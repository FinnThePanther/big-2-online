package rooms_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/rooms"
)

// Bots exist only through the host's Execute commands, so every helper here
// goes through the wire-equivalent seam. The shared executeChanged helpers are
// not used because they expect a session for every member, and bots have none.

func addBot(t *testing.T, m *rooms.Manager, host rooms.Connection) rooms.CommandResult {
	t.Helper()
	got, err := m.Execute(host, rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: view(t, m).RoomRevision, Difficulty: rooms.Easy})
	must(t, err)
	return got
}

func removeBot(t *testing.T, m *rooms.Manager, host rooms.Connection, id string) rooms.CommandResult {
	t.Helper()
	got, err := m.Execute(host, rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: view(t, m).RoomRevision, TargetID: id})
	must(t, err)
	return got
}

func memberNames(snapshot rooms.Snapshot) []string {
	names := make([]string, len(snapshot.Members))
	for i, member := range snapshot.Members {
		names[i] = member.DisplayName
	}
	return names
}

func botIDs(snapshot rooms.Snapshot) []string {
	var ids []string
	for _, member := range snapshot.Members {
		if member.Kind == rooms.BotMember {
			ids = append(ids, member.ID)
		}
	}
	return ids
}

func readyHumans(t *testing.T, m *rooms.Manager) {
	t.Helper()
	for _, member := range view(t, m).Members {
		if member.Kind == rooms.HumanMember {
			must(t, m.SetReady(code, member.ID, true))
		}
	}
}

func wantRoomGone(t *testing.T, m *rooms.Manager, token string) {
	t.Helper()
	if _, err := m.Lookup(code); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("lookup after last human left error = %v, want ErrRoomNotFound", err)
	}
	if _, err := m.JoinSession(code, "Late"); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("join after last human left error = %v, want ErrRoomNotFound", err)
	}
	invalidSession(t, m, token)
	if _, _, err := m.ConnectSession(token); !errors.Is(err, rooms.ErrInvalidSession) {
		t.Fatalf("connect after last human left error = %v, want ErrInvalidSession", err)
	}
}

// AC1, AC2, AC4, AC14: member fields, placement, revision, preserved readiness,
// and identity. The guest is named like a pool entry to show a human's name
// never influences bot naming, and joins after the first bot to show a later
// human session cannot receive a bot's ID.
func TestAddBotAppendsAReadyBotWithAPoolNameAndAnUnsharedID(t *testing.T) {
	m := sessionManager()
	host := createdSession(t, m)
	hostClaim, _ := connected(t, m, host)
	guest, err := m.JoinSession(code, "Bot Ace")
	must(t, err)
	must(t, m.SetReady(code, guest.Identity.PlayerID, true))
	before := view(t, m)

	result := addBot(t, m, hostClaim)

	got := view(t, m)
	bot := got.Members[2]
	if !result.Changed || result.RoomRevision != before.RoomRevision+1 || got.RoomRevision != before.RoomRevision+1 || len(result.Views) != 3 {
		t.Fatalf("add_bot result = %+v, want one changed revision with a view per member", result)
	}
	if want := (rooms.Member{ID: bot.ID, DisplayName: "Bot Ace", Ready: true, Connected: false, Kind: rooms.BotMember, Difficulty: rooms.Easy}); bot != want || bot.ID == "" {
		t.Fatalf("bot = %+v, want %+v", bot, want)
	}
	if !slices.Equal(got.Members[:2], before.Members) || !got.Members[1].Ready || got.Members[0].Ready {
		t.Fatalf("existing members changed: %+v, want %+v", got.Members[:2], before.Members)
	}
	late, err := m.JoinSession(code, "Late")
	must(t, err)
	if late.Identity.PlayerID == bot.ID || bot.ID == host.Identity.PlayerID || bot.ID == guest.Identity.PlayerID {
		t.Fatalf("bot ID %q is shared with a human (%q, %q, %q)", bot.ID, host.Identity.PlayerID, guest.Identity.PlayerID, late.Identity.PlayerID)
	}
}

// AC2: the first free pool name in order, never a duplicate, reusing a removed
// bot's name. Removing the middle bot separates "first free" from a count-based
// choice, which would hand out the still-used "Bot Queen".
func TestBotNamesAreTheFirstFreePoolNameInOrder(t *testing.T) {
	m := sessionManager()
	_, claims := commandMembers(t, m, 1)
	for range 3 {
		addBot(t, m, claims[0])
	}
	snapshot := view(t, m)
	if want := []string{"Player", "Bot Ace", "Bot King", "Bot Queen"}; !slices.Equal(memberNames(snapshot), want) {
		t.Fatalf("names = %v, want %v", memberNames(snapshot), want)
	}
	removeBot(t, m, claims[0], botIDs(snapshot)[1])
	addBot(t, m, claims[0])
	if want := []string{"Player", "Bot Ace", "Bot Queen", "Bot King"}; !slices.Equal(memberNames(view(t, m)), want) {
		t.Fatalf("names after remove and add = %v, want %v", memberNames(view(t, m)), want)
	}
}

