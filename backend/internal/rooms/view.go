package rooms

import (
	"fmt"
	"slices"

	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// PlayerView contains public room metadata and an optional player-safe game.
type PlayerView struct {
	Code    string
	HostID  string
	Members []Member
	Rules   combinations.Rules
	Started bool
	Game    *game.PlayerView
}

// ViewSession atomically resolves a live session and returns its detached view.
func (m *Manager) ViewSession(token string) (PlayerView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.resolveSession(token)
	if err != nil {
		return PlayerView{}, err
	}
	r := record.room
	seat := r.memberIndex(record.playerID)
	view := PlayerView{
		Code: r.code, HostID: r.hostID, Members: slices.Clone(r.members),
		Rules: r.rules, Started: r.state != nil,
	}
	if r.state != nil {
		state, err := r.state.ViewFor(seat)
		if err != nil {
			return PlayerView{}, fmt.Errorf("view room game: %w", err)
		}
		view.Game = &state
	}
	return view, nil
}
