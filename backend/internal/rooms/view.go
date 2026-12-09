package rooms

import (
	"fmt"
	"slices"

	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// PlayerView contains public room metadata and an optional player-safe game.
type PlayerView struct {
	SelfPlayerID string
	RoomRevision int64
	GameID       string
	GameRevision int64
	Code         string
	HostID       string
	Members      []Member
	Rules        combinations.Rules
	Started      bool
	Game         *game.PlayerView
}

// ViewSession atomically resolves a live session and returns its detached view.
func (m *Manager) ViewSession(token string) (PlayerView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.resolveSession(token)
	if err != nil {
		return PlayerView{}, err
	}
	return record.room.playerView(record.playerID)
}

// CurrentResult returns the room's current context and every member's view, as
// a commit would, for trusted server code that acts for the room's bots.
func (m *Manager) CurrentResult(code string) (CommandResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(code)
	if err != nil {
		return CommandResult{}, err
	}
	return r.commandResult()
}

// playerView requires the manager lock and a live membership.
func (r *room) playerView(playerID string) (PlayerView, error) {
	seat := r.memberIndex(playerID)
	members := slices.Clone(r.members)
	for i := range members {
		members[i].TelegramUserID = 0
	}
	view := PlayerView{
		SelfPlayerID: playerID, RoomRevision: r.revision, GameID: r.gameID, GameRevision: r.gameRevision,
		Code: r.code, HostID: r.hostID, Members: members,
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
