package cards_test

import (
	"math/rand/v2"
	"slices"
	"testing"

	"big2online/backend/internal/cards"
)

var ranks = []cards.Rank{
	cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven,
	cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen,
	cards.King, cards.Ace, cards.Two,
}

var suits = []cards.Suit{
	cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades,
}

// orderedDeck is an independent, fixed fixture. It never calls NewDeck.
func orderedDeck() []cards.Card {
	deck := make([]cards.Card, 0, 52)
	for _, rank := range ranks {
		for _, suit := range suits {
			deck = append(deck, cards.Card{Rank: rank, Suit: suit})
		}
	}
	return deck
}

func sameCards(a, b []cards.Card) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[cards.Card]int, len(a))
	for _, card := range a {
		counts[card]++
	}
	for _, card := range b {
		counts[card]--
	}
	for _, count := range counts {
		if count != 0 {
			return false
		}
	}
	return true
}

func TestNewDeckCompleteOrderedAndIndependent(t *testing.T) {
	want := orderedDeck()
	first := cards.NewDeck()
	second := cards.NewDeck()

	if !slices.Equal(first, want) {
		t.Fatalf("NewDeck() = %v, want all 52 cards in rank-then-suit order: %v", first, want)
	}
	if !slices.Equal(second, want) {
		t.Fatalf("second NewDeck() = %v, want %v", second, want)
	}
	unique := make(map[cards.Card]struct{}, len(first))
	for _, card := range first {
		if card.Rank == 0 || card.Suit == 0 {
			t.Errorf("NewDeck() contains an invalid zero rank or suit: %v", card)
		}
		unique[card] = struct{}{}
	}
	if len(unique) != 52 {
		t.Errorf("NewDeck() contains %d unique cards, want 52", len(unique))
	}

	first[0] = cards.Card{}
	if !slices.Equal(second, want) {
		t.Errorf("changing one NewDeck result changed another: %v", second)
	}
}

func TestCompareRankThenSuit(t *testing.T) {
	for i := 0; i+1 < len(ranks); i++ {
		lower := cards.Card{Rank: ranks[i], Suit: cards.Spades}
		higher := cards.Card{Rank: ranks[i+1], Suit: cards.Diamonds}
		if got := cards.Compare(lower, higher); got != -1 {
			t.Errorf("Compare(%v, %v) = %d, want -1", lower, higher, got)
		}
		if got := cards.Compare(higher, lower); got != 1 {
			t.Errorf("Compare(%v, %v) = %d, want 1", higher, lower, got)
		}
	}

	for i := 0; i+1 < len(suits); i++ {
		lower := cards.Card{Rank: cards.Ace, Suit: suits[i]}
		higher := cards.Card{Rank: cards.Ace, Suit: suits[i+1]}
		if got := cards.Compare(lower, higher); got != -1 {
			t.Errorf("Compare(%v, %v) = %d, want -1", lower, higher, got)
		}
		if got := cards.Compare(higher, lower); got != 1 {
			t.Errorf("Compare(%v, %v) = %d, want 1", higher, lower, got)
		}
	}

	card := cards.Card{Rank: cards.Two, Suit: cards.Spades}
	if got := cards.Compare(card, card); got != 0 {
		t.Errorf("Compare(%v, itself) = %d, want 0", card, got)
	}
}

func TestDealFixedOrderAndIndependentHands(t *testing.T) {
	deck := orderedDeck()
	wantDeck := slices.Clone(deck)
	hands, err := cards.Deal(deck)
	if err != nil {
		t.Fatalf("Deal(valid deck): %v", err)
	}
	if !slices.Equal(deck, wantDeck) {
		t.Fatalf("Deal changed its input: %v", deck)
	}

	for seat := range hands {
		if len(hands[seat]) != 13 {
			t.Fatalf("seat %d received %d cards, want 13", seat, len(hands[seat]))
		}
		for position, got := range hands[seat] {
			want := wantDeck[seat+4*position]
			if got != want {
				t.Errorf("seat %d card %d = %v, want %v", seat, position, got, want)
			}
		}
	}
	if t.Failed() {
		return
	}

	secondHands, err := cards.Deal(deck)
	if err != nil {
		t.Fatalf("second Deal(valid deck): %v", err)
	}
	secondHands[0][1] = cards.Card{}
	if hands[0][1] != wantDeck[4] {
		t.Error("changing a later Deal result changed an earlier result")
	}

	hands[0][0] = cards.Card{}
	if secondHands[0][0] != wantDeck[0] {
		t.Error("changing an earlier Deal result changed a later result")
	}
	if !slices.Equal(deck, wantDeck) {
		t.Errorf("changing a hand changed the input deck")
	}
	for seat := 1; seat < len(hands); seat++ {
		for position, got := range hands[seat] {
			if want := wantDeck[seat+4*position]; got != want {
				t.Errorf("changing seat 0 changed seat %d card %d to %v", seat, position, got)
			}
		}
	}

	deck[1] = cards.Card{}
	if hands[1][0] != wantDeck[1] {
		t.Errorf("changing the input changed seat 1 card 0 to %v", hands[1][0])
	}

	_ = append(hands[0], cards.Card{})
	for seat := 1; seat < len(hands); seat++ {
		for position, got := range hands[seat] {
			if want := wantDeck[seat+4*position]; got != want {
				t.Errorf("appending to seat 0 changed seat %d card %d to %v", seat, position, got)
			}
		}
	}
}

