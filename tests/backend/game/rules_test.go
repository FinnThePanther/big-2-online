package game_test

import (
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

func TestLegalCombinationLeadsAndResponses(t *testing.T) {
	cases := []struct {
		name  string
		kind  combinations.Type
		plays [4][]cards.Card
	}{
		{"pair highest suit", combinations.Pair, [4][]cards.Card{
			{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs)},
			{card(cards.Three, cards.Hearts), card(cards.Three, cards.Spades)},
		}},
		// The four sequences are lowest, ordinary low, royal, and highest.
		// Their ranks/suits are disjoint across seats in a real deck.
		{"special straight ordering", combinations.Straight, [4][]cards.Card{
			{card(cards.Ace, cards.Diamonds), card(cards.Two, cards.Clubs), card(cards.Three, cards.Diamonds), card(cards.Four, cards.Hearts), card(cards.Five, cards.Spades)},
			{card(cards.Three, cards.Clubs), card(cards.Four, cards.Diamonds), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades), card(cards.Seven, cards.Diamonds)},
			{card(cards.Ten, cards.Diamonds), card(cards.Jack, cards.Clubs), card(cards.Queen, cards.Hearts), card(cards.King, cards.Spades), card(cards.Ace, cards.Clubs)},
			{card(cards.Two, cards.Diamonds), card(cards.Three, cards.Hearts), card(cards.Four, cards.Spades), card(cards.Five, cards.Diamonds), card(cards.Six, cards.Clubs)},
		}},
		{"flush", combinations.Flush, [4][]cards.Card{
			{card(cards.Three, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Seven, cards.Diamonds), card(cards.Nine, cards.Diamonds), card(cards.Jack, cards.Diamonds)},
			{card(cards.Three, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Seven, cards.Clubs), card(cards.Nine, cards.Clubs), card(cards.Queen, cards.Clubs)},
		}},
		{"four of a kind ignores kicker", combinations.FourOfAKind, [4][]cards.Card{
			{card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Three, cards.Spades), card(cards.Two, cards.Spades)},
			{card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Four, cards.Spades), card(cards.Five, cards.Diamonds)},
		}},
		{"straight flush", combinations.StraightFlush, [4][]cards.Card{
			{card(cards.Three, cards.Diamonds), card(cards.Four, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Six, cards.Diamonds), card(cards.Seven, cards.Diamonds)},
			{card(cards.Four, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Six, cards.Clubs), card(cards.Seven, cards.Clubs), card(cards.Eight, cards.Clubs)},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := newGame(t, deckWithHands(t, tc.plays), combinations.Rules{})
			for seat, selected := range tc.plays {
				if len(selected) != 0 {
					state = played(t, state, seat, selected, tc.kind, [4]int{1, 2, 3, 0}[seat])
				}
			}
		})
	}
}

