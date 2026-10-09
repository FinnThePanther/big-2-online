package bots_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

const (
	rankSymbols = "3456789TJQKA2"
	suitSymbols = "DCHS"
)

// mustCards parses hand-written fixtures such as "3D TC 2S". A bad literal is a
// bug in the test file itself, so it panics.
func mustCards(spec string) []cards.Card {
	var out []cards.Card
	for _, token := range strings.Fields(spec) {
		if len(token) != 2 || strings.IndexByte(rankSymbols, token[0]) < 0 || strings.IndexByte(suitSymbols, token[1]) < 0 {
			panic("bad card fixture " + token)
		}
		out = append(out, cards.Card{
			Rank: cards.Three + cards.Rank(strings.IndexByte(rankSymbols, token[0])),
			Suit: cards.Diamonds + cards.Suit(strings.IndexByte(suitSymbols, token[1])),
		})
	}
	return out
}

func cardString(c cards.Card) string {
	return string([]byte{rankSymbols[c.Rank-cards.Three], suitSymbols[c.Suit-cards.Diamonds]})
}

func playOf(seat int, spec string) game.Action {
	return game.Action{Kind: game.Play, Seat: seat, Cards: mustCards(spec)}
}

func passOf(seat int) game.Action { return game.Action{Kind: game.Pass, Seat: seat} }

// listOf builds an expected list in documented order: pass first, then plays.
func listOf(seat int, pass bool, plays ...string) []game.Action {
	var out []game.Action
	if pass {
		out = append(out, passOf(seat))
	}
	for _, spec := range plays {
		out = append(out, playOf(seat, spec))
	}
	return out
}

// describe renders an action with its cards sorted, so it doubles as a set key.
func describe(a game.Action) string {
	if a.Kind == game.Pass {
		return fmt.Sprintf("pass(seat %d)", a.Seat)
	}
	sorted := slices.Clone(a.Cards)
	slices.SortFunc(sorted, cards.Compare)
	parts := make([]string, len(sorted))
	for i, c := range sorted {
		parts[i] = cardString(c)
	}
	return fmt.Sprintf("play(seat %d: %s)", a.Seat, strings.Join(parts, " "))
}

func sameAction(a, b game.Action) bool {
	return a.Kind == b.Kind && a.Seat == b.Seat && slices.Equal(a.Cards, b.Cards)
}

func newView(seat int, hand string, triplets bool) game.PlayerView {
	view := game.PlayerView{
		Seat: seat, Hand: mustCards(hand), Rules: combinations.Rules{AllowTriplets: triplets},
		Turn: seat, LastPlayer: -1, Winner: -1,
	}
	view.HandCounts = [4]int{13, 13, 13, 13}
	view.HandCounts[seat] = len(view.Hand)
	return view
}

func asOpening(view game.PlayerView) game.PlayerView {
	view.Opening = true
	return view
}

func responding(view game.PlayerView, kind combinations.Type, current string) game.PlayerView {
	view.CurrentPlay = combinations.Combination{Type: kind, Cards: mustCards(current)}
	view.LastPlayer = (view.Seat + 3) % 4
	return view
}

func alreadyPassed(view game.PlayerView) game.PlayerView {
	view.Passed[view.Seat] = true
	view.PassCount = 1
	return view
}

type fixture struct {
	name string
	view game.PlayerView
	want []game.Action // documented order
}

