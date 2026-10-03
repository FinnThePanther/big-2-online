package combinations_test

import (
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
)

func card(rank cards.Rank, suit cards.Suit) cards.Card {
	return cards.Card{Rank: rank, Suit: suit}
}

func eachOrder(t *testing.T, selected []cards.Card, check func([]cards.Card)) {
	t.Helper()
	order := slices.Clone(selected)
	var visit func(int)
	visit = func(start int) {
		if start == len(order) {
			check(order)
			return
		}
		for i := start; i < len(order); i++ {
			order[start], order[i] = order[i], order[start]
			visit(start + 1)
			order[start], order[i] = order[i], order[start]
		}
	}
	visit(0)
	if !slices.Equal(selected, order) {
		t.Fatalf("permutation check changed fixture from %v to %v", selected, order)
	}
}

func assertTypeInEveryOrder(t *testing.T, selected []cards.Card, rules combinations.Rules, want combinations.Type) {
	t.Helper()
	eachOrder(t, selected, func(order []cards.Card) {
		before := slices.Clone(order)
		got, err := combinations.Classify(order, rules)
		if err != nil {
			t.Fatalf("Classify(%v) returned an error: %v", before, err)
		}
		if got.Type != want || len(got.Cards) != len(before) || !slices.Equal(got.Cards, before) {
			t.Fatalf("Classify(%v) = (%v, %v), want type %v and cards in supplied order", before, got.Type, got.Cards, want)
		}
		if !slices.Equal(order, before) {
			t.Fatalf("Classify changed input from %v to %v", before, order)
		}
	})
}

func assertRejected(t *testing.T, selected []cards.Card, rules combinations.Rules) {
	t.Helper()
	before := slices.Clone(selected)
	got, err := combinations.Classify(selected, rules)
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("Classify(%v) error = %v, want a descriptive error", before, err)
	}
	if got.Type != combinations.Invalid || got.Cards != nil {
		t.Fatalf("Classify(%v) result = (%v, %v), want zero combination", before, got.Type, got.Cards)
	}
	if !slices.Equal(selected, before) {
		t.Fatalf("Classify changed rejected input from %v to %v", before, selected)
	}
}

func rankCards(ranks [5]cards.Rank, suits [5]cards.Suit) []cards.Card {
	selected := make([]cards.Card, 5)
	for i := range selected {
		selected[i] = card(ranks[i], suits[i])
	}
	return selected
}

func TestClassifyLegalTypes(t *testing.T) {
	cases := []struct {
		name     string
		selected []cards.Card
		want     combinations.Type
	}{
		{"single", []cards.Card{card(cards.Ace, cards.Clubs)}, combinations.Single},
		{"pair", []cards.Card{card(cards.Nine, cards.Hearts), card(cards.Nine, cards.Diamonds)}, combinations.Pair},
		{"flush without sequence", []cards.Card{
			card(cards.Three, cards.Hearts), card(cards.Five, cards.Hearts), card(cards.Seven, cards.Hearts),
			card(cards.Jack, cards.Hearts), card(cards.King, cards.Hearts),
		}, combinations.Flush},
		{"four of a kind", []cards.Card{
			card(cards.Jack, cards.Diamonds), card(cards.Five, cards.Spades), card(cards.Jack, cards.Hearts),
			card(cards.Jack, cards.Clubs), card(cards.Jack, cards.Spades),
		}, combinations.FourOfAKind},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertTypeInEveryOrder(t, tc.selected, combinations.Rules{}, tc.want)
		})
	}
}

