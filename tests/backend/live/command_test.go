package live_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

var mutationIDs atomic.Uint64

// Every new intent has its own ID; these tests do not depend on DEV-86 replay.
func intent(kind, fields string) (string, *string) {
	n := mutationIDs.Add(1)
	id := fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n)
	return `{"version":3,"type":"` + kind + `","command_id":"` + id + `"` + fields + `}`, &id
}

func roomFields(revision int64, extra string) string {
	return fmt.Sprintf(`,"expected_room_revision":%d%s`, revision, extra)
}

func gameFields(state protocol.RoomState, extra string) string {
	id, _ := json.Marshal(state.Game.GameID)
	return fmt.Sprintf(`,"game_id":%s,"expected_game_revision":%d%s`, id, state.Game.GameRevision, extra)
}

func checkContext(t *testing.T, r protocol.CommandResult, state protocol.RoomState) {
	t.Helper()
	if r.RoomCode == nil || *r.RoomCode != state.RoomCode || r.RoomRevision == nil || *r.RoomRevision != state.RoomRevision {
		t.Fatalf("result room context differs from committed state: %+v / %+v", r, state)
	}
	if state.Game == nil {
		if r.GameID != nil || r.GameRevision != nil {
			t.Fatal("lobby result invented game context")
		}
	} else if r.GameID == nil || *r.GameID != state.Game.GameID || r.GameRevision == nil || *r.GameRevision != state.Game.GameRevision {
		t.Fatal("result game context differs from committed state")
	}
}

func intentResult(t *testing.T, c *websocket.Conn, status string, code protocol.ErrorCode, id *string, sessions []rooms.Session) protocol.CommandResult {
	t.Helper()
	fields, raw := read(t, c)
	r := checkResult(t, fields, raw, status, code, id)
	privatePayload(t, raw, nil, sessions)
	return r
}

type commandPeers struct {
	m        *rooms.Manager
	sessions []rooms.Session
	clients  []*websocket.Conn
	states   []protocol.RoomState
	hands    [4][]protocol.Card
	public   []protocol.Card
}

func connectCommands(t *testing.T, m *rooms.Manager, sessions []rooms.Session, url string) *commandPeers {
	t.Helper()
	p := &commandPeers{m: m, sessions: sessions}
	for i, s := range sessions {
		c := dial(t, url, nil)
		state, _ := authenticate(t, c, s.Token)
		p.clients = append(p.clients, c)
		p.states = append(p.states, state)
		for j := 0; j < i; j++ {
			p.states[j], _ = event(t, p.clients[j], "room_updated")
		}
	}
	return p
}

func (p *commandPeers) inspect(t *testing.T, i int, state protocol.RoomState, raw []byte) {
	t.Helper()
	if state.SelfPlayerID != p.sessions[i].Identity.PlayerID {
		t.Fatal("mutation event used another recipient's identity")
	}
	var allowed []protocol.Card
	if state.Game != nil {
		g := state.Game
		for seat, hand := range p.hands {
			if g.HandCounts[seat] != len(hand) {
				t.Fatal("mutation event reported wrong public hand counts")
			}
		}
		if g.Seat != i || !slices.Equal([]protocol.Card(g.Hand), p.hands[i]) || !slices.Equal([]protocol.Card(g.CurrentPlay.Cards), p.public) {
			t.Fatalf("mutation changed recipient seat/hand/public cards: %+v", g)
		}
		var shape struct {
			State struct {
				Game map[string]json.RawMessage `json:"game"`
			} `json:"state"`
		}
		must(t, json.Unmarshal(raw, &shape))
		for _, field := range []string{"game_id", "game_revision", "seat", "hand", "hand_counts", "rules", "turn", "current_play", "last_player", "opening", "passed", "pass_count", "complete", "winner"} {
			if _, ok := shape.State.Game[field]; !ok {
				t.Fatalf("mutation event omitted %s", field)
			}
		}
		allowed = append(slices.Clone(p.hands[i]), p.public...)
	}
	// Include public current_play as well as own cards in the whole-payload scan.
	privatePayload(t, raw, allowed, p.sessions)
}

func (p *commandPeers) unchanged(t *testing.T, optionalNoopBroadcast ...bool) {
	t.Helper()
	for i, c := range p.clients {
		if c == nil {
			continue
		}
		raw, id := intent("sync_state", "")
		send(t, c, raw)
		fields, encoded := read(t, c)
		for len(optionalNoopBroadcast) > 0 && optionalNoopBroadcast[0] && string(fields["type"]) == `"room_updated"` {
			var e protocol.StateEvent
			must(t, json.Unmarshal(encoded, &e))
			p.inspect(t, i, e.State, encoded)
			if !reflect.DeepEqual(e.State, p.states[i]) {
				t.Fatal("no-op broadcast changed state or revisions")
			}
			fields, encoded = read(t, c)
		}
		r := checkResult(t, fields, encoded, "accepted", "", id)
		privatePayload(t, encoded, nil, p.sessions)
		state, encoded := event(t, c, "state_snapshot")
		checkContext(t, r, state)
		p.inspect(t, i, state, encoded)
		if !reflect.DeepEqual(state, p.states[i]) {
			t.Fatal("rejection/no-op/read changed state, or emitted an extra event")
		}
	}
}

