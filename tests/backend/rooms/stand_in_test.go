package rooms_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/rooms"
)

// DEV-154: the trusted stand-in start, its clearing on reconnect, and the
// ExecuteBot gate. standInRoom is four connected humans in a started game with
// seat 0 holding the opening turn.
func standInRoom(t *testing.T) (*rooms.Manager, []rooms.Session, []rooms.Connection) {
	t.Helper()
	m := sessionManager()
	sessions, claims := commandMembers(t, m, 4)
	startGame(t, m, sessions, claims)
	if view(t, m).Game.Turn != 0 {
		t.Fatal("fixture error: seat 0 does not hold the opening turn")
	}
	return m, sessions, claims
}

// standInStarted is standInRoom with seat 0 disconnected and standing in.
func standInStarted(t *testing.T) (*rooms.Manager, []rooms.Session, []rooms.Connection) {
	t.Helper()
	m, sessions, claims := standInRoom(t)
	disconnect(t, m, claims[0])
	if _, err := m.StartStandIn(code, sessions[0].Identity.PlayerID); err != nil {
		t.Fatal(err)
	}
	return m, sessions, claims
}

func withMember(s rooms.Snapshot, seat int, change func(*rooms.Member)) rooms.Snapshot {
	s.Members = slices.Clone(s.Members)
	change(&s.Members[seat])
	return s
}

// DEV-154 AC1, AC7, AC8, AC9: the start marks exactly the one member, advances
// the room revision once, and leaves the game, readiness, identity, token and
// hand alone. A plain disconnect never sets the flag. The result reports the
// change to every member.
func TestStartStandInMarksOnlyTheAbsentMemberAndAdvancesTheRevisionOnce(t *testing.T) {
	m, sessions, claims := standInRoom(t)
	disconnect(t, m, claims[0])
	away := view(t, m)
	if away.Members[0].StandIn {
		t.Fatal("a disconnect set the stand-in flag")
	}
	handBefore := sessionView(t, m, sessions[0].Token)

	got, err := m.StartStandIn(code, sessions[0].Identity.PlayerID)

	must(t, err)
	want := withMember(away, 0, func(member *rooms.Member) { member.StandIn = true })
	want.RoomRevision++
	if after := view(t, m); !reflect.DeepEqual(after, want) {
		t.Fatalf("after the start: %+v, want only member 0 flagged at revision %d: %+v", after, want.RoomRevision, want)
	}
	if !got.Changed || got.Replay || got.RoomCode != code || got.RoomRevision != want.RoomRevision || got.GameID != away.GameID || got.GameRevision != away.GameRevision || len(got.Views) != 4 {
		t.Fatalf("result = %+v, want one changed revision, the same game and a view per member", got)
	}
	for seat := 1; seat < 4; seat++ {
		if v := got.Views[seat]; !v.Members[0].StandIn || v.RoomRevision != want.RoomRevision || v.Game.Seat != seat {
			t.Fatalf("seat %d view = %+v, want member 0 shown as a stand-in", seat, v)
		}
	}
	// The absent human's seat, token and hand are untouched.
	if after := sessionView(t, m, sessions[0].Token); !reflect.DeepEqual(after.Game, handBefore.Game) || after.SelfPlayerID != handBefore.SelfPlayerID {
		t.Fatal("the stand-in changed the absent human's seat or hand")
	}
}

