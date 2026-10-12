package rooms_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/rooms"
)

const historyID = "abcdefab-cdef-4abc-8def-abcdefabcdef"

func retained(t *testing.T, m *rooms.Manager, claim rooms.Connection, cmd rooms.Command, original rooms.CommandResult, wantErr error) rooms.CommandResult {
	t.Helper()
	before := view(t, m)
	got, err := m.Execute(claim, cmd)
	if !errors.Is(err, wantErr) || !got.Replay || got.Changed || got.Left || got.CommandID != original.CommandID || got.RoomCode != original.RoomCode || got.RoomRevision != original.RoomRevision || got.GameID != original.GameID || got.GameRevision != original.GameRevision {
		t.Fatalf("retry lost original terminal context: got %+v / %v, original %+v / %v", got, err, original, wantErr)
	}
	if !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("retry mutated authority")
	}
	foundActor := false
	for _, projection := range got.Views {
		want, err := m.ViewConnection(claim)
		must(t, err)
		if projection.SelfPlayerID == want.SelfPlayerID {
			foundActor = true
			if !reflect.DeepEqual(projection, want) {
				t.Fatal("retry returned a historical projection")
			}
		}
	}
	if !foundActor {
		t.Fatal("retry omitted current actor projection")
	}
	return got
}

func TestRetainedOutcomesSurviveAuthorityChangesButRequireCurrentMembership(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ready bool
		stale bool
	}{
		{"accepted transition", true, false},
		{"accepted no-op", false, false},
		{"retained rejection", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sessionManager()
			sessions, claims := commandMembers(t, m, 2)
			cmd := rooms.Command{ID: historyID, Kind: rooms.SetReady, ExpectedRoomRevision: view(t, m).RoomRevision, Ready: tc.ready}
			var wantErr error
			if tc.stale {
				cmd.ExpectedRoomRevision--
				wantErr = rooms.ErrStaleRoomRevision
			}
			original, err := m.Execute(claims[0], cmd)
			if !errors.Is(err, wantErr) || original.Replay || original.CommandID != historyID {
				t.Fatalf("first outcome = %+v / %v", original, err)
			}
			// A different membership can establish a different intent under the same ID.
			other := rooms.Command{ID: historyID, Kind: rooms.SetReady, ExpectedRoomRevision: view(t, m).RoomRevision, Ready: true}
			second, err := m.Execute(claims[1], other)
			must(t, err)
			if second.Replay || !second.Changed {
				t.Fatal("history leaked across memberships")
			}
			must(t, m.SetRules(code, sessions[0].Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
			current, _ := connected(t, m, sessions[0])
			got, err := m.Execute(claims[0], cmd)
			if !errors.Is(err, rooms.ErrInactiveConnection) || !reflect.DeepEqual(got, rooms.CommandResult{}) {
				t.Fatal("replaced claim could read retained state")
			}
			cmd.ID = strings.ToUpper(historyID)
			replayed := retained(t, m, current, cmd, original, wantErr)
			replayed.Views[0].Members[0].DisplayName = "caller mutation"
			retained(t, m, current, cmd, original, wantErr)
			// Successful departure ends history and authority immediately.
			leave, err := m.Execute(current, rooms.Command{ID: "abcdefab-cdef-4abc-8def-abcdefabcdea", Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision})
			must(t, err)
			if !leave.Left {
				t.Fatal("departure lost terminal result")
			}
			got, err = m.Execute(current, cmd)
			if !errors.Is(err, rooms.ErrInvalidSession) || !reflect.DeepEqual(got, rooms.CommandResult{}) {
				t.Fatal("departed claim replayed retained history")
			}
			newSession := joinedSession(t, m)
			newClaim, _ := connected(t, m, newSession)
			other.ExpectedRoomRevision = view(t, m).RoomRevision
			fresh, err := m.Execute(newClaim, other)
			must(t, err)
			if fresh.Replay || !fresh.Changed {
				t.Fatal("new membership inherited departed history")
			}
			must(t, m.Expire(code))
			got, err = m.Execute(newClaim, other)
			if !errors.Is(err, rooms.ErrInvalidSession) || !reflect.DeepEqual(got, rooms.CommandResult{}) {
				t.Fatal("expired room retained replay access")
			}
			newSession = createdSession(t, m)
			newClaim, _ = connected(t, m, newSession)
			other.ExpectedRoomRevision = view(t, m).RoomRevision
			fresh, err = m.Execute(newClaim, other)
			must(t, err)
			if fresh.Replay || !fresh.Changed {
				t.Fatal("reused room code inherited removed history")
			}
		})
	}
}

