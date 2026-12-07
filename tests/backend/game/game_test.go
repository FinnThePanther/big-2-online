package game_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

func card(rank cards.Rank, suit cards.Suit) cards.Card {
	return cards.Card{Rank: rank, Suit: suit}
}

// deckWithSeatZero places the supplied cards first in seat 0's hand and deals
// every remaining standard card in stable order to complete a real deck.
func deckWithSeatZero(t *testing.T, selected ...cards.Card) []cards.Card {
	t.Helper()
	return deckWithHands(t, [4][]cards.Card{selected})
}

// deckWithHands reserves disjoint cards for each seat, then completes and
// interleaves their hands so New still deals a complete standard deck.
func deckWithHands(t *testing.T, reserved [4][]cards.Card) []cards.Card {
	t.Helper()
	standard := cards.NewDeck()
	seen := make(map[cards.Card]bool, 52)
	var hands [4][]cards.Card
	for seat, selected := range reserved {
		if len(selected) > 13 {
			t.Fatalf("seat %d fixture has more than 13 cards", seat)
		}
		for _, wanted := range selected {
			if seen[wanted] || !slices.Contains(standard, wanted) {
				t.Fatalf("invalid or repeated seat %d fixture card %v", seat, wanted)
			}
			seen[wanted] = true
		}
		hands[seat] = slices.Clone(selected)
	}
	remaining := make([]cards.Card, 0, 52-len(seen))
	for _, next := range standard {
		if !seen[next] {
			remaining = append(remaining, next)
		}
	}
	for seat := range hands {
		count := 13 - len(hands[seat])
		hands[seat] = append(hands[seat], remaining[:count]...)
		remaining = remaining[count:]
	}
	deck := make([]cards.Card, 0, 52)
	for i := 0; i < 13; i++ {
		for seat := range hands {
			deck = append(deck, hands[seat][i])
		}
	}
	return deck
}

func newGame(t *testing.T, deck []cards.Card, rules combinations.Rules) game.State {
	t.Helper()
	state, err := game.New(deck, rules)
	if err != nil {
		t.Fatalf("New(valid deck): %v", err)
	}
	if got := snapshot(t, state).Rules; got != rules {
		t.Fatalf("New(valid deck) snapshot rules = %+v, want %+v", got, rules)
	}
	return state
}

func snapshot(t *testing.T, state game.State) game.Snapshot {
	t.Helper()
	got, err := state.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot(valid state): %v", err)
	}
	return got
}

func apply(t *testing.T, state game.State, action game.Action) game.State {
	t.Helper()
	next, err := state.Apply(action)
	if err != nil {
		t.Fatalf("Apply(%+v): %v", action, err)
	}
	return next
}

// played checks the observable contract of an accepted play. Expected types
// and turns come from each hand-checked scenario, never Classify or Compare.
func played(t *testing.T, state game.State, seat int, selected []cards.Card, wantType combinations.Type, wantTurn int) game.State {
	t.Helper()
	before := snapshot(t, state)
	input := slices.Clone(selected)
	wantHands := before.Hands
	wantHands[seat] = slices.Clone(before.Hands[seat])
	for _, chosen := range selected {
		index := slices.Index(wantHands[seat], chosen)
		if index < 0 {
			t.Fatalf("seat %d does not own fixture card %v", seat, chosen)
		}
		wantHands[seat] = slices.Delete(wantHands[seat], index, index+1)
	}
	next := apply(t, state, game.Action{Kind: game.Play, Seat: seat, Cards: selected})
	got := snapshot(t, next)
	if got.CurrentPlay.Type != wantType || !slices.Equal(got.CurrentPlay.Cards, input) ||
		!reflect.DeepEqual(got.Hands, wantHands) || got.Turn != wantTurn || got.LastPlayer != seat ||
		got.Opening || got.PassCount != 0 || got.Passed != before.Passed || got.Rules != before.Rules {
		t.Fatalf("seat %d play %v: state = %+v, want type %v, turn %d, hands %v", seat, input, got, wantType, wantTurn, wantHands)
	}
	if wantTurn == -1 {
		if !got.Complete || got.Winner != seat || len(got.Hands[seat]) != 0 {
			t.Fatalf("winning response did not complete immediately: %+v", got)
		}
	} else if got.Complete || got.Winner != -1 {
		t.Fatalf("non-winning play completed the game: %+v", got)
	}
	if !slices.Equal(selected, input) || !reflect.DeepEqual(snapshot(t, state), before) {
		t.Fatal("accepted play changed caller selection or source state")
	}
	return next
}