// AC5: later members move down, only humans lose readiness, and the removed
// bot's seat does not leave a gap.
func TestRemoveBotKeepsOrderClearsHumanReadinessAndKeepsBotsReady(t *testing.T) {
	m := sessionManager()
	host := createdSession(t, m)
	hostClaim, _ := connected(t, m, host)
	addBot(t, m, hostClaim)
	guest := joinedSession(t, m)
	addBot(t, m, hostClaim)
	readyHumans(t, m)
	before := view(t, m)
	ids := botIDs(before)

	result := removeBot(t, m, hostClaim, ids[0])

	got := view(t, m)
	want := []rooms.Member{
		{ID: host.Identity.PlayerID, DisplayName: "Player", Connected: true},
		{ID: guest.Identity.PlayerID, DisplayName: "Player"},
		before.Members[3],
	}
	if !result.Changed || result.RoomRevision != before.RoomRevision+1 || got.RoomRevision != before.RoomRevision+1 || !slices.Equal(got.Members, want) || !got.Members[2].Ready {
		t.Fatalf("members after remove = %+v (revision %d), want %+v", got.Members, got.RoomRevision, want)
	}
}

// AC6-AC9: one precedence order for both commands. Each case is the first
// check that fires while every later check would also fail, and none of them
// may change the room.
func TestBotCommandRejectionPrecedence(t *testing.T) {
	type env struct {
		m      *rooms.Manager
		host   rooms.Session
		guest  rooms.Session
		claims []rooms.Connection
		bot    string
	}
	build := func(t *testing.T, bots int, start bool) env {
		m := sessionManager()
		sessions, claims := commandMembers(t, m, 2)
		for range bots {
			addBot(t, m, claims[0])
		}
		if start {
			readyHumans(t, m)
			_, err := m.Execute(claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
			must(t, err)
		}
		return env{m, sessions[0], sessions[1], claims, botIDs(view(t, m))[0]}
	}
	current := func(t *testing.T, e env) int64 { return view(t, e.m).RoomRevision }
	const stale = int64(-1)
	for _, tc := range []struct {
		name  string
		bots  int
		start bool
		actor int
		cmd   func(t *testing.T, e env) rooms.Command
		want  error
	}{
		{"add after start, guest and stale", 2, true, 1, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: stale, Difficulty: rooms.Easy}
		}, rooms.ErrRoomStarted},
		{"remove after start, guest and stale", 2, true, 1, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: stale, TargetID: e.bot}
		}, rooms.ErrRoomStarted},
		{"add by guest, stale", 1, false, 1, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: stale, Difficulty: rooms.Easy}
		}, rooms.ErrForbidden},
		{"remove by guest, stale", 1, false, 1, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: stale, TargetID: e.bot}
		}, rooms.ErrForbidden},
		{"add stale in a full room", 2, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: stale, Difficulty: rooms.Easy}
		}, rooms.ErrStaleRoomRevision},
		{"remove stale with an unknown target", 1, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: stale, TargetID: "no-such-player"}
		}, rooms.ErrStaleRoomRevision},
		{"add to a full room", 2, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: current(t, e), Difficulty: rooms.Easy}
		}, rooms.ErrRoomFull},
		{"add without a supported difficulty", 1, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: current(t, e)}
		}, rooms.ErrInvalidCommand},
		{"remove an unknown player", 1, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: current(t, e), TargetID: "no-such-player"}
		}, rooms.ErrInvalidCommand},
		{"remove a human", 1, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: current(t, e), TargetID: e.guest.Identity.PlayerID}
		}, rooms.ErrInvalidCommand},
		{"remove the host", 1, false, 0, func(t *testing.T, e env) rooms.Command {
			return rooms.Command{Kind: rooms.RemoveBot, ExpectedRoomRevision: current(t, e), TargetID: e.host.Identity.PlayerID}
		}, rooms.ErrInvalidCommand},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := build(t, tc.bots, tc.start)
			before := view(t, e.m)
			got, err := e.m.Execute(e.claims[tc.actor], tc.cmd(t, e))
			if !errors.Is(err, tc.want) || got.Changed || got.RoomCode != code || got.RoomRevision != before.RoomRevision {
				t.Fatalf("result = %+v / %v, want unchanged %v", got, err, tc.want)
			}
			if !reflect.DeepEqual(view(t, e.m), before) {
				t.Fatal("rejected command changed the room")
			}
		})
	}
}

