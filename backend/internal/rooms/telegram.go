package rooms

import (
	"errors"
	"slices"
	"strings"
)

// ErrAlreadyInRoom rejects a Telegram user who already holds an active seat in
// another unfinished room.
var ErrAlreadyInRoom = errors.New("player is already in another room")

// ConflictError carries the active room context for an ErrAlreadyInRoom error.
type ConflictError struct {
	RoomCode     string
	RoomRevision int64
	GameID       string
	GameRevision int64
}

func (e *ConflictError) Error() string { return ErrAlreadyInRoom.Error() }

func (e *ConflictError) Unwrap() error { return ErrAlreadyInRoom }

// TelegramLeaveResult captures a committed Telegram departure so the transport
// layer can close any active WebSocket, notify survivors, and update bot timers.
type TelegramLeaveResult struct {
	Identity Identity
	Result   CommandResult
}

// TelegramSessionResult captures the issued or rotated session and any
// finished-room auto-leave committed atomically with it.
type TelegramSessionResult struct {
	Session   Session
	Reclaimed bool
	AutoLeft  *TelegramLeaveResult
}

// TelegramInviteInfo captures the public lobby metadata needed to prepare a
// Telegram invite card for an unstarted room with open seats.
type TelegramInviteInfo struct {
	Instance      string
	RoomCode      string
	PlayerCount   int
	AllowTriplets bool
}

// TelegramRoomStatus captures read-only metadata for a Telegram user's active
// seat without mutating room state or allocating a session token.
type TelegramRoomStatus struct {
	Instance      string
	RoomCode      string
	PlayerCount   int
	AllowTriplets bool
	Started       bool
	Complete      bool
}

// TelegramInlineLobbyResult captures an unstarted lobby created from a Telegram
// inline query along with any finished-room auto-leave committed atomically.
type TelegramInlineLobbyResult struct {
	Room     TelegramInviteInfo
	AutoLeft *TelegramLeaveResult
}

type preparedTelegramLeave struct {
	room         *room
	candidate    room
	playerID     string
	botID        string
	nextPlayerID uint64
	wasConnected bool
	result       CommandResult
}

// LookupTelegramSession returns a freshly rotated session for a Telegram user's
// active seat, or found == false when the user holds no active seat. Rotation
// revokes prior bearer tokens for that seat without changing room state,
// display name, retained command history, or active connection claims.
func (m *Manager) LookupTelegramSession(telegramUserID int64) (Session, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return Session{}, false, ErrInvalidCommand
	}
	r, playerID, ok := m.resolveTelegramSeat(telegramUserID)
	if !ok {
		return Session{}, false, nil
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return Session{}, false, err
	}
	m.revokeSessionTokensOnly(r, playerID)
	return m.bindSession(token, digest, r, playerID), true, nil
}

// CreateTelegramSession atomically creates a lobby bound to telegramUserID. If
// the user holds a seat in a finished room, that finished room is auto-left
// only after the new room is ready to commit. An unfinished seat returns
// *ConflictError.
func (m *Manager) CreateTelegramSession(telegramUserID int64, displayName string) (TelegramSessionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramSessionResult{}, ErrInvalidCommand
	}
	displayName, err := normalizeName(displayName)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	autoLeave, err := m.checkTelegramConflict(telegramUserID)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return TelegramSessionResult{}, err
	}
	playerID, nextPlayerID, err := m.playerID(m.nextPlayerID)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	r, err := m.newRoom(playerID, displayName)
	if err != nil {
		// Trusted callbacks may fail with secret-bearing details; the session
		// boundary must not expose them.
		return TelegramSessionResult{}, errors.New("session room creation failed")
	}
	r.members[0].TelegramUserID = telegramUserID

	var departed *TelegramLeaveResult
	if autoLeave != nil {
		leave := m.commitTelegramLeave(*autoLeave)
		departed = &leave
	}
	m.rooms[r.code] = r
	m.nextPlayerID = nextPlayerID
	m.telegramSeats[telegramUserID] = sessionRecord{room: r, playerID: playerID}
	return TelegramSessionResult{
		Session:  m.bindSession(token, digest, r, playerID),
		AutoLeft: departed,
	}, nil
}

