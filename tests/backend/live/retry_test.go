package live_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

// FIFO sync barriers detect extra sender snapshots and peer broadcasts without
// read timeouts; each replay also scans the complete wire payload for privacy.
func replayWire(t *testing.T, p *commandPeers, actor int, raw string, id *string, original protocol.CommandResult) {
	t.Helper()
	before := lookup(t, p.m, p.states[actor].RoomCode)
	send(t, p.clients[actor], raw)
	code := protocol.ErrorCode("")
	if original.Error != nil {
		code = original.Error.Code
	}
	got := intentResult(t, p.clients[actor], original.Status, code, id, p.sessions)
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("retry result = %+v, original %+v", got, original)
	}
	state, encoded := event(t, p.clients[actor], "state_snapshot")
	p.inspect(t, actor, state, encoded)
	if !reflect.DeepEqual(state, p.states[actor]) || !reflect.DeepEqual(lookup(t, p.m, before.Code), before) {
		t.Fatal("retry re-executed mutation or returned historical snapshot")
	}
	p.unchanged(t)
}

func TestWireRetryUsesTypedContentAndPreservesFirstOutcome(t *testing.T) {
	m, sessions := room(t, 2)
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	lower := "abcdefab-cdef-4abc-8def-abcdefabcdef"
	upper := strings.ToUpper(lower)
	// Structural rejection cannot reserve this ID. Read/auth IDs likewise remain
	// outside mutation history, although they share the fixed helper ID.
	malformed := fmt.Sprintf(`{"version":3,"type":"set_ready","command_id":"%s","expected_room_revision":%d,"ready":"bad"}`, upper, p.states[0].RoomRevision)
	send(t, p.clients[0], malformed)
	intentResult(t, p.clients[0], "rejected", protocol.ErrInvalidMessage, &upper, sessions)
	p.unchanged(t)
	raw := fmt.Sprintf(`{"version":3,"type":"set_ready","command_id":"%s","expected_room_revision":%d,"ready":true}`, upper, p.states[0].RoomRevision)
	send(t, p.clients[0], raw)
	original := intentResult(t, p.clients[0], "accepted", "", &upper, sessions)
	for i, c := range p.clients {
		p.states[i], _ = event(t, c, "room_updated")
	}
	// A no-op outcome also survives a later rules reset that makes it a change.
	noopRaw, noopID := intent("set_ready", roomFields(p.states[0].RoomRevision, `,"ready":true`))
	send(t, p.clients[0], noopRaw)
	noop := intentResult(t, p.clients[0], "accepted", "", noopID, sessions)
	p.unchanged(t, true)
	// Retain a semantic rejection before ownership changes make it legal.
	rejectedRaw, rejectedID := intent("set_rules", roomFields(p.states[1].RoomRevision, `,"rules":{"allow_triplets":true}`))
	send(t, p.clients[1], rejectedRaw)
	rejected := intentResult(t, p.clients[1], "rejected", protocol.ErrForbidden, rejectedID, sessions)
	p.mutate(t, 0, "set_rules", roomFields(p.states[0].RoomRevision, `,"rules":{"allow_triplets":true}`), "room_updated")
	// Object order/whitespace and decoded escapes are presentation only; UUID
	// value is case insensitive. Exact original ID spelling must be replayed.
	retry := fmt.Sprintf(" { \"ready\":true, \"command_id\":\"%s\", \"type\":\"set_\\u0072eady\", \"expected_room_revision\":%d, \"version\":3 } ", lower, *original.RoomRevision-1)
	replayWire(t, p, 0, retry, &upper, original)
	replayWire(t, p, 0, noopRaw, noopID, noop)
	for _, extra := range []string{
		fmt.Sprintf(`"expected_room_revision":%d,"ready":false`, *original.RoomRevision-1),
		fmt.Sprintf(`"expected_room_revision":%d,"ready":true`, p.states[0].RoomRevision),
	} {
		conflict := fmt.Sprintf(`{"version":3,"type":"set_ready","command_id":"%s",%s}`, lower, extra)
		send(t, p.clients[0], conflict)
		r := intentResult(t, p.clients[0], "rejected", protocol.ErrCommandIDConflict, &lower, sessions)
		checkContext(t, r, p.states[0])
		p.unchanged(t) // conflict adds neither snapshot nor broadcast and leaves socket usable.
		replayWire(t, p, 0, raw, &upper, original)
	}
	// Leave changes host ownership; retained forbidden result still wins over
	// today's permission/revision, while a new intent can use new authority.
	leaveRaw, leaveID := intent("leave_room", roomFields(p.states[0].RoomRevision, ""))
	send(t, p.clients[0], leaveRaw)
	intentResult(t, p.clients[0], "accepted", "", leaveID, sessions)
	p.states[1], _ = event(t, p.clients[1], "room_updated")
	closed(t, p.clients[0], 1000)
	p.clients[0] = nil
	replayWire(t, p, 1, rejectedRaw, rejectedID, rejected)
	p.mutate(t, 1, "set_rules", roomFields(p.states[1].RoomRevision, `,"rules":{"allow_triplets":false}`), "room_updated")
	// authenticate and repeated sync_state already used commandID on this socket.
	send(t, p.clients[1], command("set_ready", roomFields(p.states[1].RoomRevision, `,"ready":true`)))
	intentResult(t, p.clients[1], "accepted", "", id(), sessions)
	p.states[1], _ = event(t, p.clients[1], "room_updated")
	p.unchanged(t)
}

