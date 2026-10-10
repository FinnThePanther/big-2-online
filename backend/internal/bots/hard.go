package bots

import (
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- The Bot interface passes a caller-chosen source. Hard ignores it.
	"slices"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// Hard splits its hand into the fewest legal combinations (its plan) and plays
// them in order, breaking one only when no intact combination can respond. It
// holds its 2s until late and plays to block when an opponent is nearly out.
// It also counts cards: it knows which have been played, so it can tell when a
// combination is a boss that no opponent can beat, and it spends bosses to win
// tricks and run out its hand. It is stateless and deterministic, so its zero
// value is ready to use.
type Hard struct{}

// Choose ignores rng, so it may be nil. It errors only when the seat has no
// legal move.
//
// The plan P splits the hand into the fewest combinations legal under
// view.Rules, then the fewest singles. The unseen cards are the deck minus the
// hand and view.Played. A combination is a boss when no unseen cards of its
// size make a combination that beats it, or when every opponent holds fewer
// cards than it has.
//
// It leads its only combination, or else the boss holding its lowest card when
// P has a boss and at most one combination that is not a boss, except on the
// opening lead.
// Otherwise it leads the combination of P that holds its lowest card. When an
// opponent holds two cards or fewer (danger) it instead leads a multi-card
// combination of P or else its highest card.
//
// It responds with the weakest combination of P that beats the trick. With
// none, it plays the weakest legal play, which breaks a combination. It passes
// only when nothing beats the trick, or instead of playing a 2 while P has more
// than two combinations and no opponent is in danger. Before that, it plays its
// response if that empties its hand, takes the trick with a boss of the right
// size if at most one combination of P is not a boss, and answers a single with
// its highest card when an opponent has one card left.
func (Hard) Choose(view game.PlayerView, _ *rand.Rand) (game.Action, error) {
	moves := LegalMoves(view)
	if len(moves) == 0 {
		return game.Action{}, fmt.Errorf("seat %d has no legal move", view.Seat)
	}

	responding := view.CurrentPlay.Type != combinations.Invalid
	if responding && len(moves) == 1 {
		return moves[0], nil // only a pass is legal
	}

	plan, err := newPlan(view)
	if err != nil {
		return game.Action{}, err
	}
	unseen := newUnseen(view)
	var bosses []int
	for _, index := range plan.chosen {
		if unseen.isBoss(plan.combos[index].play) {
			bosses = append(bosses, index)
		}
	}
	nonBosses := len(plan.chosen) - len(bosses)
	play := func(combo combinations.Combination) game.Action {
		return game.Action{Kind: game.Play, Seat: view.Seat, Cards: combo.Cards}
	}

	danger := opponentInDanger(view)
	if !responding {
		if len(plan.chosen) == 1 {
			return play(plan.combos[plan.chosen[0]].play), nil
		}
		if !view.Opening && len(bosses) > 0 && nonBosses <= 1 {
			return play(plan.combos[bosses[0]].play), nil
		}
		return plan.lead(view, danger), nil
	}

	candidate, err := plan.response(view, moves)
	if err != nil {
		return game.Action{}, err
	}
	if len(candidate.Cards) == len(view.Hand) {
		return candidate, nil
	}
	if nonBosses <= 1 {
		for _, index := range bosses {
			boss := plan.combos[index].play
			if len(boss.Cards) != len(view.CurrentPlay.Cards) {
				continue
			}
			if strength, err := combinations.Compare(boss, view.CurrentPlay, view.Rules); err == nil && strength == 1 {
				return play(boss), nil
			}
		}
	}
	if unseen.minOpponent == 1 && len(view.CurrentPlay.Cards) == 1 {
		return moves[len(moves)-1], nil // the highest card, since moves are ascending
	}
	if !danger && len(plan.chosen) > holdTwosAbove && slices.ContainsFunc(candidate.Cards, isTwo) {
		return moves[0], nil
	}
	return candidate, nil
}

// unseen is what a seat can deduce about the cards its opponents hold.
type unseen struct {
	cards []cards.Card // ascending
	rules combinations.Rules
	// maxOpponent and minOpponent are the largest and smallest opponent hand
	// counts.
	maxOpponent, minOpponent int
}

// newUnseen derives the cards in neither the seat's hand nor view.Played.
func newUnseen(view game.PlayerView) unseen {
	var known [cards.Two + 1][cards.Spades + 1]bool
	for _, card := range view.Hand {
		known[card.Rank][card.Suit] = true
	}
	for _, card := range view.Played {
		known[card.Rank][card.Suit] = true
	}
	result := unseen{rules: view.Rules, minOpponent: len(cards.NewDeck())}
	for _, card := range cards.NewDeck() {
		if !known[card.Rank][card.Suit] {
			result.cards = append(result.cards, card)
		}
	}
	slices.SortFunc(result.cards, cards.Compare)
	for seat, count := range view.HandCounts {
		if seat != view.Seat {
			result.maxOpponent = max(result.maxOpponent, count)
			result.minOpponent = min(result.minOpponent, count)
		}
	}
	return result
}

// isBoss reports whether no opponent can beat play: every opponent holds fewer
// cards than play has, or no combination of unseen cards of its size beats it.
func (u unseen) isBoss(play combinations.Combination) bool {
	size := len(play.Cards)
	if size > u.maxOpponent {
		return true
	}
	beats := func(selected []cards.Card) bool {
		candidate, err := combinations.Classify(selected, u.rules)
		if err != nil {
			return false
		}
		strength, err := combinations.Compare(candidate, play, u.rules)
		return err == nil && strength == 1
	}
	return !slices.ContainsFunc(u.strongest(size), beats)
}

// strongest lists the strongest combination of each category and key that the
// unseen cards can make with size cards. A play that any unseen cards of that
// size beat is beaten by one of these, so isBoss avoids enumerating every
// subset. The candidates are not yet classified: those the rules do not allow,
// such as triplets, are rejected by combinations.Classify.
//
// A single is strongest as the highest unseen card. A pair is strongest as the
// two highest suits of its rank, and a triplet, which compares by rank alone,
// as any three of its rank. A five-card play has one candidate per straight
// window, each suit's straight flush and flush, each full-house triplet rank,
// and each quad.
func (u unseen) strongest(size int) [][]cards.Card {
	var byRank [cards.Two + 1][]cards.Card // ascending suit
	for _, card := range u.cards {
		byRank[card.Rank] = append(byRank[card.Rank], card)
	}

	var strongest [][]cards.Card
	switch size {
	case 1:
		if len(u.cards) > 0 {
			strongest = append(strongest, u.cards[len(u.cards)-1:])
		}
	case 2:
		for rank := cards.Three; rank <= cards.Two; rank++ {
			if suited := byRank[rank]; len(suited) >= 2 {
				strongest = append(strongest, suited[len(suited)-2:])
			}
		}
	case 3:
		for rank := cards.Three; rank <= cards.Two; rank++ {
			if len(byRank[rank]) >= 3 {
				strongest = append(strongest, byRank[rank][:3])
			}
		}
	case 5:
		strongest = u.strongestFives(byRank)
	}
	return strongest
}

// strongestFives lists the strongest five-card candidates described at
// strongest, given the unseen cards grouped by rank.
func (u unseen) strongestFives(byRank [cards.Two + 1][]cards.Card) [][]cards.Card {
	var bySuit [cards.Spades + 1][]cards.Card
	for _, card := range u.cards {
		bySuit[card.Suit] = append(bySuit[card.Suit], card)
	}

	// The windows are the two that wrap the low Ace and 2, then the eight
	// ordinary runs from 3-7 through 10-A.
	windows := [][]cards.Rank{
		{cards.Ace, cards.Two, cards.Three, cards.Four, cards.Five},
		{cards.Two, cards.Three, cards.Four, cards.Five, cards.Six},
	}
	for rank := cards.Three; rank <= cards.Ten; rank++ {
		windows = append(windows, []cards.Rank{rank, rank + 1, rank + 2, rank + 3, rank + 4})
	}

	var fives [][]cards.Card
	for _, window := range windows {
		var straight []cards.Card // the highest suit of each rank ties to the strongest
		for _, rank := range window {
			if len(byRank[rank]) == 0 {
				break
			}
			straight = append(straight, byRank[rank][len(byRank[rank])-1])
		}
		if len(straight) == len(window) {
			fives = append(fives, straight)
		}
		for suit := cards.Diamonds; suit <= cards.Spades; suit++ {
			var flush []cards.Card
			for _, rank := range window {
				card := cards.Card{Rank: rank, Suit: suit}
				if !slices.Contains(byRank[rank], card) {
					break
				}
				flush = append(flush, card)
			}
			if len(flush) == len(window) {
				fives = append(fives, flush)
			}
		}
	}
	for suit := cards.Diamonds; suit <= cards.Spades; suit++ {
		if suited := bySuit[suit]; len(suited) >= 5 {
			fives = append(fives, slices.Clone(suited[len(suited)-5:]))
		}
	}
	for triplet := cards.Two; triplet >= cards.Three; triplet-- {
		if len(byRank[triplet]) >= 3 {
			// A full house compares by its triplet rank alone, so any pair
			// completes the strongest one.
			for pair := cards.Three; pair <= cards.Two; pair++ {
				if pair != triplet && len(byRank[pair]) >= 2 {
					fives = append(fives, append(slices.Clone(byRank[triplet][:3]), byRank[pair][:2]...))
					break
				}
			}
		}
		if len(byRank[triplet]) == 4 {
			for _, kicker := range u.cards {
				if kicker.Rank != triplet {
					fives = append(fives, append(slices.Clone(byRank[triplet]), kicker))
					break
				}
			}
		}
	}
	return fives
}
