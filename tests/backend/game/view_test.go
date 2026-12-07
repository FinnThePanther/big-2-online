package game_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
	"big2online/backend/internal/selfplay"
)

// playerViewFixture reuses the terminal replay's real deck and actions, with
// deliberately unsorted selections so projection must preserve hand order.
func playerViewFixture(t *testing.T) ([]game.State, [4][]cards.Card, [][]cards.Card) {
	t.Helper()
	first := []cards.Card{card(cards.Four, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Three, cards.Diamonds), card(cards.Four, cards.Diamonds), card(cards.Three, cards.Clubs)}
	second := []cards.Card{card(cards.Six, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Five, cards.Diamonds), card(cards.Six, cards.Diamonds), card(cards.Five, cards.Clubs)}
	third := []cards.Card{card(cards.Seven, cards.Hearts), card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs)}
	selected := append(append(slices.Clone(first), second...), third...)
	base := deckWithSeatZero(t, selected...)
	deck := append(slices.Clone(base[50:]), base[:50]...)
	var hands [4][]cards.Card
	for i, c := range deck {
		hands[i%4] = append(hands[i%4], c)
	}
	opening := newGame(t, deck, combinations.Rules{AllowTriplets: true})
	progressed := apply(t, opening, game.Action{Kind: game.Play, Seat: 2, Cards: first})
	progressed = apply(t, progressed, game.Action{Kind: game.Pass, Seat: 3})
	reset := apply(t, progressed, game.Action{Kind: game.Pass, Seat: 0})
	reset = apply(t, reset, game.Action{Kind: game.Pass, Seat: 1})
	firstFinished := apply(t, reset, game.Action{Kind: game.Play, Seat: 2, Cards: second})
	for _, seat := range []int{3, 0, 1} {
		firstFinished = apply(t, firstFinished, game.Action{Kind: game.Pass, Seat: seat})
	}
	firstFinished = apply(t, firstFinished, game.Action{Kind: game.Play, Seat: 2, Cards: third})
	// Play seats 3 and 0 out one card at a time so seat 1 takes 4th.
	complete := firstFinished
	for _, seat := range []int{3, 0, 1} {
		complete = apply(t, complete, game.Action{Kind: game.Pass, Seat: seat})
	}
	var extraPlayed []cards.Card
	for !snapshot(t, complete).Complete {
		cur := snapshot(t, complete)
		if cur.Turn == 3 || (len(cur.Hands[3]) == 0 && cur.Turn == 0) {
			c := cur.Hands[cur.Turn][0]
			extraPlayed = append(extraPlayed, c)
			complete = apply(t, complete, game.Action{Kind: game.Play, Seat: cur.Turn, Cards: []cards.Card{c}})
		} else {
			complete = apply(t, complete, game.Action{Kind: game.Pass, Seat: cur.Turn})
		}
	}
	return []game.State{opening, progressed, reset, firstFinished, complete}, hands, [][]cards.Card{first, second, third, extraPlayed}
}

// sortedCards joins card groups and sorts the result ascending, the order of
// PlayerView.Played.
func sortedCards(groups ...[]cards.Card) []cards.Card {
	var all []cards.Card
	for _, group := range groups {
		all = append(all, group...)
	}
	slices.SortFunc(all, cards.Compare)
	return all
}

func playerView(t *testing.T, state game.State, seat int) game.PlayerView {
	t.Helper()
	got, err := state.ViewFor(seat)
	if err != nil {
		t.Fatalf("ViewFor(%d): %v", seat, err)
	}
	return got
}

// Inspect every JSON object, including any accidentally added/embedded field.
// Narrow decoding into PlayerView would silently ignore such disclosures.
func assertSerializedViewCards(t *testing.T, payload any, allowed []cards.Card) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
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
		t.Fatalf("complete serialized view card inventory = %v, want only own/public cards %v", got, want)
	}
}