// AC10: the retention range covers the new kinds, so a retry replays instead of
// adding or removing a second bot, and reusing the ID for different content is a
// conflict.
func TestBotCommandsRetainTheirOutcome(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  bool
		command  func(t *testing.T, m *rooms.Manager) rooms.Command
		conflict func(c rooms.Command) rooms.Command
	}{
		{"add_bot", false, func(t *testing.T, m *rooms.Manager) rooms.Command {
			return rooms.Command{ID: historyID, Kind: rooms.AddBot, ExpectedRoomRevision: view(t, m).RoomRevision, Difficulty: rooms.Easy}
		}, func(c rooms.Command) rooms.Command { c.Difficulty = rooms.NoDifficulty; return c }},
		{"remove_bot", true, func(t *testing.T, m *rooms.Manager) rooms.Command {
			return rooms.Command{ID: historyID, Kind: rooms.RemoveBot, ExpectedRoomRevision: view(t, m).RoomRevision, TargetID: botIDs(view(t, m))[0]}
		}, func(c rooms.Command) rooms.Command { c.TargetID = "someone-else"; return c }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sessionManager()
			_, claims := commandMembers(t, m, 1)
			if tc.prepare {
				addBot(t, m, claims[0])
			}
			cmd := tc.command(t, m)
			original, err := m.Execute(claims[0], cmd)
			must(t, err)
			if !original.Changed {
				t.Fatal("first execution did not change the room")
			}
			retained(t, m, claims[0], cmd, original, nil)

			before := view(t, m)
			if _, err := m.Execute(claims[0], tc.conflict(cmd)); !errors.Is(err, rooms.ErrCommandIDConflict) || !reflect.DeepEqual(view(t, m), before) {
				t.Fatalf("changed content under a retained ID error = %v, want ErrCommandIDConflict without a change", err)
			}
		})
	}
}

// AC11: a bot first in seat order never inherits the room.
func TestHostLeavingWithABotAtSeatOnePassesTheRoomToTheNextHuman(t *testing.T) {
	m := sessionManager()
	host := createdSession(t, m)
	hostClaim, _ := connected(t, m, host)
	addBot(t, m, hostClaim)
	guest := joinedSession(t, m)

	result, err := m.Execute(hostClaim, rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision})
	must(t, err)

	got := view(t, m)
	if !result.Left || got.HostID != guest.Identity.PlayerID || len(got.Members) != 2 || got.Members[0].Kind != rooms.BotMember || got.Members[1].ID != guest.Identity.PlayerID {
		t.Fatalf("after host left: host %q, members %+v; want the guest as host behind the bot", got.HostID, got.Members)
	}
}

// AC12: the last human leaving ends a room that only has bots left, through
// every departure path and in both phases. The human-only empty lobby is
// covered elsewhere and deliberately not repeated here.
func TestLastHumanLeavingDeletesARoomThatStillHasBots(t *testing.T) {
	leaves := []struct {
		name  string
		leave func(t *testing.T, m *rooms.Manager, s rooms.Session, claim rooms.Connection) rooms.CommandResult
	}{
		{"leave_room command", func(t *testing.T, m *rooms.Manager, s rooms.Session, claim rooms.Connection) rooms.CommandResult {
			result, err := m.Execute(claim, rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision})
			must(t, err)
			return result
		}},
		{"Manager.Leave", func(t *testing.T, m *rooms.Manager, s rooms.Session, _ rooms.Connection) rooms.CommandResult {
			must(t, m.Leave(code, s.Identity.PlayerID))
			return rooms.CommandResult{}
		}},
		{"LeaveSession", func(t *testing.T, m *rooms.Manager, s rooms.Session, _ rooms.Connection) rooms.CommandResult {
			must(t, m.LeaveSession(s.Token))
			return rooms.CommandResult{}
		}},
	}
	for _, phase := range []struct {
		name  string
		bots  int
		start bool
	}{{"lobby", 1, false}, {"active game", 3, true}} {
		for _, leave := range leaves {
			t.Run(phase.name+"/"+leave.name, func(t *testing.T) {
				m := sessionManager()
				sessions, claims := commandMembers(t, m, 1)
				for range phase.bots {
					addBot(t, m, claims[0])
				}
				if phase.start {
					readyHumans(t, m)
					_, err := m.Execute(claims[0], rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
					must(t, err)
					if !view(t, m).Started {
						t.Fatal("fixture did not start the game")
					}
				}
				revision := view(t, m).RoomRevision

				result := leave.leave(t, m, sessions[0], claims[0])

				wantRoomGone(t, m, sessions[0].Token)
				if leave.name == "leave_room command" && (!result.Changed || !result.Left || result.RoomCode != code || result.RoomRevision != revision+1) {
					t.Fatalf("leave result = %+v, want changed and left at revision %d", result, revision+1)
				}
			})
		}
	}
}