// CreateTelegramPracticeSession atomically creates a started practice room
// bound to telegramUserID. Finished-room auto-leave and unfinished-room
// conflicts follow CreateTelegramSession.
func (m *Manager) CreateTelegramPracticeSession(telegramUserID int64, displayName string, difficulty Difficulty) (TelegramSessionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramSessionResult{}, ErrInvalidCommand
	}
	displayName, err := normalizeName(displayName)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	if difficulty != Easy && difficulty != Hard {
		return TelegramSessionResult{}, ErrInvalidCommand
	}
	autoLeave, err := m.checkTelegramConflict(telegramUserID)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return TelegramSessionResult{}, err
	}
	var ids [4]string
	nextPlayerID := m.nextPlayerID
	for i := range ids {
		if ids[i], nextPlayerID, err = m.playerID(nextPlayerID); err != nil {
			return TelegramSessionResult{}, err
		}
	}
	failed := errors.New("practice session creation failed")
	r, err := m.newRoom(ids[0], displayName)
	if err != nil {
		return TelegramSessionResult{}, failed
	}
	r.members[0].TelegramUserID = telegramUserID
	for _, id := range ids[1:] {
		if err := r.addBot(id, difficulty); err != nil {
			return TelegramSessionResult{}, failed
		}
	}
	r.members[0].Ready = true // start requires it; start clears it again
	if err := m.start(r); err != nil {
		return TelegramSessionResult{}, failed
	}

	var departed *TelegramLeaveResult
	if autoLeave != nil {
		leave := m.commitTelegramLeave(*autoLeave)
		departed = &leave
	}
	m.rooms[r.code] = r
	m.nextPlayerID = nextPlayerID
	m.nextGameID++
	m.telegramSeats[telegramUserID] = sessionRecord{room: r, playerID: ids[0]}
	return TelegramSessionResult{
		Session:  m.bindSession(token, digest, r, ids[0]),
		AutoLeft: departed,
	}, nil
}

// JoinTelegramSession either reclaims telegramUserID's existing seat in code
// (rotating the session token even if the room is full, started, or finished)
// or admits telegramUserID to a different joinable room. For a different room,
// target room existence, started, and full checks run before active-seat
// conflict or finished-room auto-leave checks.
func (m *Manager) JoinTelegramSession(telegramUserID int64, code, displayName string) (TelegramSessionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramSessionResult{}, ErrInvalidCommand
	}
	displayName, err := normalizeName(displayName)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	normalizedCode := strings.ToUpper(strings.TrimSpace(code))

	// Same-room seat reclaim runs before full/started checks and leaves room
	// state, display name, and retained command history untouched.
	if existingRoom, existingPlayerID, ok := m.resolveTelegramSeat(telegramUserID); ok && existingRoom.code == normalizedCode {
		token, digest, err := m.availableToken()
		if err != nil {
			return TelegramSessionResult{}, err
		}
		m.revokeSessionTokensOnly(existingRoom, existingPlayerID)
		return TelegramSessionResult{
			Session:   m.bindSession(token, digest, existingRoom, existingPlayerID),
			Reclaimed: true,
		}, nil
	}

	// Validate target room before conflict or finished-room auto-leave checks so
	// a missing, started, or full invite never prompts or triggers leaving room A.
	target, err := m.lobby(normalizedCode)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	if len(target.members) == 4 {
		return TelegramSessionResult{}, ErrRoomFull
	}
	if err := target.canChange(); err != nil {
		return TelegramSessionResult{}, err
	}

	autoLeave, err := m.checkTelegramConflict(telegramUserID)
	if err != nil {
		return TelegramSessionResult{}, err
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return TelegramSessionResult{}, err
	}
	playerID, nextPlayerID, err := m.playerID(m.nextPlayerID)
	if err != nil {
		return TelegramSessionResult{}, err
	}

	var departed *TelegramLeaveResult
	if autoLeave != nil {
		leave := m.commitTelegramLeave(*autoLeave)
		departed = &leave
	}
	target.members = append(target.members, Member{
		ID:             playerID,
		DisplayName:    displayName,
		TelegramUserID: telegramUserID,
	})
	target.revision++
	target.idleSince = m.options.Now()
	target.notify()
	if len(target.members) == 1 {
		target.hostID = playerID
	}
	m.nextPlayerID = nextPlayerID
	m.telegramSeats[telegramUserID] = sessionRecord{room: target, playerID: playerID}
	return TelegramSessionResult{
		Session:  m.bindSession(token, digest, target, playerID),
		AutoLeft: departed,
	}, nil
}