func rejected(t *testing.T, state game.State, action game.Action) {
	t.Helper()
	before := snapshot(t, state)
	selected := slices.Clone(action.Cards)
	next, err := state.Apply(action)
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("Apply(%+v) error = %v, want descriptive error", action, err)
	}
	if _, err := next.Snapshot(); err == nil {
		t.Errorf("Apply(%+v) returned usable state on error", action)
	}
	if !slices.Equal(action.Cards, selected) {
		t.Errorf("Apply(%+v) changed caller selection from %v", action, selected)
	}
	if after := snapshot(t, state); !reflect.DeepEqual(after, before) {
		t.Errorf("Apply(%+v) changed source state: before %+v, after %+v", action, before, after)
	}
}

func TestNewDealsAndFindsOpeningSeat(t *testing.T) {
	ordered := cards.NewDeck()
	state := newGame(t, ordered, combinations.Rules{})
	got := snapshot(t, state)
	if got.Turn != 0 || !got.Opening || got.CurrentPlay.Type != combinations.Invalid || len(got.CurrentPlay.Cards) != 0 ||
		got.LastPlayer != -1 || got.PassCount != 0 || got.Passed != [4]bool{} || got.Complete || got.Winner != -1 || got.Rules.AllowTriplets {
		t.Fatalf("initial state = %+v", got)
	}
	for seat := range got.Hands {
		if len(got.Hands[seat]) != 13 {
			t.Errorf("seat %d has %d cards, want 13", seat, len(got.Hands[seat]))
		}
	}
	if got.Hands[0][0] != card(cards.Three, cards.Diamonds) ||
		got.Hands[0][1] != card(cards.Four, cards.Diamonds) ||
		got.Hands[1][0] != card(cards.Three, cards.Clubs) ||
		got.Hands[2][0] != card(cards.Three, cards.Hearts) ||
		got.Hands[3][0] != card(cards.Three, cards.Spades) {
		t.Errorf("game did not use round-robin deal: first cards %v %v %v %v", got.Hands[0][:2], got.Hands[1][0], got.Hands[2][0], got.Hands[3][0])
	}

	rotated := append(slices.Clone(ordered[49:]), ordered[:49]...)
	shifted := snapshot(t, newGame(t, rotated, combinations.Rules{}))
	if shifted.Turn != 3 || shifted.Hands[3][0] != card(cards.Three, cards.Diamonds) ||
		shifted.Hands[0][0] != card(cards.Two, cards.Clubs) ||
		shifted.Hands[1][0] != card(cards.Two, cards.Hearts) ||
		shifted.Hands[2][0] != card(cards.Two, cards.Spades) {
		t.Errorf("rotated deck opening/deal = %+v", shifted)
	}

	duplicate := slices.Clone(ordered)
	duplicate[1] = duplicate[0]
	for _, tc := range []struct {
		name string
		deck []cards.Card
	}{
		{"short", ordered[:51]},
		{"duplicate", duplicate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.deck)
			bad, err := game.New(tc.deck, combinations.Rules{})
			if err == nil || strings.TrimSpace(err.Error()) == "" {
				t.Fatalf("New(invalid deck) error = %v, want descriptive error", err)
			}
			if _, err := bad.Snapshot(); err == nil {
				t.Error("New(invalid deck) returned usable state")
			}
			if !slices.Equal(tc.deck, before) {
				t.Error("New(invalid deck) changed caller deck")
			}
		})
	}
}

