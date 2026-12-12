// Package rooms owns process-local lobbies and their initialized games.
package rooms

import (
	"crypto/rand"
	"fmt"
	"math"
	mathrand "math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- Each live shuffle uses a new ChaCha8 source seeded with 256 bits from crypto/rand; no predictable seeds or shared generator.
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
const codeLength = 6
const collisionRetries = 10

// Maximum exact integer supported by the wire protocol and JavaScript clients.
const maxRoomRevision int64 = 9007199254740991

// Idle timeouts: how long a room with no connected member is kept, by state.
// Each is also that room's reconnect window.
const (
	lobbyIdleTimeout    = 30 * time.Minute
	playingIdleTimeout  = 2 * time.Hour
	finishedIdleTimeout = 15 * time.Minute
)

// Options supplies nondeterministic boundaries. Nil fields use secure code
// generation, secure session tokens, and a fresh shuffle. Callbacks are serialized
// under the manager's lock and must finish without calling back into the manager. Returned decks
// remain caller-owned and must not be mutated concurrently with initialization.
type Options struct {
	GenerateInstance func() string
	GenerateCode     func() (string, error)
	GenerateToken    func() (string, error)
	NewDeck          func() ([]cards.Card, error)
	// Now supplies the manager's clock. Nil uses time.Now. Called under the manager lock.
	Now func() time.Time
}

// Expired describes one room removed by ExpireIdle. It contains no player or card data.
type Expired struct {
	Code    string
	State   string // "lobby", "playing", or "finished"
	Members int
	Idle    time.Duration
}

// MemberKind distinguishes people from server-controlled bots. The zero value
// is a human, so code that builds members without a kind builds humans.
type MemberKind uint8

const (
	HumanMember MemberKind = iota
	BotMember
)

// Difficulty is a bot's strength. Humans have NoDifficulty.
type Difficulty uint8

const (
	NoDifficulty Difficulty = iota
	Easy
	Hard
)

// botNames is the ordered pool a new bot draws its name from.
var botNames = [...]string{"Bot Ace", "Bot King", "Bot Queen", "Bot Jack"}

// Member identifies a trusted caller and their explicit lobby readiness. A bot
// is always ready and never connected. StandIn is set only on a disconnected
// human whose turns a bot plays; connecting clears it. TelegramUserID is
// backend-internal metadata (0 for anonymous web players and bots) and must
// never be exposed in wire views.
type Member struct {
	ID             string
	DisplayName    string
	Ready          bool
	Connected      bool
	Kind           MemberKind
	Difficulty     Difficulty
	StandIn        bool
	TelegramUserID int64
}

// StandInDifficulty is the strength of a bot that plays for a human: the first
// bot's in member order, or Easy when the room has none.
func StandInDifficulty(members []Member) Difficulty {
	if i := slices.IndexFunc(members, func(member Member) bool { return member.Kind == BotMember }); i >= 0 {
		return members[i].Difficulty
	}
	return Easy
}

// Snapshot is detached from authoritative room state. Members' array positions
// become fixed seats when started. Game includes private hands and is an
// internal view, not a client payload.
type Snapshot struct {
	RoomRevision int64
	GameID       string
	GameRevision int64
	Code         string
	HostID       string
	Members      []Member
	Rules        combinations.Rules
	Started      bool
	Game         *game.Snapshot
}

type room struct {
	instance     string
	observe      func(TableState)
	revision     int64
	gameID       string
	gameRevision int64
	history      map[string]map[string]retainedCommand
	connections  map[string]uint64
	code         string
	hostID       string
	members      []Member
	rules        combinations.Rules
	state        *game.State
	// idleSince is when the room last became or started being without a
	// connected member; it matters only while no member is connected.
	idleSince time.Time
}

// Manager serializes complete room operations, including generated inputs.
// Construct a manager with New; rooms are not persisted across restarts.
type Manager struct {
	mu             sync.Mutex
	rooms          map[string]*room
	options        Options
	sessions       map[[32]byte]sessionRecord
	telegramSeats  map[int64]sessionRecord
	nextPlayerID   uint64
	nextGameID     uint64
	nextConnection uint64
}

// New constructs an empty manager with the supplied generation boundaries.
func New(options Options) *Manager {
	if options.GenerateInstance == nil {
		options.GenerateInstance = func() string { return rand.Text()[:26] }
	}
	if options.GenerateCode == nil {
		options.GenerateCode = generateCode
	}
	if options.NewDeck == nil {
		options.NewDeck = shuffledDeck
	}
	if options.GenerateToken == nil {
		options.GenerateToken = generateToken
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	return &Manager{
		rooms:         make(map[string]*room),
		sessions:      make(map[[32]byte]sessionRecord),
		telegramSeats: make(map[int64]sessionRecord),
		options:       options,
	}
}

// Create admits the creator as the initially unready host and first member.
func (m *Manager) Create(playerID, displayName string) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.create(playerID, displayName)
}

// create, join, and leave require m.mu to be held.
func (m *Manager) create(playerID, displayName string) (Snapshot, error) {
	r, err := m.newRoom(playerID, displayName)
	if err != nil {
		return Snapshot{}, err
	}
	m.rooms[r.code] = r
	return r.snapshot()
}

// newRoom builds a lobby under a code no live room holds, without registering
// it. It requires m.mu to be held.
func (m *Manager) newRoom(playerID, displayName string) (*room, error) {
	displayName, err := normalizeName(displayName)
	if err != nil {
		return nil, err
	}
	if playerID == "" {
		return nil, fmt.Errorf("player ID must be nonempty")
	}
	for attempt := 0; attempt <= collisionRetries; attempt++ {
		code, err := m.options.GenerateCode()
		if err != nil {
			return nil, fmt.Errorf("generate room code: %w", err)
		}
		if len(code) != codeLength || strings.Trim(code, codeAlphabet) != "" {
			return nil, fmt.Errorf("generated room code %q is invalid", code)
		}
		if _, exists := m.rooms[code]; exists {
			continue
		}
		return &room{code: code, instance: m.options.GenerateInstance(), hostID: playerID, revision: 1, connections: make(map[string]uint64), members: []Member{{ID: playerID, DisplayName: displayName}}, idleSince: m.options.Now()}, nil
	}
	return nil, fmt.Errorf("room code collisions exhausted %d retries", collisionRetries)
}

// Join appends an unready member without changing existing readiness.
func (m *Manager) Join(code, playerID, displayName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.join(code, playerID, displayName)
}

func (m *Manager) join(code, playerID, displayName string) error {
	displayName, err := normalizeName(displayName)
	if err != nil {
		return err
	}
	r, err := m.lobby(code)
	if err != nil {
		return err
	}
	if playerID == "" {
		return fmt.Errorf("player ID must be nonempty")
	}
	if r.memberIndex(playerID) >= 0 {
		return fmt.Errorf("player is already a room member")
	}
	if len(r.members) == 4 {
		return ErrRoomFull
	}
	if err := r.canChange(); err != nil {
		return err
	}
	r.members = append(r.members, Member{ID: playerID, DisplayName: displayName})
	r.revision++
	r.idleSince = m.options.Now()
	if len(r.members) == 1 {
		r.hostID = playerID
	}
	r.notify()
	return nil
}

// Lookup trims whitespace and accepts lowercase room codes.
func (m *Manager) Lookup(code string) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(code)
	if err != nil {
		return Snapshot{}, err
	}
	return r.snapshot()
}

