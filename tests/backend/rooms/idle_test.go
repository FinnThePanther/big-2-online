package rooms_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/rooms"
)

// Production timeouts. The tests use the real defaults through an injected
// clock, so a wrong constant fails here.
const (
	lobbyTimeout    = 30 * time.Minute
	playingTimeout  = 2 * time.Hour
	finishedTimeout = 15 * time.Minute
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func idleManager() (*rooms.Manager, *fakeClock) {
	clock := &fakeClock{now: time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)}
	next := byte(0)
	return rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return code, nil },
		GenerateToken: func() (string, error) {
			next++
			return tokenFixture(next), nil
		},
		NewDeck: func() ([]cards.Card, error) { return fixedDeck(), nil },
		Now:     clock.Now,
	}), clock
}

func disconnect(t *testing.T, m *rooms.Manager, claim rooms.Connection) {
	t.Helper()
	changed, err := m.DisconnectSession(claim)
	must(t, err)
	if !changed {
		t.Fatal("disconnect did not change presence")
	}
}

func disconnectAll(t *testing.T, m *rooms.Manager, claims []rooms.Connection) {
	t.Helper()
	for _, claim := range claims {
		disconnect(t, m, claim)
	}
}

func wantKept(t *testing.T, m *rooms.Manager) {
	t.Helper()
	if got := m.ExpireIdle(); len(got) != 0 {
		t.Fatalf("ExpireIdle removed %+v, want nothing", got)
	}
	view(t, m)
}

func wantExpired(t *testing.T, m *rooms.Manager, state string, members int, idle time.Duration) {
	t.Helper()
	want := []rooms.Expired{{Code: code, State: state, Members: members, Idle: idle}}
	if got := m.ExpireIdle(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ExpireIdle = %+v, want %+v", got, want)
	}
	if _, err := m.Lookup(code); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("expired room lookup error = %v, want ErrRoomNotFound", err)
	}
}

// Each case ends with the room idle at the clock's current time. Setups spend
// connected time first, so the reported Idle proves the clock starts at the
// moment the room became idle, not at creation.
func TestExpireIdleRemovesAtExactStateTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   string
		members int
		timeout time.Duration
		setup   func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session
	}{
		{"lobby emptied by the last connected member leaving", "lobby", 0, lobbyTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			sessions, claims := commandMembers(t, m, 1)
			clock.advance(10 * time.Minute)
			executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 0)
			return sessions
		}},
		{"lobby returned from a finished game by the last connected member leaving", "lobby", 3, lobbyTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			sessions, claims := commandMembers(t, m, 4)
			started := startGame(t, m, sessions, claims)
			playToCompletion(t, m, sessions, claims, started.GameID)
			clock.advance(time.Hour)
			disconnectAll(t, m, claims[1:])
			clock.advance(10 * time.Minute)
			executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, -view(t, m).GameRevision)
			return sessions
		}},
		// Disconnected humans still count as remaining, so the leave is a takeover and
		// the bot cannot keep the room alive.
		{"playing after the last connected member leaves and a bot takes the seat", "playing", 4, playingTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			sessions, claims := commandMembers(t, m, 4)
			startGame(t, m, sessions, claims)
			clock.advance(time.Hour)
			disconnectAll(t, m, claims[1:])
			clock.advance(10 * time.Minute)
			_, err := m.Execute(claims[0], rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision})
			must(t, err)
			return sessions
		}},
		{"lobby whose members never connected", "lobby", 2, lobbyTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			first := createdSession(t, m)
			clock.advance(5 * time.Minute)
			return []rooms.Session{first, joinedSession(t, m)}
		}},
		// Bots are never connected, so they cannot keep a room of absent humans alive;
		// the reported member count still includes them.
		{"lobby of disconnected humans and a bot", "lobby", 3, lobbyTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			sessions, claims := commandMembers(t, m, 2)
			addBot(t, m, claims[0])
			clock.advance(10 * time.Minute)
			disconnectAll(t, m, claims)
			return sessions
		}},
		{"playing with every member disconnected", "playing", 4, playingTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			sessions, claims := commandMembers(t, m, 4)
			startGame(t, m, sessions, claims)
			clock.advance(time.Hour)
			// Idleness begins with the last disconnect, not the first.
			disconnectAll(t, m, claims[1:])
			clock.advance(time.Hour)
			disconnect(t, m, claims[0])
			return sessions
		}},
		{"finished with every member disconnected", "finished", 4, finishedTimeout, func(t *testing.T, m *rooms.Manager, clock *fakeClock) []rooms.Session {
			sessions, claims := commandMembers(t, m, 4)
			started := startGame(t, m, sessions, claims)
			playToCompletion(t, m, sessions, claims, started.GameID)
			clock.advance(20 * time.Minute)
			disconnectAll(t, m, claims)
			return sessions
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, clock := idleManager()
			sessions := tc.setup(t, m, clock)
			before := view(t, m)

			clock.advance(tc.timeout - time.Second)
			wantKept(t, m)
			if after := view(t, m); !reflect.DeepEqual(after, before) {
				t.Fatalf("early sweep changed the room: before %+v, after %+v", before, after)
			}

			clock.advance(time.Second)
			wantExpired(t, m, tc.state, tc.members, tc.timeout)
			if again := m.ExpireIdle(); len(again) != 0 {
				t.Fatalf("removed room reported twice: %+v", again)
			}

			// Removal uses Expire semantics: every credential is dead and the code is gone.
			for _, s := range sessions {
				invalidSession(t, m, s.Token)
				if _, _, err := m.ConnectSession(s.Token); !errors.Is(err, rooms.ErrInvalidSession) {
					t.Fatalf("connect after expiry error = %v, want ErrInvalidSession", err)
				}
			}
			if _, err := m.JoinSession(normalizedCode, "Late"); !errors.Is(err, rooms.ErrRoomNotFound) {
				t.Fatalf("join after expiry error = %v, want ErrRoomNotFound", err)
			}
		})
	}
}