func TestFailedStartRetryRetainsSanitizedResultUntilNewIntent(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) {
		calls.Add(1)
		if fail.Load() {
			return nil, errors.New("private-shuffle-credential")
		}
		return cards.NewDeck(), nil
	}})
	sessions := readySessions(t, m, 4)
	logs := &logSink{}
	p := connectCommands(t, m, sessions[:1], serve(t, m, live.Options{Logger: logs.logger()}))
	raw, id := intent("start_game", roomFields(p.states[0].RoomRevision, ""))
	send(t, p.clients[0], raw)
	original := intentResult(t, p.clients[0], "rejected", protocol.ErrInternal, id, sessions)
	if strings.Contains(original.Error.Message, "private") || calls.Load() != 1 {
		t.Fatal("first failure unsanitized or provider repeated")
	}
	// The cause the client must not see is what the operator needs: one ERROR
	// line with the command context and the provider failure.
	var failures []record
	waitForLog(t, logs, "the internal_error line", func(rs []record) bool {
		failures = where(rs, func(r record) bool { return r["level"] == "ERROR" })
		return len(failures) > 0
	})
	if f := failures[0]; len(failures) != 1 || f.msg() != "command rejected" || f.str(t, "error") != "internal_error" ||
		f.str(t, "command") != "start_game" || f.str(t, "room_code") != sessions[0].Identity.RoomCode ||
		f.str(t, "player_id") != sessions[0].Identity.PlayerID || f.str(t, "command_id") != *id ||
		!strings.Contains(f.str(t, "cause"), "private-shuffle-credential") {
		t.Fatalf("want one ERROR command rejected with the provider cause, got %v", failures)
	}
	fail.Store(false)
	replayWire(t, p, 0, raw, id, original)
	if calls.Load() != 1 {
		t.Fatal("retained failed-start retry executed recovered provider")
	}
	// Do not duplicate privacy fixture/dealing tests: discover only this player's
	// hand from the real current projection after a fresh-ID successful start.
	freshRaw, freshID := intent("start_game", roomFields(p.states[0].RoomRevision, ""))
	send(t, p.clients[0], freshRaw)
	started := intentResult(t, p.clients[0], "accepted", "", freshID, sessions)
	p.states[0], _ = event(t, p.clients[0], "game_started")
	if calls.Load() != 2 || p.states[0].Game == nil {
		t.Fatal("new intent did not execute successful provider")
	}
	for seat := range 4 {
		for rank := cards.Rank(1); rank <= 13; rank++ {
			p.hands[seat] = append(p.hands[seat], protocol.Card{Rank: rank, Suit: cards.Suit(seat + 1)})
		}
	}
	replayWire(t, p, 0, raw, id, original) // Retained rejection before now-started phase check.
	replayWire(t, p, 0, freshRaw, freshID, started)
	if calls.Load() != 2 {
		t.Fatal("accepted start replay executed provider")
	}
}
