package rooms_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/rooms"
)

// tokenFixture supplies the approved nondeterministic boundary, independently
// of production token generation. Its final byte distinguishes test credentials.
func tokenFixture(value byte) string {
	var bytes [32]byte
	bytes[31] = value
	return base64.RawURLEncoding.EncodeToString(bytes[:])
}

func sessionManager() *rooms.Manager {
	next := byte(0)
	return rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return code, nil },
		GenerateToken: func() (string, error) {
			next++
			return tokenFixture(next), nil
		},
		NewDeck: func() ([]cards.Card, error) { return fixedDeck(), nil },
	})
}

func createdSession(t *testing.T, m *rooms.Manager) rooms.Session {
	t.Helper()
	s, err := m.CreateSession("Player")
	must(t, err)
	return s
}

func joinedSession(t *testing.T, m *rooms.Manager) rooms.Session {
	t.Helper()
	s, err := m.JoinSession(normalizedCode, "Player")
	must(t, err)
	return s
}

func restored(t *testing.T, m *rooms.Manager, s rooms.Session) {
	t.Helper()
	identity, err := m.RestoreSession(strings.Clone(s.Token))
	must(t, err)
	if identity != s.Identity {
		t.Fatal("restoration resolved a different membership")
	}
}

func invalidSession(t *testing.T, m *rooms.Manager, token string) {
	t.Helper()
	identity, err := m.RestoreSession(token)
	if !errors.Is(err, rooms.ErrInvalidSession) || identity != (rooms.Identity{}) {
		t.Fatal("invalid credential did not return the stable rejection and empty identity")
	}
	if token != "" && strings.Contains(err.Error(), token) {
		t.Fatal("invalid-session error disclosed its credential input")
	}
}

func failedIssuance(t *testing.T, s rooms.Session, err error) {
	t.Helper()
	if err == nil || s != (rooms.Session{}) {
		t.Fatal("failed registration returned success or a partial issuance result")
	}
}

func TestSessionIdentityReuseAndOwnership(t *testing.T) {
	codes := []string{code, "GHJKLM"}
	m := rooms.New(rooms.Options{GenerateCode: func() (string, error) {
		next := codes[0]
		codes = codes[1:]
		return next, nil
	}})
	host := createdSession(t, m)
	guest := joinedSession(t, m)
	other := createdSession(t, m)
	seenIDs, seenTokens := map[string]bool{}, map[string]bool{}
	for _, s := range []rooms.Session{host, guest, other} {
		decoded, err := base64.RawURLEncoding.DecodeString(s.Token)
		if err != nil || len(decoded) != 32 || len(s.Token) != 43 || base64.RawURLEncoding.EncodeToString(decoded) != s.Token {
			t.Fatal("issued credential is not a canonical 256-bit unpadded base64url token")
		}
		if s.Identity.PlayerID == "" || s.Identity.PlayerID == s.Token || seenIDs[s.Identity.PlayerID] || seenTokens[s.Token] {
			t.Fatal("registration did not issue distinct public identities and credentials")
		}
		seenIDs[s.Identity.PlayerID], seenTokens[s.Token] = true, true
		restored(t, m, s)
	}
	if host.Identity.RoomCode != code || guest.Identity.RoomCode != code || other.Identity.RoomCode != "GHJKLM" {
		t.Fatal("credential bindings selected incorrect rooms")
	}
	wantMembers(t, m, host.Identity.PlayerID, []rooms.Member{{ID: host.Identity.PlayerID, DisplayName: "Player"}, {ID: guest.Identity.PlayerID, DisplayName: "Player"}})
	// Public identity and room knowledge cannot substitute for the bearer token.
	invalidSession(t, m, host.Identity.PlayerID)
	invalidSession(t, m, host.Identity.RoomCode)
	for _, roomCode := range []string{code, "GHJKLM"} {
		snapshot, err := m.Lookup(roomCode)
		must(t, err)
		encoded, err := json.Marshal(snapshot)
		must(t, err)
		for token := range seenTokens {
			if strings.Contains(string(encoded), token) {
				t.Fatal("shared room snapshot disclosed a credential")
			}
		}
	}
}