// AC15, AC16: bots are ready in every state and never gate or block a start.
// The sequence runs the three operations that clear human readiness (a rules
// change, a human leaving, and the start itself); a cleared bot could never be
// readied again, so the start would be rejected.
func TestBotsStayReadyThroughResetsAndTakeSeatsInMemberOrder(t *testing.T) {
	m := sessionManager()
	host := createdSession(t, m)
	hostClaim, _ := connected(t, m, host)
	guest := joinedSession(t, m)
	addBot(t, m, hostClaim)
	addBot(t, m, hostClaim)
	wantBotsReady := func(step string) {
		t.Helper()
		for _, member := range view(t, m).Members {
			if member.Kind == rooms.BotMember && !member.Ready {
				t.Fatalf("%s left bot %q unready", step, member.DisplayName)
			}
		}
	}

	_, err := m.Execute(hostClaim, rooms.Command{Kind: rooms.SetRules, ExpectedRoomRevision: view(t, m).RoomRevision, Rules: combinations.Rules{AllowTriplets: true}})
	must(t, err)
	wantBotsReady("a rules change")
	must(t, m.Leave(code, guest.Identity.PlayerID))
	wantBotsReady("a human leaving")
	late := joinedSession(t, m)
	readyHumans(t, m)

	started, err := m.Execute(hostClaim, rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
	must(t, err)

	wantBotsReady("the start")
	got := view(t, m)
	if !got.Started || len(started.Views) != 4 || got.Members[0].Ready || got.Members[3].Ready {
		t.Fatalf("start = started %v, %d views, members %+v; want a started game with humans unready", got.Started, len(started.Views), got.Members)
	}
	if got.Members[0].ID != host.Identity.PlayerID || got.Members[3].ID != late.Identity.PlayerID {
		t.Fatalf("members = %+v, want the host first and the late joiner last", got.Members)
	}
	for seat, projection := range started.Views {
		if projection.SelfPlayerID != got.Members[seat].ID || projection.Game == nil || projection.Game.Seat != seat || len(projection.Game.Hand) != 13 {
			t.Fatalf("seat %d view = %+v, want member order with a 13-card hand", seat, projection)
		}
	}
}

// botTurnRoom is one human followed by three bots, started or still in the
// lobby. The fixed deck is rotated by one card, so the 3 of diamonds is dealt to
// seat 1 (the first bot), who holds the opening turn.
func botTurnRoom(t *testing.T, start bool) *rooms.Manager {
	t.Helper()
	deck := fixedDeck()
	deck = slices.Concat(deck[len(deck)-1:], deck[:len(deck)-1])
	m := manager(func() ([]cards.Card, error) { return slices.Clone(deck), nil })
	host := createdSession(t, m)
	hostClaim, _ := connected(t, m, host)
	for range 3 {
		addBot(t, m, hostClaim)
	}
	if start {
		readyHumans(t, m)
		_, err := m.Execute(hostClaim, rooms.Command{Kind: rooms.StartGame, ExpectedRoomRevision: view(t, m).RoomRevision})
		must(t, err)
		if got := view(t, m).Game.Turn; got != 1 {
			t.Fatalf("fixture error: seat %d has the opening turn, want the first bot at seat 1", got)
		}
	}
	return m
}

var botOpening = []cards.Card{{Rank: cards.Three, Suit: cards.Diamonds}}

// DEV-122 AC10: ExecuteBot is the server's trusted entry point, so every way a
// caller could aim it at the wrong target, phase, or game must be rejected
// without touching the room. Each case isolates one check; the legal move is the
// opening single, so only the named check can reject it.
func TestExecuteBotRejectsWithoutChangingState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		started bool
		build   func(s rooms.Snapshot) (roomCode, actor string, command rooms.Command)
		want    error
		context bool // rejections from the play/pass preconditions report the current context
	}{
		{"unknown room", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return "ZZZZZZ", s.Members[1].ID, openingPlay(s)
		}, rooms.ErrRoomNotFound, false},
		{"human target", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return code, s.Members[0].ID, openingPlay(s)
		}, rooms.ErrInvalidCommand, false},
		{"unknown target", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return code, "no-such-player", openingPlay(s)
		}, rooms.ErrInvalidCommand, false},
		{"lobby command kind", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return code, s.Members[1].ID, rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: s.RoomRevision}
		}, rooms.ErrInvalidCommand, false},
		{"unknown command kind", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return code, s.Members[1].ID, rooms.Command{}
		}, rooms.ErrInvalidCommand, false},
		{"game not started", false, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return code, s.Members[1].ID, openingPlay(s)
		}, rooms.ErrGameNotStarted, true},
		{"game mismatch", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			c := openingPlay(s)
			c.GameID = "game-other"
			return code, s.Members[1].ID, c
		}, rooms.ErrGameMismatch, true},
		{"stale game revision", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			c := openingPlay(s)
			c.ExpectedGameRevision--
			return code, s.Members[1].ID, c
		}, rooms.ErrStaleGameRevision, true},
		{"not the bot's turn", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			return code, s.Members[2].ID, openingPlay(s)
		}, rooms.ErrNotYourTurn, true},
		{"illegal pass reaches the engine", true, func(s rooms.Snapshot) (string, string, rooms.Command) {
			c := openingPlay(s)
			c.Kind, c.Cards = rooms.Pass, nil
			return code, s.Members[1].ID, c
		}, rooms.ErrInvalidPass, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := botTurnRoom(t, tc.started)
			before := view(t, m)
			roomCode, actor, command := tc.build(before)

			got, err := m.ExecuteBot(roomCode, actor, command)

			if !errors.Is(err, tc.want) || got.Changed || got.Replay || got.Left {
				t.Fatalf("result = %+v / %v, want unchanged %v", got, err, tc.want)
			}
			if tc.context && (got.RoomCode != code || got.RoomRevision != before.RoomRevision || got.GameID != before.GameID || got.GameRevision != before.GameRevision || len(got.Views) != len(before.Members)) {
				t.Fatalf("rejection context = %+v, want the current room and game context", got)
			}
			if !reflect.DeepEqual(view(t, m), before) {
				t.Fatal("rejected bot command changed the room")
			}
		})
	}
}

