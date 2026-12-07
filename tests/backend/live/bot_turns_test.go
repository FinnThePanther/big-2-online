package live_test

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

// fakeTimers replaces live.Options.AfterFunc. It records every scheduled
// (d, f) and never runs anything itself: tests run f from their own goroutine,
// because AfterFunc is called under the server lock and running f there would
// deadlock. stop follows time.Timer.Stop: true only before the timer fires or
// is stopped, and always false while refuseStop simulates a callback that has
// already started and is blocked on the server lock.
type fakeTimers struct {
	mu         sync.Mutex
	refuseStop bool
	timers     []*fakeTimer
}

type fakeTimer struct {
	d       time.Duration
	f       func()
	fired   bool
	stopped bool
	stops   int // calls to stop, whatever they returned
}

func (ft *fakeTimers) AfterFunc(d time.Duration, f func()) func() bool {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	timer := &fakeTimer{d: d, f: f}
	ft.timers = append(ft.timers, timer)
	return func() bool {
		ft.mu.Lock()
		defer ft.mu.Unlock()
		timer.stops++
		if timer.fired || timer.stopped || ft.refuseStop {
			return false
		}
		timer.stopped = true
		return true
	}
}

// fire runs timer i's callback on the calling goroutine, at most once. Tests
// fire only timers whose stop was not honored: after stop returns true the
// time.Timer contract says f never runs, and the server may rely on that.
func (ft *fakeTimers) fire(i int) {
	ft.mu.Lock()
	timer := ft.timers[i]
	already := timer.fired
	timer.fired = true
	ft.mu.Unlock()
	if !already {
		timer.f()
	}
}

func (ft *fakeTimers) total() int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return len(ft.timers)
}

func (ft *fakeTimers) delay(i int) time.Duration {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return ft.timers[i].d
}

func (ft *fakeTimers) stopCalls(i int) int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return ft.timers[i].stops
}

func (ft *fakeTimers) stopped(i int) bool {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return ft.timers[i].stopped
}

// pending counts timers that neither fired nor were stopped.
func (ft *fakeTimers) pending() int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	n := 0
	for _, timer := range ft.timers {
		if !timer.fired && !timer.stopped {
			n++
		}
	}
	return n
}

func (ft *fakeTimers) anyStopped() bool {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return slices.ContainsFunc(ft.timers, func(timer *fakeTimer) bool { return timer.stopped })
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * readBudget)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// deckOpenedBy rotates the ordered deck so the 3 of diamonds is dealt to seat.
func deckOpenedBy(seat int) []cards.Card {
	ordered := cards.NewDeck()
	deck := make([]cards.Card, len(ordered))
	for i, c := range ordered {
		deck[(i+seat)%len(deck)] = c
	}
	return deck
}

// botRoom is humans followed by bots, all in the lobby with everyone ready, on a
// real HTTP/WebSocket server whose deal gives the opening turn to seat opener.
type botRoom struct {
	m        *rooms.Manager
	sockets  *live.Server
	http     *httptest.Server
	url      string
	sessions []rooms.Session
	p        *commandPeers
	logs     *logSink
	opener   int
}

func newBotRoom(t *testing.T, humans, bots, opener int, options live.Options) *botRoom {
	t.Helper()
	return newBotRoomOf(t, humans, bots, opener, "easy", deckOpenedBy(opener), options)
}

// newBotRoomOf is newBotRoom with every bot added at difficulty and the given
// deal, whose 3 of diamonds must go to seat opener.
func newBotRoomOf(t *testing.T, humans, bots, opener int, difficulty string, deck []cards.Card, options live.Options) *botRoom {
	t.Helper()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return slices.Clone(deck), nil }})
	host, err := m.CreateSession("Host")
	must(t, err)
	sessions := []rooms.Session{host}
	for range humans - 1 {
		guest, err := m.JoinSession(host.Identity.RoomCode, "Guest")
		must(t, err)
		sessions = append(sessions, guest)
	}
	logs := &logSink{}
	options.Logger = logs.logger()
	sockets, err := live.New(m, options)
	must(t, err)
	server := httptest.NewServer(sockets)
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	p := connectCommands(t, m, sessions, url)
	for range bots {
		p.mutate(t, 0, "add_bot", roomFields(p.states[0].RoomRevision, `,"difficulty":"`+difficulty+`"`), "room_updated")
	}
	for i := range sessions {
		p.mutate(t, i, "set_ready", roomFields(p.states[i].RoomRevision, `,"ready":true`), "room_updated")
	}
	return &botRoom{m: m, sockets: sockets, http: server, url: url, sessions: sessions, p: p, logs: logs, opener: opener}
}

// start sends the host's start_game and reads its result and every connected
// peer's game_started.
func (b *botRoom) start(t *testing.T) (string, *string) {
	t.Helper()
	raw, id := intent("start_game", roomFields(b.p.states[0].RoomRevision, ""))
	send(t, b.p.clients[0], raw)
	intentResult(t, b.p.clients[0], "accepted", "", id, b.sessions)
	for i, c := range b.p.clients {
		if c != nil {
			b.p.states[i], _ = event(t, c, "game_started")
		}
	}
	// Check the dealt state the host received, not the live room: with a real
	// timer the opening bot may already have moved.
	if turn := b.p.states[0].Game.Turn; turn != b.opener {
		t.Fatalf("fixture error: seat %d has the opening turn, want %d", turn, b.opener)
	}
	return raw, id
}