func (p *commandPeers) reject(t *testing.T, actor int, kind, fields string, code protocol.ErrorCode, snapshot bool) {
	t.Helper()
	before := lookup(t, p.m, p.states[actor].RoomCode)
	raw, id := intent(kind, fields)
	send(t, p.clients[actor], raw)
	r := intentResult(t, p.clients[actor], "rejected", code, id, p.sessions)
	checkContext(t, r, p.states[actor])
	if snapshot {
		state, encoded := event(t, p.clients[actor], "state_snapshot")
		p.inspect(t, actor, state, encoded)
		if !reflect.DeepEqual(state, p.states[actor]) {
			t.Fatal("mismatch recovery did not return current recipient state")
		}
	}
	p.unchanged(t)
	if !reflect.DeepEqual(lookup(t, p.m, before.Code), before) {
		t.Fatal("rejected mutation changed authoritative state/revisions")
	}
}

func (p *commandPeers) mutate(t *testing.T, actor int, kind, fields, eventKind string) (string, *string, protocol.CommandResult) {
	t.Helper()
	before := p.states[actor]
	raw, id := intent(kind, fields)
	send(t, p.clients[actor], raw)
	// Reading the private result first proves that no sender event overtakes it.
	r := intentResult(t, p.clients[actor], "accepted", "", id, p.sessions)
	for i, c := range p.clients {
		if c == nil {
			continue
		}
		state, encoded := event(t, c, eventKind)
		p.inspect(t, i, state, encoded)
		if state.RoomRevision != before.RoomRevision+1 {
			t.Fatal("mutation did not advance room revision exactly once")
		}
		if state.Game != nil {
			want := int64(1)
			if before.Game != nil {
				want = before.Game.GameRevision + 1
			}
			if state.Game.GameRevision != want {
				t.Fatal("mutation did not advance game revision exactly once")
			}
		}
		checkContext(t, r, state)
		p.states[i] = state
	}
	return raw, id, r
}

func (p *commandPeers) noop(t *testing.T, actor int, kind, fields string) {
	t.Helper()
	raw, id := intent(kind, fields)
	send(t, p.clients[actor], raw)
	r := intentResult(t, p.clients[actor], "accepted", "", id, p.sessions)
	checkContext(t, r, p.states[actor])
	p.unchanged(t, true)
}

func TestLobbyMutationsUseActorTypedFieldsAndRevisionPolicy(t *testing.T) {
	m, sessions := room(t, 4)
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	p.mutate(t, 1, "set_ready", roomFields(p.states[1].RoomRevision, `,"ready":true`), "room_updated")
	for i, member := range p.states[0].Members {
		if member.Ready != (i == 1) {
			t.Fatal("set_ready did not use the authenticated actor")
		}
	}
	p.noop(t, 1, "set_ready", roomFields(p.states[1].RoomRevision, `,"ready":true`))
	p.noop(t, 0, "set_rules", roomFields(p.states[0].RoomRevision, `,"rules":{"allow_triplets":false}`))
	p.reject(t, 1, "set_rules", roomFields(1, `,"rules":{"allow_triplets":true}`), protocol.ErrForbidden, false)
	p.reject(t, 1, "start_game", roomFields(1, ""), protocol.ErrForbidden, false)
	p.reject(t, 0, "start_game", roomFields(1, ""), protocol.ErrStaleRoomRevision, true)
	p.reject(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), protocol.ErrRoomNotReady, false)
	for _, kind := range []string{"play", "pass"} {
		extra := ""
		if kind == "play" {
			extra = `,"cards":[]`
		}
		p.reject(t, 1, kind, `,"game_id":"wrong","expected_game_revision":99`+extra, protocol.ErrGameNotStarted, false)
	}
	p.mutate(t, 0, "set_rules", roomFields(p.states[0].RoomRevision, `,"rules":{"allow_triplets":true}`), "room_updated")
	for _, state := range p.states {
		if !state.Rules.AllowTriplets || state.Game != nil {
			t.Fatal("typed rule payload was lost or lobby invented game state")
		}
		for _, member := range state.Members {
			if member.Ready {
				t.Fatal("changed rules did not clear readiness")
			}
		}
	}
	p.noop(t, 0, "set_rules", roomFields(p.states[0].RoomRevision, `,"rules":{"allow_triplets":true}`))
	for i := range sessions {
		p.mutate(t, i, "set_ready", roomFields(p.states[i].RoomRevision, `,"ready":true`), "room_updated")
		for rank := cards.Rank(1); rank <= 13; rank++ {
			p.hands[i] = append(p.hands[i], protocol.Card{Rank: rank, Suit: cards.Suit(i + 1)})
		}
	}
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")
	for _, state := range p.states {
		g := state.Game
		if !state.Started || g == nil || g.GameID == "" || g.GameRevision != 1 || g.Turn != 0 || !g.Opening || g.HandCounts != [4]int{13, 13, 13, 13} || !g.Rules.AllowTriplets {
			t.Fatalf("network start lost setup policy: %+v", state)
		}
	}
	for _, tc := range []struct{ kind, extra string }{
		{"set_ready", `,"ready":false`}, {"set_rules", `,"rules":{"allow_triplets":false}`}, {"start_game", ""},
	} {
		p.reject(t, 1, tc.kind, roomFields(1, tc.extra), protocol.ErrRoomStarted, false)
	}
	p.unchanged(t)
}