func TestRetainedContentUsesApplicableFieldsAndOwnsCardInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   rooms.CommandKind
		change func(*rooms.Command)
	}{
		{"ready payload", rooms.SetReady, func(c *rooms.Command) { c.Ready = true }},
		{"rules payload", rooms.SetRules, func(c *rooms.Command) { c.Rules.AllowTriplets = true }},
		{"lobby revision", rooms.SetReady, func(c *rooms.Command) { c.ExpectedRoomRevision++ }},
		{"lobby kind", rooms.SetReady, func(c *rooms.Command) { c.Kind = rooms.LeaveRoom }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sessionManager()
			_, claims := commandMembers(t, m, 1)
			cmd := rooms.Command{ID: historyID, Kind: tc.kind, ExpectedRoomRevision: view(t, m).RoomRevision}
			first, err := m.Execute(claims[0], cmd)
			must(t, err)
			irrelevant := cmd
			irrelevant.GameID, irrelevant.ExpectedGameRevision = "ignored", 99
			irrelevant.Cards = []cards.Card{{Rank: cards.Two, Suit: cards.Spades}}
			retained(t, m, claims[0], irrelevant, first, nil)
			changed := cmd
			tc.change(&changed)
			got, err := m.Execute(claims[0], changed)
			if !errors.Is(err, rooms.ErrCommandIDConflict) || got.Replay || got.Changed {
				t.Fatalf("changed typed content = %+v / %v", got, err)
			}
			retained(t, m, claims[0], cmd, first, nil)
		})
	}
	m := sessionManager()
	_, claims := commandMembers(t, m, 4)
	readyAll(t, m)
	started, err := m.Execute(claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
	must(t, err)
	originalCards := []cards.Card{{Rank: cards.Three, Suit: cards.Diamonds}, {Rank: cards.Four, Suit: cards.Diamonds}}
	cmd := rooms.Command{ID: historyID, Kind: rooms.Play, GameID: started.GameID, ExpectedGameRevision: 1, Cards: slices.Clone(originalCards)}
	first, err := m.Execute(claims[0], cmd) // Distinct-rank pair is illegal; terminal rejection still claims ID.
	if !errors.Is(err, rooms.ErrInvalidPlay) {
		t.Fatalf("fixture error = %v", err)
	}
	cmd.Cards[0] = cards.Card{Rank: cards.Two, Suit: cards.Diamonds}
	cmd.Cards = slices.Clone(originalCards)
	cmd.ExpectedRoomRevision, cmd.Ready, cmd.Rules = -99, true, combinations.Rules{AllowTriplets: true}
	retained(t, m, claims[0], cmd, first, rooms.ErrInvalidPlay) // Inapplicable lobby fields cannot conflict.
	for _, tc := range []struct {
		name   string
		change func(*rooms.Command)
	}{
		{"kind", func(c *rooms.Command) { c.Kind = rooms.Pass }},
		{"game revision", func(c *rooms.Command) { c.ExpectedGameRevision++ }},
		{"opaque game identity", func(c *rooms.Command) { c.GameID += "X" }},
		{"ordered cards", func(c *rooms.Command) { slices.Reverse(c.Cards) }},
		{"cards", func(c *rooms.Command) { c.Cards = c.Cards[:1] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := cmd
			changed.ID, changed.Cards = strings.ToUpper(historyID), slices.Clone(cmd.Cards)
			tc.change(&changed)
			before := view(t, m)
			got, err := m.Execute(claims[0], changed)
			if !errors.Is(err, rooms.ErrCommandIDConflict) || got.CommandID != changed.ID || got.Replay || got.Changed || got.RoomRevision != before.RoomRevision || got.GameRevision != before.GameRevision || !reflect.DeepEqual(view(t, m), before) {
				t.Fatalf("conflict changed original history/authority: %+v / %v", got, err)
			}
			retained(t, m, claims[0], cmd, first, rooms.ErrInvalidPlay)
		})
	}
}