// next reads one event from c and requires it to be the single state event for
// a committed move: state_updated, or game_completed for the winning move, with
// the game revision one past prev and nothing but the recipient's own cards and
// the public play in the payload. A command_result fails the type check.
func (b *botRoom) next(t *testing.T, c *websocket.Conn, prev protocol.RoomState) protocol.RoomState {
	t.Helper()
	_, raw := read(t, c)
	var e protocol.StateEvent
	must(t, json.Unmarshal(raw, &e))
	g := e.State.Game
	if g == nil {
		t.Fatalf("want a game state event, got %s", raw)
	}
	want := "state_updated"
	if g.Complete {
		want = "game_completed"
	}
	if e.Type != want {
		t.Fatalf("want %s, got %s", want, raw)
	}
	fastForwarded := g.Complete && prev.Game.HandCounts[prev.Game.Seat] == 0
	if fastForwarded {
		if g.GameRevision < prev.Game.GameRevision+1 {
			t.Fatalf("want %s at game revision >= %d, got %s", want, prev.Game.GameRevision+1, raw)
		}
	} else if g.GameRevision != prev.Game.GameRevision+1 {
		t.Fatalf("want %s at game revision %d, got %s", want, prev.Game.GameRevision+1, raw)
	}
	privatePayload(t, raw, append(slices.Clone([]protocol.Card(g.Hand)), g.CurrentPlay.Cards...), b.sessions)
	return e.State
}

// hardOpenerDeck deals seat 1 a hand whose unique best plan (fewest
// combinations, then fewest singles) is the four pairs 3, 5, 8 and J plus the
// five singles 6, 9, 10, K and 2 (no five-card hand exists in it: its ranks
// contain no straight window, no suit has five cards, and nothing is tripled).
// Hard therefore opens with the pair of 3s, where Easy opens with the single
// 3 of diamonds. The other 39 cards go round-robin to seats 0, 2 and 3.
func hardOpenerDeck() []cards.Card {
	d, c, h, s := cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades
	hand := []cards.Card{
		{Rank: cards.Three, Suit: d}, {Rank: cards.Three, Suit: c},
		{Rank: cards.Five, Suit: h}, {Rank: cards.Five, Suit: s},
		{Rank: cards.Eight, Suit: d}, {Rank: cards.Eight, Suit: c},
		{Rank: cards.Jack, Suit: h}, {Rank: cards.Jack, Suit: s},
		{Rank: cards.Six, Suit: h}, {Rank: cards.Nine, Suit: s}, {Rank: cards.Ten, Suit: c},
		{Rank: cards.King, Suit: d}, {Rank: cards.Two, Suit: s},
	}
	deck := make([]cards.Card, 52)
	rest := slices.DeleteFunc(cards.NewDeck(), func(card cards.Card) bool { return slices.Contains(hand, card) })
	others := []int{0, 2, 3}
	for i, card := range rest {
		deck[4*(i/3)+others[i%3]] = card
	}
	for i, card := range hand {
		deck[4*i+1] = card
	}
	return deck
}

// humanRand is the generator behind the human's Easy moves, in both the wire
// game and its replay.
func humanRand() *rand.Rand { return rand.New(rand.NewPCG(7, 7)) }

// replayGame plays the deal out in the domain with the human's Easy policy at
// seat 0 and bot at the other three seats, and returns every action in order.
func replayGame(t *testing.T, deck []cards.Card, bot bots.Bot) []game.Action {
	t.Helper()
	state, err := game.New(deck, combinations.Rules{})
	must(t, err)
	human := humanRand()
	var actions []game.Action
	for {
		snapshot, err := state.Snapshot()
		must(t, err)
		if snapshot.Complete {
			return actions
		}
		view, err := state.ViewFor(snapshot.Turn)
		must(t, err)
		chooser := bot
		if snapshot.Turn == 0 {
			chooser = bots.Easy{}
		}
		action, err := chooser.Choose(view, human)
		must(t, err)
		slices.SortFunc(action.Cards, cards.Compare)
		actions = append(actions, action)
		state, err = state.Apply(action)
		must(t, err)
	}
}

// DEV-122 AC1, AC7, AC12 and DEV-126 AC13, AC15: one human and three bots of
// one difficulty play a whole game over real sockets with the default timer,
// and the winner's game_completed ends it. The bots are added over the wire at
// that difficulty and show it on every member. The bot dealt the 3 of diamonds
// opens with the play only its difficulty chooses: the single 3 of diamonds
// for Easy, the pair of 3s for Hard (see hardOpenerDeck). Easy plays from the
// server's random source, so only Hard can be replayed: the whole game is
// replayed in the domain from the same deal with bots.Hard in the bot seats and
// must equal the wire game action for action. Together the pair opening (which
// an Easy-dispatched bot cannot play) and the exact replay show Hard ran.
// Every bot move reaches the human as exactly one state event and never as a
// command_result. Each bot move is logged once with the documented fields and
// no private data. The finished game shows every bot ready, so the human's
// request_rematch alone starts the next game, whose opener (a bot again, from
// the same deal) moves with no human action.
func TestBotsPlayAFullGameThenRematchOverTheWire(t *testing.T) {
	threeOfDiamonds := protocol.Card{Rank: cards.Three, Suit: cards.Diamonds}
	for _, tc := range []struct {
		difficulty string
		deck       []cards.Card
		opening    []protocol.Card
		replay     bots.Bot // nil when the bot is not deterministic
	}{
		{"easy", deckOpenedBy(1), []protocol.Card{threeOfDiamonds}, nil},
		{"hard", hardOpenerDeck(), []protocol.Card{threeOfDiamonds, {Rank: cards.Three, Suit: cards.Clubs}}, bots.Hard{}},
	} {
		t.Run(tc.difficulty, func(t *testing.T) {
			br := newBotRoomOf(t, 1, 3, 1, tc.difficulty, tc.deck, live.Options{BotDelay: func() time.Duration { return time.Millisecond }})
			wire := playBotGameThenRematch(t, br, tc.difficulty, tc.opening)
			if tc.replay == nil {
				return
			}
			if want := replayGame(t, tc.deck, tc.replay); len(wire) > len(want) || !slices.EqualFunc(wire, want[:len(wire)], sameAction) {
				t.Fatalf("the wire game's actions differ from the %s replay:\nwire   %v\nreplay %v", tc.difficulty, wire, want)
			}
		})
	}
}