// A hand-checked winner uses two full houses then a triplet, with three passes
// between plays. The other 39 cards form complete real hands, independently of
// production NewDeck/Deal/Classify/Apply helpers.
func winningDeck() ([]cards.Card, [4][]protocol.Card, [][]protocol.Card) {
	plays := [][]protocol.Card{
		{{Rank: 1, Suit: 1}, {Rank: 1, Suit: 2}, {Rank: 1, Suit: 3}, {Rank: 2, Suit: 1}, {Rank: 2, Suit: 2}},
		{{Rank: 3, Suit: 1}, {Rank: 3, Suit: 2}, {Rank: 3, Suit: 3}, {Rank: 4, Suit: 1}, {Rank: 4, Suit: 2}},
		{{Rank: 5, Suit: 1}, {Rank: 5, Suit: 2}, {Rank: 5, Suit: 3}},
	}
	var hands [4][]protocol.Card
	selected := map[protocol.Card]bool{}
	for _, play := range plays {
		for _, c := range play {
			hands[0] = append(hands[0], c)
			selected[c] = true
		}
	}
	seat := 1
	for rank := cards.Rank(1); rank <= 13; rank++ {
		for suit := cards.Suit(1); suit <= 4; suit++ {
			c := protocol.Card{Rank: rank, Suit: suit}
			if selected[c] {
				continue
			}
			hands[seat] = append(hands[seat], c)
			if len(hands[seat]) == 13 {
				seat++
			}
		}
	}
	var deck []cards.Card
	for n := range 13 {
		for seat := range 4 {
			c := hands[seat][n]
			deck = append(deck, cards.Card{Rank: c.Rank, Suit: c.Suit})
		}
	}
	return deck, hands, plays
}

// playOutRemainingSeats finishes seats 1 and 2 one card at a time after seat 0
// empties its hand, returning every card group played by seats 1 and 2.
func playOutRemainingSeats(t *testing.T, p *commandPeers) [][]protocol.Card {
	t.Helper()
	var extra [][]protocol.Card
	// Seats 1, 2, and 3 pass seat 0's finishing play so seat 1 leads the new trick.
	for actor := 1; actor <= 3; actor++ {
		if actor == 3 {
			p.public = nil
		}
		p.mutate(t, actor, "pass", gameFields(p.states[actor], ""), "state_updated")
	}
	for seat := 1; seat <= 2; seat++ {
		for len(p.hands[seat]) > 0 {
			play := []protocol.Card{p.hands[seat][0]}
			encoded, err := json.Marshal(play)
			must(t, err)
			p.public = slices.Clone(play)
			p.hands[seat] = p.hands[seat][1:]
			extra = append(extra, play)
			kind := "state_updated"
			if seat == 2 && len(p.hands[seat]) == 0 {
				kind = "game_completed"
			}
			p.mutate(t, seat, "play", gameFields(p.states[seat], `,"cards":`+string(encoded)), kind)
			if kind == "game_completed" {
				return extra
			}
			for other := seat + 1; other <= 3; other++ {
				if other == 3 {
					p.public = nil
				}
				p.mutate(t, other, "pass", gameFields(p.states[other], ""), "state_updated")
			}
		}
	}
	return extra
}

