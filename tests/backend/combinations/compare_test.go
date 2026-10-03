package combinations_test

import (
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
)

func play(t *testing.T, rules combinations.Rules, selected ...cards.Card) combinations.Combination {
	t.Helper()
	got, err := combinations.Classify(selected, rules)
	if err != nil {
		t.Fatalf("invalid comparison fixture %v: %v", selected, err)
	}
	return got
}

func unchanged(t *testing.T, label string, got, before combinations.Combination) {
	t.Helper()
	if got.Type != before.Type || !slices.Equal(got.Cards, before.Cards) || (got.Cards == nil) != (before.Cards == nil) {
		t.Errorf("Compare changed %s from %+v to %+v", label, before, got)
	}
}

func compareWant(t *testing.T, a, b combinations.Combination, rules combinations.Rules, want int) {
	t.Helper()
	beforeA := combinations.Combination{Type: a.Type, Cards: slices.Clone(a.Cards)}
	beforeB := combinations.Combination{Type: b.Type, Cards: slices.Clone(b.Cards)}
	got, err := combinations.Compare(a, b, rules)
	if err != nil || got != want {
		t.Errorf("Compare(%+v, %+v) = (%d, %v), want (%d, nil)", beforeA, beforeB, got, err, want)
	}
	unchanged(t, "first input", a, beforeA)
	unchanged(t, "second input", b, beforeB)
}

func compareError(t *testing.T, a, b combinations.Combination, rules combinations.Rules) {
	t.Helper()
	beforeA := combinations.Combination{Type: a.Type, Cards: slices.Clone(a.Cards)}
	beforeB := combinations.Combination{Type: b.Type, Cards: slices.Clone(b.Cards)}
	_, err := combinations.Compare(a, b, rules)
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Errorf("Compare(%+v, %+v) error = %v, want a descriptive error", beforeA, beforeB, err)
	}
	unchanged(t, "first input", a, beforeA)
	unchanged(t, "second input", b, beforeB)
}

func TestCompareSmallHands(t *testing.T) {
	triplets := combinations.Rules{AllowTriplets: true}
	cases := []struct {
		name  string
		a, b  []cards.Card
		rules combinations.Rules
		want  int
	}{
		{"single rank outranks suit", []cards.Card{card(cards.Two, cards.Diamonds)}, []cards.Card{card(cards.Ace, cards.Spades)}, combinations.Rules{}, 1},
		{"single equal rank uses suit", []cards.Card{card(cards.Nine, cards.Clubs)}, []cards.Card{card(cards.Nine, cards.Hearts)}, combinations.Rules{}, -1},
		{"pair rank outranks suit", []cards.Card{card(cards.Eight, cards.Hearts), card(cards.Eight, cards.Spades)}, []cards.Card{card(cards.Nine, cards.Diamonds), card(cards.Nine, cards.Clubs)}, combinations.Rules{}, -1},
		{"pair highest suit", []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Spades)}, []cards.Card{card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts)}, combinations.Rules{}, 1},
		{"pair lower suit ignored", []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Hearts)}, []cards.Card{card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts)}, combinations.Rules{}, 0},
		{"triplet rank", []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Spades)}, []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts)}, triplets, -1},
		{"triplet suits ignored", []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Spades)}, []cards.Card{card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Seven, cards.Spades)}, triplets, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := play(t, tc.rules, tc.a...)
			b := play(t, tc.rules, tc.b...)
			compareWant(t, a, b, tc.rules, tc.want)
			if tc.want != 0 {
				compareWant(t, b, a, tc.rules, -tc.want)
			}
		})
	}
}

func TestCompareFiveCardTypeOrder(t *testing.T) {
	// Intrinsic strengths run against category order at each boundary.
	hands := []struct {
		name  string
		cards []cards.Card
	}{
		{"straight", []cards.Card{card(cards.Two, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Five, cards.Spades), card(cards.Six, cards.Diamonds)}},
		{"flush", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Seven, cards.Diamonds), card(cards.Nine, cards.Diamonds), card(cards.Jack, cards.Diamonds)}},
		{"full house", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs)}},
		{"four of a kind", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Three, cards.Spades), card(cards.Four, cards.Diamonds)}},
		{"straight flush", []cards.Card{card(cards.Ace, cards.Clubs), card(cards.Two, cards.Clubs), card(cards.Three, cards.Clubs), card(cards.Four, cards.Clubs), card(cards.Five, cards.Clubs)}},
	}
	for i := 0; i+1 < len(hands); i++ {
		t.Run(hands[i].name+" below "+hands[i+1].name, func(t *testing.T) {
			a := play(t, combinations.Rules{}, hands[i].cards...)
			b := play(t, combinations.Rules{}, hands[i+1].cards...)
			compareWant(t, a, b, combinations.Rules{}, -1)
			compareWant(t, b, a, combinations.Rules{}, 1)
		})
	}
}