// DEV-130 AC3, AC4: after an Easy-bot game over the wire, the host's
// rematch_with_difficulty "hard" is accepted privately and answered by exactly
// one game_started (no room_updated: the next event the host reads is the
// opener's own state_updated). Every bot keeps its ID, name and seat but now
// reports "hard", and the bot dealt the 3 of diamonds opens the new game with
// the pair of 3s that only Hard chooses, where in the Easy game on this same
// deal it opened with the single 3 of diamonds.
func TestRematchWithDifficultyBotsOpenAtTheNewDifficultyOverTheWire(t *testing.T) {
	threeOfDiamonds := protocol.Card{Rank: cards.Three, Suit: cards.Diamonds}
	br := newBotRoomOf(t, 1, 3, 1, "easy", hardOpenerDeck(), live.Options{BotDelay: func() time.Duration { return time.Millisecond }})
	human := br.p.clients[0]
	_, finished := playBotGame(t, br, "easy", []protocol.Card{threeOfDiamonds})

	raw, id := intent("rematch_with_difficulty", `,"game_id":"`+finished.Game.GameID+`","difficulty":"hard"`)
	send(t, human, raw)
	intentResult(t, human, "accepted", "", id, br.sessions)
	started, _ := event(t, human, "game_started")
	if started.Game.GameID == finished.Game.GameID || started.Game.GameRevision != 1 || started.Game.Turn != 1 {
		t.Fatalf("rematch state = %+v, want a fresh game opened by the bot at seat 1", started.Game)
	}
	for seat, member := range started.Members {
		old := finished.Members[seat]
		if member.PlayerID != old.PlayerID || member.DisplayName != old.DisplayName || member.Kind != old.Kind {
			t.Fatalf("seat %d member = %+v, want %+v unchanged except for difficulty", seat, member, old)
		}
		if member.Kind == protocol.KindBot && (member.Difficulty == nil || *member.Difficulty != protocol.DifficultyHard) {
			t.Fatalf("seat %d bot = %+v, want difficulty hard", seat, member)
		}
	}
	opened := br.next(t, human, started)
	if want := []protocol.Card{threeOfDiamonds, {Rank: cards.Three, Suit: cards.Clubs}}; !sameCards(opened.Game.CurrentPlay.Cards, want) {
		t.Fatalf("the rematch opener played %v, want Hard's pair of 3s", opened.Game.CurrentPlay.Cards)
	}
}

func sameAction(a, b game.Action) bool {
	return a.Kind == b.Kind && a.Seat == b.Seat && slices.Equal(a.Cards, b.Cards)
}

// wireAction is the move that took the human's view from before to after,
// with its cards in ascending order.
func wireAction(before, after protocol.RoomState) game.Action {
	seat := before.Game.Turn
	if after.Game.HandCounts[seat] == before.Game.HandCounts[seat] {
		return game.Action{Kind: game.Pass, Seat: seat}
	}
	played := toCards(after.Game.CurrentPlay.Cards)
	slices.SortFunc(played, cards.Compare)
	return game.Action{Kind: game.Play, Seat: seat, Cards: played}
}

func playBotGameThenRematch(t *testing.T, br *botRoom, difficulty string, opening []protocol.Card) []game.Action {
	t.Helper()
	human := br.p.clients[0]
	actions, state := playBotGame(t, br, difficulty, opening)
	finished := state.Game.GameID
	raw, id := intent("request_rematch", `,"game_id":"`+finished+`"`)
	send(t, human, raw)
	intentResult(t, human, "accepted", "", id, br.sessions)
	started, _ := event(t, human, "game_started")
	if started.Game.GameID == finished || started.Game.GameRevision != 1 || started.Game.Turn != 1 {
		t.Fatalf("rematch state = %+v, want a fresh game opened by the bot at seat 1", started.Game)
	}
	opened := br.next(t, human, started)
	if opened.Game.Turn != 2 || !slices.Contains(opened.Game.CurrentPlay.Cards, protocol.Card{Rank: cards.Three, Suit: cards.Diamonds}) {
		t.Fatalf("the rematch opener did not move on its own: %+v", opened.Game)
	}
	return actions
}