func readySessions(t *testing.T, m *rooms.Manager, count int) []rooms.Session {
	t.Helper()
	host, err := m.CreateSession("Host")
	must(t, err)
	sessions := []rooms.Session{host}
	for i := 1; i < count; i++ {
		s, err := m.JoinSession(host.Identity.RoomCode, "Guest")
		must(t, err)
		sessions = append(sessions, s)
	}
	must(t, m.SetRules(host.Identity.RoomCode, host.Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
	for _, s := range sessions {
		must(t, m.SetReady(s.Identity.RoomCode, s.Identity.PlayerID, true))
	}
	return sessions
}

func TestGameMutationsResetCompleteAndRecoverWithoutPrivateLeaks(t *testing.T) {
	deck, hands, plays := winningDeck()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return deck, nil }})
	sessions := readySessions(t, m, 4)
	url := serve(t, m, live.Options{})
	p := connectCommands(t, m, sessions, url)
	p.hands = hands
	startRaw, startID, startResult := p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")
	p.reject(t, 0, "pass", `,"game_id":"游戏","expected_game_revision":9007199254740991`, protocol.ErrGameMismatch, true)
	p.reject(t, 0, "pass", strings.Replace(gameFields(p.states[0], ""), `"expected_game_revision":1`, `"expected_game_revision":2`, 1), protocol.ErrStaleGameRevision, true)
	p.reject(t, 1, "play", gameFields(p.states[1], `,"cards":[]`), protocol.ErrNotYourTurn, false)
	p.reject(t, 0, "pass", gameFields(p.states[0], ""), protocol.ErrInvalidPass, false)
	p.reject(t, 0, "play", gameFields(p.states[0], `,"cards":[{"rank":2,"suit":1}]`), protocol.ErrInvalidPlay, false)

	// Presence is room-only. Replacing the active socket changes no game/room
	// revision, and the replaced socket cannot submit a game action.
	old := p.clients[0]
	replacement := dial(t, url, nil)
	restored, _ := authenticate(t, replacement, sessions[0].Token)
	if !reflect.DeepEqual(restored, p.states[0]) {
		t.Fatal("replacement changed game state")
	}
	raw, _ := intent("play", gameFields(p.states[0], `,"cards":[{"rank":1,"suit":1}]`))
	_ = old.WriteMessage(websocket.TextMessage, []byte(raw)) // Either already closed or fenced by the server.
	closed(t, old, 4001)
	p.clients[0] = replacement
	p.unchanged(t)

	// A disconnect advances only room_revision, so the current game revision
	// remains sufficient for the next action. Reconnect restores seat three.
	before := p.states[0]
	p.clients[3].Close()
	p.clients[3] = nil
	for i := 0; i < 3; i++ {
		state, encoded := event(t, p.clients[i], "room_updated")
		p.inspect(t, i, state, encoded)
		if state.RoomRevision != before.RoomRevision+1 || state.Members[3].Connected || !reflect.DeepEqual(state.Game, p.states[i].Game) {
			t.Fatal("presence changed game or wrong revision")
		}
		p.states[i] = state
	}
	var firstPlayRaw string
	var firstPlayID *string
	var firstPlayResult protocol.CommandResult
	for n, play := range plays {
		encoded, err := json.Marshal(play)
		must(t, err)
		p.public = slices.Clone(play)
		p.hands[0] = p.hands[0][len(play):]
		playRaw, playID, playResult := p.mutate(t, 0, "play", gameFields(p.states[0], `,"cards":`+string(encoded)), "state_updated")
		if n == 0 {
			firstPlayRaw, firstPlayID, firstPlayResult = playRaw, playID, playResult
			replayWire(t, p, 0, playRaw, playID, playResult)
			// A separate double-tap ID at the original revision must be stale.
			duplicate, duplicateID := intent("play", `,"game_id":"`+p.states[0].Game.GameID+`","expected_game_revision":1,"cards":`+string(encoded))
			send(t, p.clients[0], duplicate)
			intentResult(t, p.clients[0], "rejected", protocol.ErrStaleGameRevision, duplicateID, sessions)
			event(t, p.clients[0], "state_snapshot")
			p.unchanged(t)
		}
		if n == 0 {
			c := dial(t, url, nil)
			state, encoded := authenticate(t, c, sessions[3].Token)
			p.clients[3], p.states[3] = c, state
			p.inspect(t, 3, state, encoded)
			for i := 0; i < 3; i++ {
				p.states[i], _ = event(t, p.clients[i], "room_updated")
			}
		}
		if n == 2 {
			break
		}
		for actor := 1; actor <= 3; actor++ {
			if actor == 3 {
				p.public = nil
			}
			passRaw, passID, passResult := p.mutate(t, actor, "pass", gameFields(p.states[actor], ""), "state_updated")
			if actor == 1 && n == 0 {
				replayWire(t, p, actor, passRaw, passID, passResult)
			}
			if actor < 3 {
				g := p.states[0].Game
				passed := [4]bool{false, true, false, false}
				if actor == 2 {
					passed[2] = true
				}
				if g.PassCount != actor || g.Passed != passed || g.Turn != actor+1 {
					t.Fatalf("pass event lost public turn/pass state: %+v", g)
				}
			}
		}
		for _, state := range p.states {
			g := state.Game
			if g.Turn != 0 || g.LastPlayer != 0 || g.PassCount != 0 || g.Passed != [4]bool{} || len(g.CurrentPlay.Cards) != 0 || g.Opening || g.Complete {
				t.Fatalf("pass transaction lost trick reset: %+v", g)
			}
		}
	}
	for _, state := range p.states {
		g := state.Game
		if g.Complete || g.Winner != -1 || g.Turn != 1 || !slices.Equal(g.Placements, []int{0}) || g.HandCounts != [4]int{0, 13, 13, 13} || g.CurrentPlay.Type != combinations.Triplet {
			t.Fatalf("first finisher state = %+v, want seat 0 placed 1st and game continuing", g)
		}
	}
	playOutRemainingSeats(t, p)
	finalRev := p.states[0].Game.GameRevision
	for _, state := range p.states {
		g := state.Game
		if !g.Complete || g.Winner != 0 || !slices.Equal(g.Placements, []int{0, 1, 2, 3}) || g.Turn != -1 || g.HandCounts != [4]int{0, 0, 0, 13} {
			t.Fatalf("winning transaction lost terminal state: %+v", g)
		}
	}
	p.reject(t, 1, "pass", `,"game_id":"wrong","expected_game_revision":1`, protocol.ErrGameMismatch, true)
	p.reject(t, 1, "pass", strings.Replace(gameFields(p.states[1], ""), fmt.Sprintf(`"expected_game_revision":%d`, finalRev), `"expected_game_revision":1`, 1), protocol.ErrStaleGameRevision, true)
	p.reject(t, 1, "pass", gameFields(p.states[1], ""), protocol.ErrGameComplete, false)
	replayWire(t, p, 0, startRaw, startID, startResult)
	replayWire(t, p, 0, firstPlayRaw, firstPlayID, firstPlayResult)
	p.unchanged(t) // Also proves winning play emitted only game_completed.
}

