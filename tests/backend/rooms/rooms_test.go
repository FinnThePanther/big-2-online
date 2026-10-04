package rooms_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/rooms"
)

const code = "ABCDEF"
const normalizedCode = " \tabcdef\n"

// Fixed fixtures are independent of the production deck/deal helpers.
var ranks = []cards.Rank{
	cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven,
	cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen,
	cards.King, cards.Ace, cards.Two,
}

func fixedDeck() []cards.Card {
	deck := make([]cards.Card, 0, 52)
	for _, rank := range ranks {
		for _, suit := range []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades} {
			deck = append(deck, cards.Card{Rank: rank, Suit: suit})
		}
	}
	return deck
}

func manager(deck func() ([]cards.Card, error)) *rooms.Manager {
	return rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return code, nil },
		NewDeck:      deck,
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func view(t *testing.T, m *rooms.Manager) rooms.Snapshot {
	t.Helper()
	got, err := m.Lookup(normalizedCode)
	must(t, err)
	return got
}

func create(t *testing.T, m *rooms.Manager, host string) rooms.Snapshot {
	t.Helper()
	got, err := m.Create(host, host)
	must(t, err)
	return got
}

func readyFour(t *testing.T, m *rooms.Manager) {
	t.Helper()
	create(t, m, "host")
	for _, id := range []string{"third", "second", "fourth"} {
		must(t, m.Join(normalizedCode, id, id))
	}
	readyAll(t, m)
}

func readyAll(t *testing.T, m *rooms.Manager) {
	t.Helper()
	for _, member := range view(t, m).Members {
		must(t, m.SetReady(normalizedCode, member.ID, true))
	}
}

func wantMembers(t *testing.T, m *rooms.Manager, host string, members []rooms.Member) {
	t.Helper()
	got := view(t, m)
	if got.HostID != host || !slices.Equal(got.Members, members) {
		t.Fatalf("host/members = %q/%+v, want %q/%+v", got.HostID, got.Members, host, members)
	}
}

func descriptiveError(t *testing.T, err error) {
	t.Helper()
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("error = %v, want descriptive rejection", err)
	}
}

func rejected(t *testing.T, m *rooms.Manager, op func() error) {
	t.Helper()
	before := view(t, m)
	descriptiveError(t, op())
	if after := view(t, m); !reflect.DeepEqual(after, before) {
		t.Fatalf("rejected operation changed room: before %+v, after %+v", before, after)
	}
}

func TestCodesAndCreation(t *testing.T) {
	t.Run("invalid identity and generator results do not publish rooms", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			code string
			err  error
		}{
			{"short", "ABCDE", nil},
			{"long", "ABCDEFG", nil},
			{"ambiguous character", "ABCD01", nil},
			{"lowercase", "abcdef", nil},
			{"generator error", code, errors.New("entropy unavailable")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				generated, generationErr := tc.code, tc.err
				m := rooms.New(rooms.Options{GenerateCode: func() (string, error) { return generated, generationErr }})
				_, err := m.Create("host", "host")
				descriptiveError(t, err)
				_, err = m.Lookup(generated)
				descriptiveError(t, err)
				generated, generationErr = code, nil
				got := create(t, m, "host")
				if got.Code != code || got.HostID != "host" || got.RoomRevision != 1 || got.GameID != "" || got.GameRevision != 0 || got.Started || got.Game != nil || got.Rules.AllowTriplets ||
					!slices.Equal(got.Members, []rooms.Member{{ID: "host", DisplayName: "host"}}) {
					t.Fatalf("new room = %+v", got)
				}
			})
		}
		m := manager(nil)
		_, err := m.Create("", "Player")
		descriptiveError(t, err)
		create(t, m, "host")
	})

	t.Run("collision retries include the tenth retry", func(t *testing.T) {
		attempt := 0
		m := rooms.New(rooms.Options{GenerateCode: func() (string, error) {
			attempt++
			if attempt == 12 {
				return "GHJKLM", nil
			}
			return code, nil
		}})
		original := create(t, m, "first")
		second := create(t, m, "second")
		if attempt != 12 || second.Code != "GHJKLM" || !reflect.DeepEqual(view(t, m), original) {
			t.Fatalf("last permitted retry failed or overwrote room: attempts %d, second %+v", attempt, second)
		}
	})

	t.Run("exhaustion preserves rooms and permits later creation", func(t *testing.T) {
		attempt, exhausted := 0, false
		m := rooms.New(rooms.Options{GenerateCode: func() (string, error) {
			attempt++
			if exhausted {
				return "GHJKLM", nil
			}
			// Keep a broken unbounded retry loop finite and observable.
			if attempt > 11 {
				return "", errors.New("unexpected extra generation")
			}
			return code, nil
		}})
		original := create(t, m, "first")
		attempt = 0
		_, err := m.Create("second", "second")
		descriptiveError(t, err)
		if attempt != 11 || !reflect.DeepEqual(view(t, m), original) {
			t.Fatalf("collision exhaustion: attempts %d, room %+v", attempt, view(t, m))
		}
		exhausted = true
		create(t, m, "second")
	})

	t.Run("defaults generate canonical codes and a complete live deal", func(t *testing.T) {
		m := rooms.New(rooms.Options{})
		first := create(t, m, "host")
		if len(first.Code) != 6 || strings.Trim(first.Code, "ABCDEFGHJKLMNPQRSTUVWXYZ23456789") != "" {
			t.Fatalf("default code = %q", first.Code)
		}
		second := create(t, m, "host")
		if second.Code == first.Code {
			t.Fatal("separate rooms received the same stored code")
		}
		for _, id := range []string{"a", "b", "c"} {
			must(t, m.Join(first.Code, id, id))
		}
		for _, id := range []string{"host", "a", "b", "c"} {
			must(t, m.SetReady(first.Code, id, true))
		}
		must(t, m.Start(first.Code, "host"))
		got, err := m.Lookup(first.Code)
		must(t, err)
		if !got.Started || got.Game == nil {
			t.Fatalf("default start = %+v", got)
		}
		seen := make(map[cards.Card]bool, 52)
		for _, hand := range got.Game.Hands {
			if len(hand) != 13 {
				t.Fatalf("default hand has %d cards", len(hand))
			}
			for _, card := range hand {
				if seen[card] || card.Rank < cards.Three || card.Rank > cards.Two || card.Suit < cards.Diamonds || card.Suit > cards.Spades {
					t.Fatalf("default deal contains duplicate/invalid card %v", card)
				}
				seen[card] = true
			}
		}
	})
}