func TestCompareStraightSequenceOrderAndTies(t *testing.T) {
	sequences := []struct {
		name  string
		ranks [5]cards.Rank
	}{
		{"A-2-3-4-5", [5]cards.Rank{cards.Ace, cards.Two, cards.Three, cards.Four, cards.Five}},
		{"3-4-5-6-7", [5]cards.Rank{cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven}},
		{"4-5-6-7-8", [5]cards.Rank{cards.Four, cards.Five, cards.Six, cards.Seven, cards.Eight}},
		{"5-6-7-8-9", [5]cards.Rank{cards.Five, cards.Six, cards.Seven, cards.Eight, cards.Nine}},
		{"6-7-8-9-10", [5]cards.Rank{cards.Six, cards.Seven, cards.Eight, cards.Nine, cards.Ten}},
		{"7-8-9-10-J", [5]cards.Rank{cards.Seven, cards.Eight, cards.Nine, cards.Ten, cards.Jack}},
		{"8-9-10-J-Q", [5]cards.Rank{cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen}},
		{"9-10-J-Q-K", [5]cards.Rank{cards.Nine, cards.Ten, cards.Jack, cards.Queen, cards.King}},
		{"10-J-Q-K-A", [5]cards.Rank{cards.Ten, cards.Jack, cards.Queen, cards.King, cards.Ace}},
		{"2-3-4-5-6", [5]cards.Rank{cards.Two, cards.Three, cards.Four, cards.Five, cards.Six}},
	}
	mixed := [5]cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades, cards.Diamonds}
	flush := [5]cards.Suit{cards.Clubs, cards.Clubs, cards.Clubs, cards.Clubs, cards.Clubs}
	for _, kind := range []struct {
		name  string
		suits [5]cards.Suit
	}{{"straight", mixed}, {"straight flush", flush}} {
		t.Run(kind.name, func(t *testing.T) {
			for i := 0; i+1 < len(sequences); i++ {
				t.Run(sequences[i].name+" below "+sequences[i+1].name, func(t *testing.T) {
					a := play(t, combinations.Rules{}, rankCards(sequences[i].ranks, kind.suits)...)
					b := play(t, combinations.Rules{}, rankCards(sequences[i+1].ranks, kind.suits)...)
					compareWant(t, a, b, combinations.Rules{}, -1)
					compareWant(t, b, a, combinations.Rules{}, 1)
				})
			}
		})
	}

	ties := []struct {
		name string
		a, b []cards.Card
		want int
	}{
		{"lowest sequence uses two suit", []cards.Card{card(cards.Ace, cards.Spades), card(cards.Two, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Four, cards.Diamonds), card(cards.Five, cards.Hearts)}, []cards.Card{card(cards.Ace, cards.Diamonds), card(cards.Two, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Four, cards.Spades), card(cards.Five, cards.Diamonds)}, -1},
		{"highest sequence uses two suit", []cards.Card{card(cards.Two, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Five, cards.Diamonds), card(cards.Six, cards.Spades)}, []cards.Card{card(cards.Two, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Four, cards.Diamonds), card(cards.Five, cards.Spades), card(cards.Six, cards.Diamonds)}, -1},
		{"ordinary sequence uses high card suit", []cards.Card{card(cards.Three, cards.Spades), card(cards.Four, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Six, cards.Hearts), card(cards.Seven, cards.Clubs)}, []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Seven, cards.Hearts)}, -1},
		{"lower cards ignored", []cards.Card{card(cards.Three, cards.Spades), card(cards.Four, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Six, cards.Diamonds), card(cards.Seven, cards.Hearts)}, []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Seven, cards.Hearts)}, 0},
		{"straight flush suit", []cards.Card{card(cards.Three, cards.Clubs), card(cards.Four, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Six, cards.Clubs), card(cards.Seven, cards.Clubs)}, []cards.Card{card(cards.Three, cards.Hearts), card(cards.Four, cards.Hearts), card(cards.Five, cards.Hearts), card(cards.Six, cards.Hearts), card(cards.Seven, cards.Hearts)}, -1},
	}
	for _, tc := range ties {
		t.Run(tc.name, func(t *testing.T) {
			a := play(t, combinations.Rules{}, tc.a...)
			b := play(t, combinations.Rules{}, tc.b...)
			compareWant(t, a, b, combinations.Rules{}, tc.want)
		})
	}
}