func TestConcurrentPlayRetainsExactlyOneTerminalTransition(t *testing.T) {
	for _, mode := range []string{"identical ID", "conflicting ID", "distinct IDs"} {
		t.Run(mode, func(t *testing.T) {
			m := sessionManager()
			_, claims := commandMembers(t, m, 4)
			readyAll(t, m)
			started, err := m.Execute(claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
			must(t, err)
			commands := [2]rooms.Command{
				{ID: historyID, Kind: rooms.Play, GameID: started.GameID, ExpectedGameRevision: 1, Cards: []cards.Card{{Rank: cards.Three, Suit: cards.Diamonds}}},
				{ID: historyID, Kind: rooms.Play, GameID: started.GameID, ExpectedGameRevision: 1, Cards: []cards.Card{{Rank: cards.Three, Suit: cards.Diamonds}}},
			}
			if mode == "conflicting ID" {
				commands[1].ExpectedGameRevision = 2
			}
			if mode == "distinct IDs" {
				commands[1].ID = "abcdefab-cdef-4abc-8def-abcdefabcdea"
			}
			type outcome struct {
				index  int
				result rooms.CommandResult
				err    error
			}
			start, output := make(chan struct{}), make(chan outcome, 2)
			for i, cmd := range commands {
				go func() { <-start; r, err := m.Execute(claims[0], cmd); output <- outcome{i, r, err} }()
			}
			before := view(t, m)
			close(start)
			outcomes := collect(t, output, 2)
			changed, conflicts := 0, 0
			for _, got := range outcomes {
				if errors.Is(got.err, rooms.ErrCommandIDConflict) {
					conflicts++
				}
				if got.result.Changed {
					changed++
				}
			}
			if mode == "conflicting ID" && conflicts != 1 {
				t.Fatalf("same-ID race conflicts = %d, want one", conflicts)
			}
			if mode == "conflicting ID" && changed == 0 {
				// The revision-2 competitor can claim the ID with a stale rejection first.
				if view(t, m).GameRevision != 1 {
					t.Fatal("rejected first intent changed game")
				}
			} else if changed != 1 || view(t, m).RoomRevision != before.RoomRevision+1 || view(t, m).GameRevision != 2 || len(view(t, m).Game.Hands[0]) != 12 {
				t.Fatalf("duplicate applied wrong transition count %d; state %+v", changed, view(t, m))
			}
			for _, got := range outcomes {
				if mode == "identical ID" && (got.err != nil || (!got.result.Changed && !got.result.Replay)) {
					t.Fatalf("identical race lost result: %+v / %v", got.result, got.err)
				}
				if mode == "distinct IDs" && !got.result.Changed && !errors.Is(got.err, rooms.ErrStaleGameRevision) {
					t.Fatalf("distinct loser = %v", got.err)
				}
				if mode == "conflicting ID" {
					if errors.Is(got.err, rooms.ErrCommandIDConflict) {
						continue
					}
					if got.err != nil && !errors.Is(got.err, rooms.ErrStaleGameRevision) {
						t.Fatalf("terminal winner = %v", got.err)
					}
				}
				retained(t, m, claims[0], commands[got.index], got.result, got.err)
			}
		})
	}
}

func TestRetainedRematchReplaysTheStartingCommandWithoutRepeating(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	started := startGame(t, m, sessions, claims)
	playToCompletion(t, m, sessions, claims, started.GameID)
	for seat := 0; seat < 3; seat++ {
		executeChanged(t, m, claims[seat], rooms.Command{Kind: rooms.RequestRematch, GameID: started.GameID}, sessions, true, 0)
	}
	cmd := rooms.Command{ID: historyID, Kind: rooms.RequestRematch, GameID: started.GameID}
	first, err := m.Execute(claims[3], cmd)
	must(t, err)
	if !first.Changed || first.GameID == started.GameID || first.GameRevision != 1 {
		t.Fatalf("fixture did not start a new game: %+v", first)
	}
	// The game has moved on; a replay must return the retained outcome, not
	// game_mismatch/game_not_complete and not a second start.
	irrelevant := cmd
	irrelevant.ExpectedRoomRevision, irrelevant.ExpectedGameRevision, irrelevant.Ready = -99, 99, true
	irrelevant.Cards = []cards.Card{{Rank: cards.Two, Suit: cards.Spades}}
	retained(t, m, claims[3], cmd, first, nil)
	retained(t, m, claims[3], irrelevant, first, nil)
	conflict := cmd
	conflict.GameID = first.GameID
	before := view(t, m)
	got, err := m.Execute(claims[3], conflict)
	if !errors.Is(err, rooms.ErrCommandIDConflict) || got.Replay || got.Changed || !reflect.DeepEqual(view(t, m), before) {
		t.Fatalf("same ID with a different game_id = %+v / %v, want an unchanged conflict", got, err)
	}
	retained(t, m, claims[3], cmd, first, nil)
}

// DEV-130 AC5: rematch_with_difficulty is retained like the other mutations. A
// retry replays the original outcome without starting another game or touching
// the bots again, and the same ID with another difficulty or game_id is a
// conflict that changes nothing.
func TestRetainedRematchWithDifficultyReplaysAndConflictsOnContent(t *testing.T) {
	tb := newBotTable(t, func() ([]cards.Card, error) { return fixedDeck(), nil }, 1, rooms.Easy, rooms.Easy, rooms.Easy)
	m := tb.m
	finished := tb.start(t)
	tb.finish(t)
	cmd := rematchWith(finished, rooms.Hard)
	cmd.ID = historyID
	first, err := m.Execute(tb.host, cmd)
	must(t, err)
	if !first.Changed || first.GameID == finished {
		t.Fatalf("fixture did not start a new game: %+v", first)
	}

	retained(t, m, tb.host, cmd, first, nil)
	for name, conflict := range map[string]rooms.Command{
		"difficulty": rematchWith(finished, rooms.Easy),
		"game_id":    rematchWith(first.GameID, rooms.Hard),
	} {
		conflict.ID = historyID
		before := view(t, m)
		got, err := m.Execute(tb.host, conflict)
		if !errors.Is(err, rooms.ErrCommandIDConflict) || got.Replay || got.Changed || !reflect.DeepEqual(view(t, m), before) {
			t.Fatalf("same ID with a different %s = %+v / %v, want an unchanged conflict", name, got, err)
		}
	}
	retained(t, m, tb.host, cmd, first, nil)
}
