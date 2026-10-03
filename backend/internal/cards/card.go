package cards

// Rank is a card's value in ascending Big 2 order.
type Rank uint8

const (
	Three Rank = iota + 1
	Four
	Five
	Six
	Seven
	Eight
	Nine
	Ten
	Jack
	Queen
	King
	Ace
	Two
)

// Suit is a card's suit in ascending Big 2 order.
type Suit uint8

const (
	Diamonds Suit = iota + 1
	Clubs
	Hearts
	Spades
)

// Card has one rank and one suit.
type Card struct {
	Rank Rank
	Suit Suit
}

// Compare orders valid cards by rank, then suit. It returns -1, 0, or 1.
// Both cards must have valid ranks and suits.
func Compare(a, b Card) int {
	if a.Rank < b.Rank {
		return -1
	}
	if a.Rank > b.Rank {
		return 1
	}
	if a.Suit < b.Suit {
		return -1
	}
	if a.Suit > b.Suit {
		return 1
	}
	return 0
}
