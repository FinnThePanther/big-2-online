package game

import (
	"errors"
	"fmt"
	"slices"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
)

// ActionKind identifies a play or pass.
type ActionKind uint8

const (
	Play ActionKind = iota + 1
	Pass
)

// Action is a move by one fixed seat.
type Action struct {
	Kind  ActionKind
	Seat  int
	Cards []cards.Card
}

// Reason identifies why a play was illegal. The zero value is not a reason.
// Reasons are listed in the order Apply checks them; the first failure wins.
type Reason int

const (
	ReasonAlreadyPassed Reason = iota + 1
	ReasonInvalidCardCount
	ReasonTripletsDisabled
	ReasonNotACombination
	ReasonCardNotInHand
	ReasonMissingThreeOfDiamonds
	ReasonCardCountMismatch
	ReasonDoesNotBeat
)

// Rejection is the error Apply returns for every illegal play.
type Rejection struct {
	Reason Reason
	detail error
}

func (r *Rejection) Error() string { return r.detail.Error() }

func (r *Rejection) Unwrap() error { return r.detail }

func reject(reason Reason, format string, args ...any) *Rejection {
	return &Rejection{Reason: reason, detail: fmt.Errorf(format, args...)}
}

// State owns the authoritative state of one game.
type State struct {
	initialized bool
	data        Snapshot
}

// Snapshot is a detached view of the full internal game state.
type Snapshot struct {
	Hands       [4][]cards.Card
	Rules       combinations.Rules
	Turn        int
	CurrentPlay combinations.Combination
	LastPlayer  int
	Opening     bool
	Passed      [4]bool
	PassCount   int
	Complete    bool
	Winner      int
	Placements  []int
}

// New starts a game from a complete ordered deck.
func New(deck []cards.Card, rules combinations.Rules) (State, error) {
	hands, err := cards.Deal(deck)
	if err != nil {
		return State{}, fmt.Errorf("deal game: %w", err)
	}
	openingCard := cards.Card{Rank: cards.Three, Suit: cards.Diamonds}
	for seat, hand := range hands {
		if slices.Contains(hand, openingCard) {
			return State{initialized: true, data: Snapshot{
				Hands: hands, Rules: rules, Turn: seat, LastPlayer: -1,
				Opening: true, Winner: -1,
			}}, nil
		}
	}
	return State{}, fmt.Errorf("deck has no 3 of Diamonds")
}