// DEV-107: every reason a game can reach crosses the wire as its snake_case
// string, and a retained rejection replays it. Cards are {rank, suit} with 3 = rank 1 and
// diamonds = suit 1. Seat 0 holds 3D 3C 3H 4D 4C 5D 5C 5H 6D 6C 7D 7C 7H, seat 1
// 3S 4H 4S 5S 6H 6S 7S 8D 8C 8H 8S 9D 9C, seat 2 starts 9H 9S, and seat 3 starts
// QS. Triplets stay off, the room default.
func TestInvalidPlayRejectionsCarryTheirReasonOnTheWire(t *testing.T) {
	deck, hands, _ := winningDeck()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return deck, nil }})
	host, err := m.CreateSession("Host")
	must(t, err)
	sessions := []rooms.Session{host}
	for range 3 {
		s, err := m.JoinSession(host.Identity.RoomCode, "Guest")
		must(t, err)
		sessions = append(sessions, s)
	}
	for _, s := range sessions {
		must(t, m.SetReady(s.Identity.RoomCode, s.Identity.PlayerID, true))
	}
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	p.hands = hands
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")

	card := func(rank, suit int) string { return fmt.Sprintf(`{"rank":%d,"suit":%d}`, rank, suit) }
	var firstRaw string
	var firstID *string
	var first protocol.CommandResult
	expect := func(actor int, reason string, selected ...string) {
		t.Helper()
		raw, id := intent("play", gameFields(p.states[actor], `,"cards":[`+strings.Join(selected, ",")+`]`))
		send(t, p.clients[actor], raw)
		fields, encoded := read(t, p.clients[actor])
		r := checkResult(t, fields, encoded, "rejected", protocol.ErrInvalidPlay, id)
		var wire struct {
			Error map[string]json.RawMessage `json:"error"`
		}
		must(t, json.Unmarshal(encoded, &wire))
		if got := string(wire.Error["reason"]); got != `"`+reason+`"` {
			t.Fatalf("invalid_play reason = %s, want %q: %s", got, reason, encoded)
		}
		p.unchanged(t)
		if firstID == nil {
			firstRaw, firstID, first = raw, id, r
		}
	}
	accept := func(actor int, kind string, selected ...string) {
		t.Helper()
		fields := gameFields(p.states[actor], "")
		if kind == "play" {
			fields = gameFields(p.states[actor], `,"cards":[`+strings.Join(selected, ",")+`]`)
		}
		p.mutate(t, actor, kind, fields, "state_updated")
	}

	// Seat 0 opens; the first rejection is retained and replayed at the end.
	expect(0, "triplets_disabled", card(1, 1), card(1, 2), card(1, 3))
	expect(0, "invalid_card_count", card(2, 1), card(2, 2), card(3, 1), card(3, 2))
	expect(0, "not_a_combination", card(1, 1), card(2, 1))
	expect(0, "card_not_in_hand", card(1, 1), card(1, 4))
	expect(0, "missing_three_of_diamonds", card(2, 1))
	p.public, p.hands[0] = []protocol.Card{{Rank: 1, Suit: 1}}, p.hands[0][1:]
	accept(0, "play", card(1, 1))
	expect(1, "card_count_mismatch", card(6, 1), card(6, 2))
	accept(1, "pass")
	p.public, p.hands[2] = []protocol.Card{{Rank: 7, Suit: 3}}, p.hands[2][1:]
	accept(2, "play", card(7, 3))
	p.public, p.hands[3] = []protocol.Card{{Rank: 10, Suit: 4}}, p.hands[3][1:]
	accept(3, "play", card(10, 4))
	expect(0, "does_not_beat", card(2, 1))
	accept(0, "pass")

	// The game has moved on, so only a retained result can still say why.
	replayWire(t, p, 0, firstRaw, firstID, first)
}