func TestPlayValidationAndStatePreservation(t *testing.T) {
	initial := newGame(t, cards.NewDeck(), combinations.Rules{})
	threeDiamonds := card(cards.Three, cards.Diamonds)
	for _, tc := range []struct {
		name   string
		action game.Action
	}{
		{"wrong turn", game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Three, cards.Clubs)}}},
		{"negative seat", game.Action{Kind: game.Play, Seat: -1, Cards: []cards.Card{threeDiamonds}}},
		{"seat four", game.Action{Kind: game.Play, Seat: 4, Cards: []cards.Card{threeDiamonds}}},
		{"missing kind", game.Action{Seat: 0, Cards: []cards.Card{threeDiamonds}}},
		{"unknown kind", game.Action{Kind: game.ActionKind(255), Seat: 0, Cards: []cards.Card{threeDiamonds}}},
		{"empty play", game.Action{Kind: game.Play, Seat: 0}},
		{"invalid rank", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(0, cards.Diamonds)}}},
		{"invalid suit", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Three, cards.Spades+1)}}},
		{"unsupported four-card selection", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{
			threeDiamonds, card(cards.Four, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Six, cards.Diamonds),
		}}},
		{"missing opening card", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Four, cards.Diamonds)}}},
		{"duplicate selection", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds, threeDiamonds}}},
		{"unowned opening pair", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds, card(cards.Three, cards.Clubs)}}},
		{"illegal pair", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds, card(cards.Four, cards.Diamonds)}}},
		{"empty-trick pass", game.Action{Kind: game.Pass, Seat: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) { rejected(t, initial, tc.action) })
	}
	illegalFive := []cards.Card{threeDiamonds, card(cards.Four, cards.Diamonds), card(cards.Six, cards.Diamonds),
		card(cards.Eight, cards.Clubs), card(cards.Ten, cards.Hearts)}
	t.Run("owned illegal five-card selection", func(t *testing.T) {
		state := newGame(t, deckWithSeatZero(t, illegalFive...), combinations.Rules{})
		rejected(t, state, game.Action{Kind: game.Play, Seat: 0, Cards: illegalFive})
	})

	first := played(t, initial, 0, []cards.Card{threeDiamonds}, combinations.Single, 1)

	for _, tc := range []struct {
		name   string
		action game.Action
	}{
		{"pass payload", game.Action{Kind: game.Pass, Seat: 1, Cards: []cards.Card{card(cards.Three, cards.Clubs)}}},
		{"unowned response", game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Three, cards.Hearts)}}},
		{"wrong size legal flush", game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{
			card(cards.Three, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Seven, cards.Clubs),
			card(cards.Nine, cards.Clubs), card(cards.Jack, cards.Clubs),
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) { rejected(t, first, tc.action) })
	}
	second := played(t, first, 1, []cards.Card{card(cards.Four, cards.Clubs)}, combinations.Single, 2)
	rejected(t, second, game.Action{Kind: game.Play, Seat: 2, Cards: []cards.Card{card(cards.Three, cards.Hearts)}})
	played(t, second, 2, []cards.Card{card(cards.Five, cards.Hearts)}, combinations.Single, 3)
}

// Each rejected play must name the first failing check, in the engine's order.
// Seats hold: 0 = 3D 3C 3H 4D 4C 5D 6D, 1 = 8D 8C 9D, 2 = 4H, 3 = 3S 5C.
func TestPlayRejectionReasons(t *testing.T) {
	threeD, threeC, threeH, threeS := card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Three, cards.Spades)
	fourD, fourC, fourH := card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts)
	fiveD, fiveC, sixD := card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Six, cards.Diamonds)
	eightD, eightC, nineD := card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Nine, cards.Diamonds)
	deck := deckWithHands(t, [4][]cards.Card{
		{threeD, threeC, threeH, fourD, fourC, fiveD, sixD},
		{eightD, eightC, nineD},
		{fourH},
		{threeS, fiveC},
	})
	play := func(seat int, selected ...cards.Card) game.Action {
		return game.Action{Kind: game.Play, Seat: seat, Cards: selected}
	}
	pass := func(seat int) game.Action { return game.Action{Kind: game.Pass, Seat: seat} }
	lead := play(0, threeD)
	for _, tc := range []struct {
		name   string
		setup  []game.Action
		action game.Action
		want   game.Reason
	}{
		{"opening triplet with triplets off", nil, play(0, threeD, threeC, threeH), game.ReasonTripletsDisabled},
		{"four-card opening without 3D reports the count first", nil, play(0, fourD, fourC, fiveD, sixD), game.ReasonInvalidCardCount},
		{"pair that is not a combination", nil, play(0, threeD, fourD), game.ReasonNotACombination},
		{"duplicate cards", nil, play(0, threeD, threeD), game.ReasonNotACombination},
		{"invalid rank", nil, play(0, card(0, cards.Diamonds)), game.ReasonNotACombination},
		{"card held by another seat", nil, play(0, threeD, threeS), game.ReasonCardNotInHand},
		{"opening without 3D", nil, play(0, fourD), game.ReasonMissingThreeOfDiamonds},
		{"pair against a single", []game.Action{lead}, play(1, eightD, eightC), game.ReasonCardCountMismatch},
		{"lower single", []game.Action{lead, pass(1), play(2, fourH)}, play(3, threeS), game.ReasonDoesNotBeat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newGame(t, deck, combinations.Rules{})
			for _, step := range tc.setup {
				state = apply(t, state, step)
			}
			_, err := state.Apply(tc.action)
			var rejection *game.Rejection
			if !errors.As(err, &rejection) || rejection.Reason != tc.want {
				t.Fatalf("Apply(%+v) error = %v, want a rejection with reason %v", tc.action, err, tc.want)
			}
		})
	}
}