func TestLobbyLifecycleAndRejectedOperations(t *testing.T) {
	m := manager(nil)
	create(t, m, "Host")
	must(t, m.SetReady(normalizedCode, "Host", true))
	// Exercise identity rejection before capacity could mask a missing check.
	rejected(t, m, func() error { return m.Join(normalizedCode, "Host", "Host") })
	rejected(t, m, func() error { return m.Join(normalizedCode, "", "Player") })
	must(t, m.Join(normalizedCode, "host", "host")) // IDs are opaque and case-sensitive.
	wantMembers(t, m, "Host", []rooms.Member{{ID: "Host", DisplayName: "Host", Ready: true}, {ID: "host", DisplayName: "host"}})
	must(t, m.SetReady(normalizedCode, "host", true))
	must(t, m.Join(normalizedCode, "third", "third"))
	must(t, m.SetReady(normalizedCode, "third", true))
	must(t, m.SetReady(normalizedCode, "third", false))
	wantMembers(t, m, "Host", []rooms.Member{{ID: "Host", DisplayName: "Host", Ready: true}, {ID: "host", DisplayName: "host", Ready: true}, {ID: "third", DisplayName: "third"}})
	must(t, m.Join(normalizedCode, "fourth", "fourth"))
	for _, tc := range []struct {
		name string
		op   func() error
	}{
		{"fifth member", func() error { return m.Join(normalizedCode, "fifth", "fifth") }},
		{"nonmember ready", func() error { return m.SetReady(normalizedCode, "HOST", true) }},
		{"guest rules", func() error { return m.SetRules(normalizedCode, "host", combinations.Rules{AllowTriplets: true}) }},
		{"nonmember rules", func() error { return m.SetRules(normalizedCode, "HOST", combinations.Rules{AllowTriplets: true}) }},
		{"nonmember leave", func() error { return m.Leave(normalizedCode, "absent") }},
	} {
		t.Run(tc.name, func(t *testing.T) { rejected(t, m, tc.op) })
	}
	readyAll(t, m)
	must(t, m.SetRules(normalizedCode, "Host", combinations.Rules{}))
	for _, member := range view(t, m).Members {
		if !member.Ready {
			t.Fatal("same-value rule change cleared readiness")
		}
	}
	must(t, m.SetRules(normalizedCode, "Host", combinations.Rules{AllowTriplets: true}))
	wantMembers(t, m, "Host", []rooms.Member{{ID: "Host", DisplayName: "Host"}, {ID: "host", DisplayName: "host"}, {ID: "third", DisplayName: "third"}, {ID: "fourth", DisplayName: "fourth"}})
	if !view(t, m).Rules.AllowTriplets {
		t.Fatal("host rule change was lost")
	}
	readyAll(t, m)
	must(t, m.Leave(normalizedCode, "third"))
	wantMembers(t, m, "Host", []rooms.Member{{ID: "Host", DisplayName: "Host"}, {ID: "host", DisplayName: "host"}, {ID: "fourth", DisplayName: "fourth"}})
	must(t, m.Join(normalizedCode, "third", "third"))
	readyAll(t, m)
	must(t, m.Leave(normalizedCode, "Host"))
	wantMembers(t, m, "host", []rooms.Member{{ID: "host", DisplayName: "host"}, {ID: "fourth", DisplayName: "fourth"}, {ID: "third", DisplayName: "third"}})
	for _, id := range []string{"host", "fourth", "third"} {
		must(t, m.Leave(normalizedCode, id))
	}
	wantMembers(t, m, "", nil)
	must(t, m.Join(normalizedCode, "new", "new"))
	wantMembers(t, m, "new", []rooms.Member{{ID: "new", DisplayName: "new"}})
}

