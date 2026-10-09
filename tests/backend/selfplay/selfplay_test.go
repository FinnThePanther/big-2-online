package selfplay_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
	"big2online/backend/internal/selfplay"
)

func allEasy() [4]bots.Bot {
	return [4]bots.Bot{bots.Easy{}, bots.Easy{}, bots.Easy{}, bots.Easy{}}
}

// dealt rebuilds a game's deck from its seed, as the harness documents.
func dealt(t *testing.T, gameSeed uint64) [4][]cards.Card {
	t.Helper()
	deck, err := cards.Shuffle(cards.NewDeck(), rand.New(rand.NewPCG(gameSeed, 0)))
	if err != nil {
		t.Fatal(err)
	}
	hands, err := cards.Deal(deck)
	if err != nil {
		t.Fatal(err)
	}
	return hands
}

// AC12: 1,000 Easy-only games per triplet setting all finish. Each recorded
// game is replayed on a fresh game.State built from its seed, so the winner and
// every action are checked against the referee rather than the harness's word.
func TestRunPlaysEasyGamesToCompletion(t *testing.T) {
	const games = 1000
	for _, triplets := range []bool{false, true} {
		t.Run(fmt.Sprintf("triplets=%v", triplets), func(t *testing.T) {
			t.Parallel()
			rules := combinations.Rules{AllowTriplets: triplets}
			const seed = 40_000
			result, err := selfplay.Run(seed, games, rules, allEasy())
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(result.Games) != games {
				t.Fatalf("got %d games, want %d", len(result.Games), games)
			}
			var wins [4]int
			for i, played := range result.Games {
				if want := uint64(seed + i); played.Seed != want {
					t.Fatalf("game %d seed = %d, want %d", i, played.Seed, want)
				}
				deck, err := cards.Shuffle(cards.NewDeck(), rand.New(rand.NewPCG(played.Seed, 0)))
				if err != nil {
					t.Fatal(err)
				}
				state, err := game.New(deck, rules)
				if err != nil {
					t.Fatal(err)
				}
				for n, action := range played.Actions {
					if state, err = state.Apply(action); err != nil {
						t.Fatalf("game %d (seed %d) action %d %+v rejected on replay: %v", i, played.Seed, n, action, err)
					}
				}
				final, err := state.Snapshot()
				if err != nil {
					t.Fatal(err)
				}
				if !final.Complete || final.Winner != played.Winner || played.Winner < 0 || played.Winner > 3 {
					t.Fatalf("game %d (seed %d): recorded winner %d, replay complete=%v winner=%d", i, played.Seed, played.Winner, final.Complete, final.Winner)
				}
				wins[played.Winner]++
			}
			if result.Wins != wins {
				t.Errorf("Wins = %v, want tally %v", result.Wins, wins)
			}
		})
	}
}

// AC13: the same seed, count, rules and seats reproduce the same Result.
func TestRunIsReproducible(t *testing.T) {
	rules := combinations.Rules{AllowTriplets: true}
	first, err := selfplay.Run(7, 100, rules, allEasy())
	if err != nil {
		t.Fatal(err)
	}
	second, err := selfplay.Run(7, 100, rules, allEasy())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Error("two identical runs returned different Results")
	}
}

var errBoom = errors.New("bot exploded")

// trapBot plays like Easy until it is dealt the 2 of Spades; at its first turn
// of such a game it misbehaves. The trigger depends only on the view, so the
// failing game is known from the deck alone.
type trapBot struct{ illegal bool }

func (b trapBot) Choose(view game.PlayerView, rng *rand.Rand) (game.Action, error) {
	if len(view.Hand) == 13 && slices.Contains(view.Hand, cards.Card{Rank: cards.Two, Suit: cards.Spades}) {
		if b.illegal {
			// The same card twice is not a legal combination.
			return game.Action{Kind: game.Play, Seat: view.Seat, Cards: []cards.Card{view.Hand[0], view.Hand[0]}}, nil
		}
		return game.Action{}, errBoom
	}
	return bots.Easy{}.Choose(view, rng)
}

// AC14, AC15: a bot error or a rejected move stops Run with a *GameError that
// names the game seed and seat and wraps the cause. Easy bots fill the other
// seats, so the right bot must be consulted for the right seat.
func TestRunReportsBotFailures(t *testing.T) {
	cases := []struct {
		name    string
		seed    uint64
		seat    int
		illegal bool
	}{
		{"bot error", 9_000, 1, false},
		{"rejected play", 9_500, 3, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The first game in which the trap seat holds the 2 of Spades.
			wantSeed := tc.seed
			for !slices.Contains(dealt(t, wantSeed)[tc.seat], cards.Card{Rank: cards.Two, Suit: cards.Spades}) {
				wantSeed++
			}

			seats := allEasy()
			seats[tc.seat] = trapBot{illegal: tc.illegal}
			_, err := selfplay.Run(tc.seed, 200, combinations.Rules{}, seats)

			var gameErr *selfplay.GameError
			if !errors.As(err, &gameErr) {
				t.Fatalf("Run error = %v, want *selfplay.GameError", err)
			}
			if gameErr.Seed != wantSeed || gameErr.Seat != tc.seat {
				t.Errorf("GameError seed/seat = %d/%d, want %d/%d", gameErr.Seed, gameErr.Seat, wantSeed, tc.seat)
			}
			if !strings.Contains(err.Error(), strconv.FormatUint(wantSeed, 10)) || !strings.Contains(err.Error(), gameErr.Err.Error()) {
				t.Errorf("error text %q should name seed %d and the cause %q", err, wantSeed, gameErr.Err)
			}
			if tc.illegal {
				var rejection *game.Rejection
				if !errors.As(err, &rejection) || rejection.Reason != game.ReasonNotACombination {
					t.Errorf("error %v does not wrap a not-a-combination Rejection", err)
				}
				if gameErr.Action.Kind != game.Play || gameErr.Action.Seat != tc.seat || len(gameErr.Action.Cards) != 2 {
					t.Errorf("GameError.Action = %+v, want the rejected two-card play", gameErr.Action)
				}
			} else {
				if !errors.Is(err, errBoom) {
					t.Errorf("error %v does not wrap the bot's error", err)
				}
				if gameErr.Action.Kind != 0 || len(gameErr.Action.Cards) != 0 {
					t.Errorf("GameError.Action = %+v, want zero when the bot returned no action", gameErr.Action)
				}
			}
		})
	}
}

// Run refuses arguments that cannot produce a meaningful Result.
func TestRunRejectsBadArguments(t *testing.T) {
	missingSeat := allEasy()
	missingSeat[2] = nil
	cases := []struct {
		name  string
		games int
		seats [4]bots.Bot
	}{
		{"no games", 0, allEasy()},
		{"negative games", -3, allEasy()},
		{"nil seat", 1, missingSeat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := selfplay.Run(1, tc.games, combinations.Rules{}, tc.seats); err == nil {
				t.Error("Run succeeded, want error")
			}
		})
	}
}
