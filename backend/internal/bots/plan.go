package bots

import (
	"fmt"
	"math/bits"
	"slices"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// dangerCount is the largest public hand size that puts an opponent in danger.
const dangerCount = 2

// holdTwosAbove is the plan size above which Hard holds back a response that
// contains a 2.
const holdTwosAbove = 2

// opponentInDanger reports whether any active opponent holds dangerCount cards or fewer.
func opponentInDanger(view game.PlayerView) bool {
	for seat, count := range view.HandCounts {
		if seat != view.Seat && count > 0 && count <= dangerCount {
			return true
		}
	}
	return false
}

func isTwo(card cards.Card) bool { return card.Rank == cards.Two }

// weakestAction returns the weakest of plays, which must share a card count and
// be legal. The earliest listed play wins a tie.
func weakestAction(plays []game.Action, rules combinations.Rules) (game.Action, error) {
	best := plays[0]
	bestPlay, err := combinations.Classify(best.Cards, rules)
	if err != nil {
		return game.Action{}, fmt.Errorf("classify listed play: %w", err)
	}
	for _, candidate := range plays[1:] {
		play, err := combinations.Classify(candidate.Cards, rules)
		if err != nil {
			return game.Action{}, fmt.Errorf("classify listed play: %w", err)
		}
		strength, err := combinations.Compare(play, bestPlay, rules)
		if err != nil {
			return game.Action{}, fmt.Errorf("compare listed plays: %w", err)
		}
		if strength < 0 {
			best, bestPlay = candidate, play
		}
	}
	return best, nil
}

// maxHand is the largest hand size, so a hand fits in a 13-bit mask.
const maxHand = 13

// handCombo is one legal combination of the hand. mask has bit i set for the
// card at position i of the ascending hand.
type handCombo struct {
	mask uint16
	play combinations.Combination
}

// plan is a partition of an ascending hand into legal combinations.
type plan struct {
	hand []cards.Card
	// combos lists every legal combination of the hand once, in LegalMoves
	// order. chosen picks the plan's own combinations from it.
	combos []handCombo
	// chosen indexes combos for the plan, ordered by lowest card.
	chosen []int
}

// planSearch memoizes the best partition of each set of remaining cards.
type planSearch struct {
	combos []handCombo
	// byLowest[i] lists the combinations whose lowest card is at position i.
	byLowest [maxHand][]int
	// cost[rest] is the best cost to cover the cards in rest: 16 per
	// combination plus 1 per single. Zero means not yet solved. A hand has at
	// most 13 singles, so the singles never overflow into the combination count.
	cost [1 << maxHand]uint8
	// pick[rest] is the combination that covers the lowest card of rest.
	pick [1 << maxHand]uint16
}

// newPlan builds the plan for view.Hand: fewest combinations, then fewest
// singles. Covering the lowest remaining card first visits each partition once.
// The earliest listed combination wins a tie, so the result is deterministic.
func newPlan(view game.PlayerView) (plan, error) {
	hand := slices.Clone(view.Hand)
	slices.SortFunc(hand, cards.Compare)
	if len(hand) > maxHand {
		return plan{}, fmt.Errorf("hand has %d cards, want at most %d", len(hand), maxHand)
	}

	search := &planSearch{}
	for _, size := range playSizes {
		forEachSubset(hand, size, func(selected []cards.Card) {
			play, err := combinations.Classify(selected, view.Rules)
			if err != nil {
				return
			}
			var mask uint16
			position := 0
			for _, card := range selected {
				for hand[position] != card {
					position++
				}
				mask |= 1 << position
			}
			lowest := bits.TrailingZeros16(mask)
			search.byLowest[lowest] = append(search.byLowest[lowest], len(search.combos))
			search.combos = append(search.combos, handCombo{mask: mask, play: play})
		})
	}

	rest := uint16(1)<<len(hand) - 1
	search.solve(rest)
	result := plan{hand: hand, combos: search.combos}
	for rest != 0 {
		index := int(search.pick[rest])
		result.chosen = append(result.chosen, index)
		rest &^= search.combos[index].mask
	}
	return result, nil
}

// solve returns the cost of the best partition of rest.
func (s *planSearch) solve(rest uint16) uint8 {
	if rest == 0 {
		return 0
	}
	if cost := s.cost[rest]; cost != 0 {
		return cost
	}
	best := uint8(255)
	for _, index := range s.byLowest[bits.TrailingZeros16(rest)] {
		combo := &s.combos[index]
		if combo.mask&^rest != 0 {
			continue
		}
		cost := s.solve(rest&^combo.mask) + 16
		if len(combo.play.Cards) == 1 {
			cost++
		}
		if cost < best {
			best = cost
			s.pick[rest] = uint16(index)
		}
	}
	s.cost[rest] = best
	return best
}

// lead returns the opening or ordinary lead for the plan.
func (p plan) lead(view game.PlayerView, danger bool) game.Action {
	action := func(play combinations.Combination) game.Action {
		return game.Action{Kind: game.Play, Seat: view.Seat, Cards: play.Cards}
	}
	if danger {
		// The chosen combinations are ordered by lowest card.
		for _, index := range p.chosen {
			if play := p.combos[index].play; len(play.Cards) > 1 {
				return action(play)
			}
		}
		return action(combinations.Combination{Cards: []cards.Card{p.hand[len(p.hand)-1]}})
	}
	return action(p.combos[p.chosen[0]].play)
}

// response returns the weakest combination of the plan that beats the current
// play. With none, every legal play breaks a combination, so it returns the
// weakest play among moves, which lists a pass first and then the legal plays.
func (p plan) response(view game.PlayerView, moves []game.Action) (game.Action, error) {
	candidate, intact, err := p.weakestBeating(view)
	if err != nil {
		return game.Action{}, err
	}
	if intact {
		return candidate, nil
	}
	return weakestAction(moves[1:], view.Rules)
}

// weakestBeating returns the weakest combination of the plan that has the card
// count of the current play and beats it. It reports false when there is none.
// The earliest listed combination wins a tie.
func (p plan) weakestBeating(view game.PlayerView) (game.Action, bool, error) {
	best := -1
	for _, index := range p.chosen {
		play := p.combos[index].play
		if len(play.Cards) != len(view.CurrentPlay.Cards) {
			continue
		}
		strength, err := combinations.Compare(play, view.CurrentPlay, view.Rules)
		if err != nil {
			return game.Action{}, false, fmt.Errorf("compare plan combination: %w", err)
		}
		if strength != 1 {
			continue
		}
		if best >= 0 {
			strength, err := combinations.Compare(play, p.combos[best].play, view.Rules)
			if err != nil {
				return game.Action{}, false, fmt.Errorf("compare plan combinations: %w", err)
			}
			if strength > 0 || strength == 0 && index > best {
				continue
			}
		}
		best = index
	}
	if best < 0 {
		return game.Action{}, false, nil
	}
	return game.Action{Kind: game.Play, Seat: view.Seat, Cards: p.combos[best].play.Cards}, true, nil
}