func TestPassLockoutAndTrickReset(t *testing.T) {
	state := newGame(t, cards.NewDeck(), combinations.Rules{})
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Three, cards.Diamonds)}})
	state = apply(t, state, game.Action{Kind: game.Pass, Seat: 1})
	firstPass := snapshot(t, state)
	if firstPass.Turn != 2 || firstPass.PassCount != 1 || firstPass.Passed != [4]bool{false, true, false, false} {
		t.Fatalf("first pass state = %+v", firstPass)
	}
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 2, Cards: []cards.Card{card(cards.Four, cards.Hearts)}})
	response := snapshot(t, state)
	if response.Turn != 3 || response.PassCount != 0 || response.Passed != [4]bool{false, true, false, false} ||
		response.LastPlayer != 2 || !slices.Equal(response.CurrentPlay.Cards, []cards.Card{card(cards.Four, cards.Hearts)}) {
		t.Fatalf("response after prior pass = %+v", response)
	}
	// Seat 1 passed, so a later play skips it, and it cannot act out of turn.
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{card(cards.Five, cards.Spades)}})
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Six, cards.Diamonds)}})
	if got := snapshot(t, state); got.Turn != 2 || got.Passed != [4]bool{false, true, false, false} {
		t.Fatalf("play before a passed seat = %+v", got)
	}
	rejected(t, state, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Seven, cards.Clubs)}})
	rejected(t, state, game.Action{Kind: game.Pass, Seat: 1})
	state = apply(t, state, game.Action{Kind: game.Pass, Seat: 2})
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{card(cards.Seven, cards.Spades)}})
	// Seats 1 and 2 already passed, so seat 0's pass ends the trick at once.
	state = apply(t, state, game.Action{Kind: game.Pass, Seat: 0})
	reset := snapshot(t, state)
	if reset.Turn != 3 || reset.PassCount != 0 || reset.Passed != [4]bool{} ||
		reset.CurrentPlay.Type != combinations.Invalid || len(reset.CurrentPlay.Cards) != 0 ||
		reset.LastPlayer != 3 || reset.Opening {
		t.Fatalf("reset state = %+v", reset)
	}
	rejected(t, state, game.Action{Kind: game.Pass, Seat: 3})
	// Everyone is back in for the new trick.
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{card(cards.Three, cards.Spades)}})
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Four, cards.Diamonds)}})
	if got := snapshot(t, state); got.Turn != 1 || got.LastPlayer != 0 || got.CurrentPlay.Type != combinations.Single {
		t.Fatalf("post-reset lead and wrap = %+v", got)
	}
}

func TestTripletRuleAndFullHouse(t *testing.T) {
	three := []cards.Card{
		card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts),
	}
	fullHouse := append(slices.Clone(three), card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs))
	higherFullHouse := []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs),
		card(cards.Five, cards.Hearts), card(cards.Six, cards.Diamonds), card(cards.Six, cards.Clubs)}
	for _, tc := range []struct {
		name  string
		rules combinations.Rules
	}{
		{"default", combinations.Rules{}},
		{"enabled", combinations.Rules{AllowTriplets: true}},
	} {
		t.Run("full house/"+tc.name, func(t *testing.T) {
			state := newGame(t, deckWithHands(t, [4][]cards.Card{fullHouse, higherFullHouse}), tc.rules)
			if !tc.rules.AllowTriplets {
				rejected(t, state, game.Action{Kind: game.Play, Seat: 0, Cards: three})
			}
			state = played(t, state, 0, fullHouse, combinations.FullHouse, 1)
			played(t, state, 1, higherFullHouse, combinations.FullHouse, 2)
		})
	}
	t.Run("enabled triplet", func(t *testing.T) {
		higher := []cards.Card{card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts)}
		state := newGame(t, deckWithHands(t, [4][]cards.Card{three, higher}), combinations.Rules{AllowTriplets: true})
		state = played(t, state, 0, three, combinations.Triplet, 1)
		played(t, state, 1, higher, combinations.Triplet, 2)
	})
}

