package live_test

import (
	"slices"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
)

// DEV-154: a disconnected human's turn that keeps another human waiting for 60
// seconds is played by a stand-in bot until the human returns. All timing runs
// through the fake AfterFunc seam, so a 60 s timer is told apart from a bot
// move by its delay alone (botDelay below is deliberately not 60 s).
const (
	standInWait = 60 * time.Second
	botDelay    = 2 * time.Second
)

// waits returns the index of every stand-in wait scheduled so far.
func (ft *fakeTimers) waits() []int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	var out []int
	for i, timer := range ft.timers {
		if timer.d == standInWait {
			out = append(out, i)
		}
	}
	return out
}

// pendingWaits counts stand-in waits that neither fired nor were stopped.
func (ft *fakeTimers) pendingWaits() int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	n := 0
	for _, timer := range ft.timers {
		if timer.d == standInWait && !timer.fired && !timer.stopped {
			n++
		}
	}
	return n
}

func standInOptions(timers *fakeTimers) live.Options {
	return live.Options{AfterFunc: timers.AfterFunc, BotDelay: func() time.Duration { return botDelay }}
}

func (b *botRoom) code() string { return b.sessions[0].Identity.RoomCode }

// updated reads one room_updated from every connected client except skip, and
// records each as that client's latest state.
func (b *botRoom) updated(t *testing.T, skip int) {
	t.Helper()
	for i, c := range b.p.clients {
		if c != nil && i != skip {
			b.p.states[i], _ = event(t, c, "room_updated")
		}
	}
}

// drop closes human i's socket, waits for the server to see it, and reads the
// disconnect's room_updated on every other connected client.
func (b *botRoom) drop(t *testing.T, i int) {
	t.Helper()
	b.p.clients[i].Close()
	b.p.clients[i] = nil
	waitFor(t, "the disconnect", func() bool { return !lookup(t, b.m, b.code()).Members[i].Connected })
	b.updated(t, i)
}

// reconnect authenticates human i on a new socket and reads the room_updated
// the others get.
func (b *botRoom) reconnect(t *testing.T, i int) protocol.RoomState {
	t.Helper()
	c := dial(t, b.url, nil)
	state, _ := authenticate(t, c, b.sessions[i].Token)
	b.p.clients[i], b.p.states[i] = c, state
	b.updated(t, i)
	return state
}

// waitForTimers waits until the fake has been asked for n timers in all.
func waitForTimers(t *testing.T, timers *fakeTimers, n int) {
	t.Helper()
	waitFor(t, "a scheduled timer", func() bool { return timers.total() >= n })
	if timers.total() != n {
		t.Fatalf("%d timers scheduled, want %d", timers.total(), n)
	}
}

// DEV-154 AC1, AC3, AC5, AC8, AC9, AC11: seat 1 holds the turn and goes away.
// One wait of exactly 60 s is scheduled and nothing changes until it fires. When
// it does, every other connected human gets exactly one room_updated showing
// the member as a connected-false stand-in, one revision on, same game; then the
// seat's move is scheduled at the bot delay and arrives as a plain state event.
// The move shows the stand-in's difficulty, which is the first bot's, or Easy
// when the room has no bot (the deal makes Hard open with the pair of 3s and
// Easy with the single 3 of diamonds). The move is logged as a bot move.
func TestStandInStartsAfterSixtySecondsAtTheFirstBotsDifficulty(t *testing.T) {
	d3, c3 := protocol.Card{Rank: cards.Three, Suit: cards.Diamonds}, protocol.Card{Rank: cards.Three, Suit: cards.Clubs}
	for _, tc := range []struct {
		name         string
		humans, bots int
		difficulty   string
		opening      []protocol.Card
	}{
		{"first bot is hard", 2, 2, "hard", []protocol.Card{d3, c3}},
		{"no bot defaults to easy", 4, 0, "easy", []protocol.Card{d3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timers := &fakeTimers{}
			br := newBotRoomOf(t, tc.humans, tc.bots, 1, tc.difficulty, hardOpenerDeck(), standInOptions(timers))
			br.start(t)
			away := br.sessions[1].Identity.PlayerID

			br.drop(t, 1)

			waitForTimers(t, timers, 1)
			if timers.delay(0) != standInWait || timers.pendingWaits() != 1 {
				t.Fatalf("after the disconnect: delay %v, %d pending waits; want one 60s wait", timers.delay(0), timers.pendingWaits())
			}
			disconnected := lookup(t, br.m, br.code())
			timers.fire(0)

			br.updated(t, 1)
			for i, c := range br.p.clients {
				if c == nil {
					continue
				}
				state := br.p.states[i]
				if m1 := state.Members[1]; !m1.StandIn || m1.Connected || m1.PlayerID != away || state.RoomRevision != disconnected.RoomRevision+1 ||
					state.Game.GameRevision != disconnected.GameRevision || state.Game.Turn != 1 {
					t.Fatalf("client %d room_updated = %+v, want member 1 standing in at revision %d on the same game", i, state, disconnected.RoomRevision+1)
				}
				for j, member := range state.Members {
					if j != 1 && member.StandIn {
						t.Fatalf("client %d sees member %d standing in", i, j)
					}
				}
			}
			waitForTimers(t, timers, 2)
			if timers.delay(1) != botDelay || timers.total() != 2 {
				t.Fatalf("stand-in move timer delay %v, want the bot delay %v", timers.delay(1), botDelay)
			}

			timers.fire(1)
			for i, c := range br.p.clients {
				if c == nil {
					continue
				}
				moved := br.next(t, c, br.p.states[i])
				if !sameCards(moved.Game.CurrentPlay.Cards, tc.opening) || !moved.Members[1].StandIn || moved.Game.Turn != 2 {
					t.Fatalf("client %d state after the stand-in move = %+v, want opening %v by seat 1 and the turn passed", i, moved.Game, tc.opening)
				}
				br.p.states[i] = moved
			}
			lines := botAccepted(br.logs.records(t))
			if len(lines) != 1 || lines[0].str(t, "player_id") != away || lines[0].str(t, "command") != "play" {
				t.Fatalf("bot move log lines = %v, want one play by %s", lines, away)
			}
		})
	}
}

