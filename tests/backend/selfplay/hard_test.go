package selfplay_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
	"big2online/backend/internal/selfplay"
)

// legalHard is Hard that fails the game when an action is not in the documented
// legal-move list for its view. The harness builds each view with ViewFor, so
// the view includes Played.
type legalHard struct{}

func (legalHard) Choose(view game.PlayerView, rng *rand.Rand) (game.Action, error) {
	action, err := bots.Hard{}.Choose(view, rng)
	if err != nil {
		return action, err
	}
	if !slices.ContainsFunc(bots.LegalMoves(view), func(legal game.Action) bool {
		return legal.Kind == action.Kind && legal.Seat == action.Seat && slices.Equal(legal.Cards, action.Cards)
	}) {
		return action, fmt.Errorf("hard chose %+v, which is not in LegalMoves", action)
	}
	return action, nil
}

// timedHard records how long each Hard decision takes. One instance serves one
// Run, which is single-threaded.
type timedHard struct{ durations []time.Duration }

func (h *timedHard) Choose(view game.PlayerView, rng *rand.Rand) (game.Action, error) {
	start := time.Now()
	action, err := bots.Hard{}.Choose(view, rng)
	h.durations = append(h.durations, time.Since(start))
	return action, err
}

// greedy is the test-only reference opponent: Easy without the random pass. It
// plays the fewest-card, then weakest (by Compare), legal play, the first in
// list order on a tie, and passes only when it has no play.
type greedy struct{}

func (greedy) Choose(view game.PlayerView, _ *rand.Rand) (game.Action, error) {
	moves := bots.LegalMoves(view)
	if len(moves) == 0 {
		return game.Action{}, fmt.Errorf("seat %d has no legal move", view.Seat)
	}
	var best game.Action
	var bestPlay combinations.Combination
	found := false
	for _, move := range moves {
		if move.Kind == game.Pass {
			continue
		}
		play, err := combinations.Classify(move.Cards, view.Rules)
		if err != nil {
			return game.Action{}, err
		}
		if found && len(move.Cards) > len(best.Cards) {
			continue
		}
		if found && len(move.Cards) == len(best.Cards) {
			strength, err := combinations.Compare(play, bestPlay, view.Rules)
			if err != nil {
				return game.Action{}, err
			}
			if strength >= 0 {
				continue
			}
		}
		best, bestPlay, found = move, play, true
	}
	if !found {
		return moves[0], nil // only a pass is legal
	}
	return best, nil
}

// AC8: 500 Hard-only games per triplet setting all finish, Apply rejects no
// move (Run reports one as an error), and every Hard action is a listed legal
// move.
func TestHardPlaysLegalGamesToCompletion(t *testing.T) {
	const games = 500
	for _, triplets := range []bool{false, true} {
		t.Run(fmt.Sprintf("triplets=%v", triplets), func(t *testing.T) {
			t.Parallel()
			seed := uint64(80_000)
			if triplets {
				seed = 90_000
			}
			seats := [4]bots.Bot{legalHard{}, legalHard{}, legalHard{}, legalHard{}}
			result, err := selfplay.Run(seed, games, combinations.Rules{AllowTriplets: triplets}, seats)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(result.Games) != games || result.Wins[0]+result.Wins[1]+result.Wins[2]+result.Wins[3] != games {
				t.Errorf("finished %d games with wins %v, want %d games each with a winner", len(result.Games), result.Wins, games)
			}
		})
	}
}

// AC9, AC10: with default rules and Hard taking each seat for 1,000 games, Hard
// wins at least 49% against three Easy bots and at least 45% against three
// Greedy bots, the weakest-legal-play reference. The win rates and Hard's
// per-move time are logged; no wall-clock limit is asserted. The seeds were
// fixed before the first run and are not tuned.
func TestHardStrength(t *testing.T) {
	t.Parallel()
	const gamesPerSeat = 1000
	opponents := []struct {
		name    string
		bot     bots.Bot
		atLeast int // percent
	}{
		{"3 Easy", bots.Easy{}, 49},
		{"3 Greedy", greedy{}, 45},
	}

	var mu sync.Mutex
	wins := make([][4]int, len(opponents))
	var durations []time.Duration

	// Parallel subtests finish before this t.Run returns, so the results below
	// are complete.
	t.Run("games", func(t *testing.T) {
		for o, opponent := range opponents {
			for seat := range 4 {
				t.Run(fmt.Sprintf("%s/hard in seat %d", opponent.name, seat), func(t *testing.T) {
					t.Parallel()
					timed := &timedHard{}
					seats := [4]bots.Bot{opponent.bot, opponent.bot, opponent.bot, opponent.bot}
					seats[seat] = timed
					seed := uint64(3_000_000*(o+1) + 10_000*seat)
					result, err := selfplay.Run(seed, gamesPerSeat, combinations.Rules{}, seats)
					if err != nil {
						t.Fatalf("Run: %v", err)
					}
					mu.Lock()
					defer mu.Unlock()
					wins[o][seat] = result.Wins[seat]
					durations = append(durations, timed.durations...)
				})
			}
		}
	})

	for o, opponent := range opponents {
		total := wins[o][0] + wins[o][1] + wins[o][2] + wins[o][3]
		games := 4 * gamesPerSeat
		t.Logf("Hard vs %s: %d of %d wins = %.1f%% (by seat %v)", opponent.name, total, games, 100*float64(total)/float64(games), wins[o])
		if total*100 < opponent.atLeast*games {
			t.Errorf("Hard won %.1f%% against %s, want at least %d%%", 100*float64(total)/float64(games), opponent.name, opponent.atLeast)
		}
	}

	if len(durations) > 0 {
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		at := func(q float64) time.Duration { return durations[int(q*float64(len(durations)-1))] }
		t.Logf("Hard per move over %d moves: p50 %v, p99 %v, max %v", len(durations), at(0.50), at(0.99), durations[len(durations)-1])
	}
}
