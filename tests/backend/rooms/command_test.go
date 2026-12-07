package rooms_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/rooms"
)

func commandMembers(t *testing.T, m *rooms.Manager, count int) ([]rooms.Session, []rooms.Connection) {
	t.Helper()
	sessions := []rooms.Session{createdSession(t, m)}
	for len(sessions) < count {
		sessions = append(sessions, joinedSession(t, m))
	}
	connections := make([]rooms.Connection, count)
	for i, session := range sessions {
		connections[i], _ = connected(t, m, session)
	}
	return sessions, connections
}

// Existing read seams already protect projection contents. Here they prove
// Execute captures the complete post-transaction recipient set and context.
func wantCommandResult(t *testing.T, m *rooms.Manager, got rooms.CommandResult, sessions []rooms.Session, changed, left bool) {
	t.Helper()
	snapshot := view(t, m)
	if got.RoomCode != code || got.RoomRevision != snapshot.RoomRevision || got.GameID != snapshot.GameID || got.GameRevision != snapshot.GameRevision || got.Changed != changed || got.Left != left {
		t.Fatalf("command context = %+v; snapshot = %+v, changed/left = %v/%v", got, snapshot, changed, left)
	}
	if len(got.Views) != len(snapshot.Members) {
		t.Fatalf("command returned %d views for %d members", len(got.Views), len(snapshot.Members))
	}
	for i, member := range snapshot.Members {
		index := slices.IndexFunc(sessions, func(s rooms.Session) bool { return s.Identity.PlayerID == member.ID })
		if index < 0 {
			t.Fatalf("unknown result member %q", member.ID)
		}
		if want := sessionView(t, m, sessions[index].Token); !reflect.DeepEqual(got.Views[i], want) {
			t.Fatalf("recipient %d view = %+v, want %+v", i, got.Views[i], want)
		}
	}
}

func executeChanged(t *testing.T, m *rooms.Manager, claim rooms.Connection, command rooms.Command, sessions []rooms.Session, changed bool, gameDelta int64) rooms.CommandResult {
	t.Helper()
	before := view(t, m)
	got, err := m.Execute(claim, command)
	must(t, err)
	wantCommandResult(t, m, got, sessions, changed, command.Kind == rooms.LeaveRoom)
	roomDelta := int64(0)
	if changed {
		roomDelta = 1
	}
	if got.RoomRevision != before.RoomRevision+roomDelta || got.GameRevision != before.GameRevision+gameDelta {
		t.Fatalf("command %d revisions = %d/%d, before %d/%d, want deltas %d/%d", command.Kind, got.RoomRevision, got.GameRevision, before.RoomRevision, before.GameRevision, roomDelta, gameDelta)
	}
	if !changed && !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("accepted no-op changed authoritative state")
	}
	return got
}

func executeRejected(t *testing.T, m *rooms.Manager, claim rooms.Connection, command rooms.Command, sessions []rooms.Session, want error) {
	t.Helper()
	before := view(t, m)
	got, err := m.Execute(claim, command)
	if !errors.Is(err, want) {
		t.Fatalf("command %d error = %v, want %v", command.Kind, err, want)
	}
	if !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("rejected command changed room/game state or revisions")
	}
	wantCommandResult(t, m, got, sessions, false, false)
}

func TestExecuteLobbyTransitionsAndNoOps(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 3)
	revision := func() int64 { return view(t, m).RoomRevision }
	executeChanged(t, m, claims[1], rooms.Command{Kind: rooms.SetReady, ExpectedRoomRevision: revision(), Ready: true}, sessions, true, 0)
	if got := view(t, m).Members; got[0].Ready || !got[1].Ready || got[2].Ready {
		t.Fatal("ready command did not target only the authenticated actor")
	}
	executeChanged(t, m, claims[1], rooms.Command{Kind: rooms.SetReady, ExpectedRoomRevision: revision(), Ready: true}, sessions, false, 0)
	readyAll(t, m)
	executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.SetRules, ExpectedRoomRevision: revision(), Rules: combinations.Rules{}}, sessions, false, 0)
	executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.SetRules, ExpectedRoomRevision: revision(), Rules: combinations.Rules{AllowTriplets: true}}, sessions, true, 0)
	if !view(t, m).Rules.AllowTriplets {
		t.Fatal("rule payload was discarded")
	}
	for _, member := range view(t, m).Members {
		if member.Ready {
			t.Fatal("changed rules did not clear readiness")
		}
	}
	readyAll(t, m)
	executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: revision()}, sessions, true, 0)
	got := view(t, m)
	if got.HostID != sessions[1].Identity.PlayerID || len(got.Members) != 2 || got.Members[0].ID != sessions[1].Identity.PlayerID || got.Members[1].ID != sessions[2].Identity.PlayerID || got.Members[0].Ready || got.Members[1].Ready {
		t.Fatal("departure lost survivor order, host succession, or readiness reset")
	}
	invalidSession(t, m, sessions[0].Token)
}

func TestExecuteLobbyRejectionPrecedence(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	for _, tc := range []struct {
		name string
		seat int
		cmd  rooms.Command
		want error
	}{
		{"guest rules before stale", 1, rooms.Command{Kind: rooms.SetRules}, rooms.ErrForbidden},
		{"guest start before stale and unready", 1, rooms.Command{Kind: rooms.StartGame}, rooms.ErrForbidden},
		{"host stale before unready", 0, rooms.Command{Kind: rooms.StartGame}, rooms.ErrStaleRoomRevision},
		{"unready start", 0, rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision}, rooms.ErrRoomNotReady},
		{"stale ready no-op", 0, rooms.Command{Kind: rooms.SetReady}, rooms.ErrStaleRoomRevision},
		{"stale rules no-op", 0, rooms.Command{Kind: rooms.SetRules}, rooms.ErrStaleRoomRevision},
		{"stale leave", 0, rooms.Command{Kind: rooms.LeaveRoom}, rooms.ErrStaleRoomRevision},
		{"unknown kind", 0, rooms.Command{}, rooms.ErrInvalidCommand},
	} {
		t.Run(tc.name, func(t *testing.T) { executeRejected(t, m, claims[tc.seat], tc.cmd, sessions, tc.want) })
	}
	readyAll(t, m)
	executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 1)
	for _, kind := range []rooms.CommandKind{rooms.SetReady, rooms.SetRules, rooms.StartGame} {
		// Guest + stale deliberately overlap the phase, permission, and revision checks.
		// Leaving is deliberately absent: it is allowed after start.
		executeRejected(t, m, claims[1], rooms.Command{Kind: kind}, sessions, rooms.ErrRoomStarted)
	}
}