// DEV-98: a disconnected turn player stalls the game. Presence is the only
// thing that changes; nobody is skipped, and the player resumes on return.
func TestDisconnectedTurnPlayerStallsTheGameUntilTheyReturnAndPlay(t *testing.T) {
	deck, hands, plays := winningDeck()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return deck, nil }})
	sessions := readySessions(t, m, 4)
	url := serve(t, m, live.Options{})
	p := connectCommands(t, m, sessions, url)
	p.hands = hands
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")
	if p.states[0].Game.Turn != 0 {
		t.Fatalf("seat 0 should hold the turn, got %d", p.states[0].Game.Turn)
	}

	before, own := p.states[1], p.states[0]
	p.clients[0].Close()
	p.clients[0] = nil
	for i := 1; i < 4; i++ {
		state, encoded := event(t, p.clients[i], "room_updated")
		p.inspect(t, i, state, encoded)
		if state.Members[0].Connected || state.RoomRevision != before.RoomRevision+1 ||
			!reflect.DeepEqual(state.Game, p.states[i].Game) {
			t.Fatalf("disconnect changed more than presence: %+v", state)
		}
		p.states[i] = state
	}

	// The game waits: no skip, no auto-pass, and nobody else may act.
	otherCard, err := json.Marshal([]protocol.Card{hands[1][0]})
	must(t, err)
	p.reject(t, 1, "pass", gameFields(p.states[1], ""), protocol.ErrNotYourTurn, false)
	p.reject(t, 1, "play", gameFields(p.states[1], `,"cards":`+string(otherCard)), protocol.ErrNotYourTurn, false)

	// Returning restores the same private game and presence, then play resumes.
	returned := dial(t, url, nil)
	state, encoded := authenticate(t, returned, sessions[0].Token)
	if !state.Members[0].Connected || !reflect.DeepEqual(state.Game, own.Game) {
		t.Fatalf("reconnect did not restore the unchanged game: %+v", state)
	}
	p.clients[0], p.states[0] = returned, state
	p.inspect(t, 0, state, encoded)
	for i := 1; i < 4; i++ {
		p.states[i], _ = event(t, p.clients[i], "room_updated")
		if !p.states[i].Members[0].Connected {
			t.Fatal("others were not told the player is back")
		}
	}
	p.unchanged(t)

	encodedPlay, err := json.Marshal(plays[0])
	must(t, err)
	p.public = slices.Clone(plays[0])
	p.hands[0] = p.hands[0][len(plays[0]):]
	p.mutate(t, 0, "play", gameFields(p.states[0], `,"cards":`+string(encodedPlay)), "state_updated")
	if g := p.states[1].Game; g.Turn != 1 || g.GameRevision != before.Game.GameRevision+1 {
		t.Fatalf("game did not continue after the player returned: %+v", g)
	}
}

func TestRematchFromCompletionStartsFreshPrivateGameOnTheFourthReady(t *testing.T) {
	deck, hands, plays := winningDeck()
	// The rematch deck gives every seat the next seat's old hand: hand-checked,
	// distinct deals without depending on the production shuffle or deal.
	var next []cards.Card
	for n := range 13 {
		for seat := range 4 {
			c := hands[(seat+1)%4][n]
			next = append(next, cards.Card{Rank: c.Rank, Suit: c.Suit})
		}
	}
	dealt := 0
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) {
		dealt++
		if dealt == 1 {
			return deck, nil
		}
		return next, nil
	}})
	sessions := readySessions(t, m, 4)
	url := serve(t, m, live.Options{})
	p := connectCommands(t, m, sessions, url)
	p.hands = hands
	rematchFields := func(state protocol.RoomState) string {
		id, _ := json.Marshal(state.Game.GameID)
		return `,"game_id":` + string(id)
	}
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")
	p.reject(t, 1, "request_rematch", rematchFields(p.states[1]), protocol.ErrGameNotComplete, false)
	for n, play := range plays {
		encoded, err := json.Marshal(play)
		must(t, err)
		p.public = slices.Clone(play)
		p.hands[0] = p.hands[0][len(play):]
		p.mutate(t, 0, "play", gameFields(p.states[0], `,"cards":`+string(encoded)), "state_updated")
		if n == 2 {
			break
		}
		for actor := 1; actor <= 3; actor++ {
			if actor == 3 {
				p.public = nil
			}
			p.mutate(t, actor, "pass", gameFields(p.states[actor], ""), "state_updated")
		}
	}
	playOutRemainingSeats(t, p)
	finished := p.states[0].Game.GameID
	p.reject(t, 1, "request_rematch", `,"game_id":"wrong"`, protocol.ErrGameMismatch, true)

	var ready [4]bool
	// A readiness change is one room_updated for everyone that leaves the finished game untouched.
	accept := func(actor int) (string, *string, protocol.CommandResult) {
		t.Helper()
		before := p.states[actor]
		raw, id := intent("request_rematch", rematchFields(before))
		send(t, p.clients[actor], raw)
		r := intentResult(t, p.clients[actor], "accepted", "", id, sessions)
		ready[actor] = true
		for i, c := range p.clients {
			if c == nil {
				continue
			}
			state, encoded := event(t, c, "room_updated")
			p.inspect(t, i, state, encoded)
			if state.RoomRevision != before.RoomRevision+1 || !reflect.DeepEqual(state.Game, p.states[i].Game) {
				t.Fatalf("readiness advanced the revision wrongly or touched the finished game: %+v", state)
			}
			for seat, member := range state.Members {
				if member.Ready != ready[seat] {
					t.Fatalf("member %d ready = %v, want %v", seat, member.Ready, ready[seat])
				}
			}
			checkContext(t, r, state)
			p.states[i] = state
		}
		return raw, id, r
	}
	raw, id, first := accept(1)
	replayWire(t, p, 1, raw, id, first)
	// A second tap with a new ID is an accepted no-op: no event and no revision.
	again, againID := intent("request_rematch", rematchFields(p.states[1]))
	send(t, p.clients[1], again)
	checkContext(t, intentResult(t, p.clients[1], "accepted", "", againID, sessions), p.states[1])
	p.unchanged(t)

	// Readiness survives the member leaving and returning.
	p.clients[1].Close()
	p.clients[1] = nil
	for _, i := range []int{0, 2, 3} {
		state, _ := event(t, p.clients[i], "room_updated")
		if state.Members[1].Connected || !state.Members[1].Ready {
			t.Fatal("disconnect lost or ignored rematch readiness")
		}
		p.states[i] = state
	}
	returned := dial(t, url, nil)
	state, encoded := authenticate(t, returned, sessions[1].Token)
	p.clients[1], p.states[1] = returned, state
	p.inspect(t, 1, state, encoded)
	if !state.Members[1].Connected || !state.Members[1].Ready {
		t.Fatal("reconnect lost rematch readiness")
	}
	for _, i := range []int{0, 2, 3} {
		p.states[i], _ = event(t, p.clients[i], "room_updated")
	}
	// No room revision is needed, so the presence changes above cannot have made these stale.
	accept(2)
	accept(3)

	before := p.states[0]
	raw, id = intent("request_rematch", rematchFields(before))
	send(t, p.clients[0], raw)
	last := intentResult(t, p.clients[0], "accepted", "", id, sessions)
	p.hands = [4][]protocol.Card{hands[1], hands[2], hands[3], hands[0]}
	p.public = nil
	for i, c := range p.clients {
		state, encoded := event(t, c, "game_started")
		g := state.Game
		if g == nil || g.GameID == finished || g.GameRevision != 1 || g.Complete || state.RoomRevision != before.RoomRevision+1 || !reflect.DeepEqual(state.Rules, before.Rules) {
			t.Fatalf("fourth ready did not start a fresh game: %+v", state)
		}
		for seat, member := range state.Members {
			if member.Ready || member.PlayerID != before.Members[seat].PlayerID {
				t.Fatalf("member %d = %+v, want same seat with ready cleared", seat, member)
			}
		}
		// Checks seat, the new 13-card hand and a whole-payload scan for other hands.
		p.inspect(t, i, state, encoded)
		checkContext(t, last, state)
		p.states[i] = state
	}
	if dealt != 2 {
		t.Fatalf("deck provider called %d times, want one per game", dealt)
	}
	p.unchanged(t) // The start sent no separate room_updated.
	replayWire(t, p, 0, raw, id, last)
	p.reject(t, 1, "request_rematch", `,"game_id":"`+finished+`"`, protocol.ErrGameMismatch, true)
}

