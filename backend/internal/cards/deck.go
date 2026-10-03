package cards

import (
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- The caller chooses the random source. Seeds make tests repeatable. Game setup chooses live-game entropy.
)

// NewDeck returns all standard cards in ascending rank and suit order.
func NewDeck() []Card {
	deck := make([]Card, 0, 52)
	for rank := Three; rank <= Two; rank++ {
		for suit := Diamonds; suit <= Spades; suit++ {
			deck = append(deck, Card{Rank: rank, Suit: suit})
		}
	}
	return deck
}

// Shuffle returns a shuffled copy of a complete deck using rng.
func Shuffle(deck []Card, rng *rand.Rand) ([]Card, error) {
	if err := validateDeck(deck); err != nil {
		return nil, err
	}
	if rng == nil {
		return nil, fmt.Errorf("shuffle requires a random generator")
	}

	shuffled := append([]Card(nil), deck...)
	rng.Shuffle(len(shuffled), func(i, j int) {
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	})
	return shuffled, nil
}

// Deal returns four independent hands in seat order from a complete deck.
func Deal(deck []Card) ([4][]Card, error) {
	var hands [4][]Card
	if err := validateDeck(deck); err != nil {
		return hands, err
	}

	for seat := range hands {
		hands[seat] = make([]Card, 13)
		for position := range hands[seat] {
			hands[seat][position] = deck[seat+4*position]
		}
	}
	return hands, nil
}

func validateDeck(deck []Card) error {
	if len(deck) != 52 {
		return fmt.Errorf("deck has %d cards, want 52", len(deck))
	}

	seen := make(map[Card]bool, 52)
	for i, card := range deck {
		if card.Rank < Three || card.Rank > Two {
			return fmt.Errorf("card at index %d has invalid rank %d", i, card.Rank)
		}
		if card.Suit < Diamonds || card.Suit > Spades {
			return fmt.Errorf("card at index %d has invalid suit %d", i, card.Suit)
		}
		if seen[card] {
			return fmt.Errorf("duplicate card at index %d: rank %d, suit %d", i, card.Rank, card.Suit)
		}
		seen[card] = true
	}
	return nil
}