func TestExecuteGameChecksAndRevisionTransactions(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	for _, kind := range []rooms.CommandKind{rooms.Play, rooms.Pass} {
		executeRejected(t, m, claims[1], rooms.Command{Kind: kind, GameID: "wrong", ExpectedGameRevision: -1}, sessions, rooms.ErrGameNotStarted)
	}
	readyAll(t, m)
	started := executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 1)
	if started.GameID == "" || !view(t, m).Started {
		t.Fatal("start did not initialize a game identity")
	}
	// readyAll above made every member ready; a started game must hold none of it.
	for _, member := range view(t, m).Members {
		if member.Ready {
			t.Fatal("start left lobby readiness set; during a game ready means rematch only")
		}
	}
	for seat, projection := range started.Views {
		if projection.Game == nil || projection.Game.Seat != seat || len(projection.Game.Hand) != 13 || projection.Game.Hand[0] != (cards.Card{Rank: cards.Three, Suit: []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades}[seat]}) {
			t.Fatalf("start did not deal fixed join-order seat %d", seat)
		}
	}
	command := func(kind rooms.CommandKind, selected ...cards.Card) rooms.Command {
		return rooms.Command{Kind: kind, GameID: started.GameID, ExpectedGameRevision: view(t, m).GameRevision, Cards: selected}
	}
	for _, kind := range []rooms.CommandKind{rooms.Play, rooms.Pass} {
		executeRejected(t, m, claims[1], rooms.Command{Kind: kind, GameID: "wrong"}, sessions, rooms.ErrGameMismatch)
		executeRejected(t, m, claims[1], rooms.Command{Kind: kind, GameID: started.GameID}, sessions, rooms.ErrStaleGameRevision)
		executeRejected(t, m, claims[1], command(kind), sessions, rooms.ErrNotYourTurn)
	}
	for _, tc := range []struct {
		name string
		cmd  rooms.Command
		want error
	}{
		{"empty trick pass", command(rooms.Pass), rooms.ErrInvalidPass},
		{"opening card omitted", command(rooms.Play, cards.Card{Rank: cards.Four, Suit: cards.Diamonds}), rooms.ErrInvalidPlay},
		{"unowned card", command(rooms.Play, cards.Card{Rank: cards.Three, Suit: cards.Diamonds}, cards.Card{Rank: cards.Three, Suit: cards.Clubs}), rooms.ErrInvalidPlay},
		{"duplicate cards", command(rooms.Play, cards.Card{Rank: cards.Three, Suit: cards.Diamonds}, cards.Card{Rank: cards.Three, Suit: cards.Diamonds}), rooms.ErrInvalidPlay},
	} {
		t.Run(tc.name, func(t *testing.T) { executeRejected(t, m, claims[0], tc.cmd, sessions, tc.want) })
	}
	// Only game_revision gates game actions: the room precondition is deliberately stale.
	opening := command(rooms.Play, cards.Card{Rank: cards.Three, Suit: cards.Diamonds})
	opening.ExpectedRoomRevision = -1
	executeChanged(t, m, claims[0], opening, sessions, true, 1)
	if got := view(t, m).Game; got.Turn != 1 || got.Opening || len(got.Hands[0]) != 12 || !slices.Equal(got.CurrentPlay.Cards, opening.Cards) {
		t.Fatal("play payload or authenticated seat was not applied by the game engine")
	}
	// Seats 0, 1, 2 play out their suits one card at a time while remaining
	// active seats pass. This exercises resets, placements, and completion.
	suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
	for seat, suit := range suits {
		for rankIndex, rank := range ranks {
			if !(seat == 0 && rankIndex == 0) {
				executeChanged(t, m, claims[seat], command(rooms.Play, cards.Card{Rank: rank, Suit: suit}), sessions, true, 1)
			}
			if seat == 2 && rankIndex == len(ranks)-1 {
				break
			}
			for other := seat + 1; other < 4; other++ {
				executeChanged(t, m, claims[other], command(rooms.Pass), sessions, true, 1)
			}
			wantLead := seat
			if rankIndex == len(ranks)-1 {
				wantLead = seat + 1
			}
			if got := view(t, m).Game; got.Turn != wantLead || got.PassCount != 0 || got.Passed != ([4]bool{}) || got.CurrentPlay.Type != combinations.Invalid {
				t.Fatalf("seat %d rank %d pass did not atomically reset the trick to seat %d: %+v", seat, rank, wantLead, got)
			}
		}
	}
	// Seat 0: 13*(1+3)=52 actions; Seat 1: 13*(1+2)=39; Seat 2: 12*(1+1)+1=25. Total 116 actions -> rev 117.
	if got := view(t, m); !got.Game.Complete || got.Game.Winner != 0 || !slices.Equal(got.Game.Placements, []int{0, 1, 2, 3}) || got.GameRevision != 117 {
		t.Fatalf("winning transaction = %+v, want completed placements [0 1 2 3] at game revision 117", got)
	}
	for _, kind := range []rooms.CommandKind{rooms.Play, rooms.Pass} {
		executeRejected(t, m, claims[1], rooms.Command{Kind: kind, GameID: "wrong"}, sessions, rooms.ErrGameMismatch)
		executeRejected(t, m, claims[1], rooms.Command{Kind: kind, GameID: started.GameID}, sessions, rooms.ErrStaleGameRevision)
		executeRejected(t, m, claims[1], command(kind), sessions, rooms.ErrGameComplete)
	}
}