// DEV-155 AC1-AC3, AC5: the host's return_to_lobby gets the private accepted
// result first, then every connected human (the host too) gets exactly one
// room_updated showing the lobby with the same members, rules and host. The
// documented rejections reach the client as their wire codes, and a repeat of
// the accepted command replays its outcome instead of reaching the lobby again.
func TestReturnToLobbyAfterCompletionRoundTripsOnTheWire(t *testing.T) {
	deck, hands, plays := winningDeck()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return deck, nil }})
	sessions := readySessions(t, m, 4)
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	p.hands = hands
	lobbyFields := func(state protocol.RoomState) string {
		id, _ := json.Marshal(state.Game.GameID)
		return `,"game_id":` + string(id)
	}
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")
	finished := lobbyFields(p.states[0])
	p.reject(t, 0, "return_to_lobby", finished, protocol.ErrGameNotComplete, false)
	p.reject(t, 0, "return_to_lobby", `,"game_id":"wrong"`, protocol.ErrGameMismatch, true)
	for n, play := range plays {
		encoded, err := json.Marshal(play)
		must(t, err)
		p.public = slices.Clone(play)
		p.hands[0] = p.hands[0][len(play):]
		p.mutate(t, 0, "play", gameFields(p.states[0], `,"cards":`+string(encoded)), "state_updated")
		for actor := 1; actor <= 3 && n < len(plays)-1; actor++ {
			if actor == 3 {
				p.public = nil
			}
			p.mutate(t, actor, "pass", gameFields(p.states[actor], ""), "state_updated")
		}
	}
	playOutRemainingSeats(t, p)
	p.reject(t, 1, "return_to_lobby", finished, protocol.ErrForbidden, false)

	before := p.states[0]
	raw, id, accepted := p.mutate(t, 0, "return_to_lobby", finished, "room_updated")
	for i, state := range p.states {
		if state.Started || state.Game != nil || state.HostID != before.HostID || state.Rules != before.Rules {
			t.Fatalf("recipient %d did not get the lobby with the same host and rules: %+v", i, state)
		}
		for seat, member := range state.Members {
			if member.PlayerID != before.Members[seat].PlayerID || member.Ready {
				t.Fatalf("recipient %d member %d = %+v, want the same player, not ready", i, seat, member)
			}
		}
	}
	p.unchanged(t) // One room_updated each; nothing further for the host.
	replayWire(t, p, 0, raw, id, accepted)
	p.reject(t, 0, "return_to_lobby", finished, protocol.ErrGameNotStarted, false)
}