// A connected member keeps the room regardless of other members' presence or
// elapsed time, and the idle clock restarts from each reconnect-then-disconnect.
func TestConnectedMemberKeepsRoomAndDisconnectRestartsClock(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   string
		members int
		timeout time.Duration
		setup   func(t *testing.T, m *rooms.Manager) ([]rooms.Session, []rooms.Connection)
	}{
		{"lobby", "lobby", 2, lobbyTimeout, func(t *testing.T, m *rooms.Manager) ([]rooms.Session, []rooms.Connection) {
			return commandMembers(t, m, 2)
		}},
		{"playing", "playing", 4, playingTimeout, func(t *testing.T, m *rooms.Manager) ([]rooms.Session, []rooms.Connection) {
			sessions, claims := commandMembers(t, m, 4)
			startGame(t, m, sessions, claims)
			return sessions, claims
		}},
		{"finished", "finished", 4, finishedTimeout, func(t *testing.T, m *rooms.Manager) ([]rooms.Session, []rooms.Connection) {
			sessions, claims := commandMembers(t, m, 4)
			started := startGame(t, m, sessions, claims)
			playToCompletion(t, m, sessions, claims, started.GameID)
			return sessions, claims
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, clock := idleManager()
			sessions, claims := tc.setup(t, m)

			// Everyone leaves the socket; the room is nearly out of time.
			disconnectAll(t, m, claims)
			clock.advance(tc.timeout - time.Second)
			wantKept(t, m)

			// One reconnect keeps the room alive far past every timeout.
			reconnected, _ := connected(t, m, sessions[0])
			clock.advance(24 * time.Hour)
			wantKept(t, m)

			// The next disconnect starts a fresh window.
			disconnect(t, m, reconnected)
			clock.advance(tc.timeout - time.Second)
			wantKept(t, m)
			clock.advance(time.Second)
			wantExpired(t, m, tc.state, tc.members, tc.timeout)
		})
	}
}

// The last connected member leaving does not remove the lobby, an HTTP join
// restarts the clock, and the lobby then expires 30 minutes after that join.
func TestLobbyStaysJoinableAfterLastLeaveAndJoinRestartsClock(t *testing.T) {
	m, clock := idleManager()
	sessions, claims := commandMembers(t, m, 1)
	clock.advance(10 * time.Minute)
	executeChanged(t, m, claims[0], rooms.Command{Kind: rooms.LeaveRoom, ExpectedRoomRevision: view(t, m).RoomRevision}, sessions, true, 0)
	wantKept(t, m)

	clock.advance(lobbyTimeout - time.Second)
	joinedSession(t, m) // never connects
	clock.advance(lobbyTimeout - time.Second)
	wantKept(t, m)
	clock.advance(time.Second)
	wantExpired(t, m, "lobby", 1, lobbyTimeout)
}