func TestExecuteFailedStartPreservesLobbyAndCanRetry(t *testing.T) {
	const privateMarker = "DEV-85 private shuffle failure"
	for _, failure := range []struct {
		name string
		err  error
	}{
		{"deck error", errors.New(privateMarker)},
		{"invalid deck", nil},
		// Reviewer regression: provider failures cannot impersonate semantic errors.
		{"deck wraps room-not-ready", fmt.Errorf("%s: %w", privateMarker, rooms.ErrRoomNotReady)},
		{"deck wraps invalid-play", fmt.Errorf("%s: %w", privateMarker, rooms.ErrInvalidPlay)},
		{"deck wraps invalid-pass", fmt.Errorf("%s: %w", privateMarker, rooms.ErrInvalidPass)},
	} {
		t.Run(failure.name, func(t *testing.T) {
			fail := true
			m := rooms.New(rooms.Options{GenerateCode: func() (string, error) { return code, nil }, NewDeck: func() ([]cards.Card, error) {
				if fail {
					if failure.err != nil {
						return nil, failure.err
					}
					return fixedDeck()[:51], nil
				}
				return fixedDeck(), nil
			}})
			sessions := []rooms.Session{createdSession(t, m), joinedSession(t, m), joinedSession(t, m), joinedSession(t, m)}
			claim, _ := connected(t, m, sessions[0]) // Readiness does not require connected guests.
			readyAll(t, m)
			cmd := rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision}
			before := view(t, m)
			result, err := m.Execute(claim, cmd)
			if !errors.Is(err, rooms.ErrInternal) {
				t.Errorf("failed initialization error = %v, want %v", err, rooms.ErrInternal)
			}
			// The cause is preserved for the operator log (client messages are fixed in
			// the live layer) but flattened, so it can never be misclassified.
			if failure.err != nil && (err == nil || !strings.Contains(err.Error(), privateMarker)) {
				t.Errorf("failed initialization error = %v, want the provider cause preserved", err)
			}
			for _, semantic := range []error{rooms.ErrRoomNotReady, rooms.ErrInvalidPlay, rooms.ErrInvalidPass} {
				if errors.Is(err, semantic) {
					t.Errorf("provider failure was classified as %v", semantic)
				}
			}
			if !reflect.DeepEqual(view(t, m), before) {
				t.Fatal("failed initialization changed lobby state or revisions")
			}
			wantCommandResult(t, m, result, sessions, false, false)
			fail = false
			executeChanged(t, m, claim, cmd, sessions, true, 1)
		})
	}
}

func TestExecuteFencesInvalidConnectionClaims(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 2)
	current, _ := connected(t, m, sessions[0])
	foreign := sessionManager()
	_, foreignClaims := commandMembers(t, foreign, 1) // Same public room/player identifiers.
	for _, tc := range []struct {
		name  string
		claim rooms.Connection
		want  error
	}{
		{"zero", rooms.Connection{}, rooms.ErrInvalidSession},
		{"foreign", foreignClaims[0], rooms.ErrInvalidSession},
		{"replaced", claims[0], rooms.ErrInactiveConnection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := view(t, m)
			got, err := m.Execute(tc.claim, rooms.Command{Kind: rooms.SetReady, ExpectedRoomRevision: before.RoomRevision, Ready: true})
			if !errors.Is(err, tc.want) || !reflect.DeepEqual(got, rooms.CommandResult{}) || !reflect.DeepEqual(view(t, m), before) {
				t.Fatalf("invalid claim mutated/disclosed state: %+v, %v", got, err)
			}
		})
	}
	executeChanged(t, m, current, rooms.Command{Kind: rooms.SetReady, ExpectedRoomRevision: view(t, m).RoomRevision, Ready: true}, sessions, true, 0)
	executeChanged(t, m, current, rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 0)
	before := view(t, m)
	got, err := m.Execute(current, rooms.Command{Kind: rooms.SetReady, ExpectedRoomRevision: before.RoomRevision, Ready: true})
	if !errors.Is(err, rooms.ErrInvalidSession) || !reflect.DeepEqual(got, rooms.CommandResult{}) || !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("departed claim retained mutation access or exposed survivor state")
	}
}

func TestExecuteResultsAreDetachedAcrossRecipientsAndTransactions(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	readyAll(t, m)
	started := executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 1)
	prior := sessionView(t, m, sessions[0].Token)
	selected := []cards.Card{{Rank: cards.Three, Suit: cards.Diamonds}}
	played := executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.Play, GameID: started.GameID, ExpectedGameRevision: 1, Cards: selected}, sessions, true, 1)
	if !reflect.DeepEqual(started.Views[0], prior) {
		t.Fatal("a later transaction changed an earlier result")
	}
	before := view(t, m)
	other := sessionView(t, m, sessions[1].Token)
	selected[0] = cards.Card{}
	played.Views[0].Members[1].DisplayName = "caller mutation"
	played.Views[0].Game.Hand[0] = cards.Card{}
	played.Views[0].Game.CurrentPlay.Cards[0] = cards.Card{}
	if !reflect.DeepEqual(played.Views[1], other) || !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("command input/result aliases authoritative state or another recipient")
	}
	// Domain rejection results must own their slices too.
	rejected, err := m.Execute(claims[0], rooms.Command{Kind: rooms.Pass, GameID: started.GameID, ExpectedGameRevision: 1})
	if !errors.Is(err, rooms.ErrStaleGameRevision) {
		t.Fatalf("stale command error = %v", err)
	}
	wantCommandResult(t, m, rejected, sessions, false, false)
	rejected.Views[0].Members[1].ID = "caller mutation"
	rejected.Views[0].Game.Hand[0] = cards.Card{}
	rejected.Views[0].Game.CurrentPlay.Cards[0] = cards.Card{}
	if !reflect.DeepEqual(rejected.Views[1], other) || !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("rejection result aliases authoritative state or another recipient")
	}
}