// LeaveTelegramSession leaves code if telegramUserID holds an active seat in
// that room, using the same departure, takeover, and bots-only deletion rules
// as LeaveRoom. If telegramUserID does not hold a seat in code, it returns
// ErrRoomNotFound.
func (m *Manager) LeaveTelegramSession(telegramUserID int64, code string) (TelegramLeaveResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramLeaveResult{}, ErrInvalidCommand
	}
	r, playerID, ok := m.resolveTelegramSeat(telegramUserID)
	if !ok || r.code != strings.ToUpper(strings.TrimSpace(code)) {
		return TelegramLeaveResult{}, ErrRoomNotFound
	}
	prepared, err := m.prepareTelegramLeave(r, playerID)
	if err != nil {
		return TelegramLeaveResult{}, err
	}
	return m.commitTelegramLeave(prepared), nil
}

// TelegramInviteRoom checks that telegramUserID holds an active seat in code
// and that the room is an unstarted lobby with fewer than four members.
func (m *Manager) TelegramInviteRoom(telegramUserID int64, code string) (TelegramInviteInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramInviteInfo{}, ErrInvalidCommand
	}
	r, _, ok := m.resolveTelegramSeat(telegramUserID)
	if !ok || r.code != strings.ToUpper(strings.TrimSpace(code)) {
		return TelegramInviteInfo{}, ErrRoomNotFound
	}
	if r.state != nil {
		return TelegramInviteInfo{}, ErrRoomStarted
	}
	if len(r.members) >= 4 {
		return TelegramInviteInfo{}, ErrRoomFull
	}
	return TelegramInviteInfo{
		RoomCode:      r.code,
		Instance:      r.instance,
		PlayerCount:   len(r.members),
		AllowTriplets: r.rules.AllowTriplets,
	}, nil
}

// LookupTelegramRoom returns read-only metadata for telegramUserID's active
// seat without mutating room state or allocating bearer tokens.
func (m *Manager) LookupTelegramRoom(telegramUserID int64) (TelegramRoomStatus, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramRoomStatus{}, false, ErrInvalidCommand
	}
	r, _, ok := m.resolveTelegramSeat(telegramUserID)
	if !ok {
		return TelegramRoomStatus{}, false, nil
	}
	return TelegramRoomStatus{
		RoomCode:      r.code,
		Instance:      r.instance,
		PlayerCount:   len(r.members),
		AllowTriplets: r.rules.AllowTriplets,
		Started:       r.state != nil,
		Complete:      r.isComplete(),
	}, true, nil
}