func TestCompareFiveCardTieBreaks(t *testing.T) {
	cases := []struct {
		name string
		a, b []cards.Card
		want int
	}{
		{"flush top rank before suit", []cards.Card{card(cards.Ace, cards.Diamonds), card(cards.Three, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Seven, cards.Diamonds), card(cards.Nine, cards.Diamonds)}, []cards.Card{card(cards.King, cards.Spades), card(cards.Queen, cards.Spades), card(cards.Ten, cards.Spades), card(cards.Six, cards.Spades), card(cards.Three, cards.Spades)}, 1},
		{"flush top suit before lower rank", []cards.Card{card(cards.Ace, cards.Hearts), card(cards.Three, cards.Hearts), card(cards.Five, cards.Hearts), card(cards.Seven, cards.Hearts), card(cards.Nine, cards.Hearts)}, []cards.Card{card(cards.Ace, cards.Clubs), card(cards.King, cards.Clubs), card(cards.Queen, cards.Clubs), card(cards.Jack, cards.Clubs), card(cards.Nine, cards.Clubs)}, 1},
		{"flush first differing lower rank", []cards.Card{card(cards.Ace, cards.Hearts), card(cards.King, cards.Hearts), card(cards.Queen, cards.Hearts), card(cards.Seven, cards.Hearts), card(cards.Three, cards.Hearts)}, []cards.Card{card(cards.Ace, cards.Hearts), card(cards.King, cards.Hearts), card(cards.Jack, cards.Hearts), card(cards.Nine, cards.Hearts), card(cards.Five, cards.Hearts)}, 1},
		{"full house triplet rank", []cards.Card{card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Two, cards.Diamonds), card(cards.Two, cards.Clubs)}, []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs)}, -1},
		{"full house pair and suits ignored", []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Two, cards.Diamonds), card(cards.Two, cards.Clubs)}, []cards.Card{card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Seven, cards.Spades), card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs)}, 0},
		{"four matching rank", []cards.Card{card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Four, cards.Spades), card(cards.Two, cards.Spades)}, []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Five, cards.Spades), card(cards.Three, cards.Diamonds)}, -1},
		{"four of a kind kicker ignored", []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts), card(cards.Eight, cards.Spades), card(cards.Three, cards.Diamonds)}, []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts), card(cards.Eight, cards.Spades), card(cards.Two, cards.Spades)}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := play(t, combinations.Rules{}, tc.a...)
			b := play(t, combinations.Rules{}, tc.b...)
			compareWant(t, a, b, combinations.Rules{}, tc.want)
			if tc.want != 0 {
				compareWant(t, b, a, combinations.Rules{}, -tc.want)
			}
		})
	}
}