func TestSessionRestorePreservesLobbyAndStartedState(t *testing.T) {
	generations := 0
	m := rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return code, nil },
		GenerateToken: func() (string, error) {
			generations++
			return tokenFixture(byte(generations)), nil
		},
		NewDeck: func() ([]cards.Card, error) { return fixedDeck(), nil },
	})
	sessions := []rooms.Session{createdSession(t, m), joinedSession(t, m)}
	must(t, m.SetRules(code, sessions[0].Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
	must(t, m.SetReady(code, sessions[0].Identity.PlayerID, true))
	check := func(t *testing.T) {
		t.Helper()
		before, calls := view(t, m), generations
		for range 3 {
			for _, s := range sessions {
				restored(t, m, s)
			}
		}
		if !reflect.DeepEqual(view(t, m), before) || generations != calls {
			t.Fatal("restoration mutated membership, lobby/game state, or generated a new credential")
		}
		encoded, err := json.Marshal(before)
		must(t, err)
		for _, s := range sessions {
			if strings.Contains(string(encoded), s.Token) {
				t.Fatal("shared lobby/game snapshot disclosed a credential")
			}
		}
	}
	t.Run("populated lobby", check)
	sessions = append(sessions, joinedSession(t, m), joinedSession(t, m))
	readyAll(t, m)
	t.Run("full ready lobby", check)
	must(t, m.Start(code, sessions[0].Identity.PlayerID))
	t.Run("started game", check)
	// Both trusted departure seams accept a leave after start: a bot takes each
	// leaver's seat, the game continues, the leavers are revoked, and the
	// survivors stay restorable.
	must(t, m.LeaveSession(sessions[1].Token))
	must(t, m.Leave(code, sessions[0].Identity.PlayerID))
	invalidSession(t, m, sessions[0].Token)
	invalidSession(t, m, sessions[1].Token)
	if got := view(t, m); !got.Started || got.Game == nil || got.HostID != sessions[2].Identity.PlayerID || len(got.Members) != 4 ||
		got.Members[0].Kind != rooms.BotMember || got.Members[1].Kind != rooms.BotMember || got.Members[2].ID != sessions[2].Identity.PlayerID || got.Members[3].ID != sessions[3].Identity.PlayerID {
		t.Fatalf("trusted departures after start left %+v", got)
	}
	for _, s := range sessions[2:] {
		restored(t, m, s)
	}
	must(t, m.Expire(code))
	for _, s := range sessions {
		invalidSession(t, m, s.Token)
	}
}

func TestSessionInvalidTokensCannotRegisterOrDepart(t *testing.T) {
	m := sessionManager()
	host := createdSession(t, m)
	before := view(t, m)
	// The last character F has nonzero unused bits but permissive decoders can
	// decode it to the same bytes as this issued token's final character E.
	for _, tc := range []struct{ name, token string }{
		{"missing", ""},
		{"whitespace", " " + host.Token},
		{"padded", host.Token + "="},
		{"short", host.Token[:42]},
		{"wrong alphabet", "+" + host.Token[1:]},
		{"noncanonical trailing bits", host.Token[:42] + "F"},
		{"unknown canonical", tokenFixture(99)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalidSession(t, m, tc.token)
			err := m.LeaveSession(tc.token)
			if !errors.Is(err, rooms.ErrInvalidSession) || tc.token != "" && strings.Contains(err.Error(), tc.token) {
				t.Fatal("invalid departure did not return a redacted invalid-session rejection")
			}
			if !reflect.DeepEqual(view(t, m), before) {
				t.Fatal("invalid credential registered or removed a member")
			}
			restored(t, m, host)
		})
	}
}