// DEV-154 AC1, AC4: every precondition is checked on its own. The legal call is
// the disconnected human on turn with another human connected; each case breaks
// exactly one condition, and a refusal changes nothing.
func TestStartStandInRefusesUnlessEveryConditionHolds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) (m *rooms.Manager, roomCode, playerID string)
	}{
		{"unknown room", func(t *testing.T) (*rooms.Manager, string, string) {
			m, sessions, claims := standInRoom(t)
			disconnect(t, m, claims[0])
			return m, "ZZZZZZ", sessions[0].Identity.PlayerID
		}},
		{"unknown player", func(t *testing.T) (*rooms.Manager, string, string) {
			m, _, claims := standInRoom(t)
			disconnect(t, m, claims[0])
			return m, code, "no-such-player"
		}},
		{"game not started", func(t *testing.T) (*rooms.Manager, string, string) {
			m := sessionManager()
			sessions, claims := commandMembers(t, m, 4)
			disconnect(t, m, claims[0])
			return m, code, sessions[0].Identity.PlayerID
		}},
		{"the human is connected", func(t *testing.T) (*rooms.Manager, string, string) {
			m, sessions, _ := standInRoom(t)
			return m, code, sessions[0].Identity.PlayerID
		}},
		{"it is not the human's turn", func(t *testing.T) (*rooms.Manager, string, string) {
			m, sessions, claims := standInRoom(t)
			disconnect(t, m, claims[2])
			return m, code, sessions[2].Identity.PlayerID
		}},
		{"no other human is connected", func(t *testing.T) (*rooms.Manager, string, string) {
			m, sessions, claims := standInRoom(t)
			for _, claim := range claims[1:] {
				disconnect(t, m, claim)
			}
			disconnect(t, m, claims[0])
			return m, code, sessions[0].Identity.PlayerID
		}},
		{"already standing in", func(t *testing.T) (*rooms.Manager, string, string) {
			m, sessions, _ := standInStarted(t)
			return m, code, sessions[0].Identity.PlayerID
		}},
		{"a bot is on turn", func(t *testing.T) (*rooms.Manager, string, string) {
			m := botTurnRoom(t, true)
			return m, code, view(t, m).Members[1].ID
		}},
		{"the game is complete", func(t *testing.T) (*rooms.Manager, string, string) {
			m, sessions, claims := standInRoom(t)
			playToCompletion(t, m, sessions, claims, view(t, m).GameID)
			disconnect(t, m, claims[0])
			return m, code, sessions[0].Identity.PlayerID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, roomCode, playerID := tc.build(t)
			before := view(t, m)

			got, err := m.StartStandIn(roomCode, playerID)

			if err == nil || got.Changed {
				t.Fatalf("result = %+v / %v, want an unchanged refusal", got, err)
			}
			if !reflect.DeepEqual(view(t, m), before) {
				t.Fatal("a refused stand-in start changed the room")
			}
		})
	}
}

// DEV-154 AC6, AC7: an accepted connection ends the stand-in in the same single
// revision as the presence change, and nothing else about the member changes.
// The returning human, not the server, is then the only one who may move.
func TestConnectSessionEndsAStandInInOneRevision(t *testing.T) {
	m, sessions, _ := standInStarted(t)
	before := view(t, m)
	handBefore := sessionView(t, m, sessions[0].Token)

	_, got, err := m.ConnectSession(sessions[0].Token)

	must(t, err)
	want := withMember(before, 0, func(member *rooms.Member) { member.StandIn, member.Connected = false, true })
	want.RoomRevision++
	if after := view(t, m); !reflect.DeepEqual(after, want) {
		t.Fatalf("after reconnecting: %+v, want %+v", after, want)
	}
	if m0 := got.Members[0]; m0.StandIn || !m0.Connected || got.RoomRevision != want.RoomRevision || !reflect.DeepEqual(got.Game, handBefore.Game) || got.SelfPlayerID != sessions[0].Identity.PlayerID {
		t.Fatalf("connect view = %+v, want the same seat and hand with the stand-in cleared at revision %d", got, want.RoomRevision)
	}
	if _, err := m.ExecuteBot(code, sessions[0].Identity.PlayerID, openingPlay(view(t, m))); !errors.Is(err, rooms.ErrInvalidCommand) {
		t.Fatalf("ExecuteBot for the returned human error = %v, want ErrInvalidCommand", err)
	}
}

// DEV-154 AC1, AC2 and the security boundary: ExecuteBot drives a human seat
// only while its stand-in flag is set. A connected human, a disconnected human
// without the flag, and a different human while another stands in all stay
// untouchable; the active stand-in's move commits like any server-applied move.
func TestExecuteBotMovesAHumanOnlyWhileTheyAreAStandIn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) (*rooms.Manager, string) // the target's player ID
	}{
		{"connected human", func(t *testing.T) (*rooms.Manager, string) {
			m, sessions, _ := standInRoom(t)
			return m, sessions[0].Identity.PlayerID
		}},
		{"disconnected human without a stand-in", func(t *testing.T) (*rooms.Manager, string) {
			m, sessions, claims := standInRoom(t)
			disconnect(t, m, claims[0])
			return m, sessions[0].Identity.PlayerID
		}},
		{"a different human while another stands in", func(t *testing.T) (*rooms.Manager, string) {
			m, sessions, _ := standInStarted(t)
			return m, sessions[1].Identity.PlayerID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, target := tc.build(t)
			before := view(t, m)

			got, err := m.ExecuteBot(code, target, openingPlay(before))

			if err == nil || got.Changed {
				t.Fatalf("result = %+v / %v, want an unchanged refusal", got, err)
			}
			if !reflect.DeepEqual(view(t, m), before) {
				t.Fatal("a refused ExecuteBot changed the room")
			}
		})
	}

	m, sessions, _ := standInStarted(t)
	before := view(t, m)
	got, err := m.ExecuteBot(code, sessions[0].Identity.PlayerID, openingPlay(before))
	must(t, err)
	after := view(t, m)
	if !got.Changed || got.CommandID != "" || got.RoomRevision != before.RoomRevision+1 || got.GameRevision != before.GameRevision+1 || len(got.Views) != 4 ||
		after.Game.Turn != 1 || !after.Members[0].StandIn || after.Members[0].Connected {
		t.Fatalf("stand-in move result = %+v, after = %+v; want one move, the turn passed on and the human still standing in", got, after)
	}
}