// DEV-154 AC2, AC6, AC7: once standing in, the seat plays each later turn at the
// bot delay with no second 60 s wait. Coming back with the existing token ends
// the stand-in in one revision, tells the others once, cancels the move that
// was pending for the seat, and leaves the human to play that turn.
func TestStandInKeepsPlayingEachTurnAndYieldsToTheReturningHuman(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoomOf(t, 2, 2, 1, "hard", hardOpenerDeck(), standInOptions(timers))
	br.start(t)
	host := br.p.clients[0]
	br.drop(t, 1)
	waitForTimers(t, timers, 1)
	timers.fire(0)
	br.updated(t, 1)
	waitForTimers(t, timers, 2)
	timers.fire(1)
	state := br.next(t, host, br.p.states[0])

	// The bots at seats 2 and 3 and the connected host take their turns until
	// the turn comes back round to the stand-in.
	rng := humanRand()
	for state.Game.Turn != 1 {
		before := state
		if state.Game.Turn == 0 {
			kind, fields := humanMove(t, state.Game, rng)
			raw, id := intent(kind, fields)
			send(t, host, raw)
			intentResult(t, host, "accepted", "", id, br.sessions)
		} else {
			timers.fire(timers.total() - 1)
		}
		state = br.next(t, host, before)
		if state.Game.Complete {
			t.Fatal("fixture error: the game ended before the stand-in's second turn")
		}
	}
	// The commit that gave seat 1 the turn scheduled its move at the bot delay.
	waitFor(t, "the stand-in's next move", func() bool { return timers.pending() == 1 })
	move := timers.total() - 1
	if timers.delay(move) != botDelay || len(timers.waits()) != 1 || !state.Members[1].StandIn {
		t.Fatalf("second turn: move delay %v, %d waits in all, stand-in %v; want the bot delay and the 60s wait to be a one-off", timers.delay(move), len(timers.waits()), state.Members[1].StandIn)
	}

	returned := br.reconnect(t, 1)
	if m1 := returned.Members[1]; m1.StandIn || !m1.Connected || returned.RoomRevision != state.RoomRevision+1 || returned.Game.Turn != 1 ||
		returned.Game.GameRevision != state.Game.GameRevision || returned.SelfPlayerID != br.sessions[1].Identity.PlayerID {
		t.Fatalf("authenticate snapshot = %+v, want the same turn with the stand-in cleared at revision %d", returned, state.RoomRevision+1)
	}
	if m1 := br.p.states[0].Members[1]; m1.StandIn || !m1.Connected || br.p.states[0].RoomRevision != returned.RoomRevision {
		t.Fatalf("host room_updated = %+v, want the same single revision with the stand-in cleared", br.p.states[0])
	}
	if !timers.stopped(move) {
		t.Fatal("reconnecting did not cancel the stand-in's pending move")
	}

	// The human now plays that turn and the game continues from their move.
	kind, fields := humanMove(t, returned.Game, humanRand())
	raw, id := intent(kind, fields)
	send(t, br.p.clients[1], raw)
	intentResult(t, br.p.clients[1], "accepted", "", id, br.sessions)
	if moved := br.next(t, host, state); moved.Game.GameRevision != state.Game.GameRevision+1 || moved.Members[1].StandIn {
		t.Fatalf("after the human's own move: %+v", moved)
	}
}