func TestSessionFailedIssuanceIsAtomicAndCollisionsBounded(t *testing.T) {
	t.Run("generation failure and invalid credentials", func(t *testing.T) {
		for _, tc := range []struct {
			name, token string
			err         error
		}{
			{"callback error", tokenFixture(10), errors.New("secret callback detail " + tokenFixture(10))},
			{"invalid length", "private-invalid-token", nil},
			{"noncanonical bits", tokenFixture(0)[:42] + "B", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				generated, generationErr := tc.token, tc.err
				m := rooms.New(rooms.Options{
					GenerateCode:  func() (string, error) { return code, nil },
					GenerateToken: func() (string, error) { return generated, generationErr },
				})
				s, err := m.CreateSession("Player")
				failedIssuance(t, s, err)
				if strings.Contains(err.Error(), tc.token) || tc.err != nil && strings.Contains(err.Error(), tc.err.Error()) {
					t.Fatal("issuance error disclosed generated credentials or callback details")
				}
				_, err = m.Lookup(code)
				descriptiveError(t, err)
				invalidSession(t, m, tc.token)
				generated, generationErr = tokenFixture(1), nil
				host := createdSession(t, m)
				before := view(t, m)
				generated, generationErr = tc.token, tc.err
				s, err = m.JoinSession(code, "Player")
				failedIssuance(t, s, err)
				if strings.Contains(err.Error(), tc.token) {
					t.Fatal("join issuance error disclosed generated credential")
				}
				if !reflect.DeepEqual(view(t, m), before) {
					t.Fatal("failed join issuance occupied a slot or changed room state")
				}
				generated, generationErr = tokenFixture(2), nil
				restored(t, m, joinedSession(t, m))
				restored(t, m, host)
			})
		}
	})

	t.Run("failed admission does not publish a credential", func(t *testing.T) {
		for _, kind := range []string{"missing", "full", "started", "code generation", "code collision"} {
			t.Run(kind, func(t *testing.T) {
				generated := tokenFixture(1)
				codeErr := error(nil)
				m := rooms.New(rooms.Options{
					GenerateCode:  func() (string, error) { return code, codeErr },
					GenerateToken: func() (string, error) { return generated, nil },
					NewDeck:       func() ([]cards.Card, error) { return fixedDeck(), nil },
				})
				host := createdSession(t, m)
				if kind == "full" || kind == "started" {
					for _, id := range []string{"one", "two", "three"} {
						must(t, m.Join(code, id, id))
					}
				}
				if kind == "started" {
					readyAll(t, m)
					must(t, m.Start(code, host.Identity.PlayerID))
				}
				before := view(t, m)
				generated = tokenFixture(2)
				var s rooms.Session
				var err error
				switch kind {
				case "missing":
					s, err = m.JoinSession("GHJKLM", "Player")
				case "code generation":
					codeErr = errors.New("code source unavailable " + generated)
					s, err = m.CreateSession("Player")
				case "code collision":
					s, err = m.CreateSession("Player")
				default:
					s, err = m.JoinSession(code, "Player")
				}
				failedIssuance(t, s, err)
				if strings.Contains(err.Error(), generated) {
					t.Fatal("admission error disclosed its pending credential")
				}
				invalidSession(t, m, generated)
				if !reflect.DeepEqual(view(t, m), before) {
					t.Fatal("failed admission changed an existing room")
				}
				restored(t, m, host)
			})
		}
	})

	t.Run("last allowed retry and exhaustion", func(t *testing.T) {
		for _, succeed := range []bool{true, false} {
			t.Run(fmt.Sprintf("success=%v", succeed), func(t *testing.T) {
				calls, collisionMode := 0, false
				m := rooms.New(rooms.Options{
					GenerateCode: func() (string, error) { return code, nil },
					GenerateToken: func() (string, error) {
						if !collisionMode {
							return tokenFixture(1), nil
						}
						calls++
						if calls > 11 {
							return "", errors.New("unexpected extra retry")
						}
						if succeed && calls == 11 {
							return tokenFixture(2), nil
						}
						return tokenFixture(1), nil
					},
				})
				host := createdSession(t, m)
				before := view(t, m)
				collisionMode = true
				s, err := m.JoinSession(code, "Player")
				if calls != 11 {
					t.Fatalf("collision generation attempts = %d, want initial plus ten retries", calls)
				}
				if succeed {
					must(t, err)
					restored(t, m, s)
					wantMembers(t, m, host.Identity.PlayerID, []rooms.Member{{ID: host.Identity.PlayerID, DisplayName: "Player"}, {ID: s.Identity.PlayerID, DisplayName: "Player"}})
				} else {
					failedIssuance(t, s, err)
					if !reflect.DeepEqual(view(t, m), before) {
						t.Fatal("exhausted token collisions changed membership")
					}
				}
				restored(t, m, host)
			})
		}
	})
}

func TestSessionInvalidationHooksAndRoomCodeReuse(t *testing.T) {
	tokens := []string{tokenFixture(1), tokenFixture(2)}
	m := rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return code, nil },
		GenerateToken: func() (string, error) {
			next := tokens[0]
			tokens = tokens[1:]
			return next, nil
		},
	})
	host, guest := createdSession(t, m), joinedSession(t, m)
	descriptiveError(t, m.Leave(code, "nonmember"))
	descriptiveError(t, m.RemoveEmpty(code))
	restored(t, m, host)
	restored(t, m, guest)
	must(t, m.LeaveSession(guest.Token))
	invalidSession(t, m, guest.Token)
	restored(t, m, host)
	must(t, m.Leave(code, host.Identity.PlayerID))
	invalidSession(t, m, host.Token)
	must(t, m.RemoveEmpty(code))
	// Both issued/revoked credentials must be skipped for a replacement room.
	tokens = []string{host.Token, guest.Token, tokenFixture(3)}
	fresh := createdSession(t, m)
	if fresh.Token != tokenFixture(3) || fresh.Identity.PlayerID == host.Identity.PlayerID || fresh.Identity.PlayerID == guest.Identity.PlayerID {
		t.Fatal("removed-room credentials or public identities were reused")
	}
	invalidSession(t, m, host.Token)
	invalidSession(t, m, guest.Token)
	restored(t, m, fresh)
	invalidSession(t, sessionManager(), fresh.Token)
	must(t, m.Expire(code))
	invalidSession(t, m, fresh.Token)
	tokens = []string{fresh.Token, tokenFixture(4)}
	replacement := createdSession(t, m)
	invalidSession(t, m, fresh.Token)
	restored(t, m, replacement)
}