// standInWinsTheGame plays a whole game in which seat 0 is a stand-in that leads
// one diamond at a time while the others pass, as playToCompletion does.
func standInWinsTheGame(t *testing.T) (*rooms.Manager, []rooms.Session, []rooms.Connection, string) {
	t.Helper()
	m, sessions, claims := standInStarted(t)
	stand := sessions[0].Identity.PlayerID
	gameID := view(t, m).GameID
	command := func(kind rooms.CommandKind, selected ...cards.Card) rooms.Command {
		return rooms.Command{Kind: kind, GameID: gameID, ExpectedGameRevision: view(t, m).GameRevision, Cards: selected}
	}
	suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
	for seat, suit := range suits {
		for rankIndex, rank := range ranks {
			play := command(rooms.Play, cards.Card{Rank: rank, Suit: suit})
			var err error
			if seat == 0 {
				_, err = m.ExecuteBot(code, stand, play)
			} else {
				_, err = m.Execute(claims[seat], play)
			}
			if err != nil {
				t.Fatal(err)
			}
			if seat == 2 && rankIndex == len(ranks)-1 {
				break
			}
			for other := seat + 1; other < 4; other++ {
				if _, err := m.Execute(claims[other], command(rooms.Pass)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if !view(t, m).Game.Complete {
		t.Fatal("fixture did not complete the game")
	}
	return m, sessions, claims, gameID
}

// DEV-154 AC11: a stand-in that plays the game to its end never readies the
// human, so the rematch waits for the human's own request.
func TestStandInWinningDoesNotReadyTheHumanForARematch(t *testing.T) {
	m, _, claims, gameID := standInWinsTheGame(t)

	for _, claim := range claims[1:] {
		if _, err := m.Execute(claim, rooms.Command{Kind: rooms.RequestRematch, GameID: gameID}); err != nil {
			t.Fatal(err)
		}
	}

	after := view(t, m)
	if !after.Game.Complete || after.GameID != gameID || after.Members[0].Ready {
		t.Fatalf("after three rematch requests: complete %v, game %q, member 0 ready %v; want the finished game waiting on the human's own request", after.Game.Complete, after.GameID, after.Members[0].Ready)
	}
}

// DEV-154 (review L1): the stand-in flag never outlives its game. A human who
// leaves a finished game while a stand-in is still marked discards the game and
// returns the room to the lobby, where nobody is a stand-in.
func TestStandInFlagDoesNotSurviveIntoTheLobby(t *testing.T) {
	m, sessions, _, _ := standInWinsTheGame(t)

	must(t, m.Leave(code, sessions[2].Identity.PlayerID))

	after := view(t, m)
	if after.Started || after.Game != nil {
		t.Fatalf("room = %+v, want the lobby", after)
	}
	for _, member := range after.Members {
		if member.StandIn {
			t.Fatalf("member %+v is still a stand-in in the lobby", member)
		}
	}
}

// DEV-154 DEV-129 interplay: a human who leaves while standing in is replaced
// by an ordinary bot, not by another stand-in.
func TestLeavingWhileStandingInTakesOverWithAnOrdinaryBot(t *testing.T) {
	m, sessions, claims := takeoverRoom(t)
	disconnect(t, m, claims[0])
	_, err := m.StartStandIn(code, sessions[0].Identity.PlayerID)
	must(t, err)

	must(t, m.Leave(code, sessions[0].Identity.PlayerID))

	if bot := view(t, m).Members[0]; bot.Kind != rooms.BotMember || bot.StandIn || bot.ID == sessions[0].Identity.PlayerID {
		t.Fatalf("seat 0 = %+v, want a new bot that is not a stand-in", bot)
	}
}
