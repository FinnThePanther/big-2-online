package rooms_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
	"big2online/backend/internal/rooms"
)

func sessionView(t *testing.T, m *rooms.Manager, token string) rooms.PlayerView {
	t.Helper()
	got, err := m.ViewSession(token)
	must(t, err)
	return got
}

func invalidSessionView(t *testing.T, m *rooms.Manager, token string) {
	t.Helper()
	got, err := m.ViewSession(token)
	if !errors.Is(err, rooms.ErrInvalidSession) || !reflect.DeepEqual(got, rooms.PlayerView{}) {
		t.Fatal("invalid view credential did not return ErrInvalidSession and a zero result")
	}
	if token != "" && strings.Contains(err.Error(), token) {
		t.Fatal("view rejection disclosed its credential input")
	}
}

// Inspect the entire room result, including any unexpected nested fields.
func assertSerializedSessionView(t *testing.T, payload rooms.PlayerView, allowed []cards.Card, sessions []rooms.Session) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	must(t, err)
	for _, session := range sessions {
		digest := sha256.Sum256([]byte(session.Token))
		digestJSON, err := json.Marshal(digest)
		must(t, err)
		for _, forbidden := range []string{session.Token, string(digestJSON), hex.EncodeToString(digest[:]), base64.StdEncoding.EncodeToString(digest[:]), base64.RawURLEncoding.EncodeToString(digest[:])} {
			if strings.Contains(string(encoded), forbidden) {
				t.Fatal("complete serialized session view disclosed a credential or digest")
			}
		}
	}
	var decoded any
	must(t, json.Unmarshal(encoded, &decoded))
	want, got := make(map[cards.Card]int), make(map[cards.Card]int)
	for _, c := range allowed {
		want[c]++
	}
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			rank, rankOK := value["Rank"].(float64)
			suit, suitOK := value["Suit"].(float64)
			if rankOK && suitOK {
				got[cards.Card{Rank: cards.Rank(rank), Suit: cards.Suit(suit)}]++
			}
			for _, child := range value {
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	visit(decoded)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("complete serialized room view contained hidden cards, extra cards, or omitted own cards")
	}
}

