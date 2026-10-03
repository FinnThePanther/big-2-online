package game_test

import (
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
	if len(selected) > 13 {
		t.Fatal("seat 0 fixture has more than 13 cards")
	}
	remaining := cards.NewDeck()
	seatZero := slices.Clone(selected)
	seen := make(map[cards.Card]bool, len(selected))
	for _, wanted := range selected {
		if seen[wanted] || !slices.Contains(remaining, wanted) {
			t.Fatalf("invalid seat 0 fixture card %v", wanted)
		}
		seen[wanted] = true
	}
	for _, next := range remaining {
		if !seen[next] && len(seatZero) < 13 {
			seatZero = append(seatZero, next)
			seen[next] = true
		}
	}
	other := make([]cards.Card, 0, 39)
	for _, next := range remaining {
		if !seen[next] {
			other = append(other, next)
		}
	}
	deck := make([]cards.Card, 0, 52)
	for i := 0; i < 13; i++ {
		deck = append(deck, seatZero[i], other[3*i], other[3*i+1], other[3*i+2])
	}
	return deck
}

func newGame(t *testing.T, deck []cards.Card, rules combinations.Rules) game.State {
	t.Helper()
	state, err := game.New(deck, rules)
	if err != nil {
		t.Fatalf("New(valid deck): %v", err)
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
		{"missing opening card", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Four, cards.Diamonds)}}},
		{"duplicate selection", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds, threeDiamonds}}},
		{"unowned opening pair", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds, card(cards.Three, cards.Clubs)}}},
		{"illegal pair", game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds, card(cards.Four, cards.Diamonds)}}},
		{"empty-trick pass", game.Action{Kind: game.Pass, Seat: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) { rejected(t, initial, tc.action) })
	}

	first := apply(t, initial, game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{threeDiamonds}})
	firstView := snapshot(t, first)
	if firstView.Turn != 1 || firstView.Opening || firstView.LastPlayer != 0 ||
		firstView.CurrentPlay.Type != combinations.Single || !slices.Equal(firstView.CurrentPlay.Cards, []cards.Card{threeDiamonds}) ||
		len(firstView.Hands[0]) != 12 || firstView.Hands[0][0] != card(cards.Four, cards.Diamonds) {
		t.Fatalf("opening play state = %+v", firstView)
	}
	if snapshot(t, initial).Opening != true || snapshot(t, initial).Hands[0][0] != threeDiamonds {
		t.Error("opening play consumed the source state's opening requirement or cards")
	}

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
	second := apply(t, first, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Four, cards.Clubs)}})
	rejected(t, second, game.Action{Kind: game.Play, Seat: 2, Cards: []cards.Card{card(cards.Three, cards.Hearts)}})
	third := apply(t, second, game.Action{Kind: game.Play, Seat: 2, Cards: []cards.Card{card(cards.Five, cards.Hearts)}})
	thirdView := snapshot(t, third)
	if thirdView.Turn != 3 || thirdView.LastPlayer != 2 || thirdView.CurrentPlay.Type != combinations.Single ||
		!slices.Equal(thirdView.CurrentPlay.Cards, []cards.Card{card(cards.Five, cards.Hearts)}) ||
		len(thirdView.Hands[2]) != 12 || thirdView.Hands[2][0] != card(cards.Three, cards.Hearts) {
		t.Fatalf("higher response state = %+v", thirdView)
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
	state = apply(t, state, game.Action{Kind: game.Pass, Seat: 3})
	if got := snapshot(t, state); got.Turn != 0 || got.PassCount != 1 {
		t.Fatalf("D pass state = %+v", got)
	}
	state = apply(t, state, game.Action{Kind: game.Pass, Seat: 0})
	if got := snapshot(t, state); got.Turn != 1 || got.PassCount != 2 {
		t.Fatalf("A pass state = %+v", got)
	}
	rejected(t, state, game.Action{Kind: game.Play, Seat: 1, Cards: []cards.Card{card(cards.Five, cards.Clubs)}})
	state = apply(t, state, game.Action{Kind: game.Pass, Seat: 1})
	reset := snapshot(t, state)
	if reset.Turn != 2 || reset.PassCount != 0 || reset.Passed != [4]bool{} ||
		reset.CurrentPlay.Type != combinations.Invalid || len(reset.CurrentPlay.Cards) != 0 ||
		reset.LastPlayer != 2 || reset.Opening {
		t.Fatalf("reset state = %+v", reset)
	}
	rejected(t, state, game.Action{Kind: game.Pass, Seat: 2})
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 2, Cards: []cards.Card{card(cards.Three, cards.Hearts)}})
	state = apply(t, state, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{card(cards.Three, cards.Spades)}})
	if got := snapshot(t, state); got.Turn != 0 || got.LastPlayer != 3 || got.CurrentPlay.Type != combinations.Single {
		t.Fatalf("post-reset lead and wrap = %+v", got)
	}
}