func TestStateAndSnapshotIsolation(t *testing.T) {
	deck := cards.NewDeck()
	initial := newGame(t, deck, combinations.Rules{})
	deck[0] = cards.Card{}
	if got := snapshot(t, initial); got.Hands[0][0] != card(cards.Three, cards.Diamonds) {
		t.Fatalf("caller deck mutation changed game hand: %v", got.Hands[0])
	}
	selected := []cards.Card{card(cards.Three, cards.Diamonds)}
	afterOpen := apply(t, initial, game.Action{Kind: game.Play, Seat: 0, Cards: selected})
	selected[0] = cards.Card{}
	view := snapshot(t, afterOpen)
	view.Hands[0][0] = cards.Card{}
	view.CurrentPlay.Cards[0] = cards.Card{}
	fresh := snapshot(t, afterOpen)
	if fresh.Hands[0][0] != card(cards.Four, cards.Diamonds) ||
		!slices.Equal(fresh.CurrentPlay.Cards, []cards.Card{card(cards.Three, cards.Diamonds)}) {
		t.Fatalf("caller selection or snapshot mutation changed game state: %+v", fresh)
	}
	old := snapshot(t, initial)
	if old.Turn != 0 || !old.Opening || len(old.Hands[0]) != 13 || old.Hands[0][0] != card(cards.Three, cards.Diamonds) ||
		old.CurrentPlay.Type != combinations.Invalid {
		t.Fatalf("accepted transition changed previous state: %+v", old)
	}
	afterResponse := apply(t, afterOpen, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Four, cards.Clubs)}})
	if previous := snapshot(t, afterOpen); !reflect.DeepEqual(previous, fresh) {
		t.Fatalf("later transition changed previous state: before %+v, after %+v", fresh, previous)
	}
	if got := snapshot(t, afterResponse); got.Turn != 2 || got.LastPlayer != 1 || len(got.Hands[1]) != 12 {
		t.Fatalf("later transition state = %+v", got)
	}
}

