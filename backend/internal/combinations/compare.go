package combinations

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"big2online/backend/internal/cards"
)

// ErrCardCountMismatch reports that Compare was given plays of different sizes.
var ErrCardCountMismatch = errors.New("plays have different card counts")

// Compare orders two legal plays under rules, returning -1, 0, or 1.
// It rejects invalid plays and plays with different card counts.
func Compare(a, b Combination, rules Rules) (int, error) {
	first, err := Classify(a.Cards, rules)
	if err != nil {
		return 0, fmt.Errorf("first play: %w", err)
	}
	if first.Type != a.Type {
		return 0, fmt.Errorf("first play declares type %d, but its cards have type %d", a.Type, first.Type)
	}
	second, err := Classify(b.Cards, rules)
	if err != nil {
		return 0, fmt.Errorf("second play: %w", err)
	}
	if second.Type != b.Type {
		return 0, fmt.Errorf("second play declares type %d, but its cards have type %d", b.Type, second.Type)
	}
	if len(first.Cards) != len(second.Cards) {
		return 0, fmt.Errorf("%w: %d and %d", ErrCardCountMismatch, len(first.Cards), len(second.Cards))
	}

	if first.Type != second.Type {
		return cmp.Compare(first.Type, second.Type), nil
	}

	switch first.Type {
	case Single:
		return cards.Compare(first.Cards[0], second.Cards[0]), nil
	case Pair:
		if result := cmp.Compare(first.Cards[0].Rank, second.Cards[0].Rank); result != 0 {
			return result, nil
		}
		return cmp.Compare(highestSuit(first.Cards), highestSuit(second.Cards)), nil
	case Triplet:
		return cmp.Compare(first.Cards[0].Rank, second.Cards[0].Rank), nil
	case Straight, StraightFlush:
		if result := cmp.Compare(straightOrder(first.Cards), straightOrder(second.Cards)); result != 0 {
			return result, nil
		}
		return cmp.Compare(straightTieSuit(first.Cards), straightTieSuit(second.Cards)), nil
	case Flush:
		slices.SortFunc(first.Cards, func(a, b cards.Card) int { return cards.Compare(b, a) })
		slices.SortFunc(second.Cards, func(a, b cards.Card) int { return cards.Compare(b, a) })
		for i := range first.Cards {
			if result := cards.Compare(first.Cards[i], second.Cards[i]); result != 0 {
				return result, nil
			}
		}
		return 0, nil
	case FullHouse:
		return cmp.Compare(rankWithCount(first.Cards, 3), rankWithCount(second.Cards, 3)), nil
	case FourOfAKind:
		return cmp.Compare(rankWithCount(first.Cards, 4), rankWithCount(second.Cards, 4)), nil
	}
	return 0, fmt.Errorf("unsupported combination type %d", first.Type)
}

func highestSuit(hand []cards.Card) cards.Suit {
	var highest cards.Suit
	for _, card := range hand {
		if card.Suit > highest {
			highest = card.Suit
		}
	}
	return highest
}

// straightOrder ranks the two sequences containing a 2 outside the ordinary windows.
func straightOrder(hand []cards.Card) int {
	var high cards.Rank
	for _, card := range hand {
		if card.Rank > high {
			high = card.Rank
		}
	}
	if high != cards.Two {
		return int(high)
	}
	for _, card := range hand {
		if card.Rank == cards.Six {
			return int(cards.Two)
		}
	}
	return 0 // A-2-3-4-5 is the lowest sequence.
}

func straightTieSuit(hand []cards.Card) cards.Suit {
	highest := hand[0]
	for _, card := range hand[1:] {
		if cards.Compare(card, highest) > 0 {
			highest = card
		}
	}
	return highest.Suit
}

func rankWithCount(hand []cards.Card, want int) cards.Rank {
	for _, card := range hand {
		count := 0
		for _, other := range hand {
			if card.Rank == other.Rank {
				count++
			}
		}
		if count == want {
			return card.Rank
		}
	}
	return 0 // Classify has already proved this group exists.
}
