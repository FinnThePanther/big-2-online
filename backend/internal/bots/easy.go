package bots

import (
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- The caller chooses the random source. Seeds make tests repeatable. Game setup chooses live-game entropy.

	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// Bot chooses one action for the seat described by view.
type Bot interface {
	Choose(view game.PlayerView, rng *rand.Rand) (game.Action, error)
}

// Easy plays its weakest cards and sometimes passes when it could respond.
// It is stateless, so its zero value is ready to use.
type Easy struct{}

// passOneIn is the odds against Easy passing a trick it could respond to.
const passOneIn = 5

// Choose passes with probability 1/5 when it could beat a non-empty trick.
// Otherwise it plays the fewest-card, then weakest, legal play, preferring the
// earlier listed play on a tie, or passes when it has no play.
func (Easy) Choose(view game.PlayerView, rng *rand.Rand) (game.Action, error) {
	if rng == nil {
		return game.Action{}, fmt.Errorf("easy bot requires a random generator")
	}
	moves := LegalMoves(view)
	if len(moves) == 0 {
		return game.Action{}, fmt.Errorf("seat %d has no legal move", view.Seat)
	}

	responding := view.CurrentPlay.Type != combinations.Invalid
	plays := moves
	if responding {
		plays = moves[1:] // pass is listed first
	}
	if len(plays) == 0 {
		return moves[0], nil
	}
	if responding && rng.IntN(passOneIn) == 0 {
		return moves[0], nil
	}

	// Plays are grouped by ascending card count, so the first has the fewest.
	best := plays[0]
	bestPlay, err := combinations.Classify(best.Cards, view.Rules)
	if err != nil {
		return game.Action{}, fmt.Errorf("classify listed play: %w", err)
	}
	for _, candidate := range plays[1:] {
		if len(candidate.Cards) != len(best.Cards) {
			break
		}
		play, err := combinations.Classify(candidate.Cards, view.Rules)
		if err != nil {
			return game.Action{}, fmt.Errorf("classify listed play: %w", err)
		}
		strength, err := combinations.Compare(play, bestPlay, view.Rules)
		if err != nil {
			return game.Action{}, fmt.Errorf("compare listed plays: %w", err)
		}
		if strength < 0 {
			best, bestPlay = candidate, play
		}
	}
	return best, nil
}