// playBotGame starts the room's game and plays it to the winner's
// game_completed, checking the opening and the per-move logs on the way. It
// returns the actions in order and the human's final state.
func playBotGame(t *testing.T, br *botRoom, difficulty string, opening []protocol.Card) ([]game.Action, protocol.RoomState) {
	t.Helper()
	human := br.p.clients[0]
	br.start(t)
	state := br.p.states[0]
	rng := humanRand()

	var actions []game.Action
	var moves []botMove
	fastForwarded := 0
	for !state.Game.Complete {
		before := state
		if state.Game.Turn == state.Game.Seat {
			kind, fields := humanMove(t, state.Game, rng)
			raw, id := intent(kind, fields)
			send(t, human, raw)
			intentResult(t, human, "accepted", "", id, br.sessions)
			state = br.next(t, human, before)
			actions = append(actions, wireAction(before, state))
			continue
		}
		state = br.next(t, human, before)
		if state.Game.Complete && state.Game.GameRevision > before.Game.GameRevision+1 {
			fastForwarded += int(state.Game.GameRevision - before.Game.GameRevision)
			continue
		}
		moves = append(moves, botMove{before, state})
		actions = append(actions, wireAction(before, state))
	}

	if len(moves) == 0 || moves[0].before.Game.Turn != 1 || !sameCards(moves[0].after.Game.CurrentPlay.Cards, opening) {
		t.Fatalf("the %s bot holding the 3 of diamonds did not open with %v after start_game: %+v", difficulty, opening, moves)
	}
	if state.Game.Winner < 0 || state.Game.Winner > 3 || len(state.Game.Placements) != 4 || !lookup(t, br.m, state.RoomCode).Game.Complete {
		t.Fatalf("finished game = %+v, want a winner, 4 placements, and a complete room", state.Game)
	}
	for _, member := range state.Members {
		if member.Kind == protocol.KindBot && (!member.Ready || member.Difficulty == nil || string(*member.Difficulty) != difficulty) {
			t.Fatalf("game_completed shows bot %+v, want it ready at difficulty %s", member, difficulty)
		}
	}

	records := waitForLog(t, br.logs, "a log line per bot move", func(rs []record) bool {
		return len(botAccepted(rs)) == len(moves)+fastForwarded
	})
	checkBotMoveLogs(t, records, state, moves)
	return actions, state
}

func sameCards(got, want []protocol.Card) bool {
	return len(got) == len(want) && !slices.ContainsFunc(want, func(c protocol.Card) bool { return !slices.Contains(got, c) })
}

// humanMove chooses the human's reply with the same Easy bot, from nothing but
// the human's own wire state.
func humanMove(t *testing.T, g *protocol.GameState, rng *rand.Rand) (kind, fields string) {
	t.Helper()
	view := game.PlayerView{
		Seat: g.Seat, Hand: toCards(g.Hand), HandCounts: g.HandCounts, Rules: combinations.Rules{AllowTriplets: g.Rules.AllowTriplets},
		Turn: g.Turn, CurrentPlay: combinations.Combination{Type: g.CurrentPlay.Type, Cards: toCards(g.CurrentPlay.Cards)},
		LastPlayer: g.LastPlayer, Opening: g.Opening, Passed: g.Passed, PassCount: g.PassCount, Complete: g.Complete, Winner: g.Winner,
	}
	action, err := bots.Easy{}.Choose(view, rng)
	must(t, err)
	id, _ := json.Marshal(g.GameID)
	fields = `,"game_id":` + string(id) + `,"expected_game_revision":` + strconv.FormatInt(g.GameRevision, 10)
	if action.Kind == game.Pass {
		return "pass", fields
	}
	wire := make([]protocol.Card, len(action.Cards))
	for i, c := range action.Cards {
		wire[i] = protocol.Card(c)
	}
	encoded, err := json.Marshal(wire)
	must(t, err)
	return "play", fields + `,"cards":` + string(encoded)
}

func toCards[S ~[]protocol.Card](in S) []cards.Card {
	out := make([]cards.Card, len(in))
	for i, c := range in {
		out[i] = cards.Card(c)
	}
	return out
}

func botAccepted(records []record) []record {
	return where(records, func(r record) bool { return r.msg() == "command accepted" && r["bot"] == true })
}

// botMove is one bot's committed move as the human saw it.
type botMove struct{ before, after protocol.RoomState }

// checkBotMoveLogs matches each bot move the human observed with its one log
// line, and scans the whole log for private data.
func checkBotMoveLogs(t *testing.T, records []record, final protocol.RoomState, moves []botMove) {
	t.Helper()
	lines := botAccepted(records)
	for i, move := range moves {
		before, after := move.before, move.after
		actor := before.Game.Turn
		matches := where(lines, func(r record) bool { return r.num(t, "game_revision") == after.Game.GameRevision })
		if len(matches) != 1 {
			t.Fatalf("move %d (game revision %d) has %d log lines, want 1", i, after.Game.GameRevision, len(matches))
		}
		r := matches[0]
		_, hasConn := r["conn_id"]
		_, hasCommandID := r["command_id"]
		played := after.Game.HandCounts[actor] < before.Game.HandCounts[actor]
		wantCommand := "pass"
		if played {
			wantCommand = "play"
		}
		if r["level"] != "INFO" || hasConn || hasCommandID || r.str(t, "room_code") != after.RoomCode || r.str(t, "player_id") != before.Members[actor].PlayerID ||
			r.str(t, "command") != wantCommand || r.num(t, "room_revision") != after.RoomRevision || r.str(t, "game_id") != after.Game.GameID ||
			!r.flag(t, "changed") || r.flag(t, "replay") {
			t.Fatalf("move %d log line = %v, want a bot %s by %s at room revision %d", i, r, wantCommand, before.Members[actor].PlayerID, after.RoomRevision)
		}
		cardsField, hasCards := r["cards"]
		if hasCards != played {
			t.Fatalf("move %d log line %v: cards present = %v, want %v", i, r, hasCards, played)
		}
		if played {
			encoded, err := json.Marshal(cardsField)
			must(t, err)
			var logged []protocol.Card
			must(t, json.Unmarshal(encoded, &logged))
			wantCount := before.Game.HandCounts[actor] - after.Game.HandCounts[actor]
			if len(after.Game.CurrentPlay.Cards) > 0 {
				if !slices.Equal(logged, []protocol.Card(after.Game.CurrentPlay.Cards)) {
					t.Fatalf("move %d logged cards %v, want the public play %v", i, logged, after.Game.CurrentPlay.Cards)
				}
			} else if len(logged) != wantCount {
				t.Fatalf("move %d logged %d cards %v on immediate trick reset, want %d", i, len(logged), logged, wantCount)
			}
		}
	}
	completed := where(records, func(r record) bool { return r.msg() == "game completed" && r["room_code"] == final.RoomCode })
	if len(completed) != 1 || completed[0].str(t, "winner") != final.Members[final.Game.Winner].PlayerID {
		t.Fatalf("game completed lines = %v, want one naming the winner", completed)
	}
	for _, r := range records {
		for key, value := range r {
			switch key {
			case "hand", "hand_counts":
				t.Fatalf("private key %q in log line %v", key, r)
			case "cards":
				if cards, _ := value.([]any); r.msg() != "command accepted" || r["command"] != "play" || len(cards) == 0 || len(cards) > 5 {
					t.Fatalf("cards logged on %v", r)
				}
			default:
				if encoded, _ := json.Marshal(value); strings.Contains(string(encoded), `"rank"`) {
					t.Fatalf("card-shaped value under %q in %v", key, r)
				}
			}
		}
	}
}