func TestSessionConcurrentTransitions(t *testing.T) {
	t.Run("registration commits capacity and credential together", func(t *testing.T) {
		m := sessionManager()
		host := createdSession(t, m)
		type result struct {
			s   rooms.Session
			err error
		}
		start, results := make(chan struct{}), make(chan result, 12)
		for range 12 {
			go func() {
				<-start
				s, err := m.JoinSession(code, "Player")
				results <- result{s, err}
			}()
		}
		close(start)
		accepted := map[string]bool{host.Identity.PlayerID: true}
		for _, result := range collect(t, results, 12) {
			if result.err == nil {
				if accepted[result.s.Identity.PlayerID] {
					t.Fatal("concurrent registration reused an identity")
				}
				accepted[result.s.Identity.PlayerID] = true
				restored(t, m, result.s)
			} else {
				failedIssuance(t, result.s, result.err)
			}
		}
		got := view(t, m)
		if len(accepted) != 4 || len(got.Members) != 4 {
			t.Fatal("concurrent session registration exceeded capacity or lost successful memberships")
		}
		for _, member := range got.Members {
			if !accepted[member.ID] {
				t.Fatal("room contains membership without a successful registration")
			}
		}
	})

	t.Run("removal races blocked issuance without resurrection", func(t *testing.T) {
		entered, release := make(chan struct{}, 1), make(chan struct{})
		calls := 0
		m := rooms.New(rooms.Options{
			GenerateCode: func() (string, error) { return code, nil },
			GenerateToken: func() (string, error) {
				calls++
				if calls == 2 {
					entered <- struct{}{}
					<-release
				}
				return tokenFixture(byte(calls)), nil
			},
		})
		host := createdSession(t, m)
		type result struct {
			s   rooms.Session
			err error
		}
		joinResult := make(chan result, 1)
		go func() {
			s, err := m.JoinSession(code, "Player")
			joinResult <- result{s, err}
		}()
		released := false
		t.Cleanup(func() {
			if !released {
				close(release)
			}
		})
		collect(t, entered, 1)
		launched, expiryResult := make(chan struct{}), make(chan error, 1)
		go func() {
			close(launched)
			expiryResult <- m.Expire(code)
		}()
		collect(t, launched, 1)
		close(release)
		released = true
		joined := collect(t, joinResult, 1)[0]
		must(t, collect(t, expiryResult, 1)[0])
		// Either linearizable admission outcome is acceptable, but neither
		// an accepted result nor a rejected attempt may survive removal.
		if joined.err != nil {
			failedIssuance(t, joined.s, joined.err)
		}
		invalidSession(t, m, tokenFixture(2))
		invalidSession(t, m, host.Token)
		_, err := m.Lookup(code)
		descriptiveError(t, err)
		fresh := createdSession(t, m)
		invalidSession(t, m, tokenFixture(2))
		invalidSession(t, m, host.Token)
		restored(t, m, fresh)
	})

	t.Run("restoration racing departure cannot retain membership", func(t *testing.T) {
		m := sessionManager()
		host, guest := createdSession(t, m), joinedSession(t, m)
		start, results := make(chan struct{}), make(chan error, 5)
		for range 4 {
			go func() {
				<-start
				for range 40 {
					identity, err := m.RestoreSession(guest.Token)
					if err == nil && identity != guest.Identity || err != nil && !errors.Is(err, rooms.ErrInvalidSession) {
						results <- errors.New("restoration exposed incomplete identity or unstable rejection")
						return
					}
				}
				results <- nil
			}()
		}
		go func() { <-start; results <- m.LeaveSession(guest.Token) }()
		close(start)
		for _, err := range collect(t, results, 5) {
			must(t, err)
		}
		invalidSession(t, m, guest.Token)
		restored(t, m, host)
		wantMembers(t, m, host.Identity.PlayerID, []rooms.Member{{ID: host.Identity.PlayerID, DisplayName: "Player"}})
	})
}

