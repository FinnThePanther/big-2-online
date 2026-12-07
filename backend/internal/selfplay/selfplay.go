// Package selfplay runs seeded bot-only games, using game.State as referee.
package selfplay

import (
	"errors"
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- The caller chooses the random source. Seeds make tests repeatable. Game setup chooses live-game entropy.
	"slices"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// maxActions bounds one game: at most 51 plays across 4 seats, with at most 200 total actions.
const maxActions = 208

// ErrTooManyActions reports that a game exceeded maxActions without finishing.
var ErrTooManyActions = errors.New("game exceeded 208 actions")

// Game records one finished game.
type Game struct {
	Seed       uint64
	Winner     int
	Placements [4]int
	Actions    []game.Action // every accepted action, in order
}

// Result holds every game of one run and the wins per seat.
type Result struct {
	Games []Game
	Wins  [4]int
}

// GameError reports why one game could not finish.
type GameError struct {
	Seed   uint64
	Seat   int
	Action game.Action // zero when the bot returned no action
	Err    error       // the bot error, the Apply error, or ErrTooManyActions
}

func (e *GameError) Error() string {
	return fmt.Sprintf("game seed %d, seat %d, action %+v: %v", e.Seed, e.Seat, e.Action, e.Err)
}

func (e *GameError) Unwrap() error { return e.Err }

// Run plays the given number of seeded games with one bot per seat. Game i uses seed
// seed+i for its deck and for the random generator shared by the bots.
func Run(seed uint64, games int, rules combinations.Rules, seats [4]bots.Bot) (Result, error) {
	if games < 1 {
		return Result{}, fmt.Errorf("games = %d, want at least 1", games)
	}
	for seat, bot := range seats {
		if bot == nil {
			return Result{}, fmt.Errorf("seat %d has no bot", seat)
		}
	}

	result := Result{Games: make([]Game, 0, games)}
	for i := range games {
		played, err := play(seed+uint64(i), rules, seats)
		if err != nil {
			return Result{}, err
		}
		result.Games = append(result.Games, played)
		result.Wins[played.Winner]++
	}
	return result, nil
}

func play(seed uint64, rules combinations.Rules, seats [4]bots.Bot) (Game, error) {
	deck, err := cards.Shuffle(cards.NewDeck(), rand.New(rand.NewPCG(seed, 0)))
	if err != nil {
		return Game{}, fmt.Errorf("shuffle game seed %d: %w", seed, err)
	}
	state, err := game.New(deck, rules)
	if err != nil {
		return Game{}, fmt.Errorf("start game seed %d: %w", seed, err)
	}
	rng := rand.New(rand.NewPCG(seed, 1))

	var actions []game.Action
	for {
		snapshot, err := state.Snapshot()
		if err != nil {
			return Game{}, fmt.Errorf("snapshot game seed %d: %w", seed, err)
		}
		if snapshot.Complete {
			var placements [4]int
			copy(placements[:], snapshot.Placements)
			return Game{Seed: seed, Winner: snapshot.Winner, Placements: placements, Actions: actions}, nil
		}
		turn := snapshot.Turn
		if len(actions) == maxActions {
			return Game{}, &GameError{Seed: seed, Seat: turn, Err: ErrTooManyActions}
		}

		view, err := state.ViewFor(turn)
		if err != nil {
			return Game{}, fmt.Errorf("view game seed %d seat %d: %w", seed, turn, err)
		}
		action, err := seats[turn].Choose(view, rng)
		if err != nil {
			return Game{}, &GameError{Seed: seed, Seat: turn, Err: err}
		}
		if state, err = state.Apply(action); err != nil {
			return Game{}, &GameError{Seed: seed, Seat: turn, Action: action, Err: err}
		}
		action.Cards = slices.Clone(action.Cards)
		actions = append(actions, action)
	}
}