func TestExecuteSameRevisionCommitsOneCommand(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 2)
	before := view(t, m)
	type outcome struct {
		seat   int
		result rooms.CommandResult
		err    error
	}
	start, outcomes := make(chan struct{}), make(chan outcome, 2)
	for seat, claim := range claims {
		go func() {
			<-start
			result, err := m.Execute(claim, rooms.Command{Kind: rooms.SetReady, ExpectedRoomRevision: before.RoomRevision, Ready: true})
			outcomes <- outcome{seat, result, err}
		}()
	}
	close(start)
	accepted, stale := 0, 0
	for _, got := range collect(t, outcomes, 2) {
		if got.err == nil {
			accepted++
			wantCommandResult(t, m, got.result, sessions, true, false)
			if !got.result.Views[0].Members[got.seat].Ready {
				t.Fatal("committed command changed the wrong actor")
			}
		} else if errors.Is(got.err, rooms.ErrStaleRoomRevision) {
			stale++
			wantCommandResult(t, m, got.result, sessions, false, false)
			if got.result.Views[0].Members[got.seat].Ready {
				t.Fatal("stale competitor mutated readiness")
			}
		} else {
			t.Fatalf("concurrent command error = %v", got.err)
		}
	}
	if accepted != 1 || stale != 1 || view(t, m).RoomRevision != before.RoomRevision+1 {
		t.Fatalf("same-revision commands accepted/stale = %d/%d, revision = %d", accepted, stale, view(t, m).RoomRevision)
	}
}

func startGame(t *testing.T, m *rooms.Manager, sessions []rooms.Session, claims []rooms.Connection) rooms.CommandResult {
	t.Helper()
	readyAll(t, m)
	return executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 1)
}

// playToCompletion has seats 0, 1, and 2 empty their hands in order while
// remaining active seats pass.
func playToCompletion(t *testing.T, m *rooms.Manager, sessions []rooms.Session, claims []rooms.Connection, gameID string) {
	t.Helper()
	command := func(kind rooms.CommandKind, selected ...cards.Card) rooms.Command {
		return rooms.Command{Kind: kind, GameID: gameID, ExpectedGameRevision: view(t, m).GameRevision, Cards: selected}
	}
	suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
	for seat, suit := range suits {
		for rankIndex, rank := range ranks {
			executeChanged(t, m, claims[seat], command(rooms.Play, cards.Card{Rank: rank, Suit: suit}), sessions, true, 1)
			if seat == 2 && rankIndex == len(ranks)-1 {
				break
			}
			for other := seat + 1; other < 4; other++ {
				executeChanged(t, m, claims[other], command(rooms.Pass), sessions, true, 1)
			}
		}
	}
	if !view(t, m).Game.Complete {
		t.Fatal("fixture did not complete the game")
	}
}

