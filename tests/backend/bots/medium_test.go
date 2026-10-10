package bots_test

import (
	"math/rand/v2"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// withCounts sets the public hand sizes of the opponents; seat's own count stays
// at its hand size.
func withCounts(view game.PlayerView, counts map[int]int) game.PlayerView {
	for seat, n := range counts {
		view.HandCounts[seat] = n
	}
	return view
}

type mediumCase struct {
	name string
	view game.PlayerView
	want game.Action
	// alt is a legal action a plausible but wrong policy would choose instead.
	// It proves the fixture can tell the rule under test from the naive one.
	alt game.Action
}

// Every hand below is hand-checked: its optimal plan (fewest combinations, then
// fewest singles) is unique, so the expected action never depends on how
// Medium breaks ties between equally good plans. The plan is written beside
// each hand. Unless stated, every opponent holds 13 cards (no danger).
//
// AC2 to AC5 and AC7 in one table. Each case is also run with a nil rng and two
// differently seeded rngs, so the same table proves AC6 (determinism, nil rng).
func TestMediumChoosesPlannedMove(t *testing.T) {
	cases := []mediumCase{
		// AC2, opening. Plan: straight 3D-7D, pair 9C 9H, single KH (3 combos, 1 single).
		// Medium plays the whole straight, not the single 3D that a pairs-first
		// or lowest-single policy would play.
		{"opening leads the multi-card combination holding 3D",
			asOpening(newView(2, "3D 4C 5H 6S 7D 9C 9H KH", false)),
			playOf(2, "3D 4C 5H 6S 7D"), playOf(2, "3D")},

		// AC2, normal lead, lowest card inside a pair. Plan: pair 4D 4C, singles 8H 9S KD
		// (4 combos, 3 singles). A lowest-single policy would lead 4D alone.
		{"lead plays the pair holding the lowest card",
			newView(3, "4D 4C 8H 9S KD", false),
			playOf(3, "4D 4C"), playOf(3, "4D")},

		// AC2, normal lead, lowest card is a single. Plan: pair 7C 7H, pair 9D 9S, singles
		// 4D JC (4 combos, 2 singles). Medium leads 4D although two pairs exist.
		{"lead plays the single holding the lowest card",
			newView(1, "4D 7C 7H 9D 9S JC", false),
			playOf(1, "4D"), playOf(1, "7C 7H")},

		// AC1, fewest singles. Triplets on. Plan: triplet 5D 5C 5H, triplet 9D 9C 9H (2 combos,
		// 0 singles). A full house plus one leftover single also uses 2 combos but has a
		// single, so it loses the tie-break. Want the triplet holding the lowest card 5D; a planner
		// that ignores the singles count could instead lead the single 5D.
		{"plan prefers two triplets to a full house plus a single",
			newView(0, "5D 5C 5H 9D 9C 9H", true),
			playOf(0, "5D 5C 5H"), playOf(0, "5D")},

		// AC5 (own count). Plan: singles 9D and 2S. The seat's own two cards are not
		// danger, so it leads its lowest card rather than its highest.
		{"own small hand is not danger",
			newView(0, "9D 2S", false),
			playOf(0, "9D"), playOf(0, "2S")},

		// AC3, intact before broken. Plan: pair 7D 7C, singles 9H KS (3 combos, 2 singles).
		// Against 6C, 7D is the weakest beating card but breaks the pair; 9H is the
		// weakest intact single.
		{"response keeps the pair intact",
			responding(newView(0, "7D 7C 9H KS", false), combinations.Single, "6C"),
			playOf(0, "9H"), playOf(0, "7D")},

		// AC3, break only when needed. Plan: pair 7D 7C, pair JH JS (2 combos, 0 singles).
		// Against 8S no intact single exists, so the weakest beating card JH breaks a pair
		// (a never-break policy would pass).
		{"response breaks a pair only when nothing intact beats the trick",
			responding(newView(0, "7D 7C JH JS", false), combinations.Single, "8S"),
			playOf(0, "JH"), passOf(0)},

		// AC4, hold. Plan: single 5D, pair 9D 9C, single 2S (3 combos, 2 singles). Only 2S
		// beats KC; with more than 2 combinations Medium holds it and passes.
		{"a 2 is held while the plan has more than 2 combinations",
			responding(newView(0, "5D 9D 9C 2S", false), combinations.Single, "KC"),
			passOf(0), playOf(0, "2S")},

		// AC4, hold on the breaking path. Plan: single 5D, pair 9D 9C, pair 2D 2S (3 combos,
		// 1 single). No intact single beats KC; the only beating plays (2D, 2S) break the
		// pair of 2s. The weakest, 2D, contains a 2 and the plan has more than 2 combinations,
		// so Medium passes.
		{"a 2 is held when the only beating play breaks a pair",
			responding(newView(0, "5D 9D 9C 2D 2S", false), combinations.Single, "KC"),
			passOf(0), playOf(0, "2D")},

		// AC4, spend. Plan: pair 9D 9C, single 2S (2 combos, 1 single). Same trick as the
		// hold case with 5D gone: 2 combinations, so the 2 is played.
		{"a 2 is played once the plan has 2 combinations",
			responding(newView(0, "9D 9C 2S", false), combinations.Single, "KC"),
			playOf(0, "2S"), passOf(0)},

		// AC5, respond. The first hold hand again, now with an opponent on 2 cards:
		// the 2-hold rule is skipped, so Medium spends the 2 instead of passing.
		{"danger: plays the 2 instead of passing",
			withCounts(responding(newView(0, "5D 9D 9C 2S", false), combinations.Single, "KC"), map[int]int{1: 2}),
			playOf(0, "2S"), passOf(0)},

		// AC5, respond, boundary. The same hold hand with an opponent on 3 cards is not
		// danger, so the 2 is still held.
		{"three cards is not danger: the 2 is still held",
			withCounts(responding(newView(0, "5D 9D 9C 2S", false), combinations.Single, "KC"), map[int]int{1: 3}),
			passOf(0), playOf(0, "2S")},

		// AC5, respond. The intact-response hand again (plan: pair 7D 7C, singles 9H KS)
		// with an opponent on 2 cards: danger still prefers the intact single 9H over
		// breaking the pair with 7D.
		{"danger: still plays the intact combination before breaking one",
			withCounts(responding(newView(0, "7D 7C 9H KS", false), combinations.Single, "6C"), map[int]int{2: 2}),
			playOf(0, "9H"), playOf(0, "7D")},

		// AC5, lead. The single-lead hand again with an opponent on 2 cards: Medium
		// leads the multi-card combination with the lowest card (pair 7C 7H, not 9D 9S).
		{"danger: leads the lowest multi-card combination",
			withCounts(newView(1, "4D 7C 7H 9D 9S JC", false), map[int]int{3: 2}),
			playOf(1, "7C 7H"), playOf(1, "4D")},

		// AC5, lead. Plan: five singles (no pair, no five-card hand). With an opponent
		// on 1 card, Medium leads its highest card, not its lowest.
		{"danger: leads the highest single when the plan has only singles",
			withCounts(newView(0, "4D 7C 9H JS KD", false), map[int]int{2: 1}),
			playOf(0, "KD"), playOf(0, "4D")},

		// AC7, triplets. Plan with triplets on: triplet 5D 5C 5H, single 2S (2 combos), so
		// the 2 is spent. With triplets off the triplet cannot stand alone, the plan is
		// pair + two singles (3 combos), and the 2 is held. The count is the same for
		// every optimal plan, so the tie between pairs does not matter.
		{"triplets on: the triplet is a plan combination",
			responding(newView(0, "5D 5C 5H 2S", true), combinations.Single, "KC"),
			playOf(0, "2S"), passOf(0)},
		{"triplets off: the plan has no standalone triplet",
			responding(newView(0, "5D 5C 5H 2S", false), combinations.Single, "KC"),
			passOf(0), playOf(0, "2S")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !isLegal(tc.view, tc.want) || !isLegal(tc.view, tc.alt) || sameAction(tc.want, tc.alt) {
				t.Fatalf("fixture error: want %s and alt %s must both be legal and different", describe(tc.want), describe(tc.alt))
			}
			// Medium ignores its rng: nil, two seeds, and a repeat all agree.
			for _, run := range []struct {
				name string
				rng  *rand.Rand
			}{{"nil rng", nil}, {"seed 1", newRNG(1)}, {"seed 2", newRNG(2)}, {"repeat, nil rng", nil}} {
				got, err := bots.Medium{}.Choose(tc.view, run.rng)
				if err != nil {
					t.Fatalf("%s: %v", run.name, err)
				}
				if !sameAction(got, tc.want) {
					t.Errorf("%s: got %s, want %s (not %s)", run.name, describe(got), describe(tc.want), describe(tc.alt))
				}
			}
		})
	}
}

// AC3 (forced pass) and the no-move error: a seat that already passed, or that
// has nothing to beat the trick, passes; a view with no legal move is an error.
func TestMediumForcedPassAndNoMove(t *testing.T) {
	for _, tc := range []fixture{passedSeat, noBeatingPlay} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := bots.Medium{}.Choose(tc.view, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !sameAction(got, passOf(tc.view.Seat)) {
				t.Errorf("got %s, want pass", describe(got))
			}
		})
	}

	notTurn := newView(0, "3D 4C", false)
	notTurn.Turn = 1
	if action, err := (bots.Medium{}).Choose(notTurn, nil); err == nil {
		t.Errorf("Choose out of turn = %s, want error", describe(action))
	}
}
