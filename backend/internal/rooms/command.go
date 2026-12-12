package rooms

import (
	"errors"
	"fmt"
	"slices"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/game"
)

// CommandKind identifies an authenticated room mutation.
type CommandKind uint8

const (
	SetReady CommandKind = iota + 1
	SetRules
	LeaveRoom
	StartGame
	Play
	Pass
	RequestRematch
	AddBot
	RemoveBot
	ReturnToLobby
	RematchWithDifficulty
)

// Command carries typed inputs. Actor identity comes exclusively from Connection.
// Lobby commands use ExpectedRoomRevision; play/pass use GameID and
// ExpectedGameRevision, independently of presence-only room changes.
// RequestRematch and ReturnToLobby use GameID only; RematchWithDifficulty uses
// GameID and Difficulty.
type Command struct {
	// ID enables membership-scoped retry retention. Empty IDs are reserved for
	// trusted callers that do not need the wire retry guarantee.
	ID                   string
	Kind                 CommandKind
	ExpectedRoomRevision int64
	ExpectedGameRevision int64
	GameID               string
	Ready                bool
	Rules                combinations.Rules
	Cards                []cards.Card
	// Difficulty is the new bot's strength for AddBot, and every bot's new
	// strength for RematchWithDifficulty.
	Difficulty Difficulty
	// TargetID is the bot's player ID for RemoveBot.
	TargetID string
}

// CommandResult captures current or committed context and detached recipient
// views in member order. A departed actor has no view and no remaining authority.
type CommandResult struct {
	CommandID    string
	Replay       bool
	RoomCode     string
	RoomRevision int64
	GameID       string
	GameRevision int64
	Changed      bool
	Left         bool
	// Takeover is set when a departure gave the leaver's seat to a bot.
	Takeover *Takeover
	Views    []PlayerView
}

// Takeover names the seat a bot took over and the bot's player ID.
type Takeover struct {
	Seat     int
	PlayerID string
}

// Semantic command errors contain no credentials or internal failure details.
var (
	ErrRoomNotFound      = errors.New("room does not exist")
	ErrRoomFull          = errors.New("room already has four members")
	ErrInvalidName       = errors.New("invalid display name")
	ErrRoomStarted       = errors.New("room game has already started")
	ErrForbidden         = errors.New("only the host can perform this command")
	ErrRoomNotReady      = errors.New("room is not ready")
	ErrGameNotStarted    = errors.New("game has not started")
	ErrGameComplete      = errors.New("game is complete")
	ErrGameNotComplete   = errors.New("game is not complete")
	ErrNotYourTurn       = errors.New("not your turn")
	ErrInvalidPlay       = errors.New("invalid play")
	ErrInvalidPass       = errors.New("invalid pass")
	ErrStaleRoomRevision = errors.New("stale room revision")
	ErrStaleGameRevision = errors.New("stale game revision")
	ErrCommandIDConflict = errors.New("command ID content conflict")
	ErrGameMismatch      = errors.New("game mismatch")
	ErrInvalidCommand    = errors.New("invalid command")
	ErrInternal          = errors.New("internal command failure")
)

// Execute validates ownership and preconditions, prepares a complete candidate,
// and commits it under one manager lock. Projection failure cannot reject an
// already committed mutation. No transport or network work occurs here.
func (m *Manager) Execute(connection Connection, command Command) (CommandResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.resolveConnection(connection); err != nil {
		return CommandResult{}, err
	}
	r := connection.room
	key := commandKey(command.ID)
	if retained, ok := r.history[connection.playerID][key]; command.ID != "" && ok {
		current, err := r.commandResult()
		if err != nil {
			return CommandResult{}, fmt.Errorf("%w: %v", ErrInternal, err)
		}
		if !sameCommand(retained.command, command) {
			current.CommandID = command.ID
			return current, ErrCommandIDConflict
		}
		result := retained.result
		result.Replay = true
		result.Views = current.Views
		return result, retained.err
	}
	result, err := m.execute(r, connection.playerID, command)
	result.CommandID = command.ID
	// Successful departure ends membership and its retention immediately.
	if command.ID != "" && command.Kind >= SetReady && command.Kind <= RematchWithDifficulty && !result.Left {
		r.retain(connection.playerID, key, command, result, err)
	}
	return result, err
}

