package game

import (
	"fmt"
	"slices"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
)

// PlayerView contains one player's remaining cards and public game state.
type PlayerView struct {
	Seat        int
	Hand        []cards.Card
	HandCounts  [4]int
	Rules       combinations.Rules
	Turn        int
	CurrentPlay combinations.Combination
	LastPlayer  int
	Opening     bool
	Passed      [4]bool
	PassCount   int
	Complete    bool
	Winner      int
}

// ViewFor returns a detached player-safe projection for a trusted fixed seat.
func (s State) ViewFor(seat int) (PlayerView, error) {
	if !s.initialized {
		return PlayerView{}, fmt.Errorf("game is uninitialized")
	}
	if seat < 0 || seat >= len(s.data.Hands) {
		return PlayerView{}, fmt.Errorf("invalid seat %d", seat)
	}

	view := PlayerView{
		Seat: seat, Hand: slices.Clone(s.data.Hands[seat]),
		Rules: s.data.Rules, Turn: s.data.Turn,
		CurrentPlay: combinations.Combination{
			Type: s.data.CurrentPlay.Type, Cards: slices.Clone(s.data.CurrentPlay.Cards),
		},
		LastPlayer: s.data.LastPlayer, Opening: s.data.Opening,
		Passed: s.data.Passed, PassCount: s.data.PassCount,
		Complete: s.data.Complete, Winner: s.data.Winner,
	}
	for index, hand := range s.data.Hands {
		view.HandCounts[index] = len(hand)
	}
	return view, nil
}