// DEV-122 AC5, AC6, AC8, AC9: scheduling is driven only by fresh commits.
// With every timer under the test's control: nothing is scheduled in the lobby;
// start_game schedules exactly one move with the injected delay and commits
// nothing until it fires; a replayed start and a rejected play schedule or
// cancel nothing; a disconnect or reconnect neither cancels nor reschedules the
// pending move; bots keep moving while the only human is away, one separately
// scheduled move at a time with a fresh delay for each, and stop at the human's
// turn.
func TestBotMovesAreScheduledByFreshCommitsAndIgnorePresence(t *testing.T) {
	timers := &fakeTimers{}
	var calls atomic.Int64
	br := newBotRoom(t, 1, 3, 1, live.Options{
		AfterFunc: timers.AfterFunc,
		BotRand:   rand.New(rand.NewPCG(1, 2)),
		BotDelay:  func() time.Duration { return time.Duration(calls.Add(1)) * time.Second },
	})
	code := br.p.states[0].RoomCode
	human := br.p.clients[0]
	if timers.total() != 0 {
		t.Fatalf("the lobby scheduled %d bot moves", timers.total())
	}

	raw, id := br.start(t)
	if timers.total() != 1 || timers.delay(0) != time.Second || lookup(t, br.m, code).GameRevision != 1 {
		t.Fatalf("after start: %d timers, first delay %v, game revision %d; want one 1s timer and no committed move", timers.total(), timers.delay(0), lookup(t, br.m, code).GameRevision)
	}

	send(t, human, raw) // a retry of start_game replays the retained outcome
	intentResult(t, human, "accepted", "", id, br.sessions)
	event(t, human, "state_snapshot")
	rejected, rejectedID := intent("play", gameFields(br.p.states[0], `,"cards":[{"rank":1,"suit":1}]`))
	send(t, human, rejected) // seat 1 holds the turn, not the human
	intentResult(t, human, "rejected", protocol.ErrNotYourTurn, rejectedID, br.sessions)
	syncState(t, human) // the handler for the commands above has finished
	if timers.total() != 1 || timers.stopped(0) {
		t.Fatalf("a replay or rejection touched the pending move: %d timers, stopped = %v", timers.total(), timers.stopped(0))
	}

	human.Close()
	waitFor(t, "the disconnect", func() bool { return !lookup(t, br.m, code).Members[0].Connected })
	timers.fire(0)
	if got := lookup(t, br.m, code); got.GameRevision != 2 || got.Game.Turn != 2 || timers.total() != 2 || timers.delay(1) != 2*time.Second || timers.pending() != 1 {
		t.Fatalf("after the first bot moved with the human away: game revision %d, turn %d, %d timers, pending %d; want revision 2, turn 2, a second 2s timer", got.GameRevision, got.Game.Turn, timers.total(), timers.pending())
	}

	human = dial(t, br.url, nil)
	br.p.clients[0] = human
	br.p.states[0], _ = authenticate(t, human, br.sessions[0].Token)
	timers.fire(1)
	br.p.states[0] = br.next(t, human, br.p.states[0])
	if g := br.p.states[0].Game; g.GameRevision != 3 || g.Turn != 3 || timers.total() != 3 || timers.delay(2) != 3*time.Second || timers.pending() != 1 {
		t.Fatalf("after the reconnect: game %+v, %d timers, pending %d; want the second bot's move applied and a third 3s timer", g, timers.total(), timers.pending())
	}

	timers.fire(2)
	br.p.states[0] = br.next(t, human, br.p.states[0])
	if g := br.p.states[0].Game; g.GameRevision != 4 || g.Turn != 0 || timers.total() != 3 || timers.pending() != 0 {
		t.Fatalf("at the human's turn: game %+v, %d timers, pending %d; want no further move scheduled", g, timers.total(), timers.pending())
	}
	if timers.anyStopped() {
		t.Fatal("a presence change, replay, or rejection cancelled a pending move")
	}
	if got := syncState(t, human); !reflect.DeepEqual(got, br.p.states[0]) {
		t.Fatalf("an extra event preceded the sync: %+v, want %+v", got, br.p.states[0])
	}
}

// DEV-122 AC5: without an injected BotDelay every move waits 0.8 to 1.6 seconds,
// drawn per move, and still commits nothing before its callback runs.
func TestDefaultBotDelayIsBetween800And1600Milliseconds(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoom(t, 1, 3, 1, live.Options{AfterFunc: timers.AfterFunc, BotRand: rand.New(rand.NewPCG(3, 4))})
	code := br.p.states[0].RoomCode
	br.start(t)
	for i := range 3 {
		if timers.total() != i+1 || lookup(t, br.m, code).GameRevision != int64(i+1) {
			t.Fatalf("before firing %d: %d timers, game revision %d; want one new timer and no move ahead of its callback", i, timers.total(), lookup(t, br.m, code).GameRevision)
		}
		timers.fire(i)
		br.p.states[0] = br.next(t, br.p.clients[0], br.p.states[0])
	}
	var delays []time.Duration
	for i := range timers.total() {
		d := timers.delay(i)
		if d < 800*time.Millisecond || d > 1600*time.Millisecond {
			t.Fatalf("delay %d = %v, want within [800ms, 1600ms]", i, d)
		}
		delays = append(delays, d)
	}
	if len(delays) != 3 || (delays[0] == delays[1] && delays[1] == delays[2]) {
		t.Fatalf("delays = %v, want three separate draws", delays)
	}
}

