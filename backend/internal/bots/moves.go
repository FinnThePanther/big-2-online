// Package bots chooses moves for computer players from a player's own view.
package bots

import (
	"slices"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// playSizes lists the card counts of every legal play, in listing order.
var playSizes = [...]int{1, 2, 3, 5}

// LegalMoves lists every legal action for view.Seat. It lists none when the
// game is complete or it is not view.Seat's turn.
//
// Pass comes first when legal. Plays follow, grouped by card count and, within
// a count, in lexicographic order of positions in the ascending hand. A seat
// that already passed this trick may only pass.
func LegalMoves(view game.PlayerView) []game.Action {
	if view.Complete || view.Turn != view.Seat {
		return nil
	}

	responding := view.CurrentPlay.Type != combinations.Invalid
	var moves []game.Action
	if responding {
		moves = append(moves, game.Action{Kind: game.Pass, Seat: view.Seat})
		if view.Passed[view.Seat] {
			return moves
		}
	}

	hand := slices.Clone(view.Hand)
	slices.SortFunc(hand, cards.Compare)
	threeOfDiamonds := cards.Card{Rank: cards.Three, Suit: cards.Diamonds}

	for _, size := range playSizes {
		if responding && size != len(view.CurrentPlay.Cards) {
			continue
		}
		forEachSubset(hand, size, func(selected []cards.Card) {
			if view.Opening && !slices.Contains(selected, threeOfDiamonds) {
				return
			}
			play, err := combinations.Classify(selected, view.Rules)
			if err != nil {
				return
			}
			if responding {
				if strength, err := combinations.Compare(play, view.CurrentPlay, view.Rules); err != nil || strength != 1 {
					return
				}
			}
			moves = append(moves, game.Action{Kind: game.Play, Seat: view.Seat, Cards: play.Cards})
		})
	}
	return moves
}

// forEachSubset calls visit with every size-card subset of hand in
// lexicographic order of positions. visit must not keep its argument.
func forEachSubset(hand []cards.Card, size int, visit func([]cards.Card)) {
	selected := make([]cards.Card, 0, size)
	var extend func(from int)
	extend = func(from int) {
		if len(selected) == size {
			visit(selected)
			return
		}
		for i := from; i <= len(hand)-(size-len(selected)); i++ {
			selected = append(selected, hand[i])
			extend(i + 1)
			selected = selected[:len(selected)-1]
		}
	}
	extend(0)
}