// SetReady changes only the identified member's lobby readiness.
func (m *Manager) SetReady(code, playerID string, ready bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.lobby(code)
	if err != nil {
		return err
	}
	return r.setReady(playerID, ready)
}

// setReady requires m.mu and an unstarted room.
func (r *room) setReady(playerID string, ready bool) error {
	index := r.memberIndex(playerID)
	if index < 0 {
		return fmt.Errorf("player is not a room member")
	}
	if r.members[index].Ready == ready {
		return nil
	}
	if err := r.canChange(); err != nil {
		return err
	}
	r.members[index].Ready = ready
	r.revision++
	return nil
}

// SetRules allows only the current host to change lobby rules. Actual changes
// clear every human's readiness; setting the existing value preserves it.
func (m *Manager) SetRules(code, playerID string, rules combinations.Rules) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.lobby(code)
	if err != nil {
		return err
	}
	if err := r.setRules(playerID, rules); err != nil {
		return err
	}
	r.notify()
	return nil
}

// setRules requires m.mu and an unstarted room.
func (r *room) setRules(playerID string, rules combinations.Rules) error {
	if err := r.requireHost(playerID); err != nil {
		return err
	}
	if r.rules != rules {
		if err := r.canChange(); err != nil {
			return err
		}
		r.revision++
		r.rules = rules
		r.clearReady()
	}
	return nil
}