func TestExecuteRematchGatingReadinessAndAutomaticStart(t *testing.T) {
	decks := 0
	m := rooms.New(rooms.Options{GenerateCode: func() (string, error) { return code, nil }, NewDeck: func() ([]cards.Card, error) {
		decks++
		deck := fixedDeck()
		if decks > 1 {
			slices.Reverse(deck) // Prove the new hands come from the provider's new deck.
		}
		return deck, nil
	}})
	sessions, claims := commandMembers(t, m, 4)
	must(t, m.SetRules(code, sessions[0].Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
	rematch := func(gameID string) rooms.Command { return rooms.Command{Kind: rooms.RequestRematch, GameID: gameID} }

	// Gate order: no game, then game identity, then completion.
	executeRejected(t, m, claims[1], rematch("anything"), sessions, rooms.ErrGameNotStarted)
	started := startGame(t, m, sessions, claims)
	firstHand := started.Views[0].Game.Hand
	executeRejected(t, m, claims[1], rematch("wrong"), sessions, rooms.ErrGameMismatch)
	executeRejected(t, m, claims[1], rematch(started.GameID), sessions, rooms.ErrGameNotComplete)
	playToCompletion(t, m, sessions, claims, started.GameID)
	executeRejected(t, m, claims[1], rematch("wrong"), sessions, rooms.ErrGameMismatch)
	executeRejected(t, m, claims[1], rooms.Command{Kind: rooms.SetReady, Ready: true}, sessions, rooms.ErrRoomStarted)

	wantReady := func(want ...bool) {
		t.Helper()
		for seat, member := range view(t, m).Members {
			if member.Ready != want[seat] {
				t.Fatalf("seat %d ready = %v, want %v", seat, member.Ready, want[seat])
			}
		}
	}
	wantReady(false, false, false, false)
	executeChanged(t, m, claims[1], rematch(started.GameID), sessions, true, 0)
	wantReady(false, true, false, false) // Only the authenticated actor becomes ready.
	executeChanged(t, m, claims[1], rematch(started.GameID), sessions, false, 0)

	// Readiness survives presence changes, and the start ignores presence.
	changed, err := m.DisconnectSession(claims[1])
	must(t, err)
	if !changed {
		t.Fatal("disconnect fixture did not change presence")
	}
	wantReady(false, true, false, false)
	claims[1], _ = connected(t, m, sessions[1])
	wantReady(false, true, false, false)
	executeChanged(t, m, claims[2], rematch(started.GameID), sessions, true, 0)
	_, err = m.DisconnectSession(claims[2])
	must(t, err)
	executeChanged(t, m, claims[0], rematch(started.GameID), sessions, true, 0)
	wantReady(true, true, true, false)

	before := view(t, m)
	result := executeChanged(t, m, claims[3], rematch(started.GameID), sessions, true, 1-before.GameRevision)
	if result.GameID == "" || result.GameID == started.GameID || result.GameRevision != 1 || decks != 2 {
		t.Fatalf("fourth ready result = %+v after %d deck calls, want one new game from a new deck", result, decks)
	}
	got := view(t, m)
	if got.Game.Complete || !reflect.DeepEqual(got.Rules, before.Rules) || !got.Rules.AllowTriplets || len(got.Members) != 4 {
		t.Fatalf("new game or rules wrong: %+v", got)
	}
	for seat, member := range got.Members {
		if member.ID != before.Members[seat].ID || member.Ready {
			t.Fatalf("seat %d member = %+v, want same player with ready cleared", seat, member)
		}
		if projection := result.Views[seat]; projection.Game == nil || projection.Game.Seat != seat || len(projection.Game.Hand) != 13 {
			t.Fatalf("seat %d did not receive a fresh 13-card hand", seat)
		}
	}
	if reflect.DeepEqual(result.Views[0].Game.Hand, firstHand) {
		t.Fatal("rematch reused the previous deal")
	}
	// A late tap for the finished game, or one for the live game, must not act.
	executeRejected(t, m, claims[3], rematch(started.GameID), sessions, rooms.ErrGameMismatch)
	executeRejected(t, m, claims[3], rematch(result.GameID), sessions, rooms.ErrGameNotComplete)
}

// Leaving a finished game discards it and reopens the lobby, whatever room
// revision the leave names. Another seat leaves while rematch readiness is set,
// so the readiness reset and the absence of a replacement bot are exercised.
// Leaving an unfinished game is a takeover instead (see
// TestLeavingAStartedGameHandsTheSeatToABotInPlace).
func TestExecuteLeaveAfterCompletionReturnsTheRoomToTheLobby(t *testing.T) {
	const leaver = 2
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	must(t, m.SetRules(code, sessions[0].Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
	started := startGame(t, m, sessions, claims)
	playToCompletion(t, m, sessions, claims, started.GameID)
	for _, seat := range []int{1, 2} {
		executeChanged(t, m, claims[seat], rooms.Command{Kind: rooms.RequestRematch, GameID: started.GameID}, sessions, true, 0)
	}

	// Once a game has started the revision no longer gates a leave: bot
	// moves bump it under the leaver, and a retry would lose the race again.
	stale := rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision - 1}

	before := view(t, m)
	result := executeChanged(t, m, claims[leaver], stale, sessions, true, -before.GameRevision)
	var survivors []rooms.Session
	var survivorClaims []rooms.Connection
	for seat := range sessions {
		if seat != leaver {
			survivors = append(survivors, sessions[seat])
			survivorClaims = append(survivorClaims, claims[seat])
		}
	}
	got := view(t, m)
	if got.Started || got.Game != nil || got.GameID != "" || got.GameRevision != 0 || result.GameID != "" || result.GameRevision != 0 {
		t.Fatalf("leave kept the discarded game: %+v / %+v", got, result)
	}
	if got.HostID != survivors[0].Identity.PlayerID || !got.Rules.AllowTriplets || len(got.Members) != 3 {
		t.Fatalf("leave lost host succession or rules: %+v", got)
	}
	for i, member := range got.Members {
		if member.ID != survivors[i].Identity.PlayerID || member.Ready {
			t.Fatalf("member %d = %+v, want survivor in join order with ready cleared", i, member)
		}
	}
	for _, projection := range result.Views {
		if projection.Started || projection.Game != nil || projection.GameID != "" || projection.GameRevision != 0 {
			t.Fatalf("survivor view still shows the game: %+v", projection)
		}
	}
	invalidSession(t, m, sessions[leaver].Token)

	// The discarded game is unreachable from the lobby.
	for _, kind := range []rooms.CommandKind{rooms.Play, rooms.Pass, rooms.RequestRematch} {
		executeRejected(t, m, survivorClaims[1], rooms.Command{Kind: kind, GameID: started.GameID, ExpectedGameRevision: before.GameRevision}, survivors, rooms.ErrGameNotStarted)
	}

	// The seat reopens, and the next game seats players in member order.
	joiner := joinedSession(t, m)
	joinerClaim, _ := connected(t, m, joiner)
	survivors, survivorClaims = append(survivors, joiner), append(survivorClaims, joinerClaim)
	next := startGame(t, m, survivors, survivorClaims)
	if next.GameID == "" || next.GameID == started.GameID {
		t.Fatalf("new game id = %q, old = %q", next.GameID, started.GameID)
	}
	for seat, projection := range next.Views {
		if projection.Game == nil || projection.Game.Seat != seat || projection.SelfPlayerID != survivors[seat].Identity.PlayerID {
			t.Fatalf("seat %d view = %+v, want member order", seat, projection)
		}
	}
}

// DEV-155 AC2, AC4: one precedence order, and a late return_to_lobby that lost
// a race to a rematch names a game that no longer exists. Each step is the first
// check that fires while every later check would also fail, and no rejection
// may change the room.
func TestExecuteReturnToLobbyRejectionPrecedence(t *testing.T) {
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	back := func(gameID string) rooms.Command { return rooms.Command{Kind: rooms.ReturnToLobby, GameID: gameID} }
	const host, guest = 0, 1

	executeRejected(t, m, claims[guest], back("anything"), sessions, rooms.ErrGameNotStarted)
	started := startGame(t, m, sessions, claims)
	executeRejected(t, m, claims[guest], back("wrong"), sessions, rooms.ErrGameMismatch)
	executeRejected(t, m, claims[guest], back(started.GameID), sessions, rooms.ErrGameNotComplete)
	executeRejected(t, m, claims[host], back(started.GameID), sessions, rooms.ErrGameNotComplete)
	playToCompletion(t, m, sessions, claims, started.GameID)
	executeRejected(t, m, claims[guest], back("wrong"), sessions, rooms.ErrGameMismatch)
	executeRejected(t, m, claims[guest], back(started.GameID), sessions, rooms.ErrForbidden)

	// All four rematch, so the finished game is replaced before the host's tap lands.
	rematch := rooms.Command{Kind: rooms.RequestRematch, GameID: started.GameID}
	for seat := range 3 {
		executeChanged(t, m, claims[seat], rematch, sessions, true, 0)
	}
	next, err := m.Execute(claims[3], rematch)
	must(t, err)
	if next.GameID == started.GameID || next.GameID == "" {
		t.Fatalf("fixture did not start a new game: %+v", next)
	}
	executeRejected(t, m, claims[host], back(started.GameID), sessions, rooms.ErrGameMismatch)
	executeRejected(t, m, claims[host], back(next.GameID), sessions, rooms.ErrGameNotComplete)
}

// DEV-155 AC3, AC5, AC6: the host discards the finished game and the room is an
// ordinary lobby with the same members in the same order. The full table has a
// second human who asked for a rematch and then went offline, plus an Easy and
// a Hard bot; the practice room has the host alone with three
// bots. Bots have no session, so the shared executeChanged helpers do not apply.
func TestExecuteReturnToLobbyKeepsTheTableAndClearsHumanReadiness(t *testing.T) {
	type table struct {
		m        *rooms.Manager
		sessions []rooms.Session
		claims   map[string]rooms.Connection
	}
	full := func(t *testing.T) table {
		m := sessionManager()
		host := createdSession(t, m)
		hostClaim, _ := connected(t, m, host)
		guest := joinedSession(t, m)
		guestClaim, _ := connected(t, m, guest)
		addBotOf(t, m, hostClaim, rooms.Easy)
		addBotOf(t, m, hostClaim, rooms.Hard)
		_, err := m.Execute(hostClaim, rooms.Command{Kind: rooms.SetRules, ExpectedRoomRevision: view(t, m).RoomRevision, Rules: combinations.Rules{AllowTriplets: true}})
		must(t, err)
		readyHumans(t, m)
		_, err = m.Execute(hostClaim, rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
		must(t, err)
		return table{m, []rooms.Session{host, guest}, map[string]rooms.Connection{host.Identity.PlayerID: hostClaim, guest.Identity.PlayerID: guestClaim}}
	}
	practice := func(t *testing.T) table {
		m := sessionManager()
		host, err := m.CreatePracticeSession("Ada", rooms.Hard)
		must(t, err)
		hostClaim, _ := connected(t, m, host)
		return table{m, []rooms.Session{host}, map[string]rooms.Connection{host.Identity.PlayerID: hostClaim}}
	}
	for _, tc := range []struct {
		name  string
		setup func(*testing.T) table
	}{{"a table with another human and bots", full}, {"a practice room", practice}} {
		t.Run(tc.name, func(t *testing.T) {
			tb := tc.setup(t)
			m, hostClaim := tb.m, tb.claims[tb.sessions[0].Identity.PlayerID]
			gameID := view(t, m).GameID

			// Seats 0, 1, and 2 empty their suits while remaining active members pass;
			// bots act through ExecuteBot.
			act := func(member rooms.Member, cmd rooms.Command) {
				var err error
				if member.Kind == rooms.BotMember {
					_, err = m.ExecuteBot(code, member.ID, cmd)
				} else {
					_, err = m.Execute(tb.claims[member.ID], cmd)
				}
				must(t, err)
			}
			suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
			for seat, suit := range suits {
				for rankIndex, rank := range ranks {
					members := view(t, m).Members
					act(members[seat], rooms.Command{Kind: rooms.Play, GameID: gameID, ExpectedGameRevision: view(t, m).GameRevision, Cards: []cards.Card{{Rank: rank, Suit: suit}}})
					if seat == 2 && rankIndex == len(ranks)-1 {
						break
					}
					for _, member := range members[seat+1:] {
						act(member, rooms.Command{Kind: rooms.Pass, GameID: gameID, ExpectedGameRevision: view(t, m).GameRevision})
					}
				}
			}
			// The guest, if any, asks for a rematch and goes offline. The host
			// stays unready: with the bots ready, a host request would start the
			// next game instead of leaving the finished one in place.
			for _, s := range tb.sessions[1:] {
				_, err := m.Execute(tb.claims[s.Identity.PlayerID], rooms.Command{Kind: rooms.RequestRematch, GameID: gameID})
				must(t, err)
				disconnect(t, m, tb.claims[s.Identity.PlayerID])
			}
			before := view(t, m)
			if !before.Game.Complete || (len(tb.sessions) > 1 && !before.Members[1].Ready) {
				t.Fatalf("fixture error: %+v", before)
			}

			cmd := rooms.Command{ID: historyID, Kind: rooms.ReturnToLobby, GameID: gameID}
			result, err := m.Execute(hostClaim, cmd)
			must(t, err)

			got := view(t, m)
			if got.Started || got.Game != nil || got.GameID != "" || got.GameRevision != 0 || !result.Changed || result.Left || result.GameID != "" || result.GameRevision != 0 {
				t.Fatalf("return kept the discarded game: room %+v, result %+v", got, result)
			}
			if got.RoomRevision != before.RoomRevision+1 || result.RoomRevision != got.RoomRevision {
				t.Fatalf("room revision = %d (result %d), want one step from %d", got.RoomRevision, result.RoomRevision, before.RoomRevision)
			}
			if got.HostID != before.HostID || got.Rules != before.Rules {
				t.Fatalf("host/rules = %q/%+v, want %q/%+v", got.HostID, got.Rules, before.HostID, before.Rules)
			}
			want := slices.Clone(before.Members)
			for i := range want {
				want[i].Ready = want[i].Kind == rooms.BotMember
			}
			if !slices.Equal(got.Members, want) || len(botIDs(got)) == 0 {
				t.Fatalf("members = %+v, want the same order, kind and connection with only bots ready: %+v", got.Members, want)
			}
			if len(result.Views) != len(got.Members) {
				t.Fatalf("result has %d views for %d members", len(result.Views), len(got.Members))
			}
			for _, projection := range result.Views {
				if projection.Started || projection.Game != nil || projection.GameID != "" {
					t.Fatalf("recipient view still shows the game: %+v", projection)
				}
			}
			for _, s := range tb.sessions {
				restored(t, m, s)
			}

			// An ordinary lobby again: bots stayed ready, so humans readying up
			// is all the next start needs, and the first outcome replays after it.
			readyHumans(t, m)
			_, err = m.Execute(hostClaim, rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
			must(t, err)
			if !view(t, m).Started || view(t, m).GameID == gameID {
				t.Fatalf("the lobby did not start a new game: %+v", view(t, m))
			}
			retained(t, m, hostClaim, cmd, result, nil)
		})
	}
}

// A botTable is the host, any guests, and bots in member order, with triplets
// allowed and every human ready. The deck is injectable so a test can count or
// fail the shuffle. Bots have no session, so the shared executeChanged helpers
// do not apply; bots move through ExecuteBot.
type botTable struct {
	m      *rooms.Manager
	host   rooms.Connection
	guests []rooms.Connection
	claims map[string]rooms.Connection
}

func newBotTable(t *testing.T, deck func() ([]cards.Card, error), humans int, bots ...rooms.Difficulty) *botTable {
	t.Helper()
	next := byte(0)
	m := rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return code, nil },
		GenerateToken: func() (string, error) {
			next++
			return tokenFixture(next), nil
		},
		NewDeck: deck,
	})
	tb := &botTable{m: m, claims: map[string]rooms.Connection{}}
	for i := range humans {
		var s rooms.Session
		if i == 0 {
			s = createdSession(t, m)
		} else {
			s = joinedSession(t, m)
		}
		claim, _ := connected(t, m, s)
		tb.claims[s.Identity.PlayerID] = claim
		if i == 0 {
			tb.host = claim
		} else {
			tb.guests = append(tb.guests, claim)
		}
	}
	for _, difficulty := range bots {
		addBotOf(t, m, tb.host, difficulty)
	}
	_, err := m.Execute(tb.host, rooms.Command{Kind: rooms.SetRules, ExpectedRoomRevision: view(t, m).RoomRevision, Rules: combinations.Rules{AllowTriplets: true}})
	must(t, err)
	readyHumans(t, m)
	return tb
}

func (tb *botTable) start(t *testing.T) string {
	t.Helper()
	_, err := tb.m.Execute(tb.host, rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, tb.m).RoomRevision})
	must(t, err)
	return view(t, tb.m).GameID
}