func TestClassifyStraightSequences(t *testing.T) {
	valid := []struct {
		name  string
		ranks [5]cards.Rank
	}{
		{"A-2-3-4-5", [5]cards.Rank{cards.Ace, cards.Two, cards.Three, cards.Four, cards.Five}},
		{"2-3-4-5-6", [5]cards.Rank{cards.Two, cards.Three, cards.Four, cards.Five, cards.Six}},
		{"3-4-5-6-7", [5]cards.Rank{cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven}},
		{"4-5-6-7-8", [5]cards.Rank{cards.Four, cards.Five, cards.Six, cards.Seven, cards.Eight}},
		{"5-6-7-8-9", [5]cards.Rank{cards.Five, cards.Six, cards.Seven, cards.Eight, cards.Nine}},
		{"6-7-8-9-10", [5]cards.Rank{cards.Six, cards.Seven, cards.Eight, cards.Nine, cards.Ten}},
		{"7-8-9-10-J", [5]cards.Rank{cards.Seven, cards.Eight, cards.Nine, cards.Ten, cards.Jack}},
		{"8-9-10-J-Q", [5]cards.Rank{cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen}},
		{"9-10-J-Q-K", [5]cards.Rank{cards.Nine, cards.Ten, cards.Jack, cards.Queen, cards.King}},
		{"10-J-Q-K-A", [5]cards.Rank{cards.Ten, cards.Jack, cards.Queen, cards.King, cards.Ace}},
	}
	mixed := [5]cards.Suit{cards.Hearts, cards.Diamonds, cards.Clubs, cards.Spades, cards.Hearts}
	oneSuit := [5]cards.Suit{cards.Clubs, cards.Clubs, cards.Clubs, cards.Clubs, cards.Clubs}
	for _, tc := range valid {
		t.Run(tc.name+" mixed suits", func(t *testing.T) {
			assertTypeInEveryOrder(t, rankCards(tc.ranks, mixed), combinations.Rules{}, combinations.Straight)
		})
		t.Run(tc.name+" one suit", func(t *testing.T) {
			assertTypeInEveryOrder(t, rankCards(tc.ranks, oneSuit), combinations.Rules{}, combinations.StraightFlush)
		})
	}

	forbidden := []struct {
		name  string
		ranks [5]cards.Rank
	}{
		{"2-A-K-Q-J", [5]cards.Rank{cards.Two, cards.Ace, cards.King, cards.Queen, cards.Jack}},
		{"3-2-A-K-Q", [5]cards.Rank{cards.Three, cards.Two, cards.Ace, cards.King, cards.Queen}},
		{"4-3-2-A-K", [5]cards.Rank{cards.Four, cards.Three, cards.Two, cards.Ace, cards.King}},
	}
	for _, tc := range forbidden {
		t.Run(tc.name+" mixed suits", func(t *testing.T) {
			eachOrder(t, rankCards(tc.ranks, mixed), func(order []cards.Card) {
				assertRejected(t, order, combinations.Rules{})
			})
		})
		t.Run(tc.name+" one suit", func(t *testing.T) {
			assertTypeInEveryOrder(t, rankCards(tc.ranks, oneSuit), combinations.Rules{}, combinations.Flush)
		})
	}
}

func TestTripletRulesArePerCall(t *testing.T) {
	triplet := []cards.Card{
		card(cards.Seven, cards.Spades), card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs),
	}
	fullHouse := []cards.Card{
		card(cards.Four, cards.Diamonds), card(cards.King, cards.Clubs), card(cards.Four, cards.Hearts),
		card(cards.King, cards.Diamonds), card(cards.Four, cards.Clubs),
	}
	assertRejected(t, triplet, combinations.Rules{})
	assertTypeInEveryOrder(t, triplet, combinations.Rules{AllowTriplets: true}, combinations.Triplet)
	assertTypeInEveryOrder(t, fullHouse, combinations.Rules{}, combinations.FullHouse)
	assertRejected(t, triplet, combinations.Rules{})
	assertTypeInEveryOrder(t, fullHouse, combinations.Rules{AllowTriplets: true}, combinations.FullHouse)
}