// Leave removes a member, preserving survivor order and clearing human
// readiness. The earliest remaining human becomes host; empty lobbies remain.
// Leaving an unfinished game with another human still in the room gives the
// leaver's seat to a bot and keeps the game and readiness. Leaving a completed
// game discards it and returns the room to the lobby. A room left with bots but
// no humans is deleted.
func (m *Manager) Leave(code, playerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leave(code, playerID)
}

func (m *Manager) leave(code, playerID string) error {
	r, err := m.find(code)
	if err != nil {
		return err
	}
	wasConnected := r.anyConnected()
	botID, nextPlayerID, err := m.seatBotID(r, playerID)
	if err != nil {
		return err
	}
	if err := r.leave(playerID, botID); err != nil {
		return err
	}
	if wasConnected && !r.anyConnected() {
		r.idleSince = m.options.Now()
	}
	m.release(r, r, playerID)
	m.nextPlayerID = nextPlayerID
	return nil
}

// seatBotID returns the ID for the bot that takes playerID's seat on leaving,
// or "" when the leave takes no takeover: the room is a lobby, its game is
// complete, or no other human would remain. It requires m.mu; the caller
// commits the returned counter only when the departure succeeds.
func (m *Manager) seatBotID(r *room, playerID string) (string, uint64, error) {
	if r.state == nil || r.memberIndex(playerID) < 0 || !slices.ContainsFunc(r.members, func(member Member) bool { return member.Kind == HumanMember && member.ID != playerID }) {
		return "", m.nextPlayerID, nil
	}
	if snapshot, err := r.state.Snapshot(); err != nil || snapshot.Complete {
		return "", m.nextPlayerID, err
	}
	return m.playerID(m.nextPlayerID)
}

// release requires m.mu and runs once a departure commits. after is the room as
// it stands without the leaver: r itself, or the candidate about to replace it.
// It deletes a room that only bots remain in, and otherwise revokes the leaver.
func (m *Manager) release(r, after *room, playerID string) {
	if after.botsOnly() {
		m.remove(r)
		return
	}
	m.revokeSessions(r, playerID)
	delete(r.connections, playerID)
	after.notify()
}

// leave updates room state; the caller revokes ownership after success. A
// non-empty botID, from seatBotID, puts a bot in the leaver's seat and leaves
// the game and every member's readiness alone. Otherwise a started room's game
// is discarded in the same revision as the departure.
func (r *room) leave(playerID, botID string) error {
	index := r.memberIndex(playerID)
	if index < 0 {
		return fmt.Errorf("player is not a room member")
	}
	if err := r.canChange(); err != nil {
		return err
	}
	if botID != "" {
		wasHost := playerID == r.hostID
		difficulty := StandInDifficulty(r.members)
		name, ok := r.freeBotName()
		if !ok {
			return fmt.Errorf("no free bot name")
		}
		r.members[index] = Member{ID: botID, DisplayName: name, Ready: true, Kind: BotMember, Difficulty: difficulty}
		r.revision++
		if wasHost {
			r.hostID = r.firstHuman()
		}
		return nil
	}
	r.revision++
	r.members = slices.Delete(r.members, index, index+1)
	r.hostID = r.firstHuman()
	r.clearReady()
	r.clearStandIns()
	r.state, r.gameID, r.gameRevision = nil, "", 0
	return nil
}

// firstHuman is the earliest human in member order, or "" if there is none.
func (r *room) firstHuman() string {
	for _, member := range r.members {
		if member.Kind == HumanMember {
			return member.ID
		}
	}
	return ""
}

// freeBotName is the first pool name no bot in the room uses.
func (r *room) freeBotName() (string, bool) {
	for _, name := range botNames {
		if !slices.ContainsFunc(r.members, func(member Member) bool { return member.Kind == BotMember && member.DisplayName == name }) {
			return name, true
		}
	}
	return "", false
}

// addBot appends a ready bot named from the pool. The caller supplies a unique ID.
func (r *room) addBot(id string, difficulty Difficulty) error {
	if err := r.canChange(); err != nil {
		return err
	}
	name, ok := r.freeBotName()
	if !ok {
		return fmt.Errorf("no free bot name")
	}
	r.members = append(r.members, Member{ID: id, DisplayName: name, Ready: true, Kind: BotMember, Difficulty: difficulty})
	r.revision++
	return nil
}

// removeBot removes a bot, preserving survivor order and clearing human
// readiness. The caller has checked that playerID names a bot.
func (r *room) removeBot(playerID string) error {
	if err := r.canChange(); err != nil {
		return err
	}
	index := r.memberIndex(playerID)
	r.members = slices.Delete(r.members, index, index+1)
	r.revision++
	r.clearReady()
	return nil
}