func TestStartCommitsOnlyValidGame(t *testing.T) {
	deckCalls := 0
	deck := fixedDeck()
	deckErr := error(nil)
	m := manager(func() ([]cards.Card, error) {
		deckCalls++
		return deck, deckErr
	})
	create(t, m, "host")
	must(t, m.SetReady(normalizedCode, "host", true))
	rejected(t, m, func() error { return m.Start(normalizedCode, "host") })
	for _, id := range []string{"third", "second", "fourth"} {
		must(t, m.Join(normalizedCode, id, id))
	}
	readyAll(t, m)
	for _, tc := range []struct {
		name string
		op   func() error
	}{
		{"nonhost", func() error { return m.Start(normalizedCode, "third") }},
		{"nonmember", func() error { return m.Start(normalizedCode, "absent") }},
	} {
		t.Run(tc.name, func(t *testing.T) { rejected(t, m, tc.op) })
	}
	for _, id := range []string{"host", "third", "second", "fourth"} {
		t.Run("unready "+id, func(t *testing.T) {
			must(t, m.SetReady(normalizedCode, id, false))
			rejected(t, m, func() error { return m.Start(normalizedCode, "host") })
			must(t, m.SetReady(normalizedCode, id, true))
		})
	}
	if deckCalls != 0 {
		t.Fatalf("invalid start generated %d decks", deckCalls)
	}
	for _, tc := range []struct {
		name string
		deck []cards.Card
		err  error
	}{
		{"generation error", nil, errors.New("shuffle unavailable")},
		{"invalid complete deck", append([]cards.Card{deck[1]}, deck[1:]...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deck, deckErr = tc.deck, tc.err
			rejected(t, m, func() error { return m.Start(normalizedCode, "host") })
		})
	}
	deck, deckErr = fixedDeck(), nil
	must(t, m.SetRules(normalizedCode, "host", combinations.Rules{AllowTriplets: true}))
	readyAll(t, m)
	must(t, m.Start(normalizedCode, "host"))
	got := view(t, m)
	if !got.Started || got.Game == nil || !got.Game.Rules.AllowTriplets || got.Game.Turn != 0 || !got.Game.Opening {
		t.Fatalf("started game = %+v", got)
	}
	wantMembers(t, m, "host", []rooms.Member{{ID: "host", DisplayName: "host", Ready: true}, {ID: "third", DisplayName: "third", Ready: true}, {ID: "second", DisplayName: "second", Ready: true}, {ID: "fourth", DisplayName: "fourth", Ready: true}})
	for seat, suit := range []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades} {
		want := make([]cards.Card, 0, 13)
		for _, rank := range ranks {
			want = append(want, cards.Card{Rank: rank, Suit: suit})
		}
		if !slices.Equal(got.Game.Hands[seat], want) {
			t.Fatalf("seat %d hand = %v, want %v", seat, got.Game.Hands[seat], want)
		}
	}
	for _, tc := range []struct {
		name string
		op   func() error
	}{
		{"repeat start", func() error { return m.Start(normalizedCode, "host") }},
		{"join", func() error { return m.Join(normalizedCode, "new", "new") }},
		{"leave", func() error { return m.Leave(normalizedCode, "third") }},
		{"ready", func() error { return m.SetReady(normalizedCode, "host", false) }},
		{"rules", func() error { return m.SetRules(normalizedCode, "host", combinations.Rules{}) }},
	} {
		t.Run("started/"+tc.name, func(t *testing.T) { rejected(t, m, tc.op) })
	}
	if deckCalls != 3 {
		t.Fatalf("deck generations = %d, want two failures and one successful initialization", deckCalls)
	}
}