// finish has seats 0, 1, and 2 empty their hands in order while every other
// remaining active member passes.
func (tb *botTable) finish(t *testing.T) {
	t.Helper()
	gameID := view(t, tb.m).GameID
	act := func(member rooms.Member, cmd rooms.Command) {
		var err error
		if member.Kind == rooms.BotMember {
			_, err = tb.m.ExecuteBot(code, member.ID, cmd)
		} else {
			_, err = tb.m.Execute(tb.claims[member.ID], cmd)
		}
		must(t, err)
	}
	suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
	for seat, suit := range suits {
		for rankIndex, rank := range ranks {
			members := view(t, tb.m).Members
			act(members[seat], rooms.Command{Kind: rooms.Play, GameID: gameID, ExpectedGameRevision: view(t, tb.m).GameRevision, Cards: []cards.Card{{Rank: rank, Suit: suit}}})
			if seat == 2 && rankIndex == len(ranks)-1 {
				break
			}
			for _, member := range members[seat+1:] {
				act(member, rooms.Command{Kind: rooms.Pass, GameID: gameID, ExpectedGameRevision: view(t, tb.m).GameRevision})
			}
		}
	}
	if !view(t, tb.m).Game.Complete {
		t.Fatal("fixture did not complete the game")
	}
}

func (tb *botTable) rejects(t *testing.T, claim rooms.Connection, cmd rooms.Command, want error) {
	t.Helper()
	before := view(t, tb.m)
	if _, err := tb.m.Execute(claim, cmd); !errors.Is(err, want) {
		t.Fatalf("%+v error = %v, want %v", cmd, err, want)
	}
	if !reflect.DeepEqual(view(t, tb.m), before) {
		t.Fatalf("rejected %+v changed the room, bots or revisions", cmd)
	}
}