// ExecuteBot applies a trusted play or pass for a bot member, or for a human
// while a bot stands in for them. Server code calls it; it needs no session,
// connection, or command ID, and it retains no outcome. It shares the
// preconditions and transition of a human's play or pass.
func (m *Manager) ExecuteBot(code, botID string, command Command) (CommandResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(code)
	if err != nil {
		return CommandResult{}, err
	}
	if command.Kind != Play && command.Kind != Pass {
		return CommandResult{}, ErrInvalidCommand
	}
	if index := r.memberIndex(botID); index < 0 || (r.members[index].Kind != BotMember && !r.members[index].StandIn) {
		return CommandResult{}, ErrInvalidCommand
	}
	return m.execute(r, botID, command)
}

// StartStandIn is trusted server code. It marks a disconnected human a stand-in
// when it is their turn in an unfinished game and another human is connected,
// advancing the revision once. Otherwise it changes nothing.
func (m *Manager) StartStandIn(code, playerID string) (CommandResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.find(code)
	if err != nil {
		return CommandResult{}, err
	}
	index := r.memberIndex(playerID)
	if index < 0 {
		return CommandResult{}, ErrInvalidCommand
	}
	if r.state == nil {
		return CommandResult{}, ErrGameNotStarted
	}
	member := r.members[index]
	if member.Kind != HumanMember || member.Connected || member.StandIn {
		return CommandResult{}, ErrInvalidCommand
	}
	if !slices.ContainsFunc(r.members, func(other Member) bool { return other.Kind == HumanMember && other.Connected }) {
		return CommandResult{}, ErrInvalidCommand
	}
	view, err := r.playerView(playerID)
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	if view.Game.Complete {
		return CommandResult{}, ErrGameComplete
	}
	if view.Game.Turn != index {
		return CommandResult{}, ErrNotYourTurn
	}
	if err := r.canChange(); err != nil {
		return CommandResult{}, ErrInternal
	}
	candidate := *r
	candidate.members = slices.Clone(r.members)
	candidate.members[index].StandIn = true
	candidate.revision++
	result, err := candidate.commandResult()
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	result.Changed = true
	*r = candidate
	return result, nil
}