func TestFiveCardCategoryResponses(t *testing.T) {
	// Each stronger category wins even with a lower intrinsic rank/sequence.
	cases := []struct {
		name                   string
		lead, response         []cards.Card
		leadType, responseType combinations.Type
	}{
		{"straight below flush",
			[]cards.Card{card(cards.Two, cards.Diamonds), card(cards.Three, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Five, cards.Hearts), card(cards.Six, cards.Spades)},
			[]cards.Card{card(cards.Three, cards.Clubs), card(cards.Five, cards.Clubs), card(cards.Seven, cards.Clubs), card(cards.Nine, cards.Clubs), card(cards.Jack, cards.Clubs)},
			combinations.Straight, combinations.Flush},
		{"flush below full house",
			[]cards.Card{card(cards.Three, cards.Diamonds), card(cards.Five, cards.Diamonds), card(cards.Seven, cards.Diamonds), card(cards.Nine, cards.Diamonds), card(cards.Ace, cards.Diamonds)},
			[]cards.Card{card(cards.Three, cards.Clubs), card(cards.Three, cards.Hearts), card(cards.Three, cards.Spades), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts)},
			combinations.Flush, combinations.FullHouse},
		{"full house below four of a kind",
			[]cards.Card{card(cards.King, cards.Diamonds), card(cards.King, cards.Clubs), card(cards.King, cards.Hearts), card(cards.Three, cards.Diamonds), card(cards.Three, cards.Clubs)},
			[]cards.Card{card(cards.Four, cards.Diamonds), card(cards.Four, cards.Clubs), card(cards.Four, cards.Hearts), card(cards.Four, cards.Spades), card(cards.Five, cards.Diamonds)},
			combinations.FullHouse, combinations.FourOfAKind},
		{"four of a kind below straight flush",
			[]cards.Card{card(cards.King, cards.Diamonds), card(cards.King, cards.Clubs), card(cards.King, cards.Hearts), card(cards.King, cards.Spades), card(cards.Three, cards.Diamonds)},
			[]cards.Card{card(cards.Ace, cards.Clubs), card(cards.Two, cards.Clubs), card(cards.Three, cards.Clubs), card(cards.Four, cards.Clubs), card(cards.Five, cards.Clubs)},
			combinations.FourOfAKind, combinations.StraightFlush},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := newGame(t, deckWithHands(t, [4][]cards.Card{tc.lead, tc.response}), combinations.Rules{})
			state = played(t, state, 0, tc.lead, tc.leadType, 1)
			played(t, state, 1, tc.response, tc.responseType, 2)
		})
	}
}