func TestCompleteGameReplayAndTerminalRejection(t *testing.T) {
	// Seat 2 finishes 1st, seat 3 finishes 2nd, seat 0 finishes 3rd, and seat 1
	// takes 4th automatically.
	var hands [4][]cards.Card
	// Seat 2 (starts with 3D): 5 + 5 + 3 cards
	s2p1 := []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs)}
	s2p2 := []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Diamonds), card(cards.Six, cards.Clubs)}
	s2p3 := []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts)}
	hands[2] = slices.Concat(s2p1, s2p2, s2p3)
	// Seat 3: 5 + 5 + 3 cards
	s3p1 := []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts), card(cards.Nine, cards.Diamonds), card(cards.Nine, cards.Clubs)}
	s3p2 := []cards.Card{card(cards.Ten, cards.Diamonds), card(cards.Ten, cards.Clubs), card(cards.Ten, cards.Hearts), card(cards.Jack, cards.Diamonds), card(cards.Jack, cards.Clubs)}
	s3p3 := []cards.Card{card(cards.Queen, cards.Diamonds), card(cards.Queen, cards.Clubs), card(cards.Queen, cards.Hearts)}
	hands[3] = slices.Concat(s3p1, s3p2, s3p3)
	// Seat 0: 5 + 5 + 3 cards (flush, flush, triplet of Aces)
	s0p1 := []cards.Card{card(cards.Three, cards.Spades), card(cards.Four, cards.Spades), card(cards.Five, cards.Spades), card(cards.Six, cards.Spades), card(cards.Eight, cards.Spades)}
	s0p2 := []cards.Card{card(cards.Nine, cards.Spades), card(cards.Ten, cards.Spades), card(cards.Jack, cards.Spades), card(cards.Queen, cards.Spades), card(cards.Two, cards.Spades)}
	s0p3 := []cards.Card{card(cards.Ace, cards.Diamonds), card(cards.Ace, cards.Clubs), card(cards.Ace, cards.Hearts)}
	hands[0] = slices.Concat(s0p1, s0p2, s0p3)

	deck := deckWithHands(t, hands)
	rules := combinations.Rules{AllowTriplets: true}
	actions := []game.Action{
		// Seat 2 empties hand for 1st; remaining active seats pass so seat 3 leads next.
		{Kind: game.Play, Seat: 2, Cards: s2p1},
		{Kind: game.Pass, Seat: 3}, {Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 2, Cards: s2p2},
		{Kind: game.Pass, Seat: 3}, {Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 2, Cards: s2p3},
		{Kind: game.Pass, Seat: 3}, {Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		// Seat 3 empties hand for 2nd; seat 0 and seat 1 pass so seat 0 leads next.
		{Kind: game.Play, Seat: 3, Cards: s3p1},
		{Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 3, Cards: s3p2},
		{Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 3, Cards: s3p3},
		{Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		// Seat 0 empties hand for 3rd; seat 1 takes 4th automatically.
		{Kind: game.Play, Seat: 0, Cards: s0p1},
		{Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 0, Cards: s0p2},
		{Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 0, Cards: s0p3},
	}
	a := newGame(t, deck, rules)
	b := newGame(t, deck, rules)
	if !reflect.DeepEqual(snapshot(t, a), snapshot(t, b)) {
		t.Fatal("identical initialization produced different snapshots")
	}
	for i, action := range actions {
		a = apply(t, a, action)
		b = apply(t, b, action)
		left, right := snapshot(t, a), snapshot(t, b)
		if !reflect.DeepEqual(left, right) {
			t.Fatalf("replay diverged after action %d: %+v versus %+v", i, left, right)
		}
		if i == 8 && (left.Complete || left.Winner != -1 || !slices.Equal(left.Placements, []int{2}) || left.Turn != 3) {
			t.Fatalf("after 1st finish: state = %+v", left)
		}
		if i == 11 && (left.CurrentPlay.Type != combinations.Invalid || left.Turn != 3) {
			t.Fatalf("after everyone passed 1st finisher's play: state = %+v", left)
		}
		if i == 18 && (left.Complete || left.Winner != -1 || !slices.Equal(left.Placements, []int{2, 3}) || left.Turn != 0) {
			t.Fatalf("after 2nd finish: state = %+v", left)
		}
	}
	won := snapshot(t, a)
	if !won.Complete || won.Winner != 2 || !slices.Equal(won.Placements, []int{2, 3, 0, 1}) ||
		won.Turn != -1 || len(won.Hands[0]) != 0 || len(won.Hands[2]) != 0 || len(won.Hands[3]) != 0 || len(won.Hands[1]) != 13 ||
		won.CurrentPlay.Type != combinations.Triplet || !slices.Equal(won.CurrentPlay.Cards, s0p3) ||
		won.LastPlayer != 0 || won.PassCount != 0 || won.Passed != [4]bool{} {
		t.Fatalf("completed game state = %+v", won)
	}
	rejected(t, a, game.Action{Kind: game.Pass, Seat: 1})
	rejected(t, a, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{won.Hands[1][0]}})
}