func TestPlayerViewReachableStates(t *testing.T) {
	states, hands, plays := playerViewFixture(t)
	rules := combinations.Rules{AllowTriplets: true}
	lastCard := plays[3][len(plays[3])-1]
	cases := []struct {
		name string
		want game.PlayerView
	}{
		{"opening", game.PlayerView{Rules: rules, HandCounts: [4]int{13, 13, 13, 13}, Turn: 2, LastPlayer: -1, Opening: true, Winner: -1}},
		{"progressed", game.PlayerView{Played: sortedCards(plays[0]), Rules: rules, HandCounts: [4]int{13, 13, 8, 13}, Turn: 0, CurrentPlay: combinations.Combination{Type: combinations.FullHouse, Cards: plays[0]}, LastPlayer: 2, Passed: [4]bool{false, false, false, true}, PassCount: 1, Winner: -1}},
		{"trick reset", game.PlayerView{Played: sortedCards(plays[0]), Rules: rules, HandCounts: [4]int{13, 13, 8, 13}, Turn: 2, LastPlayer: 2, Winner: -1}},
		{"first finished", game.PlayerView{Played: sortedCards(plays[0], plays[1], plays[2]), Rules: rules, HandCounts: [4]int{13, 13, 0, 13}, Turn: 3, CurrentPlay: combinations.Combination{Type: combinations.Triplet, Cards: plays[2]}, LastPlayer: 2, Winner: -1, Placements: []int{2}}},
		{"completed", game.PlayerView{Played: sortedCards(plays...), Rules: rules, HandCounts: [4]int{0, 13, 0, 0}, Turn: -1, CurrentPlay: combinations.Combination{Type: combinations.Single, Cards: []cards.Card{lastCard}}, LastPlayer: 0, Complete: true, Winner: 2, Placements: []int{2, 3, 0, 1}}},
	}
	for phase, tc := range cases {
		for seat := range 4 {
			t.Run(fmt.Sprintf("%s/seat %d", tc.name, seat), func(t *testing.T) {
				want := tc.want
				want.Seat = seat
				want.Hand = slices.Clone(hands[seat])
				if seat == 2 && phase > 0 {
					want.Hand = slices.Clone(hands[seat][5:])
					if phase >= 3 {
						want.Hand = []cards.Card{}
					}
				}
				if phase == 4 && (seat == 0 || seat == 3) {
					want.Hand = []cards.Card{}
				}
				before := snapshot(t, states[phase])
				got := playerView(t, states[phase], seat)
				// nil and empty slices both represent no cards, so compare their
				// contents separately from the remaining typed public fields.
				if !slices.Equal(got.Hand, want.Hand) || !slices.Equal(got.CurrentPlay.Cards, want.CurrentPlay.Cards) {
					t.Fatalf("own hand/public play = %v/%v, want %v/%v", got.Hand, got.CurrentPlay.Cards, want.Hand, want.CurrentPlay.Cards)
				}
				if !slices.Equal(got.Played, want.Played) {
					t.Fatalf("played = %v, want every card in no hand, ascending: %v", got.Played, want.Played)
				}
				fields, expected := got, want
				fields.Hand, expected.Hand = nil, nil
				fields.Played, expected.Played = nil, nil
				fields.CurrentPlay.Cards, expected.CurrentPlay.Cards = nil, nil
				if !reflect.DeepEqual(fields, expected) {
					t.Fatalf("view public fields = %+v, want %+v", fields, expected)
				}
				// The current play is also among the played cards, so it is allowed twice.
				assertSerializedViewCards(t, got, slices.Concat(want.Hand, want.CurrentPlay.Cards, want.Played))
				if !reflect.DeepEqual(playerView(t, states[phase], seat), got) || !reflect.DeepEqual(snapshot(t, states[phase]), before) {
					t.Fatal("repeated projection was nondeterministic or changed source state")
				}
			})
		}
	}
}

func TestPlayerViewRejectsInvalidInput(t *testing.T) {
	initialized := newGame(t, cards.NewDeck(), combinations.Rules{})
	for _, tc := range []struct {
		name  string
		state game.State
		seat  int
	}{
		{"uninitialized", game.State{}, 0},
		{"negative seat", initialized, -1},
		{"seat four", initialized, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.state.ViewFor(tc.seat)
			if err == nil || strings.TrimSpace(err.Error()) == "" || !reflect.DeepEqual(got, game.PlayerView{}) {
				t.Fatalf("ViewFor invalid input = %+v, %v; want zero view and descriptive error", got, err)
			}
		})
	}
}

func TestPlayerViewsAreDetached(t *testing.T) {
	states, _, _ := playerViewFixture(t)
	state := states[1]
	before := snapshot(t, state)
	prior, mutated := playerView(t, state, 2), playerView(t, state, 2)
	mutated.Hand[0] = cards.Card{}
	mutated.CurrentPlay.Cards[0] = cards.Card{}
	mutated.Played[0] = cards.Card{}
	mutated.HandCounts[0] = 99
	mutated.Passed[0] = true
	mutated.Rules.AllowTriplets = false
	mutated.Turn = 3
	fresh := playerView(t, state, 2)
	if !reflect.DeepEqual(snapshot(t, state), before) || !reflect.DeepEqual(prior, fresh) ||
		prior.Hand[0] != before.Hands[2][0] || prior.CurrentPlay.Cards[0] != before.CurrentPlay.Cards[0] {
		t.Fatal("mutating one player view changed authoritative state or an independent result")
	}
}

// AC2: across seeded games, at every step and for every seat, Played is exactly
// the cards of the accepted plays so far, ascending. Each game is replayed from
// its seeded deck, so the expectation comes from the actions, not from the state.
func TestPlayerViewPlayedMatchesAcceptedPlays(t *testing.T) {
	for _, triplets := range []bool{false, true} {
		rules := combinations.Rules{AllowTriplets: triplets}
		easy := [4]bots.Bot{bots.Easy{}, bots.Easy{}, bots.Easy{}, bots.Easy{}}
		result, err := selfplay.Run(500, 3, rules, easy)
		if err != nil {
			t.Fatal(err)
		}
		for _, played := range result.Games {
			deck, err := cards.Shuffle(cards.NewDeck(), rand.New(rand.NewPCG(played.Seed, 0)))
			if err != nil {
				t.Fatal(err)
			}
			state := newGame(t, deck, rules)
			var plays []cards.Card
			check := func(step int) {
				t.Helper()
				for seat := range 4 {
					if got, want := playerView(t, state, seat).Played, sortedCards(plays); !slices.Equal(got, want) {
						t.Fatalf("triplets=%v seed %d after %d actions, seat %d: Played = %v, want %v", triplets, played.Seed, step, seat, got, want)
					}
				}
			}
			check(0)
			for step, action := range played.Actions {
				state = apply(t, state, action)
				if action.Kind == game.Play {
					plays = append(plays, action.Cards...)
				}
				check(step + 1)
			}
		}
	}
}