// DEV-122 AC2, AC3 and DEV-129: a human leaving during a bot's delay changes the
// game under the pending move. The server tries to cancel it, and the callback
// that was already running (stop reports false) applies nothing, sends nothing,
// and logs no failure. The room is gone when the only human left. Otherwise a
// bot takes the seat, the game goes on unchanged, and the bot on turn gets a
// replacement timer.
func TestPendingBotMoveDoesNothingAfterAHumanLeaves(t *testing.T) {
	for _, tc := range []struct {
		name         string
		humans, bots int
		leaver       int
	}{
		{"last human, room deleted", 1, 3, 0},
		{"one of two humans, a bot takes the seat", 2, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timers := &fakeTimers{refuseStop: true}
			br := newBotRoom(t, tc.humans, tc.bots, tc.humans, live.Options{AfterFunc: timers.AfterFunc})
			code := br.p.states[0].RoomCode
			br.start(t)
			if timers.total() != 1 {
				t.Fatalf("%d timers after start, want 1", timers.total())
			}

			leaver := br.p.clients[tc.leaver]
			raw, id := intent("leave_room", roomFields(br.p.states[tc.leaver].RoomRevision, ""))
			send(t, leaver, raw)
			intentResult(t, leaver, "accepted", "", id, br.sessions)
			closed(t, leaver, 1000)
			br.p.clients[tc.leaver] = nil
			waitFor(t, "the pending move to be cancelled", func() bool { return timers.stopCalls(0) > 0 })
			var takeover protocol.RoomState
			if tc.humans > 1 {
				takeover, _ = event(t, br.p.clients[0], "room_updated")
			}
			before, beforeErr := br.m.Lookup(code)

			timers.fire(0) // the timer had already expired, so stop could not catch it
			// Refusing stop has served its purpose. Left on, cleanup could never stop the
			// replacement move's timer, and Close would wait for a callback that never runs.
			timers.mu.Lock()
			timers.refuseStop = false
			timers.mu.Unlock()

			after, afterErr := br.m.Lookup(code)
			if !errors.Is(afterErr, beforeErr) || !reflect.DeepEqual(after, before) {
				t.Fatalf("firing changed the room: %+v / %v, was %+v / %v", after, afterErr, before, beforeErr)
			}
			if tc.humans == 1 {
				if !errors.Is(afterErr, rooms.ErrRoomNotFound) {
					t.Fatalf("lookup after the last human left error = %v, want ErrRoomNotFound", afterErr)
				}
			} else if got := syncState(t, br.p.clients[0]); !got.Started || got.Game == nil || !reflect.DeepEqual(got, takeover) || timers.total() != 2 {
				t.Fatalf("survivor state = %+v with %d timers, want the unchanged takeover state %+v and one replacement timer", got, timers.total(), takeover)
			}
			records := br.logs.records(t)
			if len(botAccepted(records)) != 0 || len(where(records, func(r record) bool { return r["level"] == "ERROR" })) != 0 {
				t.Fatalf("a dropped move logged a bot move or an error:\n%s", br.logs.String())
			}
			if taken := where(records, func(r record) bool { return r.msg() == "seat taken over" }); len(taken) != tc.humans-1 {
				t.Fatalf("%d seat taken over lines, want one only when a bot took a seat:\n%s", len(taken), br.logs.String())
			}
		})
	}
}

// DEV-129 AC5, AC13, AC14: a human leaving an unfinished game while another
// human remains is answered with the private accepted result and close 1000, and
// the other human gets exactly one room_updated that shows the same game with a
// ready, disconnected Easy bot in the leaver's member slot. The leaver was on
// turn, so one move is scheduled through the timer seam; when it fires the
// other human sees one state_updated and no command_result. The server logs the
// takeover once, with only the room code, the seat and the bot's ID.
func TestMidGameLeaveHandsTheSeatToABotOnTheWire(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoom(t, 2, 2, 1, live.Options{AfterFunc: timers.AfterFunc})
	br.start(t)
	if timers.total() != 0 {
		t.Fatalf("%d timers after the start, want none while a human is on turn", timers.total())
	}
	before := br.p.states[0]
	leaver := br.p.clients[1]
	raw, id := intent("leave_room", roomFields(br.p.states[1].RoomRevision, ""))
	send(t, leaver, raw)
	r := intentResult(t, leaver, "accepted", "", id, br.sessions)
	// The leaver's result keeps the departure shape: room context only, no game.
	wantContext := br.p.states[1]
	wantContext.RoomRevision++
	wantContext.Game = nil
	checkContext(t, r, wantContext)
	closed(t, leaver, 1000)
	br.p.clients[1] = nil

	state, encoded := event(t, br.p.clients[0], "room_updated")
	br.p.states[0] = state
	if !state.Started || state.Game == nil || len(state.Members) != 4 {
		t.Fatalf("room_updated = %+v, want the started game with four members", state)
	}
	privatePayload(t, encoded, append(slices.Clone([]protocol.Card(state.Game.Hand)), state.Game.CurrentPlay.Cards...), br.sessions)
	bot := state.Members[1]
	if state.RoomRevision != before.RoomRevision+1 || state.Game.GameID != before.Game.GameID || state.Game.GameRevision != before.Game.GameRevision {
		t.Fatalf("room_updated = %+v, want the same game at one more room revision with four members", state)
	}
	if bot.Kind != protocol.KindBot || bot.PlayerID == br.sessions[1].Identity.PlayerID || !bot.Ready || bot.Connected || bot.Difficulty == nil || *bot.Difficulty != protocol.DifficultyEasy {
		t.Fatalf("member 1 = %+v, want a new ready, disconnected Easy bot", bot)
	}
	if timers.total() != 1 {
		t.Fatalf("%d timers after the takeover, want one for the bot on turn", timers.total())
	}
	timers.fire(0)
	br.p.states[0] = br.next(t, br.p.clients[0], br.p.states[0])

	taken := where(br.logs.records(t), func(r record) bool { return r.msg() == "seat taken over" })
	if len(taken) != 1 {
		t.Fatalf("%d seat taken over lines, want 1:\n%s", len(taken), br.logs.String())
	}
	line := taken[0]
	if line["level"] != "INFO" || line.str(t, "room_code") != state.RoomCode || line.num(t, "seat") != 1 || line.str(t, "player_id") != bot.PlayerID || len(line) != 6 {
		t.Fatalf("log line = %v, want INFO with exactly time, level, msg, room_code, seat 1 and the bot's player_id", line)
	}
}