func TestPlayOutTrickResetsWhenResponderFinishesOrIsSoleRemaining(t *testing.T) {
	// Seat 0 finishes 1st, then in a trick between seats 1, 2, 3:
	// seat 1 leads, seat 2 passes, seat 3 plays and finishes 2nd, and:
	// - subtest A: seat 1 beats seat 3's play -> seat 2 already passed, so trick resets at once to seat 1.
	// - subtest B: seat 1 passes -> all active seats passed, so trick resets and seat 1 (clockwise after 3) leads.
	var hands [4][]cards.Card
	s0p1 := []cards.Card{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs)}
	s0p2 := []cards.Card{card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Diamonds), card(cards.Six, cards.Clubs)}
	s0p3 := []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts)}
	hands[0] = slices.Concat(s0p1, s0p2, s0p3)

	s3p1 := []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs), card(cards.Eight, cards.Hearts), card(cards.Nine, cards.Diamonds), card(cards.Nine, cards.Clubs)}
	s3p2 := []cards.Card{card(cards.Ten, cards.Diamonds), card(cards.Ten, cards.Clubs), card(cards.Ten, cards.Hearts), card(cards.Jack, cards.Diamonds), card(cards.Jack, cards.Clubs)}
	s3p3 := []cards.Card{card(cards.Queen, cards.Diamonds), card(cards.Queen, cards.Clubs)}
	s3last := card(cards.Ace, cards.Spades)
	hands[3] = append(slices.Concat(s3p1, s3p2, s3p3), s3last)

	s1beat := card(cards.Two, cards.Spades)
	hands[1] = []cards.Card{card(cards.Three, cards.Spades), card(cards.King, cards.Hearts), s1beat}
	deck := deckWithHands(t, hands)
	s := newGame(t, deck, combinations.Rules{AllowTriplets: true})
	for _, play := range [][]cards.Card{s0p1, s0p2, s0p3} {
		s = apply(t, s, game.Action{Kind: game.Play, Seat: 0, Cards: play})
		for _, seat := range []int{1, 2, 3} {
			s = apply(t, s, game.Action{Kind: game.Pass, Seat: seat})
		}
	}
	s = apply(t, s, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Three, cards.Spades)}})
	s = apply(t, s, game.Action{Kind: game.Pass, Seat: 2})
	s = apply(t, s, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{card(cards.Queen, cards.Clubs)}})
	s = apply(t, s, game.Action{Kind: game.Pass, Seat: 1})
	for _, play := range [][]cards.Card{s3p1, s3p2} {
		s = apply(t, s, game.Action{Kind: game.Play, Seat: 3, Cards: play})
		s = apply(t, s, game.Action{Kind: game.Pass, Seat: 1})
		s = apply(t, s, game.Action{Kind: game.Pass, Seat: 2})
	}
	// Seat 3 leads QD, seat 1 beats with KH, seat 2 passes, seat 3 plays AS (finishes 2nd!).
	s = apply(t, s, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{card(cards.Queen, cards.Diamonds)}})
	s = apply(t, s, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.King, cards.Hearts)}})
	s = apply(t, s, game.Action{Kind: game.Pass, Seat: 2})
	s = apply(t, s, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{s3last}})
	mid := snapshot(t, s)
	if mid.Complete || !slices.Equal(mid.Placements, []int{0, 3}) || mid.Turn != 1 || !mid.Passed[2] {
		t.Fatalf("after seat 3 finishes 2nd: %+v", mid)
	}

	// Subcase A: seat 1 beats AS with 2S (still holds cards). Seat 2 already passed, so trick must reset at once to seat 1.
	beat := snapshot(t, apply(t, s, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{s1beat}}))
	if beat.Complete || beat.CurrentPlay.Type != combinations.Invalid || beat.Turn != 1 || beat.Passed != [4]bool{} || beat.PassCount != 0 {
		t.Fatalf("non-finishing play with all other active seats already passed did not reset immediately: %+v", beat)
	}

	// Subcase B: seat 1 passes. All remaining active seats have passed, so trick resets and next active clockwise after seat 3 (seat 1) leads.
	pass := snapshot(t, apply(t, s, game.Action{Kind: game.Pass, Seat: 1}))
	if pass.Complete || pass.CurrentPlay.Type != combinations.Invalid || pass.Turn != 1 || pass.Passed != [4]bool{} || pass.PassCount != 0 {
		t.Fatalf("pass after finished LastPlayer did not reset and hand lead to next active seat: %+v", pass)
	}
}

func TestUninitializedState(t *testing.T) {
	var zero game.State
	before := zero
	if _, err := zero.Snapshot(); err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("zero State.Snapshot error = %v, want descriptive error", err)
	}
	action := game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Three, cards.Diamonds)}}
	selected := slices.Clone(action.Cards)
	result, err := zero.Apply(action)
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Errorf("zero State.Apply(%+v) error = %v, want descriptive error", action, err)
	}
	if _, err := result.Snapshot(); err == nil {
		t.Errorf("zero State.Apply(%+v) returned usable state", action)
	}
	if !reflect.DeepEqual(zero, before) || !slices.Equal(action.Cards, selected) {
		t.Error("uninitialized rejection changed source state or caller selection")
	}
}