func rematchWith(gameID string, difficulty rooms.Difficulty) rooms.Command {
	return rooms.Command{Kind: rooms.RematchWithDifficulty, GameID: gameID, Difficulty: difficulty}
}

func botDifficulties(s rooms.Snapshot) []rooms.Difficulty {
	var out []rooms.Difficulty
	for _, member := range s.Members {
		if member.Kind == rooms.BotMember {
			out = append(out, member.Difficulty)
		}
	}
	return out
}

// DEV-130 AC2: one precedence order, each step the first check that fires
// while every later one would also fail, and no rejection changes the room.
// The guest in a two-human room is both a non-host and in a non-solo room, so
// forbidden outranks the solo rule; the host there reaches the solo rule. The
// difficulty check comes last, in a solo room.
func TestExecuteRematchWithDifficultyRejectionPrecedence(t *testing.T) {
	tb := newBotTable(t, func() ([]cards.Card, error) { return fixedDeck(), nil }, 2, rooms.Easy, rooms.Hard)
	guest := tb.guests[0]

	tb.rejects(t, guest, rematchWith("anything", rooms.Hard), rooms.ErrGameNotStarted)
	tb.rejects(t, tb.host, rematchWith("anything", rooms.Hard), rooms.ErrGameNotStarted)
	gameID := tb.start(t)
	tb.rejects(t, guest, rematchWith("wrong", rooms.Hard), rooms.ErrGameMismatch)
	tb.rejects(t, guest, rematchWith(gameID, rooms.Hard), rooms.ErrGameNotComplete)
	tb.rejects(t, tb.host, rematchWith(gameID, rooms.Hard), rooms.ErrGameNotComplete)
	tb.finish(t)
	tb.rejects(t, guest, rematchWith("wrong", rooms.Hard), rooms.ErrGameMismatch)
	tb.rejects(t, guest, rematchWith(gameID, rooms.Hard), rooms.ErrForbidden)
	tb.rejects(t, tb.host, rematchWith(gameID, rooms.Hard), rooms.ErrInvalidCommand)

	solo := newBotTable(t, func() ([]cards.Card, error) { return fixedDeck(), nil }, 1, rooms.Easy, rooms.Easy, rooms.Easy)
	soloGame := solo.start(t)
	solo.finish(t)
	for _, difficulty := range []rooms.Difficulty{rooms.NoDifficulty, rooms.Difficulty(9)} {
		solo.rejects(t, solo.host, rematchWith(soloGame, difficulty), rooms.ErrInvalidCommand)
	}
}