// Start lets the host initialize exactly one real game from four ready members.
// Deck generation or initialization failure preserves all lobby state.
func (m *Manager) Start(code, playerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.lobby(code)
	if err != nil {
		return err
	}
	if err := r.requireHost(playerID); err != nil {
		return err
	}
	if err := m.start(r); err != nil {
		return err
	}
	m.nextGameID++
	r.notify()
	return nil
}

// start prepares a game under m.mu; callers own any actor authorization. The
// caller advances nextGameID only on commit, allowing Execute to project its
// candidate before changing authority. Every start clears human readiness,
// which afterwards means only readiness for a rematch.
func (m *Manager) start(r *room) error {
	if err := r.requireReady(); err != nil {
		return err
	}
	if err := r.canChange(); err != nil {
		return err
	}
	if m.nextGameID == math.MaxUint64 {
		return fmt.Errorf("game identifiers exhausted")
	}
	deck, err := m.options.NewDeck()
	if err != nil {
		return fmt.Errorf("generate game deck: %w", err)
	}
	state, err := game.New(deck, r.rules)
	if err != nil {
		return fmt.Errorf("initialize room game: %w", err)
	}
	r.gameID = fmt.Sprintf("game-%d", m.nextGameID+1)
	r.gameRevision = 1
	r.revision++
	r.state = &state
	r.clearReady()
	return nil
}

// requestRematch requires m.mu and a completed current game. Readiness is
// one-way until the last unready member, bots being always ready, starts the
// next game in the same transaction, regardless of presence; that start
// advances the revision once.
func (m *Manager) requestRematch(r *room, playerID string) error {
	index := r.memberIndex(playerID)
	if index < 0 {
		return fmt.Errorf("player is not a room member")
	}
	if r.members[index].Ready {
		return nil
	}
	r.members[index].Ready = true
	if r.requireReady() == nil {
		return m.start(r)
	}
	if err := r.canChange(); err != nil {
		return err
	}
	r.revision++
	return nil
}

// solo reports whether playerID is the room's only human and every other member
// is a bot.
func (r *room) solo(playerID string) bool {
	for _, member := range r.members {
		if member.Kind != BotMember && member.ID != playerID {
			return false
		}
	}
	index := r.memberIndex(playerID)
	return index >= 0 && r.members[index].Kind != BotMember
}

// rematchWithDifficulty requires m.mu, a completed game and a solo room. It sets
// every bot's difficulty in place and starts the next game: the host's readiness
// was cleared by the previous start, so it is marked here, and bots are always
// ready. The caller's candidate carries the change only if the start succeeds.
func (m *Manager) rematchWithDifficulty(r *room, playerID string, difficulty Difficulty) error {
	for i := range r.members {
		if r.members[i].Kind == BotMember {
			r.members[i].Difficulty = difficulty
		}
	}
	r.members[r.memberIndex(playerID)].Ready = true
	return m.start(r)
}

// returnToLobby requires m.mu and a completed current game. It discards the
// game and keeps members, rules and host. Human readiness is cleared; bots stay
// ready.
func (r *room) returnToLobby() error {
	if err := r.canChange(); err != nil {
		return err
	}
	r.revision++
	r.clearReady()
	r.clearStandIns()
	r.state, r.gameID, r.gameRevision = nil, "", 0
	return nil
}

// RemoveEmpty removes only an empty, unstarted lobby.
func (m *Manager) RemoveEmpty(code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.lobby(code)
	if err != nil {
		return err
	}
	if len(r.members) != 0 {
		return fmt.Errorf("room is not empty")
	}
	m.remove(r)
	return nil
}

// Expire unconditionally removes a room selected by trusted server code. It
// defines no timeout policy; ExpireIdle applies the idle policy.
func (m *Manager) Expire(code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(code)
	if err != nil {
		return err
	}
	m.remove(r)
	return nil
}

// ExpireIdle removes every room that has had no connected member for at least
// its state's timeout, revoking it exactly as Expire does. Results are sorted
// by room code. The clock is read once per sweep.
func (m *Manager) ExpireIdle() []Expired {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.options.Now()
	var removed []Expired
	for _, r := range m.rooms {
		if r.anyConnected() {
			continue
		}
		state, timeout := r.idleState()
		idle := now.Sub(r.idleSince)
		if idle < timeout {
			continue
		}
		removed = append(removed, Expired{Code: r.code, State: state, Members: len(r.members), Idle: idle})
		m.remove(r)
	}
	slices.SortFunc(removed, func(a, b Expired) int { return strings.Compare(a.Code, b.Code) })
	return removed
}