// DEV-122 AC4: shutdown stops every pending move and joins the callbacks that
// stop could not catch. When stop reports the callback already started,
// Close must wait for it rather than return while it may still touch the server.
func TestShutdownStopsPendingMovesAndJoinsRunningCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name       string
		refuseStop bool
	}{
		{"stop succeeds", false},
		{"stop reports the callback already started", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timers := &fakeTimers{}
			br := newBotRoom(t, 1, 3, 1, live.Options{AfterFunc: timers.AfterFunc})
			code := br.p.states[0].RoomCode
			br.start(t)
			before := lookup(t, br.m, code)
			timers.mu.Lock()
			timers.refuseStop = tc.refuseStop
			timers.mu.Unlock()

			closing := make(chan error, 1)
			go func() { closing <- br.sockets.Close() }()
			if tc.refuseStop {
				select {
				case err := <-closing:
					t.Fatalf("Close returned (%v) before the started callback finished", err)
				case <-time.After(150 * time.Millisecond):
				}
				if timers.stopCalls(0) == 0 {
					t.Fatal("Close did not try to stop the pending move")
				}
			} else {
				must(t, <-closing)
				if !timers.stopped(0) {
					t.Fatal("Close did not stop the pending move")
				}
			}

			if tc.refuseStop {
				timers.fire(0)
				select {
				case err := <-closing:
					must(t, err)
				case <-time.After(2 * readBudget):
					t.Fatal("Close did not return after the callback finished")
				}
			}
			// Shutdown itself disconnects the human (a room-only revision); the game must not move.
			if got := lookup(t, br.m, code); got.GameRevision != before.GameRevision || !reflect.DeepEqual(got.Game, before.Game) {
				t.Fatalf("a callback during or after shutdown changed the game: %+v, was %+v", got.Game, before.Game)
			}
			if lines := botAccepted(br.logs.records(t)); len(lines) != 0 {
				t.Fatalf("a callback during or after shutdown logged a bot move: %v", lines)
			}
		})
	}
}

// DEV-122 AC4: with the real time.AfterFunc and a 1 ms delay, closing the server
// at the moment the first timers are due leaves no goroutine behind and lets no
// move land afterwards.
func TestCloseLeavesNoBotGoroutinesBehind(t *testing.T) {
	baseline := runtime.NumGoroutine()
	for range 8 {
		br := newBotRoom(t, 1, 3, 1, live.Options{BotDelay: func() time.Duration { return time.Millisecond }})
		code := br.p.states[0].RoomCode
		br.start(t)
		must(t, br.sockets.Close())
		br.http.Close()
		for _, c := range br.p.clients {
			c.Close()
		}
		settled := lookup(t, br.m, code)
		time.Sleep(10 * time.Millisecond)
		if got := lookup(t, br.m, code); !reflect.DeepEqual(got, settled) {
			t.Fatalf("a move landed after Close returned: %+v, was %+v", got, settled)
		}
	}
	waitFor(t, "goroutines to return to baseline", func() bool { return runtime.NumGoroutine() <= baseline })
}

// DEV-124 AC5: a practice game is started over HTTP, where no WebSocket exists
// to drive the bots, so the first human to authenticate starts them. A game
// waiting on a bot gets exactly one scheduled move with the normal delay, which
// is delivered as state_updated at game revision 2. A second authenticate that
// replaces the connection while that move is pending neither adds nor cancels
// one. When the human holds the 3 of diamonds, nothing is scheduled.
func TestAuthenticatingIntoAPracticeGameSchedulesTheWaitingBotOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opener int
		timers int
	}{
		{"a bot holds the 3 of diamonds", 1, 1},
		{"the human holds the 3 of diamonds", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deck := deckOpenedBy(tc.opener)
			m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return slices.Clone(deck), nil }})
			session, err := m.CreatePracticeSession("Host", rooms.Easy)
			must(t, err)
			timers := &fakeTimers{}
			url := serve(t, m, live.Options{AfterFunc: timers.AfterFunc, BotDelay: func() time.Duration { return 3 * time.Second }})
			if timers.total() != 0 {
				t.Fatalf("serving a started game scheduled %d bot moves", timers.total())
			}

			first := dial(t, url, nil)
			state, _ := authenticate(t, first, session.Token)
			if state.Game == nil || state.Game.GameRevision != 1 || state.Game.Turn != tc.opener {
				t.Fatalf("authenticated state = %+v, want the dealt game with seat %d to move", state.Game, tc.opener)
			}
			if timers.total() != tc.timers || (tc.timers == 1 && timers.delay(0) != 3*time.Second) {
				t.Fatalf("after authenticate: %d timers, want %d with the normal delay", timers.total(), tc.timers)
			}

			second := dial(t, url, nil)
			authenticate(t, second, session.Token)
			if timers.total() != tc.timers || timers.anyStopped() {
				t.Fatalf("after a replacement authenticate: %d timers (stopped: %v), want the same %d pending", timers.total(), timers.anyStopped(), tc.timers)
			}
			if tc.timers == 0 {
				return
			}

			timers.fire(0)
			moved, _ := event(t, second, "state_updated")
			if moved.Game.GameRevision != 2 || moved.Game.Turn != 2 {
				t.Fatalf("after the bot moved: game %+v, want revision 2 with seat 2 to move", moved.Game)
			}
		})
	}
}