func TestSessionViewLobbyAndSeatBinding(t *testing.T) {
	nextCode, tokenNumber := code, byte(0)
	m := rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return nextCode, nil },
		GenerateToken: func() (string, error) {
			tokenNumber++
			return tokenFixture(tokenNumber), nil
		},
		NewDeck: func() ([]cards.Card, error) { return fixedDeck(), nil },
	})
	host, departed, remaining := createdSession(t, m), joinedSession(t, m), joinedSession(t, m)
	must(t, m.SetRules(code, host.Identity.PlayerID, combinations.Rules{AllowTriplets: true}))
	must(t, m.LeaveSession(departed.Token))
	must(t, m.SetReady(code, host.Identity.PlayerID, true))
	sessions := []rooms.Session{host, remaining}
	allCredentials := []rooms.Session{host, departed, remaining}
	lobby := rooms.PlayerView{Code: code, HostID: host.Identity.PlayerID, SelfPlayerID: host.Identity.PlayerID, RoomRevision: 6,
		Members: []rooms.Member{{ID: host.Identity.PlayerID, DisplayName: "Player", Ready: true}, {ID: remaining.Identity.PlayerID, DisplayName: "Player"}},
		Rules:   combinations.Rules{AllowTriplets: true}}
	before := view(t, m)
	for _, session := range sessions {
		got := sessionView(t, m, session.Token)
		want := lobby
		want.SelfPlayerID = session.Identity.PlayerID
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("lobby view = %+v, want %+v", got, want)
		}
		assertSerializedSessionView(t, got, nil, allCredentials)
	}
	prior, mutated := sessionView(t, m, host.Token), sessionView(t, m, host.Token)
	mutated.Members[0] = rooms.Member{ID: "caller mutation", DisplayName: "caller mutation"}
	if !reflect.DeepEqual(sessionView(t, m, host.Token), prior) || !reflect.DeepEqual(view(t, m), before) {
		t.Fatal("lobby view members alias another result or authoritative state")
	}
	sessions = append(sessions, joinedSession(t, m), joinedSession(t, m))
	allCredentials = append(allCredentials, sessions[2:]...)
	readyAll(t, m)
	must(t, m.Start(code, host.Identity.PlayerID))
	nextCode = "GHJKLM"
	other := createdSession(t, m)
	allCredentials = append(allCredentials, other)
	otherView := sessionView(t, m, other.Token)
	if otherView.Code != "GHJKLM" || otherView.HostID != other.Identity.PlayerID || otherView.SelfPlayerID != other.Identity.PlayerID || otherView.RoomRevision != 1 || otherView.GameID != "" || otherView.GameRevision != 0 || otherView.Game != nil ||
		!slices.Equal(otherView.Members, []rooms.Member{{ID: other.Identity.PlayerID, DisplayName: "Player"}}) || otherView.Started || otherView.Rules != (combinations.Rules{}) {
		t.Fatal("a different room's credential selected incorrect public state")
	}
	assertSerializedSessionView(t, otherView, nil, allCredentials)
	before = view(t, m)
	for seat, session := range sessions {
		t.Run(fmt.Sprintf("live seat %d", seat), func(t *testing.T) {
			want := rooms.PlayerView{Code: code, HostID: host.Identity.PlayerID, SelfPlayerID: session.Identity.PlayerID, RoomRevision: 12, GameID: before.GameID, GameRevision: 1, Rules: combinations.Rules{AllowTriplets: true}, Started: true}
			for _, member := range sessions {
				want.Members = append(want.Members, rooms.Member{ID: member.Identity.PlayerID, DisplayName: "Player"}) // Start clears lobby readiness.
			}
			hand := make([]cards.Card, 0, 13)
			for _, rank := range ranks {
				hand = append(hand, cards.Card{Rank: rank, Suit: []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades}[seat]})
			}
			want.Game = &game.PlayerView{Seat: seat, Hand: hand, HandCounts: [4]int{13, 13, 13, 13}, Rules: want.Rules, Turn: 0, LastPlayer: -1, Opening: true, Winner: -1}
			got := sessionView(t, m, session.Token)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("session view = %+v (game %+v), want %+v (game %+v)", got, got.Game, want, want.Game)
			}
			assertSerializedSessionView(t, got, hand, allCredentials)
			independent := sessionView(t, m, session.Token)
			got.Members[0] = rooms.Member{ID: "caller mutation", DisplayName: "caller mutation"}
			got.Game.Hand[0] = cards.Card{}
			got.Game.HandCounts[0] = 99
			got.Game.Passed[0] = true
			got.Game.Rules.AllowTriplets = false
			got.Game.Turn = 3
			got.Rules.AllowTriplets = false
			if !reflect.DeepEqual(independent, want) || !reflect.DeepEqual(sessionView(t, m, session.Token), want) {
				t.Fatal("mutating a room view changed authoritative state or an independent result")
			}
			restored(t, m, session)
		})
	}
	if !reflect.DeepEqual(view(t, m), before) || !reflect.DeepEqual(prior, lobby) {
		t.Fatal("view retrieval changed authoritative state or later transitions changed an old lobby result")
	}
}