func TestDepartureResultPrecedesCloseAndRevokesWithoutCleanupRevision(t *testing.T) {
	m, sessions := room(t, 3)
	for _, s := range sessions {
		must(t, m.SetReady(s.Identity.RoomCode, s.Identity.PlayerID, true))
	}
	url := serve(t, m, live.Options{})
	p := connectCommands(t, m, sessions, url)
	before := p.states[0]
	raw, id := intent("leave_room", roomFields(before.RoomRevision, ""))
	send(t, p.clients[0], raw)
	r := intentResult(t, p.clients[0], "accepted", "", id, sessions)
	want := before
	want.RoomRevision++
	checkContext(t, r, want)
	closed(t, p.clients[0], 1000)
	p.clients[0] = nil
	for i := 1; i < 3; i++ {
		state, encoded := event(t, p.clients[i], "room_updated")
		p.inspect(t, i, state, encoded)
		if state.RoomRevision != before.RoomRevision+1 || state.HostID != sessions[1].Identity.PlayerID || len(state.Members) != 2 || state.Members[0].PlayerID != sessions[1].Identity.PlayerID || state.Members[1].PlayerID != sessions[2].Identity.PlayerID || state.Members[0].Ready || state.Members[1].Ready {
			t.Fatalf("departure lost host/order/readiness/revision policy: %+v", state)
		}
		p.states[i] = state
	}
	if _, err := m.RestoreSession(sessions[0].Token); !errors.Is(err, rooms.ErrInvalidSession) {
		t.Fatalf("departed token remains valid: %v", err)
	}
	attempt := dial(t, url, nil)
	raw, id = intent("authenticate", `,"session_token":"`+sessions[0].Token+`"`)
	send(t, attempt, raw)
	invalidSession(t, attempt, id, []string{sessions[0].Token, before.RoomCode})
	p.unchanged(t)
}

// A member may leave a finished game. The leaver gets the lobby-shaped result
// and close 1000; every survivor gets exactly one room_updated showing the lobby
// again. (An unfinished game is a takeover; see
// TestMidGameLeaveHandsTheSeatToABotOnTheWire.)
func TestDepartureAfterCompletionReturnsSurvivorsToTheLobby(t *testing.T) {
	const leaver = 2
	deck, hands, plays := winningDeck()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return deck, nil }})
	sessions := readySessions(t, m, 4)
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	p.hands = hands
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")
	for n, play := range plays {
		encoded, err := json.Marshal(play)
		must(t, err)
		p.public = slices.Clone(play)
		p.hands[0] = p.hands[0][len(play):]
		p.mutate(t, 0, "play", gameFields(p.states[0], `,"cards":`+string(encoded)), "state_updated")
		for actor := 1; actor <= 3 && n < len(plays)-1; actor++ {
			if actor == 3 {
				p.public = nil
			}
			p.mutate(t, actor, "pass", gameFields(p.states[actor], ""), "state_updated")
		}
	}
	playOutRemainingSeats(t, p)
	before := p.states[leaver]
	raw, id := intent("leave_room", roomFields(before.RoomRevision, ""))
	send(t, p.clients[leaver], raw)
	r := intentResult(t, p.clients[leaver], "accepted", "", id, sessions)
	want := before
	want.RoomRevision++
	want.Game = nil
	checkContext(t, r, want)
	closed(t, p.clients[leaver], 1000)
	p.clients[leaver] = nil
	for i, c := range p.clients {
		if c == nil {
			continue
		}
		state, encoded := event(t, c, "room_updated")
		p.inspect(t, i, state, encoded)
		if state.Started || state.Game != nil || state.RoomRevision != before.RoomRevision+1 || len(state.Members) != 3 {
			t.Fatalf("survivor %d did not return to the lobby once: %+v", i, state)
		}
		for _, member := range state.Members {
			if member.PlayerID == sessions[leaver].Identity.PlayerID || member.Ready || member.Kind == protocol.KindBot {
				t.Fatalf("lobby kept the leaver, readiness, or added a bot: %+v", state.Members)
			}
		}
		p.states[i] = state
	}
	p.unchanged(t) // No second event for survivors; none at all for the leaver.
}

func TestFailedStartIsSanitizedAndPreservesLobby(t *testing.T) {
	const secret = "deck-provider-private-credential"
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return nil, errors.New(secret) }})
	sessions := readySessions(t, m, 4)
	// Only the host is connected; readiness, rather than connected status,
	// permits the start to reach the injected real deck-provider boundary.
	p := connectCommands(t, m, sessions[:1], serve(t, m, live.Options{}))
	before := lookup(t, m, sessions[0].Identity.RoomCode)
	raw, id := intent("start_game", roomFields(p.states[0].RoomRevision, ""))
	send(t, p.clients[0], raw)
	r := intentResult(t, p.clients[0], "rejected", protocol.ErrInternal, id, sessions)
	if strings.Contains(r.Error.Message, secret) || strings.Contains(r.Error.Message, "deck") {
		t.Fatal("internal start failure leaked provider details")
	}
	checkContext(t, r, p.states[0])
	p.unchanged(t)
	if !reflect.DeepEqual(lookup(t, m, before.Code), before) {
		t.Fatal("failed start partially committed lobby or game")
	}
}