func TestSnapshotsAndDeckAreDetached(t *testing.T) {
	deck := fixedDeck()
	m := manager(func() ([]cards.Card, error) { return deck, nil })
	created := create(t, m, "host")
	created.Members[0].ID = "intruder"
	created.Members[0].Ready = true
	created.Rules.AllowTriplets = true
	wantMembers(t, m, "host", []rooms.Member{{ID: "host", DisplayName: "host"}})
	if view(t, m).Rules.AllowTriplets {
		t.Fatal("returned rules changed lobby rules")
	}
	old := view(t, m)
	for _, id := range []string{"third", "second", "fourth"} {
		must(t, m.Join(normalizedCode, id, id))
	}
	readyAll(t, m)
	must(t, m.Start(normalizedCode, "host"))
	if !slices.Equal(old.Members, []rooms.Member{{ID: "host", DisplayName: "host"}}) || old.Started || old.Game != nil {
		t.Fatalf("later transitions changed prior view: %+v", old)
	}
	baseline := view(t, m)
	mutated := view(t, m)
	deck[0] = cards.Card{}
	mutated.Members[0].ID = "intruder"
	mutated.Members[0].Ready = false
	mutated.Rules.AllowTriplets = true
	mutated.Game.Rules.AllowTriplets = true
	mutated.Game.Hands[0][0] = cards.Card{}
	mutated.Game.Turn = 3
	mutated.Game.CurrentPlay.Cards = []cards.Card{{}}
	if fresh := view(t, m); !reflect.DeepEqual(fresh, baseline) {
		t.Fatalf("caller-owned mutation changed authoritative/independent views: fresh %+v, prior %+v", fresh, baseline)
	}
	if baseline.Game.Hands[0][0] != (cards.Card{Rank: cards.Three, Suit: cards.Diamonds}) || baseline.Members[0].ID != "host" {
		t.Fatalf("independently returned result was aliased: %+v", baseline)
	}
}

func TestRemovalAndCodeReuse(t *testing.T) {
	for _, kind := range []string{"empty", "expiry"} {
		t.Run(kind, func(t *testing.T) {
			m := manager(func() ([]cards.Card, error) { return fixedDeck(), nil })
			if kind == "expiry" {
				readyFour(t, m)
				must(t, m.Start(normalizedCode, "host"))
				rejected(t, m, func() error { return m.RemoveEmpty(normalizedCode) })
				must(t, m.Expire(normalizedCode))
			} else {
				create(t, m, "host")
				rejected(t, m, func() error { return m.RemoveEmpty(normalizedCode) })
				must(t, m.Leave(normalizedCode, "host"))
				must(t, m.RemoveEmpty(normalizedCode))
			}
			for _, tc := range []struct {
				name string
				op   func() error
			}{
				{"lookup", func() error { _, err := m.Lookup(normalizedCode); return err }},
				{"join", func() error { return m.Join(normalizedCode, "new", "new") }},
				{"ready", func() error { return m.SetReady(normalizedCode, "host", true) }},
				{"rules", func() error { return m.SetRules(normalizedCode, "host", combinations.Rules{AllowTriplets: true}) }},
				{"leave", func() error { return m.Leave(normalizedCode, "host") }},
				{"start", func() error { return m.Start(normalizedCode, "host") }},
				{"remove empty", func() error { return m.RemoveEmpty(normalizedCode) }},
				{"expire", func() error { return m.Expire(normalizedCode) }},
			} {
				t.Run("missing/"+tc.name, func(t *testing.T) { descriptiveError(t, tc.op()) })
			}
			fresh := create(t, m, "new")
			if fresh.Code != code || fresh.HostID != "new" || fresh.RoomRevision != 1 || fresh.GameID != "" || fresh.GameRevision != 0 || fresh.Started || fresh.Game != nil || fresh.Rules.AllowTriplets ||
				!slices.Equal(fresh.Members, []rooms.Member{{ID: "new", DisplayName: "new"}}) {
				t.Fatalf("reused code retained deleted state: %+v", fresh)
			}
		})
	}
}

