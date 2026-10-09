package combinations

import (
	"errors"
	"fmt"

	"big2online/backend/internal/cards"
)

// Type identifies a legal combination, or Invalid for no combination.
type Type uint8

const (
	Invalid Type = iota
	Single
	Pair
	Triplet
	Straight
	Flush
	FullHouse
	FourOfAKind
	StraightFlush
)

// Classify failures wrap exactly one of these so callers can tell causes apart.
var (
	ErrInvalidCardCount = errors.New("invalid card count")
	ErrTripletsDisabled = errors.New("standalone triplets are disabled")
	ErrNotACombination  = errors.New("selected cards do not form a legal combination")
)

// Rules supplies the rule settings for one classification call.
type Rules struct {
	AllowTriplets bool
}

// Combination contains a legal type and its cards in supplied order.
type Combination struct {
	Type  Type
	Cards []cards.Card
}

// Classify identifies a legal selection under rules and copies its cards.
// Invalid selections return an empty combination and an error.
func Classify(selected []cards.Card, rules Rules) (Combination, error) {
	switch len(selected) {
	case 1, 2, 3, 5:
	default:
		return Combination{}, fmt.Errorf("%w: selection has %d cards; want 1, 2, 3, or 5", ErrInvalidCardCount, len(selected))
	}

	var rankCounts [cards.Two + 1]int
	seen := make(map[cards.Card]bool, len(selected))
	oneSuit := true
	for i, card := range selected {
		if card.Rank < cards.Three || card.Rank > cards.Two {
			return Combination{}, fmt.Errorf("%w: card at index %d has invalid rank %d", ErrNotACombination, i, card.Rank)
		}
		if card.Suit < cards.Diamonds || card.Suit > cards.Spades {
			return Combination{}, fmt.Errorf("%w: card at index %d has invalid suit %d", ErrNotACombination, i, card.Suit)
		}
		if seen[card] {
			return Combination{}, fmt.Errorf("%w: duplicate card at index %d: rank %d, suit %d", ErrNotACombination, i, card.Rank, card.Suit)
		}
		seen[card] = true
		rankCounts[card.Rank]++
		if card.Suit != selected[0].Suit {
			oneSuit = false
		}
	}

	var kind Type
	switch len(selected) {
	case 1:
		kind = Single
	case 2:
		if selected[0].Rank == selected[1].Rank {
			kind = Pair
		}
	case 3:
		if selected[0].Rank == selected[1].Rank && selected[1].Rank == selected[2].Rank {
			if !rules.AllowTriplets {
				return Combination{}, ErrTripletsDisabled
			}
			kind = Triplet
		}
	case 5:
		var pairs, triplets, fours int
		for _, count := range rankCounts {
			switch count {
			case 2:
				pairs++
			case 3:
				triplets++
			case 4:
				fours++
			}
		}
		switch {
		case fours == 1:
			kind = FourOfAKind
		case triplets == 1 && pairs == 1:
			kind = FullHouse
		case isStraight(rankCounts) && oneSuit:
			kind = StraightFlush
		case oneSuit:
			kind = Flush
		case isStraight(rankCounts):
			kind = Straight
		}
	}
	if kind == Invalid {
		return Combination{}, ErrNotACombination
	}
	return Combination{Type: kind, Cards: append([]cards.Card(nil), selected...)}, nil
}

func isStraight(counts [cards.Two + 1]int) bool {
	for _, count := range counts {
		if count > 1 {
			return false
		}
	}
	for start := cards.Three; start <= cards.Ten; start++ {
		if counts[start] == 1 && counts[start+1] == 1 && counts[start+2] == 1 && counts[start+3] == 1 && counts[start+4] == 1 {
			return true
		}
	}
	return counts[cards.Two] == 1 && (counts[cards.Three] == 1 && counts[cards.Four] == 1 && counts[cards.Five] == 1 &&
		(counts[cards.Six] == 1 || counts[cards.Ace] == 1))
}
