package bots_test

import (
	"math/rand/v2"
	"slices"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/game"
)

const seeds = 1000

func newRNG(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 0)) }

func isLegal(view game.PlayerView, action game.Action) bool {
	return slices.ContainsFunc(bots.LegalMoves(view), func(legal game.Action) bool { return sameAction(legal, action) })
}

// AC7, AC8, AC9 (lead half): a lead is always the fewest-card, weakest play and
// never a pass, whatever the rng produces.
func TestEasyLeadsLowestPlayAndNeverPasses(t *testing.T) {
	cases := []struct {
		fixture
		want game.Action
	}{
		{openingTriplets, playOf(1, "3D")}, // opening: the single 3D, not the pair or straight holding it
		{leadPair, playOf(3, "4D")},        // lowest single, although a pair is available
		{leadStraights, playOf(2, "3C")},   // lowest single, although five-card hands are available
		{leadFullHouses, playOf(1, "5D")},  // full houses and pairs exist; still the single
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !isLegal(tc.view, tc.want) {
				t.Fatalf("fixture error: %s is not legal", describe(tc.want))
			}
			for seed := range uint64(seeds) {
				got, err := bots.Easy{}.Choose(tc.view, newRNG(seed))
				if err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
				if !sameAction(got, tc.want) {
					t.Fatalf("seed %d: got %s, want %s", seed, describe(got), describe(tc.want))
				}
			}
		})
	}
}

// AC7, AC8, AC9 (response half): over 1,000 seeds the Easy bot passes about one
// time in five and otherwise plays the weakest beating play.
func TestEasyRespondsWithWeakestPlayOrPasses(t *testing.T) {
	cases := []struct {
		fixture
		want game.Action
	}{
		{respondSingle, playOf(0, "7H")},
		{respondFullHouse, playOf(2, "5D 5C 5H 5S 9D")}, // equal-strength quads: first in list order
		{respondStraight, playOf(1, "4D 9D JD KD 2D")},  // weakest type, although last in list order
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !isLegal(tc.view, tc.want) || !isLegal(tc.view, passOf(tc.view.Seat)) {
				t.Fatalf("fixture error: %s and pass must both be legal", describe(tc.want))
			}
			passes := 0
			for seed := range uint64(seeds) {
				got, err := bots.Easy{}.Choose(tc.view, newRNG(seed))
				if err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
				switch {
				case sameAction(got, passOf(tc.view.Seat)):
					passes++
				case !sameAction(got, tc.want):
					t.Fatalf("seed %d: got %s, want pass or %s", seed, describe(got), describe(tc.want))
				}
			}
			if passes < seeds/10 || passes > seeds*3/10 {
				t.Errorf("passed %d of %d times, want between 10%% and 30%%", passes, seeds)
			}
		})
	}
}

// AC10: with no beating play, or after passing, the only move is pass.
func TestEasyForcedPass(t *testing.T) {
	for _, tc := range []fixture{passedSeat, noBeatingPlay} {
		t.Run(tc.name, func(t *testing.T) {
			for seed := range uint64(50) {
				got, err := bots.Easy{}.Choose(tc.view, newRNG(seed))
				if err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
				if !sameAction(got, passOf(tc.view.Seat)) {
					t.Fatalf("seed %d: got %s, want pass", seed, describe(got))
				}
			}
		})
	}
}

// AC11: the same view and the same seed give the same move, and the rng is
// really what decides pass versus play.
func TestEasyIsDeterministicPerSeed(t *testing.T) {
	sawPass, sawPlay := false, false
	for seed := range uint64(200) {
		first, err1 := bots.Easy{}.Choose(respondSingle.view, newRNG(seed))
		second, err2 := bots.Easy{}.Choose(respondSingle.view, newRNG(seed))
		if err1 != nil || err2 != nil {
			t.Fatalf("seed %d: errors %v, %v", seed, err1, err2)
		}
		if !sameAction(first, second) {
			t.Fatalf("seed %d: %s then %s", seed, describe(first), describe(second))
		}
		if first.Kind == game.Pass {
			sawPass = true
		} else {
			sawPlay = true
		}
	}
	if !sawPass || !sawPlay {
		t.Errorf("200 seeds gave pass=%v play=%v, want both", sawPass, sawPlay)
	}
}

// AC6: Choose refuses a missing random source instead of panicking or guessing.
func TestEasyRequiresRNG(t *testing.T) {
	if action, err := (bots.Easy{}).Choose(respondSingle.view, nil); err == nil {
		t.Errorf("Choose with nil rng = %s, want error", describe(action))
	}
}
