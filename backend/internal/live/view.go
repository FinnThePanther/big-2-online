package live

import (
	"big2online/backend/internal/cards"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

func wireCards(cards []cards.Card) protocol.List[protocol.Card] {
	result := make(protocol.List[protocol.Card], 0, len(cards))
	for _, card := range cards {
		result = append(result, protocol.Card{Rank: card.Rank, Suit: card.Suit})
	}
	return result
}

func stateEvent(kind string, view rooms.PlayerView) protocol.StateEvent {
	state := protocol.RoomState{
		RoomCode: view.Code, HostID: view.HostID, SelfPlayerID: view.SelfPlayerID,
		RoomRevision: view.RoomRevision, Started: view.Started,
		Rules: protocol.Rules{AllowTriplets: view.Rules.AllowTriplets},
	}
	for _, member := range view.Members {
		wire := protocol.Member{PlayerID: member.ID, DisplayName: member.DisplayName, Ready: member.Ready, Connected: member.Connected, Kind: protocol.KindHuman, StandIn: member.StandIn}
		if member.Kind == rooms.BotMember {
			wire.Kind = protocol.KindBot
		}
		for difficulty, roomDifficulty := range roomDifficulties {
			if member.Difficulty == roomDifficulty {
				wire.Difficulty = &difficulty
			}
		}
		state.Members = append(state.Members, wire)
	}
	if g := view.Game; g != nil {
		state.Game = &protocol.GameState{
			GameID: view.GameID, GameRevision: view.GameRevision, Seat: g.Seat,
			Hand: wireCards(g.Hand), HandCounts: g.HandCounts, Rules: protocol.Rules{AllowTriplets: g.Rules.AllowTriplets},
			Turn: g.Turn, CurrentPlay: protocol.Combination{Type: g.CurrentPlay.Type, Cards: wireCards(g.CurrentPlay.Cards)},
			LastPlayer: g.LastPlayer, Opening: g.Opening, Passed: g.Passed, PassCount: g.PassCount, Complete: g.Complete, Winner: g.Winner,
			Placements: protocol.List[int](g.Placements),
		}
	}
	return protocol.StateEvent{Envelope: protocol.Envelope{Version: protocol.Version, Type: kind}, State: state}
}

func commandResult(id *string, view *rooms.PlayerView, code protocol.ErrorCode) protocol.CommandResult {
	r := protocol.CommandResult{Envelope: protocol.Envelope{Version: protocol.Version, Type: protocol.TypeCommandResult}, CommandID: id, Status: protocol.StatusAccepted}
	if view != nil {
		r.RoomCode, r.RoomRevision = &view.Code, &view.RoomRevision
		if view.Game != nil {
			r.GameID, r.GameRevision = &view.GameID, &view.GameRevision
		}
	}
	if code != "" {
		message := "The message is malformed."
		switch code {
		case protocol.ErrInvalidSession:
			message = "The session is invalid."
		case protocol.ErrUnsupportedVersion:
			message = "The protocol version is unsupported."
		case protocol.ErrUnknownCommand:
			message = "The command is unknown."
		case protocol.ErrRoomNotFound:
			message = "The room was not found."
		case protocol.ErrRoomFull:
			message = "The room is full."
		case protocol.ErrRoomStarted:
			message = "The room game has already started."
		case protocol.ErrForbidden:
			message = "Only the host can perform this command."
		case protocol.ErrRoomNotReady:
			message = "The room requires four ready members."
		case protocol.ErrGameNotStarted:
			message = "The game has not started."
		case protocol.ErrGameComplete:
			message = "The game is complete."
		case protocol.ErrGameNotComplete:
			message = "The game is not complete."
		case protocol.ErrNotYourTurn:
			message = "It is not your turn."
		case protocol.ErrInvalidPlay:
			message = "The play is invalid."
		case protocol.ErrInvalidPass:
			message = "The pass is invalid."
		case protocol.ErrStaleRoomRevision:
			message = "The room revision is stale."
		case protocol.ErrStaleGameRevision:
			message = "The game revision is stale."
		case protocol.ErrGameMismatch:
			message = "The game does not match."
		case protocol.ErrCommandIDConflict:
			message = "The command ID was used with different content."
		case protocol.ErrInvalidTelegramAuth:
			message = "The Telegram authentication payload is invalid or expired."
		case protocol.ErrAlreadyInRoom:
			message = "You already hold a seat in another room."
		case protocol.ErrTelegramUnavailable:
			message = "Telegram authentication is not configured on this server."
		case protocol.ErrInternal:
			message = "The command could not be processed."
		}
		r.Status, r.Error = protocol.StatusRejected, &protocol.Error{Code: code, Message: message}
	}
	return r
}

// Mutation context comes from the serialized manager transaction, including
// departure, whose actor no longer has a player projection. A departure carries
// no game context even when a bot took the seat and the game goes on.
func mutationResult(id *string, result rooms.CommandResult, code protocol.ErrorCode, reason *protocol.Reason) protocol.CommandResult {
	if result.CommandID != "" {
		id = &result.CommandID
	}
	r := commandResult(id, nil, code)
	if r.Error != nil {
		r.Error.Reason = reason
	}
	if result.RoomCode != "" {
		r.RoomCode, r.RoomRevision = &result.RoomCode, &result.RoomRevision
		if result.GameID != "" && !result.Left {
			r.GameID, r.GameRevision = &result.GameID, &result.GameRevision
		}
	}
	return r
}