// DEV-130 AC3, AC4, AC6: the host of a finished solo game changes every bot in
// place and starts the next game in one transaction. Bots keep their ID, name,
// seat and readiness; the game is fresh (a new deck, ID and revision 1) with the
// same rules; the room revision advances exactly once. Mixed bots all follow
// the request, and asking for the difficulty they already have still starts the
// game. The first case continues into the bots' later rematch and lobby return.
func TestExecuteRematchWithDifficultyChangesBotsInPlaceAndStartsTheNextGame(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bots      []rooms.Difficulty
		request   rooms.Difficulty
		followUps bool
	}{
		{"easy bots to hard", []rooms.Difficulty{rooms.Easy, rooms.Easy, rooms.Easy}, rooms.Hard, true},
		{"hard bots to easy", []rooms.Difficulty{rooms.Hard, rooms.Hard, rooms.Hard}, rooms.Easy, false},
		{"mixed bots", []rooms.Difficulty{rooms.Easy, rooms.Hard, rooms.Easy}, rooms.Hard, false},
		{"same difficulty", []rooms.Difficulty{rooms.Hard, rooms.Hard, rooms.Hard}, rooms.Hard, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decks := 0
			tb := newBotTable(t, func() ([]cards.Card, error) { decks++; return fixedDeck(), nil }, 1, tc.bots...)
			m := tb.m
			gameID := tb.start(t)
			tb.finish(t)
			before := view(t, m)

			result, err := m.Execute(tb.host, rematchWith(gameID, tc.request))
			must(t, err)

			got := view(t, m)
			if !result.Changed || result.Left || result.Replay || result.GameID != got.GameID || got.GameID == gameID || result.GameRevision != 1 || got.GameRevision != 1 {
				t.Fatalf("result %+v, room game %q/%d; want a changed, new game at revision 1", result, got.GameID, got.GameRevision)
			}
			if got.RoomRevision != before.RoomRevision+1 || result.RoomRevision != got.RoomRevision {
				t.Fatalf("room revision = %d (result %d), want one step from %d", got.RoomRevision, result.RoomRevision, before.RoomRevision)
			}
			if decks != 2 || got.Game.Complete || got.Rules != before.Rules || !got.Rules.AllowTriplets || got.HostID != before.HostID {
				t.Fatalf("decks %d, game %+v, rules %+v, host %q; want a fresh game from a new deck with the same rules and host", decks, got.Game, got.Rules, got.HostID)
			}
			if len(got.Members) != len(before.Members) {
				t.Fatalf("members = %+v, want the same four", got.Members)
			}
			for seat, member := range got.Members {
				want := before.Members[seat]
				if want.Kind == rooms.BotMember {
					want.Difficulty = tc.request
				} else {
					want.Ready = false
				}
				if member != want {
					t.Fatalf("seat %d member = %+v, want %+v", seat, member, want)
				}
			}
			if len(result.Views) != len(got.Members) || result.Views[0].Game == nil || result.Views[0].Game.Seat != 0 || len(result.Views[0].Game.Hand) != 13 {
				t.Fatalf("host view = %+v, want a dealt hand at seat 0 among %d views", result.Views[0].Game, len(got.Members))
			}

			if !tc.followUps {
				return
			}
			want := []rooms.Difficulty{tc.request, tc.request, tc.request}
			tb.finish(t)
			_, err = m.Execute(tb.host, rooms.Command{Kind: rooms.RequestRematch, GameID: view(t, m).GameID})
			must(t, err)
			if !slices.Equal(botDifficulties(view(t, m)), want) || view(t, m).GameRevision != 1 {
				t.Fatalf("after a plain rematch: bots %v in %+v, want a new game with bots at %v", botDifficulties(view(t, m)), view(t, m).Game, want)
			}
			tb.finish(t)
			_, err = m.Execute(tb.host, rooms.Command{Kind: rooms.ReturnToLobby, GameID: view(t, m).GameID})
			must(t, err)
			if lobby := view(t, m); lobby.Started || !slices.Equal(botDifficulties(lobby), want) {
				t.Fatalf("after returning to the lobby: bots %v, started %v, want bots at %v", botDifficulties(lobby), lobby.Started, want)
			}
		})
	}
}

// DEV-130 AC3: the bots' change and the start are one transaction. When the
// new deck cannot be built the room is exactly as it was, bots still at their
// old difficulty, and the same request succeeds once the deck works.
func TestExecuteRematchWithDifficultyFailedStartLeavesBotsUnchanged(t *testing.T) {
	fail := false
	tb := newBotTable(t, func() ([]cards.Card, error) {
		if fail {
			return nil, errors.New("deck unavailable")
		}
		return fixedDeck(), nil
	}, 1, rooms.Easy, rooms.Easy, rooms.Easy)
	gameID := tb.start(t)
	tb.finish(t)

	fail = true
	tb.rejects(t, tb.host, rematchWith(gameID, rooms.Hard), rooms.ErrInternal)

	fail = false
	_, err := tb.m.Execute(tb.host, rematchWith(gameID, rooms.Hard))
	must(t, err)
	if got := botDifficulties(view(t, tb.m)); !slices.Equal(got, []rooms.Difficulty{rooms.Hard, rooms.Hard, rooms.Hard}) {
		t.Fatalf("bots after the retry = %v, want all hard", got)
	}
}