// isComplete reports whether the room currently holds a completed game.
func (r *room) isComplete() bool {
	if r.state == nil {
		return false
	}
	snapshot, err := r.state.Snapshot()
	return err == nil && snapshot.Complete
}

// idleState names the room's state and its idle timeout. A started game is
// finished only once complete and until a rematch replaces it.
func (r *room) idleState() (string, time.Duration) {
	if r.state == nil {
		return "lobby", lobbyIdleTimeout
	}
	// A snapshot failure keeps the room on the longest timeout rather than dropping a game.
	if snapshot, err := r.state.Snapshot(); err == nil && snapshot.Complete {
		return "finished", finishedIdleTimeout
	}
	return "playing", playingIdleTimeout
}

func (r *room) anyConnected() bool {
	for _, member := range r.members {
		if member.Connected {
			return true
		}
	}
	return false
}

// find and lobby require m.mu to be held.
func (m *Manager) find(code string) (*room, error) {
	r, exists := m.rooms[strings.ToUpper(strings.TrimSpace(code))]
	if !exists {
		return nil, ErrRoomNotFound
	}
	return r, nil
}

func (m *Manager) lobby(code string) (*room, error) {
	r, err := m.find(code)
	if err != nil {
		return nil, err
	}
	if r.state != nil {
		return nil, ErrRoomStarted
	}
	return r, nil
}

// requireReady checks lobby start policy without invoking the deck provider.
func (r *room) requireReady() error {
	if len(r.members) != 4 {
		return fmt.Errorf("%w: start requires exactly four members", ErrRoomNotReady)
	}
	for _, member := range r.members {
		if !member.Ready {
			return fmt.Errorf("%w: start requires every member to be ready", ErrRoomNotReady)
		}
	}
	return nil
}

func (r *room) requireHost(playerID string) error {
	if playerID == "" || playerID != r.hostID {
		return ErrForbidden
	}
	return nil
}

func (r *room) memberIndex(playerID string) int {
	for index, member := range r.members {
		if member.ID == playerID {
			return index
		}
	}
	return -1
}

// clearReady clears humans only; bots stay ready.
func (r *room) clearReady() {
	for index := range r.members {
		if r.members[index].Kind == HumanMember {
			r.members[index].Ready = false
		}
	}
}

// clearStandIns ends every stand-in, for a room that is leaving its game.
func (r *room) clearStandIns() {
	for index := range r.members {
		r.members[index].StandIn = false
	}
}

// botsOnly reports a room that has bots but no humans, which cannot be played.
func (r *room) botsOnly() bool {
	return len(r.members) > 0 && !slices.ContainsFunc(r.members, func(member Member) bool { return member.Kind == HumanMember })
}

func (r *room) snapshot() (Snapshot, error) {
	view := Snapshot{RoomRevision: r.revision, GameID: r.gameID, GameRevision: r.gameRevision, Code: r.code, HostID: r.hostID, Members: slices.Clone(r.members), Rules: r.rules, Started: r.state != nil}
	if r.state != nil {
		state, err := r.state.Snapshot()
		if err != nil {
			return Snapshot{}, fmt.Errorf("snapshot room game: %w", err)
		}
		view.Game = &state
	}
	return view, nil
}

func generateCode() (string, error) {
	var entropy [codeLength]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", err
	}
	for index, value := range entropy {
		// The 32-character alphabet divides 256, so masking is unbiased.
		entropy[index] = codeAlphabet[value&31]
	}
	return string(entropy[:]), nil
}

func shuffledDeck() ([]cards.Card, error) {
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	return cards.Shuffle(cards.NewDeck(), mathrand.New(mathrand.NewChaCha8(seed)))
}

func (r *room) canChange() error {
	if r.revision >= maxRoomRevision {
		return fmt.Errorf("room revision exhausted")
	}
	return nil
}

// NormalizeDisplayName trims surrounding whitespace and enforces Big 2's
// display name rules (1–32 valid Unicode code points, no control characters).
func NormalizeDisplayName(name string) (string, error) {
	return normalizeName(name)
}

func normalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 32 {
		return "", fmt.Errorf("%w: must contain 1–32 Unicode code points", ErrInvalidName)
	}
	for _, point := range name {
		if unicode.IsControl(point) {
			return "", fmt.Errorf("%w: must not contain control characters", ErrInvalidName)
		}
	}
	return name, nil
}