func TestShufflePreservesCardsAndUsesSeededGenerator(t *testing.T) {
	deck := orderedDeck()
	wantDeck := slices.Clone(deck)
	seeds := [][2]uint64{{1, 2}, {3, 4}, {5, 6}, {7, 8}}
	var firstOrder []cards.Card
	sawDifferentOrder := false
	sawChangedOrder := false

	for _, seed := range seeds {
		rng := rand.New(rand.NewPCG(seed[0], seed[1]))
		shuffled, err := cards.Shuffle(deck, rng)
		if err != nil {
			t.Fatalf("Shuffle(valid deck, seed %v): %v", seed, err)
		}
		if !sameCards(shuffled, wantDeck) {
			t.Errorf("Shuffle(seed %v) did not preserve the 52-card set: %v", seed, shuffled)
		}
		if !slices.Equal(deck, wantDeck) {
			t.Fatalf("Shuffle(seed %v) changed its input", seed)
		}

		replay, err := cards.Shuffle(deck, rand.New(rand.NewPCG(seed[0], seed[1])))
		if err != nil {
			t.Fatalf("Shuffle(valid deck, repeated seed %v): %v", seed, err)
		}
		if !slices.Equal(shuffled, replay) {
			t.Errorf("Shuffle(seed %v) was not repeatable", seed)
		}
		if rng.Uint64() == rand.New(rand.NewPCG(seed[0], seed[1])).Uint64() {
			t.Errorf("Shuffle(seed %v) did not advance its supplied generator", seed)
		}
		if !slices.Equal(shuffled, wantDeck) {
			sawChangedOrder = true
		}
		if firstOrder == nil {
			firstOrder = slices.Clone(shuffled)
		} else if !slices.Equal(shuffled, firstOrder) {
			sawDifferentOrder = true
		}
	}
	if !sawChangedOrder {
		t.Error("all fixed seeds returned the original order")
	}
	if !sawDifferentOrder {
		t.Error("all fixed seeds returned the same order")
	}

	shuffled, err := cards.Shuffle(deck, rand.New(rand.NewPCG(11, 12)))
	if err != nil {
		t.Fatalf("Shuffle(valid deck) for storage check: %v", err)
	}
	wantShuffled := slices.Clone(shuffled)
	secondShuffle, err := cards.Shuffle(deck, rand.New(rand.NewPCG(11, 12)))
	if err != nil {
		t.Fatalf("second Shuffle(valid deck) for storage check: %v", err)
	}
	secondShuffle[1] = cards.Card{}
	if shuffled[1] != wantShuffled[1] {
		t.Error("changing a later Shuffle result changed an earlier result")
	}

	shuffled[0] = cards.Card{}
	if secondShuffle[0] != wantShuffled[0] {
		t.Error("changing an earlier Shuffle result changed a later result")
	}
	if !slices.Equal(deck, wantDeck) {
		t.Error("changing shuffled output changed its input")
	}
	shuffled[0] = wantShuffled[0]
	deck[1] = cards.Card{}
	if !slices.Equal(shuffled, wantShuffled) {
		t.Error("changing input changed shuffled output")
	}
}

func TestInvalidDecksAndMissingGeneratorReturnNoResult(t *testing.T) {
	valid := orderedDeck()
	duplicate := slices.Clone(valid)
	duplicate[1] = duplicate[0]
	zeroRank := slices.Clone(valid)
	zeroRank[0].Rank = 0
	highRank := slices.Clone(valid)
	highRank[0].Rank = 14
	zeroSuit := slices.Clone(valid)
	zeroSuit[0].Suit = 0
	highSuit := slices.Clone(valid)
	highSuit[0].Suit = 5

	cases := []struct {
		name string
		deck []cards.Card
	}{
		{name: "nil", deck: nil},
		{name: "empty", deck: []cards.Card{}},
		{name: "short", deck: slices.Clone(valid[:51])},
		{name: "long", deck: append(slices.Clone(valid), valid[0])},
		{name: "duplicate", deck: duplicate},
		{name: "zero rank", deck: zeroRank},
		{name: "high rank", deck: highRank},
		{name: "zero suit", deck: zeroSuit},
		{name: "high suit", deck: highSuit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.deck)
			shuffled, err := cards.Shuffle(tc.deck, rand.New(rand.NewPCG(1, 2)))
			if err == nil || shuffled != nil {
				t.Errorf("Shuffle(invalid deck) = (%v, %v), want (nil, error)", shuffled, err)
			}
			if !slices.Equal(tc.deck, before) {
				t.Error("Shuffle changed invalid input")
			}

			hands, err := cards.Deal(tc.deck)
			if err == nil {
				t.Error("Deal(invalid deck) returned no error")
			}
			for seat, hand := range hands {
				if hand != nil {
					t.Errorf("Deal(invalid deck) returned partial hand for seat %d: %v", seat, hand)
				}
			}
			if !slices.Equal(tc.deck, before) {
				t.Error("Deal changed invalid input")
			}
		})
	}

	before := slices.Clone(valid)
	shuffled, err := cards.Shuffle(valid, nil)
	if err == nil || shuffled != nil {
		t.Errorf("Shuffle(valid deck, nil generator) = (%v, %v), want (nil, error)", shuffled, err)
	}
	if !slices.Equal(valid, before) {
		t.Error("Shuffle with nil generator changed its input")
	}
}