func TestDefaultRulesCompleteGameWinsOnResponse(t *testing.T) {
	opening := []cards.Card{card(cards.Three, cards.Diamonds)}
	firstResponse := []cards.Card{card(cards.Four, cards.Diamonds)}
	secondResponse := []cards.Card{card(cards.Five, cards.Diamonds)}
	thirdResponse := []cards.Card{card(cards.Six, cards.Diamonds)}
	pairLead := []cards.Card{card(cards.Seven, cards.Diamonds), card(cards.Seven, cards.Clubs)}
	pairResponse := []cards.Card{card(cards.Seven, cards.Hearts), card(cards.Seven, cards.Spades)}
	winnerPair := []cards.Card{card(cards.Eight, cards.Diamonds), card(cards.Eight, cards.Clubs)}
	straightLead := []cards.Card{card(cards.Eight, cards.Hearts), card(cards.Nine, cards.Spades), card(cards.Ten, cards.Spades), card(cards.Jack, cards.Spades), card(cards.Queen, cards.Spades)}
	straightResponse := []cards.Card{card(cards.Ten, cards.Hearts), card(cards.Jack, cards.Clubs), card(cards.Queen, cards.Diamonds), card(cards.King, cards.Hearts), card(cards.Ace, cards.Clubs)}
	flushLead := []cards.Card{card(cards.Three, cards.Hearts), card(cards.Six, cards.Hearts), card(cards.Jack, cards.Hearts), card(cards.Queen, cards.Hearts), card(cards.Ace, cards.Hearts)}
	winningResponse := []cards.Card{card(cards.Nine, cards.Diamonds), card(cards.Nine, cards.Clubs), card(cards.Nine, cards.Hearts), card(cards.Ten, cards.Diamonds), card(cards.Ten, cards.Clubs)}
	var hands [4][]cards.Card
	hands[0] = append(hands[0], opening...)
	hands[0] = append(hands[0], pairResponse...)
	hands[1] = append(hands[1], firstResponse...)
	hands[1] = append(hands[1], winnerPair...)
	hands[1] = append(hands[1], straightLead...)
	hands[1] = append(hands[1], winningResponse...)
	hands[2] = append(hands[2], secondResponse...)
	hands[2] = append(hands[2], straightResponse...)
	hands[2] = append(hands[2], flushLead...)
	hands[3] = append(hands[3], thirdResponse...)
	hands[3] = append(hands[3], pairLead...)
	state := newGame(t, deckWithHands(t, hands), combinations.Rules{})
	actions := []struct {
		action   game.Action
		kind     combinations.Type
		wantTurn int
	}{
		{game.Action{Kind: game.Play, Seat: 0, Cards: opening}, combinations.Single, 1},
		{game.Action{Kind: game.Play, Seat: 1, Cards: firstResponse}, combinations.Single, 2},
		{game.Action{Kind: game.Play, Seat: 2, Cards: secondResponse}, combinations.Single, 3},
		{game.Action{Kind: game.Play, Seat: 3, Cards: thirdResponse}, combinations.Single, 0},
		{game.Action{Kind: game.Pass, Seat: 0}, combinations.Single, 1},
		{game.Action{Kind: game.Pass, Seat: 1}, combinations.Single, 2},
		{game.Action{Kind: game.Pass, Seat: 2}, combinations.Invalid, 3},
		{game.Action{Kind: game.Play, Seat: 3, Cards: pairLead}, combinations.Pair, 0},
		{game.Action{Kind: game.Play, Seat: 0, Cards: pairResponse}, combinations.Pair, 1},
		{game.Action{Kind: game.Play, Seat: 1, Cards: winnerPair}, combinations.Pair, 2},
		{game.Action{Kind: game.Pass, Seat: 2}, combinations.Pair, 3},
		{game.Action{Kind: game.Pass, Seat: 3}, combinations.Pair, 0},
		{game.Action{Kind: game.Pass, Seat: 0}, combinations.Invalid, 1},
		{game.Action{Kind: game.Play, Seat: 1, Cards: straightLead}, combinations.Straight, 2},
		{game.Action{Kind: game.Play, Seat: 2, Cards: straightResponse}, combinations.Straight, 3},
		{game.Action{Kind: game.Pass, Seat: 3}, combinations.Straight, 0},
		{game.Action{Kind: game.Pass, Seat: 0}, combinations.Straight, 1},
		{game.Action{Kind: game.Pass, Seat: 1}, combinations.Invalid, 2},
		{game.Action{Kind: game.Play, Seat: 2, Cards: flushLead}, combinations.Flush, 3},
		{game.Action{Kind: game.Pass, Seat: 3}, combinations.Flush, 0},
		{game.Action{Kind: game.Pass, Seat: 0}, combinations.Flush, 1},
		{game.Action{Kind: game.Play, Seat: 1, Cards: winningResponse}, combinations.FullHouse, -1},
	}
	var successful [4]bool
	for i, step := range actions {
		if step.action.Kind == game.Play {
			state = played(t, state, step.action.Seat, step.action.Cards, step.kind, step.wantTurn)
			successful[step.action.Seat] = true
		} else {
			state = apply(t, state, step.action)
		}
		got := snapshot(t, state)
		if got.Rules.AllowTriplets || got.CurrentPlay.Type != step.kind || got.Turn != step.wantTurn {
			t.Fatalf("action %d state = %+v, want default rules, type %v, turn %d", i, got, step.kind, step.wantTurn)
		}
		if step.kind == combinations.Invalid && (got.PassCount != 0 || got.Passed != [4]bool{} ||
			len(got.CurrentPlay.Cards) != 0 || got.LastPlayer != step.wantTurn || got.Opening) {
			t.Fatalf("action %d did not reset to its last successful player: %+v", i, got)
		}
		if i < len(actions)-1 && (got.Complete || got.Winner != -1) {
			t.Fatalf("game completed before final response at action %d: %+v", i, got)
		}
	}
	if successful != [4]bool{true, true, true, true} {
		t.Fatalf("successful seats = %v, want all four", successful)
	}
	won := snapshot(t, state)
	for _, seat := range []int{0, 2, 3} {
		if len(won.Hands[seat]) == 0 {
			t.Errorf("nonwinner seat %d unexpectedly emptied its hand", seat)
		}
	}
	rejected(t, state, game.Action{Kind: game.Pass, Seat: 2})
	rejected(t, state, game.Action{Kind: game.Play, Seat: 2, Cards: []cards.Card{won.Hands[2][0]}})
}
