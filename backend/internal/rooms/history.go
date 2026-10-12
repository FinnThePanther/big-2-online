package rooms

import (
	"slices"
	"strings"
)

// Retain only typed intent, terminal context, and a sanitized semantic error.
// Snapshots and transport ownership are always resolved from current authority.
type retainedCommand struct {
	command Command
	result  CommandResult
	err     error
}

// The live boundary validates UUID syntax before Execute. Hexadecimal letter
// case does not distinguish UUID values; original spelling stays in the result.
func commandKey(id string) string { return strings.ToLower(id) }

func sameCommand(a, b Command) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case SetReady:
		return a.ExpectedRoomRevision == b.ExpectedRoomRevision && a.Ready == b.Ready
	case SetRules:
		return a.ExpectedRoomRevision == b.ExpectedRoomRevision && a.Rules == b.Rules
	case LeaveRoom, StartGame:
		return a.ExpectedRoomRevision == b.ExpectedRoomRevision
	case Play:
		return a.GameID == b.GameID && a.ExpectedGameRevision == b.ExpectedGameRevision && slices.Equal(a.Cards, b.Cards)
	case AddBot:
		return a.ExpectedRoomRevision == b.ExpectedRoomRevision && a.Difficulty == b.Difficulty
	case RemoveBot:
		return a.ExpectedRoomRevision == b.ExpectedRoomRevision && a.TargetID == b.TargetID
	case Pass:
		return a.GameID == b.GameID && a.ExpectedGameRevision == b.ExpectedGameRevision
	case RequestRematch, ReturnToLobby:
		return a.GameID == b.GameID
	case RematchWithDifficulty:
		return a.GameID == b.GameID && a.Difficulty == b.Difficulty
	default:
		return false
	}
}

// retain requires m.mu. History is shared by shallow transaction candidates;
// member revocation deletes its entry before commit, without resurrecting it.
func (r *room) retain(playerID, key string, command Command, result CommandResult, err error) {
	if r.history == nil {
		r.history = make(map[string]map[string]retainedCommand)
	}
	if r.history[playerID] == nil {
		r.history[playerID] = make(map[string]retainedCommand)
	}
	command.Cards = slices.Clone(command.Cards)
	result.Views = nil
	result.Changed, result.Left, result.Replay = false, false, false
	r.history[playerID][key] = retainedCommand{command: command, result: result, err: err}
}