// CreateTelegramInlineLobby atomically creates an unstarted lobby bound to
// telegramUserID without minting an unused bearer token tombstone. Any finished
// room held by telegramUserID is auto-left atomically. An active unfinished
// seat returns *ConflictError.
func (m *Manager) CreateTelegramInlineLobby(telegramUserID int64, displayName string) (TelegramInlineLobbyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if telegramUserID <= 0 {
		return TelegramInlineLobbyResult{}, ErrInvalidCommand
	}
	displayName, err := normalizeName(displayName)
	if err != nil {
		return TelegramInlineLobbyResult{}, err
	}
	autoLeave, err := m.checkTelegramConflict(telegramUserID)
	if err != nil {
		return TelegramInlineLobbyResult{}, err
	}
	playerID, nextPlayerID, err := m.playerID(m.nextPlayerID)
	if err != nil {
		return TelegramInlineLobbyResult{}, err
	}
	r, err := m.newRoom(playerID, displayName)
	if err != nil {
		return TelegramInlineLobbyResult{}, errors.New("inline lobby creation failed")
	}
	r.members[0].TelegramUserID = telegramUserID

	var departed *TelegramLeaveResult
	if autoLeave != nil {
		leave := m.commitTelegramLeave(*autoLeave)
		departed = &leave
	}
	m.rooms[r.code] = r
	m.nextPlayerID = nextPlayerID
	m.telegramSeats[telegramUserID] = sessionRecord{room: r, playerID: playerID}
	return TelegramInlineLobbyResult{
		Room: TelegramInviteInfo{
			RoomCode:      r.code,
			Instance:      r.instance,
			PlayerCount:   len(r.members),
			AllowTriplets: r.rules.AllowTriplets,
		},
		AutoLeft: departed,
	}, nil
}

// resolveTelegramSeat requires m.mu and verifies the indexed seat still exists
// in a live room.
func (m *Manager) resolveTelegramSeat(telegramUserID int64) (*room, string, bool) {
	record, ok := m.telegramSeats[telegramUserID]
	if !ok || record.room == nil || m.rooms[record.room.code] != record.room || record.room.memberIndex(record.playerID) < 0 {
		return nil, "", false
	}
	return record.room, record.playerID, true
}

// checkTelegramConflict requires m.mu. It returns nil when telegramUserID holds
// no seat, *ConflictError when the seat is in an unfinished room, or a prepared
// auto-leave when the seat is in a finished room.
func (m *Manager) checkTelegramConflict(telegramUserID int64) (*preparedTelegramLeave, error) {
	r, playerID, ok := m.resolveTelegramSeat(telegramUserID)
	if !ok {
		return nil, nil
	}
	if !r.isComplete() {
		return nil, &ConflictError{
			RoomCode:     r.code,
			RoomRevision: r.revision,
			GameID:       r.gameID,
			GameRevision: r.gameRevision,
		}
	}
	prepared, err := m.prepareTelegramLeave(r, playerID)
	if err != nil {
		return nil, err
	}
	return &prepared, nil
}

func (m *Manager) prepareTelegramLeave(r *room, playerID string) (preparedTelegramLeave, error) {
	botID, nextPlayerID, err := m.seatBotID(r, playerID)
	if err != nil {
		return preparedTelegramLeave{}, ErrInternal
	}
	candidate := *r
	candidate.members = slices.Clone(r.members)
	if err := candidate.leave(playerID, botID); err != nil {
		return preparedTelegramLeave{}, ErrInternal
	}
	result, err := candidate.commandResult()
	if err != nil {
		return preparedTelegramLeave{}, ErrInternal
	}
	result.Changed = true
	result.Left = true
	if botID != "" {
		result.Takeover = &Takeover{Seat: r.memberIndex(playerID), PlayerID: botID}
	}
	return preparedTelegramLeave{
		room:         r,
		candidate:    candidate,
		playerID:     playerID,
		botID:        botID,
		nextPlayerID: nextPlayerID,
		wasConnected: r.anyConnected(),
		result:       result,
	}, nil
}

func (m *Manager) commitTelegramLeave(p preparedTelegramLeave) TelegramLeaveResult {
	if p.wasConnected && !p.candidate.anyConnected() {
		p.candidate.idleSince = m.options.Now()
	}
	m.release(p.room, &p.candidate, p.playerID)
	if p.botID != "" {
		m.nextPlayerID = p.nextPlayerID
	}
	*p.room = p.candidate
	return TelegramLeaveResult{
		Identity: Identity{RoomCode: p.room.code, PlayerID: p.playerID},
		Result:   p.result,
	}
}
