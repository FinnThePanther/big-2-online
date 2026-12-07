package live

import (
	"context"
	"log/slog"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

func (s *Server) log(level slog.Level, message string, attrs ...slog.Attr) {
	s.options.Logger.LogAttrs(context.Background(), level, message, attrs...)
}

// attrs identifies the connection and, once authenticated, its member. It
// requires s.mu.
func (c *connection) attrs() []slog.Attr {
	attrs := []slog.Attr{slog.Int64("conn_id", c.id)}
	if c.authenticated {
		identity := c.claim.Identity()
		attrs = append(attrs, slog.String("room_code", identity.RoomCode), slog.String("player_id", identity.PlayerID))
	}
	return attrs
}

func viewAttrs(view rooms.PlayerView) []slog.Attr {
	attrs := []slog.Attr{slog.Int64("room_revision", view.RoomRevision)}
	if view.Game != nil {
		attrs = append(attrs, slog.String("game_id", view.GameID), slog.Int64("game_revision", view.GameRevision))
	}
	return attrs
}

// logCommandLocked records a command's outcome. Only public data is logged:
// the cards of an accepted play, never those of a rejected one. The command
// type appears only when it is a known wire type, since the rest is client
// controlled text. code is empty for an accepted command.
func (c *connection) logCommandLocked(cmd command, code protocol.ErrorCode, cause error, ctx []slog.Attr) {
	level := slog.LevelInfo
	attrs := c.attrs()
	if knownCommand(cmd.kind) {
		attrs = append(attrs, slog.String("command", cmd.kind))
	}
	if cmd.id != nil {
		attrs = append(attrs, slog.String("command_id", *cmd.id))
	}
	attrs = append(attrs, ctx...)
	message := "command accepted"
	if code == "" {
		if cmd.kind == protocol.TypePlay {
			attrs = append(attrs, slog.Any("cards", wireCards(cmd.mutation.Cards)))
		}
	} else {
		message = "command rejected"
		attrs = append(attrs, slog.String("error", string(code)))
		if cmd.mutation.Kind == rooms.Play {
			attrs = append(attrs, slog.Int("card_count", len(cmd.mutation.Cards)))
		}
		switch code {
		case protocol.ErrInvalidMessage, protocol.ErrUnknownCommand, protocol.ErrUnsupportedVersion, protocol.ErrCommandIDConflict:
			level = slog.LevelWarn
		case protocol.ErrInternal:
			level = slog.LevelError
			if cause != nil {
				attrs = append(attrs, slog.String("cause", cause.Error()))
			}
		}
	}
	c.server.log(level, message, attrs...)
}

// logGameLocked records the game transition a just-committed command caused.
func (s *Server) logGameLocked(kind string, result rooms.CommandResult) {
	game := result.Views[0].Game
	attrs := []slog.Attr{slog.String("room_code", result.RoomCode), slog.String("game_id", result.GameID), slog.Int64("game_revision", result.GameRevision)}
	switch kind {
	case protocol.TypeGameStarted:
		s.log(slog.LevelInfo, "game started", append(attrs, slog.Bool("allow_triplets", game.Rules.AllowTriplets))...)
	case protocol.TypeGameCompleted:
		placements := make([]string, len(game.Placements))
		for i, seat := range game.Placements {
			placements[i] = result.Views[0].Members[seat].ID
		}
		s.log(slog.LevelInfo, "game completed", append(attrs,
			slog.String("winner", result.Views[0].Members[game.Winner].ID),
			slog.Any("placements", placements))...)
	}
}

func knownCommand(kind string) bool {
	switch kind {
	case protocol.TypeAuthenticate, protocol.TypeSyncState, protocol.TypeSetReady, protocol.TypeSetRules, protocol.TypeLeaveRoom,
		protocol.TypeStartGame, protocol.TypePlay, protocol.TypePass, protocol.TypeRequestRematch, protocol.TypeReturnToLobby, protocol.TypeRematchWithDifficulty, protocol.TypeAddBot, protocol.TypeRemoveBot:
		return true
	}
	return false
}
