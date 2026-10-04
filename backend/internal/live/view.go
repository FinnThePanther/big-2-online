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
		state.Members = append(state.Members, protocol.Member{PlayerID: member.ID, DisplayName: member.DisplayName, Ready: member.Ready, Connected: member.Connected})
	}
	if g := view.Game; g != nil {
		state.Game = &protocol.GameState{
			GameID: view.GameID, GameRevision: view.GameRevision, Seat: g.Seat,
			Hand: wireCards(g.Hand), HandCounts: g.HandCounts, Rules: protocol.Rules{AllowTriplets: g.Rules.AllowTriplets},
			Turn: g.Turn, CurrentPlay: protocol.Combination{Type: g.CurrentPlay.Type, Cards: wireCards(g.CurrentPlay.Cards)},
			LastPlayer: g.LastPlayer, Opening: g.Opening, Passed: g.Passed, PassCount: g.PassCount, Complete: g.Complete, Winner: g.Winner,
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
		case protocol.ErrInternal:
			message = "Command processing is unavailable."
		}
		r.Status, r.Error = protocol.StatusRejected, &protocol.Error{Code: code, Message: message}
	}
	return r
}