// DEV-124 AC2: one call yields a normal started room: the human hosts seat 0,
// three ready Easy bots fill seats 1-3 in pool order, and the game is dealt
// with default rules. The returned credential is an ordinary host session.
func TestCreatePracticeSessionStartsAGameWithThreeBots(t *testing.T) {
	m := sessionManager()

	s, err := m.CreatePracticeSession("  Ada ", rooms.Easy)
	must(t, err)

	got := view(t, m)
	if s.Identity.RoomCode != code || got.Code != code || got.HostID != s.Identity.PlayerID {
		t.Fatalf("session %+v, room %q hosted by %q; want the human to host the new room", s.Identity, got.Code, got.HostID)
	}
	if !got.Started || got.Game == nil || got.GameID == "" || got.GameRevision != 1 || got.Rules != (combinations.Rules{}) || len(got.Members) != 4 {
		t.Fatalf("room = %+v, want a started game at revision 1 with default rules and four members", got)
	}
	wantMembers := []rooms.Member{
		{ID: s.Identity.PlayerID, DisplayName: "Ada", Kind: rooms.HumanMember},
		{DisplayName: "Bot Ace", Ready: true, Kind: rooms.BotMember, Difficulty: rooms.Easy},
		{DisplayName: "Bot King", Ready: true, Kind: rooms.BotMember, Difficulty: rooms.Easy},
		{DisplayName: "Bot Queen", Ready: true, Kind: rooms.BotMember, Difficulty: rooms.Easy},
	}
	seen := map[string]bool{}
	for seat, member := range got.Members {
		if seat > 0 {
			wantMembers[seat].ID = member.ID
		}
		if member != wantMembers[seat] || member.ID == "" || seen[member.ID] {
			t.Fatalf("seat %d member = %+v, want %+v with a unique ID", seat, member, wantMembers[seat])
		}
		seen[member.ID] = true
	}

	restored(t, m, s)
	_, player := connected(t, m, s)
	if player.Game == nil || player.Game.Seat != 0 || len(player.Game.Hand) != 13 {
		t.Fatalf("host view = %+v, want seat 0 with a dealt hand", player.Game)
	}
}

// DEV-124 AC3: a rejected or failed practice start leaves no room behind and
// consumes no player or game identifier. The reused room code makes a leaked
// room fail the follow-up create; the follow-up's "player-1" and "game-1" show
// that the failed attempt, which draws four players and a game, left the
// counters alone.
func TestCreatePracticeSessionFailureLeavesNothingBehind(t *testing.T) {
	for _, tc := range []struct {
		name        string
		displayName string
		difficulty  rooms.Difficulty
		failing     string // which injected generator fails: code, token, or deck
		wantErr     error  // nil accepts any error
	}{
		{"invalid name", "  ", rooms.Easy, "", rooms.ErrInvalidName},
		{"no difficulty", "Ada", rooms.NoDifficulty, "", nil},
		{"unknown difficulty", "Ada", rooms.Difficulty(9), "", nil},
		{"code generation fails", "Ada", rooms.Easy, "code", nil},
		{"token generation fails", "Ada", rooms.Easy, "token", nil},
		{"deck generation fails", "Ada", rooms.Easy, "deck", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failing := tc.failing
			fail := func(which string) error {
				if failing == which {
					return errors.New("injected " + which + " failure")
				}
				return nil
			}
			tokens := byte(0)
			m := rooms.New(rooms.Options{
				GenerateCode: func() (string, error) { return code, fail("code") },
				GenerateToken: func() (string, error) {
					tokens++
					return tokenFixture(tokens), fail("token")
				},
				NewDeck: func() ([]cards.Card, error) { return fixedDeck(), fail("deck") },
			})

			s, err := m.CreatePracticeSession(tc.displayName, tc.difficulty)
			failedIssuance(t, s, err)
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if _, err := m.Lookup(code); !errors.Is(err, rooms.ErrRoomNotFound) {
				t.Fatalf("lookup after the failed attempt error = %v, want ErrRoomNotFound", err)
			}

			failing = ""
			host := createdSession(t, m)
			if host.Identity.PlayerID != "player-1" {
				t.Fatalf("first player after a failed attempt = %q, want player-1", host.Identity.PlayerID)
			}
			for range 3 {
				joinedSession(t, m)
			}
			readyAll(t, m)
			must(t, m.Start(code, host.Identity.PlayerID))
			if got := view(t, m).GameID; got != "game-1" {
				t.Fatalf("first game after a failed attempt = %q, want game-1", got)
			}
		})
	}
}