func TestTripletRuleAndFullHouse(t *testing.T) {
	three := []cards.Card{
		card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts),
	}
	fullHouse := append(slices.Clone(three), card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs))
	deck := deckWithSeatZero(t, fullHouse...)
	defaultGame := newGame(t, deck, combinations.Rules{})
	rejected(t, defaultGame, game.Action{Kind: game.Play, Seat: 0, Cards: three})
	defaultGame = apply(t, defaultGame, game.Action{Kind: game.Play, Seat: 0, Cards: fullHouse})
	defaultView := snapshot(t, defaultGame)
	if defaultView.Rules.AllowTriplets || defaultView.CurrentPlay.Type != combinations.FullHouse ||
		!slices.Equal(defaultView.CurrentPlay.Cards, fullHouse) || len(defaultView.Hands[0]) != 8 {
		t.Fatalf("default-rules full house = %+v", defaultView)
	}

	tripletGame := newGame(t, deck, combinations.Rules{AllowTriplets: true})
	tripletGame = apply(t, tripletGame, game.Action{Kind: game.Play, Seat: 0, Cards: three})
	tripletView := snapshot(t, tripletGame)
	if !tripletView.Rules.AllowTriplets || tripletView.CurrentPlay.Type != combinations.Triplet ||
		!slices.Equal(tripletView.CurrentPlay.Cards, three) || len(tripletView.Hands[0]) != 10 {
		t.Fatalf("enabled-rules triplet = %+v", tripletView)
	}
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
	first := []cards.Card{
		card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts),
		card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs),
	}
	second := []cards.Card{
		card(cards.Five, cards.Diamonds), card(cards.Five, cards.Clubs), card(cards.Five, cards.Hearts),
		card(cards.Six, cards.Diamonds), card(cards.Six, cards.Clubs),
	}
	third := []cards.Card{
		card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs), card(cards.Seven, cards.Hearts),
	}
	seatZero := append(append(slices.Clone(first), second...), third...)
	baseDeck := deckWithSeatZero(t, seatZero...)
	deck := append(slices.Clone(baseDeck[50:]), baseDeck[:50]...)
	rules := combinations.Rules{AllowTriplets: true}
	actions := []game.Action{
		{Kind: game.Play, Seat: 2, Cards: first},
		{Kind: game.Pass, Seat: 3}, {Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 2, Cards: second},
		{Kind: game.Pass, Seat: 3}, {Kind: game.Pass, Seat: 0}, {Kind: game.Pass, Seat: 1},
		{Kind: game.Play, Seat: 2, Cards: third},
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
	}
	won := snapshot(t, a)
	if !won.Complete || won.Winner != 2 || won.Turn != -1 || len(won.Hands[2]) != 0 ||
		won.CurrentPlay.Type != combinations.Triplet || !slices.Equal(won.CurrentPlay.Cards, third) ||
		won.LastPlayer != 2 || won.PassCount != 0 || won.Passed != [4]bool{} {
		t.Fatalf("immediate victory state = %+v", won)
	}
	rejected(t, a, game.Action{Kind: game.Pass, Seat: 3})
	rejected(t, a, game.Action{Kind: game.Play, Seat: 3, Cards: []cards.Card{won.Hands[3][0]}})
}

func TestUninitializedState(t *testing.T) {
	var zero game.State
	if _, err := zero.Snapshot(); err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("zero State.Snapshot error = %v, want descriptive error", err)
	}
	action := game.Action{Kind: game.Play, Seat: 0, Cards: []cards.Card{card(cards.Three, cards.Diamonds)}}
	result, err := zero.Apply(action)
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Errorf("zero State.Apply(%+v) error = %v, want descriptive error", action, err)
	}
	if _, err := result.Snapshot(); err == nil {
		t.Errorf("zero State.Apply(%+v) returned usable state", action)
	}
}