// Apply returns the state after one accepted action.
func (s State) Apply(action Action) (State, error) {
	if !s.initialized {
		return State{}, fmt.Errorf("game is uninitialized")
	}
	if s.data.Complete {
		return State{}, fmt.Errorf("game is complete")
	}
	if action.Kind != Play && action.Kind != Pass {
		return State{}, fmt.Errorf("invalid action kind %d", action.Kind)
	}
	if action.Seat < 0 || action.Seat >= len(s.data.Hands) {
		return State{}, fmt.Errorf("invalid seat %d", action.Seat)
	}
	if action.Seat != s.data.Turn {
		return State{}, fmt.Errorf("seat %d cannot act on seat %d's turn", action.Seat, s.data.Turn)
	}

	next := State{initialized: true, data: s.copyData()}
	if action.Kind == Pass {
		if len(action.Cards) != 0 {
			return State{}, fmt.Errorf("pass cannot include cards")
		}
		if s.data.CurrentPlay.Type == combinations.Invalid {
			return State{}, fmt.Errorf("cannot pass on an empty trick")
		}
		next.data.Passed[action.Seat] = true
		next.data.PassCount++
		next.data.advanceAfterTurn(action.Seat)
		return next, nil
	}

	if s.data.Passed[action.Seat] {
		return State{}, reject(ReasonAlreadyPassed, "seat %d already passed in this trick", action.Seat)
	}
	combination, err := combinations.Classify(action.Cards, s.data.Rules)
	if err != nil {
		switch {
		case errors.Is(err, combinations.ErrInvalidCardCount):
			return State{}, reject(ReasonInvalidCardCount, "invalid play: %w", err)
		case errors.Is(err, combinations.ErrTripletsDisabled):
			return State{}, reject(ReasonTripletsDisabled, "invalid play: %w", err)
		case errors.Is(err, combinations.ErrNotACombination):
			return State{}, reject(ReasonNotACombination, "invalid play: %w", err)
		}
		return State{}, fmt.Errorf("invalid play: %w", err)
	}
	for _, card := range combination.Cards {
		if !slices.Contains(s.data.Hands[action.Seat], card) {
			return State{}, reject(ReasonCardNotInHand, "seat %d does not own card %v", action.Seat, card)
		}
	}
	if s.data.Opening && !slices.Contains(combination.Cards, cards.Card{Rank: cards.Three, Suit: cards.Diamonds}) {
		return State{}, reject(ReasonMissingThreeOfDiamonds, "opening play must contain 3 of Diamonds")
	}
	if s.data.CurrentPlay.Type != combinations.Invalid {
		strength, err := combinations.Compare(combination, s.data.CurrentPlay, s.data.Rules)
		if errors.Is(err, combinations.ErrCardCountMismatch) {
			return State{}, reject(ReasonCardCountMismatch, "invalid response: %w", err)
		}
		if err != nil {
			return State{}, fmt.Errorf("invalid response: %w", err)
		}
		if strength != 1 {
			return State{}, reject(ReasonDoesNotBeat, "response does not beat current play")
		}
	}

	remaining := make([]cards.Card, 0, len(s.data.Hands[action.Seat])-len(combination.Cards))
	for _, card := range s.data.Hands[action.Seat] {
		if !slices.Contains(combination.Cards, card) {
			remaining = append(remaining, card)
		}
	}
	next.data.Hands[action.Seat] = remaining
	next.data.CurrentPlay = combination
	next.data.LastPlayer = action.Seat
	next.data.Opening = false
	next.data.PassCount = 0
	if len(remaining) == 0 {
		next.data.Placements = append(next.data.Placements, action.Seat)
		if len(next.data.Placements) == len(next.data.Hands)-1 {
			next.data.Placements = append(next.data.Placements, next.data.nextActiveSeat(action.Seat))
			next.data.Complete = true
			next.data.Winner = next.data.Placements[0]
			next.data.Turn = -1
			return next, nil
		}
	}
	next.data.advanceAfterTurn(action.Seat)
	return next, nil
}

// advanceAfterTurn moves the turn to the next active, unpassed responder, or
// resets the trick when no other active seat can respond.
func (s *Snapshot) advanceAfterTurn(seat int) {
	if responder := s.nextResponder(seat); responder >= 0 {
		s.Turn = responder
		return
	}
	s.CurrentPlay = combinations.Combination{}
	s.Passed = [4]bool{}
	s.PassCount = 0
	if len(s.Hands[s.LastPlayer]) > 0 {
		s.Turn = s.LastPlayer
		return
	}
	s.Turn = s.nextActiveSeat(s.LastPlayer)
}

// nextResponder returns the first seat clockwise after seat that still holds
// cards, has not passed this trick, and is not LastPlayer, or -1 if none.
func (s Snapshot) nextResponder(seat int) int {
	for offset := 1; offset <= len(s.Hands); offset++ {
		candidate := (seat + offset) % len(s.Hands)
		if candidate == s.LastPlayer || len(s.Hands[candidate]) == 0 || s.Passed[candidate] {
			continue
		}
		return candidate
	}
	return -1
}

// nextActiveSeat returns the first seat clockwise after seat that still holds
// cards, or -1 if no seat holds cards.
func (s Snapshot) nextActiveSeat(seat int) int {
	for offset := 1; offset <= len(s.Hands); offset++ {
		candidate := (seat + offset) % len(s.Hands)
		if len(s.Hands[candidate]) > 0 {
			return candidate
		}
	}
	return -1
}

// Snapshot returns a detached view of the game.
func (s State) Snapshot() (Snapshot, error) {
	if !s.initialized {
		return Snapshot{}, fmt.Errorf("game is uninitialized")
	}
	return s.copyData(), nil
}

func (s State) copyData() Snapshot {
	view := s.data
	for seat, hand := range view.Hands {
		view.Hands[seat] = slices.Clone(hand)
	}
	view.CurrentPlay.Cards = slices.Clone(view.CurrentPlay.Cards)
	view.Placements = slices.Clone(view.Placements)
	return view
}