// collect bounds goroutine completion without scheduler-dependent sleeps.
func collect[T any](t *testing.T, results <-chan T, count int) []T {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	all := make([]T, 0, count)
	for range count {
		select {
		case result := <-results:
			all = append(all, result)
		case <-timer.C:
			t.Fatal("concurrent operations did not finish within five seconds")
		}
	}
	return all
}

func TestConcurrentTransitions(t *testing.T) {
	t.Run("joins preserve capacity and accepted membership", func(t *testing.T) {
		m := manager(nil)
		create(t, m, "host")
		type result struct {
			id  string
			err error
		}
		start := make(chan struct{})
		results := make(chan result, 12)
		for i := range 12 {
			go func() {
				<-start
				id := fmt.Sprintf("guest-%d", i)
				results <- result{id, m.Join(normalizedCode, id, id)}
			}()
		}
		close(start)
		accepted := make(map[string]bool)
		for _, result := range collect(t, results, 12) {
			if result.err == nil {
				accepted[result.id] = true
			}
		}
		got := view(t, m)
		if len(accepted) != 3 || len(got.Members) != 4 || got.HostID != "host" || got.Members[0].ID != "host" {
			t.Fatalf("concurrent capacity: accepted %v, room %+v", accepted, got)
		}
		for _, member := range got.Members[1:] {
			if !accepted[member.ID] || member.Ready {
				t.Fatalf("lost/fabricated member or readiness: %+v", member)
			}
			delete(accepted, member.ID)
		}
		if len(accepted) != 0 {
			t.Fatalf("successful joins missing from room: %v", accepted)
		}
	})

	t.Run("competing starts initialize exactly once", func(t *testing.T) {
		deckCalls := 0 // The frozen contract serializes injected generators.
		m := manager(func() ([]cards.Card, error) {
			deckCalls++
			return fixedDeck(), nil
		})
		readyFour(t, m)
		start := make(chan struct{})
		results := make(chan error, 8)
		for range 8 {
			go func() {
				<-start
				results <- m.Start(normalizedCode, "host")
			}()
		}
		close(start)
		successes := 0
		for _, err := range collect(t, results, 8) {
			if err == nil {
				successes++
			}
		}
		if got := view(t, m); successes != 1 || deckCalls != 1 || !got.Started || got.Game == nil {
			t.Fatalf("competing starts: successes %d, deck calls %d, room %+v", successes, deckCalls, got)
		}
	})

	t.Run("expiry racing initialization cannot resurrect a room", func(t *testing.T) {
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		m := manager(func() ([]cards.Card, error) {
			entered <- struct{}{}
			<-release
			return fixedDeck(), nil
		})
		readyFour(t, m)
		startResult := make(chan error, 1)
		go func() { startResult <- m.Start(normalizedCode, "host") }()
		// Always release an in-flight callback, including if waiting fails.
		released := false
		t.Cleanup(func() {
			if !released {
				close(release)
			}
		})
		collect(t, entered, 1)
		expiryLaunched := make(chan struct{})
		expiryResult := make(chan error, 1)
		go func() {
			close(expiryLaunched)
			expiryResult <- m.Expire(normalizedCode)
		}()
		collect(t, expiryLaunched, 1)
		close(release)
		released = true
		// Either order can be linearizable; no scheduler winner is asserted.
		collect(t, startResult, 1)
		must(t, collect(t, expiryResult, 1)[0])
		_, err := m.Lookup(normalizedCode)
		descriptiveError(t, err)
		descriptiveError(t, m.SetReady(normalizedCode, "host", true))
	})

	t.Run("readers and readiness changes expose complete snapshots", func(t *testing.T) {
		m := manager(nil)
		readyFour(t, m)
		start := make(chan struct{})
		results := make(chan error, 8)
		for i := range 8 {
			go func() {
				<-start
				for step := range 40 {
					if i%2 == 0 {
						if err := m.SetReady(normalizedCode, "host", step%2 == 0); err != nil {
							results <- err
							return
						}
					} else {
						got, err := m.Lookup(normalizedCode)
						if err != nil {
							results <- err
							return
						}
						if got.HostID != "host" || len(got.Members) != 4 || got.Members[0].ID != "host" || got.Started || got.Game != nil {
							results <- fmt.Errorf("incomplete concurrent snapshot: %+v", got)
							return
						}
						got.Members[0].ID = "caller mutation"
					}
				}
				results <- nil
			}()
		}
		close(start)
		for _, err := range collect(t, results, 8) {
			must(t, err)
		}
		if got := view(t, m); got.Members[0].ID != "host" {
			t.Fatalf("concurrent caller mutation leaked: %+v", got)
		}
	})
}