// execute requires m.mu and a member of r. It is the single mutation path for
// retained wire commands and for trusted commands without IDs.
func (m *Manager) execute(r *room, actorID string, command Command) (CommandResult, error) {
	current, err := r.commandResult()
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	if err := r.commandPrecondition(actorID, command, current); err != nil {
		return current, err
	}

	// Lobby slices must not alias authority while preparing a candidate. Game
	// transitions are pure; connection ownership changes only at final commit.
	wasConnected := r.anyConnected()
	botID, nextPlayerID := "", m.nextPlayerID
	candidate := *r
	candidate.members = slices.Clone(r.members)
	switch command.Kind {
	case SetReady:
		err = candidate.setReady(actorID, command.Ready)
	case SetRules:
		err = candidate.setRules(actorID, command.Rules)
	case LeaveRoom:
		if botID, nextPlayerID, err = m.seatBotID(r, actorID); err == nil {
			err = candidate.leave(actorID, botID)
		}
	case StartGame:
		err = m.start(&candidate)
	case RequestRematch:
		err = m.requestRematch(&candidate, actorID)
	case ReturnToLobby:
		err = candidate.returnToLobby()
	case RematchWithDifficulty:
		err = m.rematchWithDifficulty(&candidate, actorID, command.Difficulty)
	case AddBot:
		if botID, nextPlayerID, err = m.playerID(m.nextPlayerID); err == nil {
			err = candidate.addBot(botID, command.Difficulty)
		}
	case RemoveBot:
		err = candidate.removeBot(command.TargetID)
	case Play, Pass:
		err = candidate.apply(actorID, command)
	}
	if err != nil {
		// Only the pure game-action helper produces semantic errors here.
		// Start/provider failures are always internal, even if they wrap a
		// command sentinel. Readiness was checked before provider invocation.
		if (command.Kind == Play || command.Kind == Pass) && (errors.Is(err, ErrInvalidPlay) || errors.Is(err, ErrInvalidPass)) {
			return current, err
		}
		if err == ErrInternal {
			return current, err
		}
		return current, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	if candidate.revision == r.revision {
		return current, nil
	}
	result, err := candidate.commandResult()
	if err != nil {
		return current, fmt.Errorf("%w: %v", ErrInternal, err)
	}
	result.Changed = true
	result.Left = command.Kind == LeaveRoom
	if result.Left {
		if botID != "" {
			result.Takeover = &Takeover{Seat: r.memberIndex(actorID), PlayerID: botID}
		}
		if wasConnected && !candidate.anyConnected() {
			candidate.idleSince = m.options.Now()
		}
		m.release(r, &candidate, actorID)
	}
	if candidate.gameID != "" && candidate.gameID != r.gameID {
		m.nextGameID++
	}
	m.nextPlayerID = nextPlayerID
	*r = candidate
	switch command.Kind {
	case Play, Pass:
		if result.Views[0].Game.Complete {
			r.notify()
		}
	case SetRules, AddBot, RemoveBot, StartGame, RequestRematch, RematchWithDifficulty, ReturnToLobby:
		r.notify()
	}
	return result, nil
}

// commandPrecondition requires m.mu and a resolved active claim. Domain
// legality remains in the existing helpers and pure game engine.
func (r *room) commandPrecondition(playerID string, command Command, current CommandResult) error {
	switch command.Kind {
	case SetReady, SetRules, LeaveRoom, StartGame, AddBot, RemoveBot:
		// Leaving is the one lobby command that remains valid after a start.
		if r.state != nil && command.Kind != LeaveRoom {
			return ErrRoomStarted
		}
		if command.Kind == SetRules || command.Kind == StartGame || command.Kind == AddBot || command.Kind == RemoveBot {
			if err := r.requireHost(playerID); err != nil {
				return err
			}
		}
		// Bot moves bump the revision under a leaver, so once a game has started
		// the actor's session alone authorizes leaving and the revision is moot.
		if command.ExpectedRoomRevision != r.revision && (command.Kind != LeaveRoom || r.state == nil) {
			return ErrStaleRoomRevision
		}
		if command.Kind == StartGame {
			if err := r.requireReady(); err != nil {
				return ErrRoomNotReady
			}
		}
		if command.Kind == AddBot {
			if len(r.members) == 4 {
				return ErrRoomFull
			}
			if command.Difficulty != Easy && command.Difficulty != Hard {
				return ErrInvalidCommand
			}
		}
		if command.Kind == RemoveBot {
			if index := r.memberIndex(command.TargetID); index < 0 || r.members[index].Kind != BotMember {
				return ErrInvalidCommand
			}
		}
	case Play, Pass:
		if r.state == nil {
			return ErrGameNotStarted
		}
		if command.GameID != r.gameID {
			return ErrGameMismatch
		}
		if command.ExpectedGameRevision != r.gameRevision {
			return ErrStaleGameRevision
		}
		seat := r.memberIndex(playerID)
		view := current.Views[seat].Game
		if view.Complete {
			return ErrGameComplete
		}
		if view.Turn != seat {
			return ErrNotYourTurn
		}
	case RequestRematch, ReturnToLobby, RematchWithDifficulty:
		if r.state == nil {
			return ErrGameNotStarted
		}
		if command.GameID != r.gameID {
			return ErrGameMismatch
		}
		if !current.Views[r.memberIndex(playerID)].Game.Complete {
			return ErrGameNotComplete
		}
		if command.Kind == ReturnToLobby {
			return r.requireHost(playerID)
		}
		if command.Kind == RematchWithDifficulty {
			if err := r.requireHost(playerID); err != nil {
				return err
			}
			// Solo means the host is the only human and every other member is a bot.
			if !r.solo(playerID) || (command.Difficulty != Easy && command.Difficulty != Hard) {
				return ErrInvalidCommand
			}
		}
	default:
		return ErrInvalidCommand
	}
	return nil
}

// apply prepares a pure transition and guards both counters before mutation.
func (r *room) apply(playerID string, command Command) error {
	kind, invalid := game.Play, ErrInvalidPlay
	if command.Kind == Pass {
		kind, invalid = game.Pass, ErrInvalidPass
	}
	state, err := r.state.Apply(game.Action{Kind: kind, Seat: r.memberIndex(playerID), Cards: command.Cards})
	if err != nil {
		var rejection *game.Rejection
		if errors.As(err, &rejection) {
			return fmt.Errorf("%w: %w", invalid, rejection)
		}
		return invalid
	}
	if err := r.canChange(); err != nil {
		return ErrInternal
	}
	if r.gameRevision >= maxRoomRevision {
		return ErrInternal
	}
	r.state = &state
	r.revision++
	r.gameRevision++
	return nil
}

// commandResult requires m.mu. Each projection owns its nested slices, including
// public current-play cards shared conceptually across all recipients.
func (r *room) commandResult() (CommandResult, error) {
	result := CommandResult{
		RoomCode: r.code, RoomRevision: r.revision,
		GameID: r.gameID, GameRevision: r.gameRevision,
		Views: make([]PlayerView, 0, len(r.members)),
	}
	for _, member := range r.members {
		view, err := r.playerView(member.ID)
		if err != nil {
			return CommandResult{}, err
		}
		result.Views = append(result.Views, view)
	}
	return result, nil
}