func TestCompareRejectsInvalidInputsAndUsesRulesPerCall(t *testing.T) {
	validSingle := play(t, combinations.Rules{}, card(cards.Seven, cards.Diamonds))
	validPair := play(t, combinations.Rules{}, card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs))
	validFive := play(t, combinations.Rules{}, card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Seven, cards.Diamonds))
	cases := []struct {
		name  string
		bad   combinations.Combination
		peer  combinations.Combination
		rules combinations.Rules
	}{
		{"nil cards", combinations.Combination{Type: combinations.Single}, validSingle, combinations.Rules{}},
		{"empty cards", combinations.Combination{Type: combinations.Single, Cards: []cards.Card{}}, validSingle, combinations.Rules{}},
		{"unsupported count", combinations.Combination{Type: combinations.FourOfAKind, Cards: []cards.Card{card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Four, cards.Spades)}}, validFive, combinations.Rules{}},
		{"invalid rank", combinations.Combination{Type: combinations.Single, Cards: []cards.Card{card(0, cards.Diamonds)}}, validSingle, combinations.Rules{}},
		{"invalid suit", combinations.Combination{Type: combinations.Single, Cards: []cards.Card{card(cards.Seven, cards.Spades+1)}}, validSingle, combinations.Rules{}},
		{"duplicate within play", combinations.Combination{Type: combinations.Pair, Cards: []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Diamonds)}}, validPair, combinations.Rules{}},
		{"illegal pair", combinations.Combination{Type: combinations.Pair, Cards: []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Eight, cards.Clubs)}}, validPair, combinations.Rules{}},
		{"illegal five cards", combinations.Combination{Type: combinations.Straight, Cards: []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Nine, cards.Spades), card(cards.Jack, cards.Diamonds)}}, validFive, combinations.Rules{}},
		{"Invalid declared type", combinations.Combination{Type: combinations.Invalid, Cards: []cards.Card{card(cards.Seven, cards.Diamonds)}}, validSingle, combinations.Rules{}},
		{"unknown declared type", combinations.Combination{Type: combinations.Type(255), Cards: []cards.Card{card(cards.Seven, cards.Diamonds)}}, validSingle, combinations.Rules{}},
		{"declared type disagrees with valid cards", combinations.Combination{Type: combinations.Single, Cards: []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs)}}, validPair, combinations.Rules{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compareError(t, tc.bad, tc.peer, tc.rules)
			compareError(t, tc.peer, tc.bad, tc.rules)
		})
	}
	compareError(t, validSingle, validPair, combinations.Rules{})
	compareError(t, validPair, validSingle, combinations.Rules{})

	triplet := play(t, combinations.Rules{AllowTriplets: true}, card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts))
	higherTriplet := play(t, combinations.Rules{AllowTriplets: true}, card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts))
	fullHouse := play(t, combinations.Rules{}, card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs))
	compareError(t, triplet, higherTriplet, combinations.Rules{})
	compareWant(t, triplet, higherTriplet, combinations.Rules{AllowTriplets: true}, -1)
	compareWant(t, fullHouse, fullHouse, combinations.Rules{}, 0)
	compareError(t, higherTriplet, triplet, combinations.Rules{})
	compareWant(t, higherTriplet, triplet, combinations.Rules{AllowTriplets: true}, 1)
	compareWant(t, fullHouse, fullHouse, combinations.Rules{AllowTriplets: true}, 0)
}

func TestCompareOverlapOrderAndPreservation(t *testing.T) {
	single := play(t, combinations.Rules{}, card(cards.Seven, cards.Diamonds))
	compareWant(t, single, single, combinations.Rules{}, 0)
	flush := play(t, combinations.Rules{}, card(cards.Three, cards.Hearts), card(cards.Five, cards.Hearts), card(cards.Seven, cards.Hearts), card(cards.Nine, cards.Hearts), card(cards.Jack, cards.Hearts))
	compareWant(t, flush, flush, combinations.Rules{}, 0)
	straightFlush := play(t, combinations.Rules{}, card(cards.Three, cards.Clubs), card(cards.Four, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Six, cards.Clubs), card(cards.Seven, cards.Clubs))
	compareWant(t, straightFlush, straightFlush, combinations.Rules{}, 0)

	cases := []struct {
		name string
		a, b []cards.Card
		want int
	}{
		{"straight", []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Seven, cards.Diamonds)}, []cards.Card{card(cards.Four, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Six, cards.Hearts), card(cards.Seven, cards.Spades), card(cards.Eight, cards.Diamonds)}, -1},
		{"flush", []cards.Card{card(cards.Three, cards.Hearts), card(cards.Five, cards.Hearts), card(cards.Seven, cards.Hearts), card(cards.Nine, cards.Hearts), card(cards.Jack, cards.Hearts)}, []cards.Card{card(cards.Three, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Seven, cards.Clubs), card(cards.Nine, cards.Clubs), card(cards.Jack, cards.Clubs)}, 1},
		{"full house with overlap", []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs)}, []cards.Card{card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts), card(cards.Seven, cards.Spades), card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs)}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := play(t, combinations.Rules{}, tc.a...)
			b := play(t, combinations.Rules{}, tc.b...)
			compareWant(t, a, b, combinations.Rules{}, tc.want)
			slices.Reverse(a.Cards)
			compareWant(t, a, b, combinations.Rules{}, tc.want)
			slices.Reverse(a.Cards)
			slices.Reverse(b.Cards)
			compareWant(t, a, b, combinations.Rules{}, tc.want)
		})
	}
}