// Every expected list below is hand-checked. Hands are small so that the
// complete set of legal plays can be verified by eye.
var (
	// Hand: 3D 3C 3H 4H 5S 6D 7C. Only the straight 3D-7C contains the 3D;
	// the straight built on 3C or 3H and every other five-card subset is illegal.
	openingTriplets = fixture{"opening, triplets on", asOpening(newView(1, "3D 3C 3H 4H 5S 6D 7C", true)),
		listOf(1, false, "3D", "3D 3C", "3D 3H", "3D 3C 3H", "3D 4H 5S 6D 7C")}
	openingNoTriplets = fixture{"opening, triplets off", asOpening(newView(1, "3D 3C 3H 4H 5S 6D 7C", false)),
		listOf(1, false, "3D", "3D 3C", "3D 3H", "3D 4H 5S 6D 7C")}

	// An empty trick that is not the opening: no pass, every legal play.
	leadPair = fixture{"lead with a pair", newView(3, "4D 4C 9H", false),
		listOf(3, false, "4D", "4C", "9H", "4D 4C")}

	// A-2-3-4-5 and 2-3-4-5-6 are straights; 2-A-K-Q-J (JH QC KD AS 2D) is not.
	// 2-3-4-5-6 precedes A-2-3-4-5 because 6S sits before AS in the sorted hand.
	leadStraights = fixture{"lead with low and wrapping straights", newView(2, "3C 4D 5H 6S JH QC KD AS 2D", false),
		listOf(2, false, "3C", "4D", "5H", "6S", "JH", "QC", "KD", "AS", "2D",
			"3C 4D 5H 6S 2D", "3C 4D 5H AS 2D")}

	// One four-of-a-kind per possible kicker; no full house or triplet exists.
	leadQuads = fixture{"lead with a four-of-a-kind per kicker", newView(0, "7D 7C 7H 7S 9D JC", false),
		listOf(0, false, "7D", "7C", "7H", "7S", "9D", "JC",
			"7D 7C", "7D 7H", "7D 7S", "7C 7H", "7C 7S", "7H 7S",
			"7D 7C 7H 7S 9D", "7D 7C 7H 7S JC")}

	// Every five-card subset of six cards is a full house (one per pair choice
	// and triple choice), legal although triplets are off; no 3-card plays.
	leadFullHouses = fixture{"lead with full houses, triplets off", newView(1, "5D 5C 5H 8D 8C 8H", false),
		listOf(1, false, "5D", "5C", "5H", "8D", "8C", "8H",
			"5D 5C", "5D 5H", "5C 5H", "8D 8C", "8D 8H", "8C 8H",
			"5D 5C 5H 8D 8C", "5D 5C 5H 8D 8H", "5D 5C 5H 8C 8H",
			"5D 5C 8D 8C 8H", "5D 5H 8D 8C 8H", "5C 5H 8D 8C 8H")}

	// Only pairs that beat 5D-5H are listed: 5C-5S wins on the high suit and the
	// 4s lose. Plays of another size (singles, the triplet of 6s, five-card
	// hands) are never listed against a pair.
	respondPair = fixture{"respond to a pair", responding(newView(3, "4D 4C 5C 5S 6D 6H 6S KD KC", true), combinations.Pair, "5D 5H"),
		listOf(3, true, "5C 5S", "6D 6H", "6D 6S", "6H 6S", "KD KC")}

	// 7D loses to 7C on suit; 7H, 9S and 2S beat it.
	respondSingle = fixture{"respond to a single", responding(newView(0, "7D 7H 9S 2S", false), combinations.Single, "7C"),
		listOf(0, true, "7H", "9S", "2S")}

	// Quads beat the full house, one per kicker (equal strength); the four lower
	// full houses of fives do not.
	respondFullHouse = fixture{"respond to a full house", responding(newView(2, "5D 5C 5H 5S 9D 9C", false), combinations.FullHouse, "3D 3C 8D 8C 8H"),
		listOf(2, true, "5D 5C 5H 5S 9D", "5D 5C 5H 5S 9C")}

	// The flush is the weakest beating play but sorts last in list order.
	respondStraight = fixture{"respond to a straight", responding(newView(1, "4D 4C 4H 4S 9D JD KD 2D", false), combinations.Straight, "5C 6H 7S 8C 9H"),
		listOf(1, true, "4D 4C 4H 4S 9D", "4D 4C 4H 4S JD", "4D 4C 4H 4S KD", "4D 4C 4H 4S 2D", "4D 9D JD KD 2D")}

	passedSeat = fixture{"seat that already passed", alreadyPassed(responding(newView(2, "9S 2S", false), combinations.Single, "7C")),
		listOf(2, true)}

	noBeatingPlay = fixture{"nothing beats the trick", responding(newView(0, "3D 5C", false), combinations.Single, "2S"),
		listOf(0, true)}
)

var fixtures = []fixture{
	openingTriplets, openingNoTriplets, leadPair, leadStraights, leadQuads, leadFullHouses,
	respondPair, respondSingle, respondFullHouse, respondStraight, passedSeat, noBeatingPlay,
}

// AC2, AC4, AC5: exactly the hand-checked moves in documented order, stable
// across calls, independent of the order of the hand supplied in the view, with
// each play's cards ascending.
func TestLegalMovesDocumentedOrder(t *testing.T) {
	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			got := bots.LegalMoves(tc.view)
			if !equalLists(got, tc.want) {
				t.Errorf("order:\n got %s\nwant %s", describeList(got), describeList(tc.want))
			}
			if again := bots.LegalMoves(tc.view); !equalLists(again, got) {
				t.Errorf("second call differs:\n got %s\nwant %s", describeList(again), describeList(got))
			}
			reversed := tc.view
			reversed.Hand = slices.Clone(tc.view.Hand)
			slices.Reverse(reversed.Hand)
			if shuffled := bots.LegalMoves(reversed); !equalLists(shuffled, tc.want) {
				t.Errorf("unsorted hand changes the result:\n got %s\nwant %s", describeList(shuffled), describeList(tc.want))
			}
		})
	}
}

// AC6: a view that is not the seat's turn, or a finished game, has no moves.
func TestInvalidViewsHaveNoMoves(t *testing.T) {
	notTurn := newView(0, "3D 4C", false)
	notTurn.Turn = 1
	finished := newView(0, "4C", false)
	finished.Complete = true
	finished.Winner = 2
	for name, view := range map[string]game.PlayerView{"not this seat's turn": notTurn, "complete game": finished} {
		t.Run(name, func(t *testing.T) {
			if got := bots.LegalMoves(view); len(got) != 0 {
				t.Errorf("LegalMoves = %s, want none", describeList(got))
			}
			if action, err := (bots.Easy{}).Choose(view, newRNG(1)); err == nil {
				t.Errorf("Easy.Choose = %s, want error", describe(action))
			}
		})
	}
}

func equalLists(a, b []game.Action) bool {
	return slices.EqualFunc(a, b, sameAction)
}

func describeList(list []game.Action) string {
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = describe(a)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