func TestSessionViewRejectsInvalidAndRevokedTokens(t *testing.T) {
	m := sessionManager()
	host, departed := createdSession(t, m), joinedSession(t, m)
	must(t, m.LeaveSession(departed.Token))
	sessions := []rooms.Session{host, joinedSession(t, m), joinedSession(t, m), joinedSession(t, m)}
	foreign := rooms.New(rooms.Options{GenerateCode: func() (string, error) { return code, nil }, GenerateToken: func() (string, error) { return tokenFixture(99), nil }})
	foreignSession := createdSession(t, foreign)
	tokens := []struct{ name, token string }{
		{"missing", ""}, {"malformed", " " + host.Token}, {"noncanonical", host.Token[:42] + "F"},
		{"unknown", tokenFixture(98)}, {"public player ID", host.Identity.PlayerID}, {"public room code", code},
		{"foreign manager", foreignSession.Token}, {"departed", departed.Token},
	}
	for _, phase := range []string{"lobby", "started"} {
		if phase == "started" {
			readyAll(t, m)
			must(t, m.Start(code, host.Identity.PlayerID))
		}
		before := view(t, m)
		for _, tc := range tokens {
			t.Run(phase+"/"+tc.name, func(t *testing.T) { invalidSessionView(t, m, tc.token) })
		}
		if !reflect.DeepEqual(view(t, m), before) {
			t.Fatal("rejected view retrieval changed authoritative room state")
		}
	}
	must(t, m.Expire(code))
	for _, session := range sessions {
		invalidSessionView(t, m, session.Token)
	}
	replacement := createdSession(t, m)
	for _, session := range append(slices.Clone(sessions), departed) {
		invalidSessionView(t, m, session.Token)
	}
	got := sessionView(t, m, replacement.Token)
	if got.Code != code || got.HostID != replacement.Identity.PlayerID || got.SelfPlayerID != replacement.Identity.PlayerID || got.RoomRevision != 1 || got.GameID != "" || got.GameRevision != 0 || got.Started || got.Game != nil ||
		!slices.Equal(got.Members, []rooms.Member{{ID: replacement.Identity.PlayerID, DisplayName: "Player"}}) {
		t.Fatal("replacement room retained stale membership or gameplay")
	}
}

func TestSessionViewConcurrentRemovalAndCodeReuse(t *testing.T) {
	m := sessionManager()
	sessions := []rooms.Session{createdSession(t, m), joinedSession(t, m), joinedSession(t, m), joinedSession(t, m)}
	readyAll(t, m)
	must(t, m.Start(code, sessions[0].Identity.PlayerID))
	want := make([]rooms.PlayerView, 4)
	for i, session := range sessions {
		want[i] = sessionView(t, m, session.Token)
	}
	type readResult struct {
		seat int
		view rooms.PlayerView
		err  error
	}
	start := make(chan struct{})
	results := make(chan readResult, 4*40)
	for seat, session := range sessions {
		go func() {
			<-start
			for range 40 {
				got, err := m.ViewSession(session.Token)
				results <- readResult{seat, got, err}
			}
		}()
	}
	replacementResult := make(chan rooms.Session, 1)
	removalError := make(chan error, 1)
	go func() {
		<-start
		if err := m.Expire(code); err != nil {
			removalError <- err
			return
		}
		replacement, err := m.CreateSession("Player")
		removalError <- err
		replacementResult <- replacement
	}()
	close(start)
	for _, result := range collect(t, results, 4*40) {
		if result.err != nil {
			if !errors.Is(result.err, rooms.ErrInvalidSession) || !reflect.DeepEqual(result.view, rooms.PlayerView{}) {
				t.Fatal("concurrent removal returned a partial view or unstable rejection")
			}
			continue
		}
		if !reflect.DeepEqual(result.view, want[result.seat]) {
			t.Fatal("concurrent retrieval returned torn original state or replacement room data")
		}
		assertSerializedSessionView(t, result.view, want[result.seat].Game.Hand, sessions)
		result.view.Members[0].ID = "caller mutation"
		result.view.Game.Hand[0] = cards.Card{}
	}
	must(t, collect(t, removalError, 1)[0])
	replacement := collect(t, replacementResult, 1)[0]
	for _, session := range sessions {
		invalidSessionView(t, m, session.Token)
	}
	got := sessionView(t, m, replacement.Token)
	if got.Code != code || got.HostID != replacement.Identity.PlayerID || got.SelfPlayerID != replacement.Identity.PlayerID || got.RoomRevision != 1 || got.GameID != "" || got.GameRevision != 0 || got.Started || got.Game != nil ||
		!slices.Equal(got.Members, []rooms.Member{{ID: replacement.Identity.PlayerID, DisplayName: "Player"}}) {
		t.Fatal("fresh session did not retrieve a complete replacement lobby")
	}
}
