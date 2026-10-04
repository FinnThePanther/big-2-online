package rooms_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/rooms"
)

func TestDisplayNamesNormalizeAndRejectBeforeAdmission(t *testing.T) {
	for _, path := range []string{"create", "join", "create session", "join session"} {
		for _, tc := range []struct {
			name, input, want string
		}{
			{"trim Unicode whitespace", "\u2003 Player \t\n", "Player"},
			{"one code point", "猫", "猫"},
			{"32 code points", strings.Repeat("猫", 32), strings.Repeat("猫", 32)},
			{"empty", "", ""},
			{"whitespace only", " \t\u2003\n", ""},
			{"33 code points", strings.Repeat("猫", 33), ""},
			{"embedded newline", "A\nB", ""},
			{"NUL control", "A\x00B", ""},
			{"Unicode control", "A\u0085B", ""},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				m := sessionManager()
				joining := strings.HasPrefix(path, "join")
				var before rooms.Snapshot
				if joining {
					createdSession(t, m)
					before = view(t, m)
				}
				var s rooms.Session
				var snapshot rooms.Snapshot
				var err error
				switch path {
				case "create":
					snapshot, err = m.Create("host", tc.input)
				case "join":
					err = m.Join(code, "guest", tc.input)
				case "create session":
					s, err = m.CreateSession(tc.input)
				case "join session":
					s, err = m.JoinSession(code, tc.input)
				}
				if tc.want == "" {
					descriptiveError(t, err)
					if s != (rooms.Session{}) || !reflect.DeepEqual(snapshot, rooms.Snapshot{}) {
						t.Fatal("invalid name returned a partial registration")
					}
					if joining {
						if !reflect.DeepEqual(view(t, m), before) {
							t.Fatal("invalid name changed membership or room metadata")
						}
						invalidSession(t, m, tokenFixture(2))
						restored(t, m, joinedSession(t, m))
					} else {
						_, err = m.Lookup(code)
						descriptiveError(t, err)
						invalidSession(t, m, tokenFixture(1))
						restored(t, m, createdSession(t, m))
					}
					return
				}
				must(t, err)
				got := view(t, m)
				member := got.Members[len(got.Members)-1]
				if member.DisplayName != tc.want || member.Connected || member.Ready {
					t.Fatalf("new member = %+v, want normalized name %q and disconnected/unready", member, tc.want)
				}
				if s.Token != "" {
					gotView := sessionView(t, m, s.Token)
					if gotView.SelfPlayerID != s.Identity.PlayerID || !reflect.DeepEqual(gotView.Members, got.Members) {
						t.Fatal("session recovery lost normalized names or viewer identity")
					}
				}
				// The Player case also proves duplicate normalized names are admitted.
				if joining && tc.want == "Player" && got.Members[0].DisplayName != member.DisplayName {
					t.Fatal("duplicate display-name fixture did not retain both names")
				}
			})
		}
	}
}

func TestRoomRevisionCountsTransactionsAndFreshGameIdentity(t *testing.T) {
	m := manager(func() ([]cards.Card, error) { return fixedDeck(), nil })
	create(t, m, "host")
	for _, step := range []struct {
		name string
		op   func() error
		want int64
	}{
		{"default rules no-op", func() error { return m.SetRules(code, "host", combinations.Rules{}) }, 1},
		{"join", func() error { return m.Join(code, "guest", "Guest") }, 2},
		{"unready no-op", func() error { return m.SetReady(code, "guest", false) }, 2},
		{"ready", func() error { return m.SetReady(code, "host", true) }, 3},
		{"ready no-op", func() error { return m.SetReady(code, "host", true) }, 3},
		{"unready", func() error { return m.SetReady(code, "host", false) }, 4},
		{"unready again no-op", func() error { return m.SetReady(code, "host", false) }, 4},
		{"ready again", func() error { return m.SetReady(code, "host", true) }, 5},
		{"guest ready", func() error { return m.SetReady(code, "guest", true) }, 6},
		{"rules clear two readiness flags once", func() error { return m.SetRules(code, "host", combinations.Rules{AllowTriplets: true}) }, 7},
		{"rules no-op", func() error { return m.SetRules(code, "host", combinations.Rules{AllowTriplets: true}) }, 7},
		{"ready after rules", func() error { return m.SetReady(code, "host", true) }, 8},
		{"guest ready after rules", func() error { return m.SetReady(code, "guest", true) }, 9},
		{"leave changes host and readiness once", func() error { return m.Leave(code, "host") }, 10},
		{"third member", func() error { return m.Join(code, "third", "Third") }, 11},
		{"fourth member", func() error { return m.Join(code, "fourth", "Fourth") }, 12},
		{"replacement member", func() error { return m.Join(code, "replacement", "Replacement") }, 13},
	} {
		t.Run(step.name, func(t *testing.T) {
			must(t, step.op())
			if got := view(t, m); got.RoomRevision != step.want || got.GameID != "" || got.GameRevision != 0 {
				t.Fatalf("transaction metadata = revision %d, game %q/%d; want %d and no game", got.RoomRevision, got.GameID, got.GameRevision, step.want)
			}
		})
	}
	rejected(t, m, func() error { return m.Join(code, "fifth", "Fifth") })
	readyAll(t, m)
	if got := view(t, m); got.RoomRevision != 17 {
		t.Fatalf("four readiness changes produced revision %d, want 17", got.RoomRevision)
	}
	must(t, m.Start(code, "guest"))
	first := view(t, m)
	if first.RoomRevision != 18 || first.GameID == "" || first.GameRevision != 1 {
		t.Fatalf("initial game metadata = %d/%q/%d, want revision 18 and fresh game revision 1", first.RoomRevision, first.GameID, first.GameRevision)
	}
	rejected(t, m, func() error { return m.Start(code, "guest") })
	must(t, m.Expire(code))
	readyFour(t, m)
	must(t, m.Start(code, "host"))
	second := view(t, m)
	if second.RoomRevision != 9 || second.GameID == "" || second.GameID == first.GameID || second.GameRevision != 1 {
		t.Fatalf("reused-code game metadata = %d/%q/%d; prior game %q", second.RoomRevision, second.GameID, second.GameRevision, first.GameID)
	}
}