func TestClassifyRejectsMalformedSelections(t *testing.T) {
	allowTriplets := combinations.Rules{AllowTriplets: true}
	cases := []struct {
		name     string
		selected []cards.Card
		rules    combinations.Rules
	}{
		{"nil", nil, combinations.Rules{}},
		{"empty", []cards.Card{}, combinations.Rules{}},
		{"four cards", []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Five, cards.Spades)}, combinations.Rules{}},
		{"six cards", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Seven, cards.Diamonds), card(cards.Eight, cards.Clubs)}, combinations.Rules{}},
		{"unequal pair", []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Six, cards.Clubs)}, combinations.Rules{}},
		{"nontriplet", []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Six, cards.Hearts)}, allowTriplets},
		{"two pairs plus kicker", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Four, cards.Spades), card(cards.Five, cards.Diamonds)}, combinations.Rules{}},
		{"unmatched five cards", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Nine, cards.Spades), card(cards.Jack, cards.Diamonds)}, combinations.Rules{}},
		{"repeated rank near straight", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Six, cards.Diamonds)}, combinations.Rules{}},
		{"zero rank single", []cards.Card{card(0, cards.Diamonds)}, combinations.Rules{}},
		{"rank above two pair", []cards.Card{card(cards.Two+1, cards.Diamonds), card(cards.Two+1, cards.Clubs)}, combinations.Rules{}},
		{"zero suit triplet", []cards.Card{card(cards.Seven, 0), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts)}, allowTriplets},
		{"suit above spades flush", []cards.Card{card(cards.Three, cards.Spades+1), card(cards.Five, cards.Spades+1), card(cards.Seven, cards.Spades+1), card(cards.Jack, cards.Spades+1), card(cards.King, cards.Spades+1)}, combinations.Rules{}},
		{"duplicate pair", []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Diamonds)}, combinations.Rules{}},
		{"duplicate triplet", []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Five, cards.Hearts)}, allowTriplets},
		{"duplicate full house", []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Hearts), card(cards.Nine, cards.Clubs), card(cards.Nine, cards.Spades)}, combinations.Rules{}},
		{"duplicate one-suit five cards", []cards.Card{card(cards.Three, cards.Clubs), card(cards.Four, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Six, cards.Clubs), card(cards.Six, cards.Clubs)}, combinations.Rules{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertRejected(t, tc.selected, tc.rules)
		})
	}
}

func TestClassifyOwnsReturnedCards(t *testing.T) {
	cases := []struct {
		name     string
		selected []cards.Card
		rules    combinations.Rules
	}{
		{"single", []cards.Card{card(cards.Ace, cards.Clubs)}, combinations.Rules{}},
		{"pair", []cards.Card{card(cards.Nine, cards.Hearts), card(cards.Nine, cards.Diamonds)}, combinations.Rules{}},
		{"triplet", []cards.Card{card(cards.Seven, cards.Spades), card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs)}, combinations.Rules{AllowTriplets: true}},
		{"five cards", []cards.Card{card(cards.Four, cards.Diamonds), card(cards.King, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.King, cards.Diamonds), card(cards.Four, cards.Clubs)}, combinations.Rules{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			selected := slices.Clone(tc.selected)
			first, err := combinations.Classify(selected, tc.rules)
			if err != nil {
				t.Fatalf("first Classify: %v", err)
			}
			second, err := combinations.Classify(selected, tc.rules)
			if err != nil {
				t.Fatalf("second Classify: %v", err)
			}
			if !slices.Equal(first.Cards, tc.selected) || !slices.Equal(second.Cards, tc.selected) {
				t.Fatalf("Classify returned changed cards: first %v, second %v, want %v", first.Cards, second.Cards, tc.selected)
			}

			first.Cards[0] = cards.Card{}
			if !slices.Equal(selected, tc.selected) || !slices.Equal(second.Cards, tc.selected) {
				t.Error("changing one result changed input or another result")
			}
			first.Cards[0] = tc.selected[0]
			selected[0] = cards.Card{}
			if !slices.Equal(first.Cards, tc.selected) || !slices.Equal(second.Cards, tc.selected) {
				t.Error("changing input changed an existing result")
			}
		})
	}
}