// DEV-154 AC4, AC5: the wait follows the conditions that make it worthwhile.
// It is not armed while the absent human is not on turn, is armed when the turn
// reaches them, is cancelled when the last other human goes away, is armed
// afresh when another human returns, and is cancelled when the absent human
// returns. Throughout, each wait is exactly 60 s.
func TestStandInWaitFollowsTurnAndPresence(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoom(t, 2, 2, 0, standInOptions(timers))
	br.start(t)
	host := br.p.clients[0]

	br.drop(t, 1) // seat 0 has the turn, so nobody waits on seat 1 yet
	syncState(t, host)
	if timers.total() != 0 {
		t.Fatalf("%d timers while the absent human is not on turn, want none", timers.total())
	}

	kind, fields := humanMove(t, br.p.states[0].Game, humanRand())
	raw, id := intent(kind, fields)
	send(t, host, raw)
	intentResult(t, host, "accepted", "", id, br.sessions)
	br.next(t, host, br.p.states[0])
	waitForTimers(t, timers, 1)
	if timers.delay(0) != standInWait || timers.pendingWaits() != 1 {
		t.Fatalf("when the turn reached the absent human: delay %v, %d pending; want one 60s wait", timers.delay(0), timers.pendingWaits())
	}

	br.p.clients[0].Close() // the only other human goes too
	br.p.clients[0] = nil
	waitFor(t, "the wait to be cancelled", func() bool { return timers.stopped(0) })
	if timers.pendingWaits() != 0 {
		t.Fatalf("%d waits pending with nobody to wait, want none", timers.pendingWaits())
	}

	br.reconnect(t, 0)
	waitForTimers(t, timers, 2)
	if timers.delay(1) != standInWait || timers.pendingWaits() != 1 {
		t.Fatalf("when another human returned: delay %v, %d pending; want a fresh 60s wait", timers.delay(1), timers.pendingWaits())
	}

	br.reconnect(t, 1)
	if !timers.stopped(1) || timers.pendingWaits() != 0 || timers.total() != 2 {
		t.Fatalf("when the absent human returned: stopped %v, %d pending, %d timers; want the wait cancelled and nothing new", timers.stopped(1), timers.pendingWaits(), timers.total())
	}
}

// DEV-154 AC4: with no other human (a practice room), the absent human's turn
// never starts a wait.
func TestNoStandInWaitWithoutAnotherHuman(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoom(t, 1, 3, 0, standInOptions(timers))
	br.start(t)

	br.drop(t, 0)
	br.reconnect(t, 0) // a later request through the server proves the disconnect was handled

	if timers.total() != 0 {
		t.Fatalf("%d timers scheduled for a room with one human, want none", timers.total())
	}
}

// DEV-154 AC4, AC6: a wait whose cancellation lost the race, or that the server
// was never told to cancel, starts nothing when it fires after its condition
// stopped holding: the human is back, the only other human is gone, or the seat
// was handed to a bot.
func TestStandInWaitThatFiresLateStartsNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		refuse bool
		act    func(t *testing.T, br *botRoom)
	}{
		{"the human reconnected", true, func(t *testing.T, br *botRoom) { br.reconnect(t, 1) }},
		{"the other human disconnected", true, func(t *testing.T, br *botRoom) { br.drop(t, 0) }},
		{"a bot took the seat", false, func(t *testing.T, br *botRoom) {
			must(t, br.m.Leave(br.code(), br.sessions[1].Identity.PlayerID))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timers := &fakeTimers{}
			br := newBotRoomOf(t, 2, 2, 1, "hard", hardOpenerDeck(), standInOptions(timers))
			br.start(t)
			br.drop(t, 1)
			waitForTimers(t, timers, 1)
			timers.mu.Lock()
			timers.refuseStop = tc.refuse
			timers.mu.Unlock()

			tc.act(t, br)
			if tc.refuse {
				waitFor(t, "the cancellation attempt", func() bool { return timers.stopCalls(0) > 0 })
			}
			before := lookup(t, br.m, br.code())
			timers.fire(0)
			timers.mu.Lock()
			timers.refuseStop = false
			timers.mu.Unlock()

			if after := lookup(t, br.m, br.code()); !slices.Equal(after.Members, before.Members) || after.RoomRevision != before.RoomRevision || after.GameRevision != before.GameRevision {
				t.Fatalf("a late wait changed the room: %+v, was %+v", after, before)
			}
			if timers.total() != 1 {
				t.Fatalf("a late wait scheduled %d more timers, want none", timers.total()-1)
			}
			records := br.logs.records(t)
			if len(botAccepted(records)) != 0 || len(where(records, func(r record) bool { return r["level"] == "ERROR" })) != 0 {
				t.Fatalf("a late wait logged a move or an error:\n%s", br.logs.String())
			}
		})
	}
}