func connected(t *testing.T, m *rooms.Manager, s rooms.Session) (rooms.Connection, rooms.PlayerView) {
	t.Helper()
	connection, got, err := m.ConnectSession(s.Token)
	must(t, err)
	if connection.Identity() != s.Identity || got.SelfPlayerID != s.Identity.PlayerID {
		t.Fatal("connection attached to a different membership or viewer")
	}
	return connection, got
}

func rejectedConnection(t *testing.T, m *rooms.Manager, connection rooms.Connection, want error) {
	t.Helper()
	got, err := m.ViewConnection(connection)
	if !errors.Is(err, want) || !reflect.DeepEqual(got, rooms.PlayerView{}) {
		t.Fatalf("inactive connection read = %+v, %v; want zero view and %v", got, err, want)
	}
	changed, err := m.DisconnectSession(connection)
	if changed || !errors.Is(err, want) {
		t.Fatalf("inactive connection cleanup = %v, %v; want false and %v", changed, err, want)
	}
}

func TestConnectionClaimsFenceReplacementAndPreserveState(t *testing.T) {
	for _, phase := range []string{"lobby", "started"} {
		t.Run(phase, func(t *testing.T) {
			m := sessionManager()
			sessions := []rooms.Session{createdSession(t, m), joinedSession(t, m), joinedSession(t, m), joinedSession(t, m)}
			must(t, m.SetRules(code, sessions[0].Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
			readyAll(t, m)
			if phase == "started" {
				must(t, m.Start(code, sessions[0].Identity.PlayerID))
			}
			s := sessions[1]
			before := view(t, m)
			first, got := connected(t, m, s)
			want := before
			want.Members = append([]rooms.Member(nil), before.Members...)
			want.Members[1].Connected = true
			want.RoomRevision++
			if !reflect.DeepEqual(view(t, m), want) || !reflect.DeepEqual(got, sessionView(t, m, s.Token)) {
				t.Fatal("connect changed more than presence/revision or returned an incomplete view")
			}
			// Recovery reads and replacement preserve game identity and all state.
			restored(t, m, s)
			read, err := m.ViewConnection(first)
			must(t, err)
			if !reflect.DeepEqual(read, got) {
				t.Fatal("connection recovery returned different state")
			}
			second, replacementView := connected(t, m, s)
			if !reflect.DeepEqual(replacementView, got) || !reflect.DeepEqual(view(t, m), want) {
				t.Fatal("seamless replacement changed presence, revision, or game")
			}
			rejectedConnection(t, m, first, rooms.ErrInactiveConnection)
			for _, token := range []string{"", tokenFixture(99)} {
				claim, payload, err := m.ConnectSession(token)
				if !errors.Is(err, rooms.ErrInvalidSession) || !reflect.DeepEqual(claim, rooms.Connection{}) || !reflect.DeepEqual(payload, rooms.PlayerView{}) {
					t.Fatal("invalid authentication returned state or a connection claim")
				}
			}
			fresh, err := m.ViewConnection(second)
			must(t, err)
			if !reflect.DeepEqual(fresh, got) || !reflect.DeepEqual(view(t, m), want) {
				t.Fatal("stale cleanup or failed authentication displaced the replacement")
			}
			// Returned metadata and hands remain detached on this new read seam.
			fresh.Members[1].DisplayName = "caller mutation"
			if fresh.Game != nil {
				fresh.Game.Hand[0] = cards.Card{}
			}
			fresh, err = m.ViewConnection(second)
			must(t, err)
			if !reflect.DeepEqual(fresh, got) {
				t.Fatal("connection view aliases authoritative state")
			}
			changed, err := m.DisconnectSession(second)
			must(t, err)
			want.Members[1].Connected = false
			want.RoomRevision++
			if !changed || !reflect.DeepEqual(view(t, m), want) {
				t.Fatal("active disconnect did not change exactly presence/revision")
			}
			rejectedConnection(t, m, second, rooms.ErrInactiveConnection)
			_, reconnected := connected(t, m, s)
			want.Members[1].Connected = true
			want.RoomRevision++
			if !reflect.DeepEqual(view(t, m), want) || reconnected.GameID != got.GameID || reconnected.GameRevision != got.GameRevision {
				t.Fatal("reconnect changed gameplay or did not count exactly one presence transition")
			}
		})
	}
}

func TestConcurrentConnectionClaimsHaveOneOwner(t *testing.T) {
	m := sessionManager()
	s := createdSession(t, m)
	type result struct {
		claim rooms.Connection
		view  rooms.PlayerView
		err   error
	}
	start, results := make(chan struct{}), make(chan result, 8)
	for range 8 {
		go func() {
			<-start
			claim, got, err := m.ConnectSession(s.Token)
			results <- result{claim, got, err}
		}()
	}
	close(start)
	all := collect(t, results, 8)
	active := 0
	var current rooms.Connection
	for _, result := range all {
		must(t, result.err)
		if result.view.RoomRevision != 2 || !result.view.Members[0].Connected || result.claim.Identity() != s.Identity {
			t.Fatal("concurrent attachment counted multiple transitions or returned torn identity/presence")
		}
		got, err := m.ViewConnection(result.claim)
		if err == nil {
			active++
			current = result.claim
			if !reflect.DeepEqual(got, result.view) {
				t.Fatal("current connection returned torn state")
			}
		} else {
			rejectedConnection(t, m, result.claim, rooms.ErrInactiveConnection)
		}
	}
	if active != 1 || view(t, m).RoomRevision != 2 || !view(t, m).Members[0].Connected {
		t.Fatalf("concurrent replacements left %d owners or changed presence/revision", active)
	}
	changed, err := m.DisconnectSession(current)
	must(t, err)
	if !changed || view(t, m).RoomRevision != 3 || view(t, m).Members[0].Connected {
		t.Fatal("the unique active claim could not disconnect")
	}
}

func TestConnectionClaimsCannotCrossManagerOrRemovedRoom(t *testing.T) {
	for _, removal := range []string{"leave", "empty removal", "expiry"} {
		t.Run(removal, func(t *testing.T) {
			m := sessionManager()
			s := createdSession(t, m)
			claim, _ := connected(t, m, s)
			rejectedConnection(t, m, rooms.Connection{}, rooms.ErrInvalidSession)
			foreign := sessionManager()
			foreignSession := createdSession(t, foreign) // Same public code/player ID.
			foreignClaim, foreignView := connected(t, foreign, foreignSession)
			rejectedConnection(t, foreign, claim, rooms.ErrInvalidSession)
			got, err := foreign.ViewConnection(foreignClaim)
			must(t, err)
			if !reflect.DeepEqual(got, foreignView) {
				t.Fatal("foreign manager claim displaced a same-identity connection")
			}
			if removal == "expiry" {
				must(t, m.Expire(code))
			} else {
				must(t, m.LeaveSession(s.Token))
				if removal == "empty removal" {
					must(t, m.RemoveEmpty(code))
				}
			}
			rejectedConnection(t, m, claim, rooms.ErrInvalidSession)
			var replacement rooms.Session
			if removal == "leave" {
				replacement = joinedSession(t, m)
			} else {
				replacement = createdSession(t, m)
			}
			current, replacementView := connected(t, m, replacement)
			rejectedConnection(t, m, claim, rooms.ErrInvalidSession)
			invalidSession(t, m, s.Token)
			got, err = m.ViewConnection(current)
			must(t, err)
			if !reflect.DeepEqual(got, replacementView) {
				t.Fatal("removed-room claim accessed or disconnected reused room-code state")
			}
		})
	}
}