func openingPlay(s rooms.Snapshot) rooms.Command {
	return rooms.Command{Kind: rooms.Play, GameID: s.GameID, ExpectedGameRevision: s.GameRevision, Cards: botOpening}
}

// DEV-122 AC10: an accepted bot move is the same one-step transition a human's
// play makes, reported to every member including the bots, and its command ID
// is ignored: repeating the identical command is a stale rejection, never a
// retained replay.
func TestExecuteBotCommitsTheMoveForEveryMember(t *testing.T) {
	m := botTurnRoom(t, true)
	before := view(t, m)
	command := openingPlay(before)
	command.ID = "ignored-command-id"

	got, err := m.ExecuteBot(normalizedCode, before.Members[1].ID, command)

	must(t, err)
	after := view(t, m)
	if !got.Changed || got.Replay || got.Left || got.CommandID != "" || got.RoomCode != code ||
		got.RoomRevision != before.RoomRevision+1 || got.GameRevision != before.GameRevision+1 ||
		after.RoomRevision != got.RoomRevision || after.GameRevision != got.GameRevision || after.Game.Turn != 2 {
		t.Fatalf("result = %+v, after = %+v; want one changed revision and the turn passed to seat 2", got, after)
	}
	if len(got.Views) != len(after.Members) {
		t.Fatalf("%d views for %d members", len(got.Views), len(after.Members))
	}
	for seat, projection := range got.Views {
		wantHand := 13
		if seat == 1 {
			wantHand = 12
		}
		g := projection.Game
		if projection.SelfPlayerID != after.Members[seat].ID || g == nil || g.Seat != seat || len(g.Hand) != wantHand || slices.Contains(g.Hand, botOpening[0]) ||
			g.Turn != 2 || g.LastPlayer != 1 || g.Opening || !slices.Equal(g.CurrentPlay.Cards, botOpening) {
			t.Fatalf("seat %d view = %+v, want the bot's opening play applied", seat, projection)
		}
	}

	again, err := m.ExecuteBot(code, before.Members[1].ID, command)
	if !errors.Is(err, rooms.ErrStaleGameRevision) || again.Replay || again.Changed || !reflect.DeepEqual(view(t, m), after) {
		t.Fatalf("repeat = %+v / %v, want an unchanged stale-revision rejection", again, err)
	}
}
