package bots_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// AC1, AC3: on every decision of 50 seeded games per triplet setting, the
// generated plays are exactly the 1/2/3/5-card subsets that game.State.Apply
// accepts, every generated move (pass included) is accepted, and pass is
// listed exactly when Apply would take it. Apply is the independent referee.
func TestLegalMovesAgreeWithApplyOnSeededGames(t *testing.T) {
	for _, triplets := range []bool{false, true} {
		t.Run(fmt.Sprintf("triplets=%v", triplets), func(t *testing.T) {
			t.Parallel()
			rules := combinations.Rules{AllowTriplets: triplets}
			decisions := 0
			for seed := range uint64(50) {
				deck, err := cards.Shuffle(cards.NewDeck(), rand.New(rand.NewPCG(seed, 0)))
				if err != nil {
					t.Fatal(err)
				}
				state, err := game.New(deck, rules)
				if err != nil {
					t.Fatal(err)
				}
				rng := rand.New(rand.NewPCG(seed, 1))
				for step := 0; ; step++ {
					snap, err := state.Snapshot()
					if err != nil {
						t.Fatal(err)
					}
					if snap.Complete {
						break
					}
					if step > 208 {
						t.Fatalf("seed %d: game exceeded 208 actions", seed)
					}
					view, err := state.ViewFor(snap.Turn)
					if err != nil {
						t.Fatal(err)
					}
					checkAgainstApply(t, fmt.Sprintf("seed %d step %d", seed, step), state, view)
					decisions++

					action, err := bots.Easy{}.Choose(view, rng)
					if err != nil {
						t.Fatalf("seed %d step %d: Choose: %v", seed, step, err)
					}
					if state, err = state.Apply(action); err != nil {
						t.Fatalf("seed %d step %d: Apply(Choose) rejected %s: %v", seed, step, describe(action), err)
					}
				}
			}
			if decisions < 1000 {
				t.Fatalf("only %d decisions checked", decisions)
			}
		})
	}
}

func checkAgainstApply(t *testing.T, where string, state game.State, view game.PlayerView) {
	t.Helper()
	moves := bots.LegalMoves(view)

	listed := map[string]bool{}
	for _, move := range moves {
		key := describe(move)
		if listed[key] {
			t.Fatalf("%s: duplicate move %s", where, key)
		}
		listed[key] = true
		if move.Seat != view.Seat {
			t.Fatalf("%s: %s has the wrong seat", where, key)
		}
		if !slices.IsSortedFunc(move.Cards, cards.Compare) {
			t.Fatalf("%s: %s cards are not ascending", where, key)
		}
		if _, err := state.Apply(move); err != nil {
			t.Fatalf("%s: listed move %s rejected by Apply: %v", where, key, err)
		}
	}

	accepted := map[string]bool{}
	hand := slices.Clone(view.Hand)
	slices.SortFunc(hand, cards.Compare)
	for _, size := range []int{1, 2, 3, 5} {
		forEachSubset(hand, size, func(subset []cards.Card) {
			action := game.Action{Kind: game.Play, Seat: view.Seat, Cards: subset}
			if _, err := state.Apply(action); err == nil {
				accepted[describe(action)] = true
			}
		})
	}
	if _, err := state.Apply(passOf(view.Seat)); err == nil {
		accepted[describe(passOf(view.Seat))] = true
	}

	for key := range accepted {
		if !listed[key] {
			t.Fatalf("%s: Apply accepts %s but LegalMoves omits it (hand %v)", where, key, describeHand(hand))
		}
	}
	for key := range listed {
		if !accepted[key] {
			t.Fatalf("%s: LegalMoves lists %s but Apply does not accept it", where, key)
		}
	}
}

// forEachSubset calls visit with every size-card subset of hand in index order.
// The slice passed to visit is reused between calls.
func forEachSubset(hand []cards.Card, size int, visit func([]cards.Card)) {
	picked := make([]cards.Card, 0, size)
	var walk func(start int)
	walk = func(start int) {
		if len(picked) == size {
			visit(picked)
			return
		}
		for i := start; i <= len(hand)-(size-len(picked)); i++ {
			picked = append(picked, hand[i])
			walk(i + 1)
			picked = picked[:len(picked)-1]
		}
	}
	walk(0)
}

func describeHand(hand []cards.Card) string {
	out := ""
	for _, c := range hand {
		out += cardString(c) + " "
	}
	return out
}