// When the sole human finishes in a practice game, every remaining active seat
// is a bot. The server resolves all remaining bot turns synchronously without
// scheduling timers and delivers one final game_completed event with all four
// placements.
func TestPracticeFastForwardsBotsImmediatelyAfterHumanFinishes(t *testing.T) {
	// Give seat 0 three unbeatable hands (quad 2s with 3D, quad Aces, triplet Kings)
	// so every bot must pass after each play and seat 0 finishes 1st cleanly.
	plays := [][]protocol.Card{
		{{Rank: cards.Two, Suit: cards.Diamonds}, {Rank: cards.Two, Suit: cards.Clubs}, {Rank: cards.Two, Suit: cards.Hearts}, {Rank: cards.Two, Suit: cards.Spades}, {Rank: cards.Three, Suit: cards.Diamonds}},
		{{Rank: cards.Ace, Suit: cards.Diamonds}, {Rank: cards.Ace, Suit: cards.Clubs}, {Rank: cards.Ace, Suit: cards.Hearts}, {Rank: cards.Ace, Suit: cards.Spades}, {Rank: cards.Four, Suit: cards.Diamonds}},
		{{Rank: cards.King, Suit: cards.Diamonds}, {Rank: cards.King, Suit: cards.Clubs}, {Rank: cards.King, Suit: cards.Hearts}},
	}
	var seatZero []cards.Card
	for _, play := range plays {
		for _, c := range play {
			seatZero = append(seatZero, cards.Card(c))
		}
	}
	rest := slices.DeleteFunc(cards.NewDeck(), func(c cards.Card) bool { return slices.Contains(seatZero, c) })
	deck := make([]cards.Card, 52)
	for i, c := range seatZero {
		deck[4*i] = c
	}
	for i, c := range rest {
		deck[4*(i/3)+(i%3)+1] = c
	}
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return slices.Clone(deck), nil }})
	session, err := m.CreateSession("Host")
	must(t, err)
	timers := &fakeTimers{}
	url := serve(t, m, live.Options{AfterFunc: timers.AfterFunc, BotDelay: func() time.Duration { return time.Hour }})

	c := dial(t, url, nil)
	state, _ := authenticate(t, c, session.Token)
	raw, id := intent("set_rules", roomFields(state.RoomRevision, `,"rules":{"allow_triplets":true}`))
	send(t, c, raw)
	intentResult(t, c, "accepted", "", id, []rooms.Session{session})
	state, _ = event(t, c, "room_updated")
	for range 3 {
		raw, id := intent("add_bot", roomFields(state.RoomRevision, `,"difficulty":"hard"`))
		send(t, c, raw)
		intentResult(t, c, "accepted", "", id, []rooms.Session{session})
		state, _ = event(t, c, "room_updated")
	}
	raw, id = intent("set_ready", roomFields(state.RoomRevision, `,"ready":true`))
	send(t, c, raw)
	intentResult(t, c, "accepted", "", id, []rooms.Session{session})
	state, _ = event(t, c, "room_updated")
	raw, id = intent("start_game", roomFields(state.RoomRevision, ""))
	send(t, c, raw)
	intentResult(t, c, "accepted", "", id, []rooms.Session{session})
	state, _ = event(t, c, "game_started")

	// Seat 0 plays 5 + 5 + 3 cards; bots pass between plays 1 and 2 via fake timers.
	for n, play := range plays {
		encoded, err := json.Marshal(play)
		must(t, err)
		raw, id := intent("play", gameFields(state, `,"cards":`+string(encoded)))
		send(t, c, raw)
		intentResult(t, c, "accepted", "", id, []rooms.Session{session})
		state, _ = event(t, c, "state_updated")
		if n < len(plays)-1 {
			for state.Game.Turn != 0 {
				timers.fire(timers.total() - 1)
				state, _ = event(t, c, "state_updated")
			}
		}
	}
	// After seat 0's 3rd play, zero extra timers should be needed: fast-forward
	// completes the bots synchronously and delivers one game_completed event.
	beforeTimers := timers.total()
	completed, _ := event(t, c, "game_completed")
	if timers.total() != beforeTimers {
		t.Fatalf("fast-forward scheduled %d bot timer(s), want 0", timers.total()-beforeTimers)
	}
	g := completed.Game
	if g == nil || !g.Complete || g.Winner != 0 || len(g.Placements) != 4 || g.Placements[0] != 0 || g.GameRevision <= state.Game.GameRevision+1 {
		t.Fatalf("fast-forwarded game_completed = %+v, want complete with seat 0 first and 4 placements past rev %d", g, state.Game.GameRevision)
	}
}