// DEV-154 (review M1, G6): nobody is waiting once no human is connected, so an
// active stand-in stops playing then. Its pending move is cancelled or does
// nothing when it runs, and when a human authenticates again the seat's move is
// scheduled at the bot delay and plays.
func TestActiveStandInStopsWhileNoHumanIsConnectedAndResumesWhenOneReturns(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoomOf(t, 2, 2, 1, "hard", hardOpenerDeck(), standInOptions(timers))
	br.start(t)
	br.drop(t, 1)
	waitForTimers(t, timers, 1)
	timers.fire(0)
	br.updated(t, 1)
	waitForTimers(t, timers, 2) // the stand-in's pending move
	before := lookup(t, br.m, br.code())

	br.p.clients[0].Close() // the last connected human goes away
	br.p.clients[0] = nil
	waitFor(t, "the disconnect", func() bool { return !lookup(t, br.m, br.code()).Members[0].Connected })
	time.Sleep(100 * time.Millisecond) // let the server settle: there is nobody to read an event from
	if !timers.stopped(1) {
		timers.fire(1) // not cancelled, so it must be a no-op
	}
	if got := lookup(t, br.m, br.code()); got.GameRevision != before.GameRevision || got.Game.Turn != 1 {
		t.Fatalf("the stand-in played with nobody connected: game revision %d, turn %d, was %d", got.GameRevision, got.Game.Turn, before.GameRevision)
	}
	if lines := botAccepted(br.logs.records(t)); len(lines) != 0 {
		t.Fatalf("a stand-in move was logged with nobody connected: %v", lines)
	}

	state := br.reconnect(t, 0)
	waitFor(t, "the stand-in's move to be scheduled again", func() bool {
		last := timers.total() - 1
		return last > 1 && timers.delay(last) == botDelay && timers.pending() == 1
	})
	timers.fire(timers.total() - 1)
	moved := br.next(t, br.p.clients[0], state)
	if !moved.Members[1].StandIn || moved.Game.Turn != 2 {
		t.Fatalf("after the human returned: %+v, want the stand-in's move applied", moved.Game)
	}
}

// DEV-154 (review M3): the wait counts from the later of the turn and the
// disconnect, so presence changes that leave it worthwhile neither restart nor
// stop it: another human leaving and returning, and a seamless replacement of a
// connection. The original wait still starts the stand-in.
func TestStandInWaitSurvivesUnrelatedPresenceChanges(t *testing.T) {
	timers := &fakeTimers{}
	br := newBotRoom(t, 3, 1, 2, standInOptions(timers))
	br.start(t)
	br.drop(t, 2)
	waitForTimers(t, timers, 1)

	br.drop(t, 1)
	old := br.p.clients[0]
	replacement := dial(t, br.url, nil)
	br.p.states[0], _ = authenticate(t, replacement, br.sessions[0].Token)
	closed(t, old, 4001)
	br.p.clients[0] = replacement
	br.reconnect(t, 1)

	if timers.total() != 1 || timers.stopped(0) || timers.stopCalls(0) != 0 || timers.pendingWaits() != 1 {
		t.Fatalf("after the presence changes: %d timers, stopped %v, %d stop calls; want the original wait untouched", timers.total(), timers.stopped(0), timers.stopCalls(0))
	}
	timers.fire(0)
	br.updated(t, 2)
	if !br.p.states[0].Members[2].StandIn || !br.p.states[1].Members[2].StandIn {
		t.Fatalf("the original wait did not start the stand-in: %+v", br.p.states[0].Members)
	}
}
