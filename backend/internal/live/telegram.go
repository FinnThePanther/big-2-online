package live

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

// maxTelegramRequestBytes fits a full 16 KiB Telegram initData string with JSON
// framing and escaping.
const maxTelegramRequestBytes = protocol.MaxTelegramRequestBytes

// TelegramSession handles POST /telegram/session.
func (s *Server) TelegramSession(w http.ResponseWriter, r *http.Request) {
	s.handleTelegram(w, r, protocol.TypeTelegramSession)
}

// TelegramCreateRoom handles POST /telegram/rooms.
func (s *Server) TelegramCreateRoom(w http.ResponseWriter, r *http.Request) {
	s.handleTelegram(w, r, protocol.TypeTelegramCreateRoom)
}

// TelegramJoinRoom handles POST /telegram/rooms/join.
func (s *Server) TelegramJoinRoom(w http.ResponseWriter, r *http.Request) {
	s.handleTelegram(w, r, protocol.TypeTelegramJoinRoom)
}

// TelegramCreatePracticeRoom handles POST /telegram/rooms/practice.
func (s *Server) TelegramCreatePracticeRoom(w http.ResponseWriter, r *http.Request) {
	s.handleTelegram(w, r, protocol.TypeTelegramCreatePracticeRoom)
}

// TelegramLeaveRoom handles POST /telegram/session/leave.
func (s *Server) TelegramLeaveRoom(w http.ResponseWriter, r *http.Request) {
	s.handleTelegram(w, r, protocol.TypeTelegramLeaveRoom)
}

type telegramRequest struct {
	kind       string
	id         *string
	initData   string
	roomCode   string
	difficulty rooms.Difficulty
	code       protocol.ErrorCode
}

// decodeTelegramRequest applies the same strict single-object JSON rules and
// precedence as decodeRegistration to /telegram/* endpoints.
func decodeTelegramRequest(raw []byte, route string) telegramRequest {
	r := telegramRequest{code: protocol.ErrInvalidMessage}
	fields, ok := strictObject(raw)
	if !ok {
		return r
	}
	var identifier string
	if json.Unmarshal(fields["command_id"], &identifier) == nil && uuid(identifier) {
		r.id = &identifier
	}
	if json.Unmarshal(fields["type"], &r.kind) != nil || r.kind == "" {
		return r
	}
	version := bytes.TrimSpace(fields["version"])
	if !integerSyntax(version) {
		return r
	}
	if !bytes.Equal(version, []byte(strconv.Itoa(protocol.Version))) {
		r.code = protocol.ErrUnsupportedVersion
		return r
	}
	if r.id == nil {
		return r
	}
	keys := []string{"version", "type", "command_id", "init_data"}
	switch r.kind {
	case protocol.TypeTelegramSession, protocol.TypeTelegramCreateRoom:
	case protocol.TypeTelegramJoinRoom, protocol.TypeTelegramLeaveRoom:
		keys = append(keys, "room_code")
	case protocol.TypeTelegramCreatePracticeRoom:
		keys = append(keys, "difficulty")
	default:
		r.code = protocol.ErrUnknownCommand
		return r
	}
	if r.kind != route || !shape(fields, keys) || !text(fields["init_data"], &r.initData) {
		return r
	}
	if (r.kind == protocol.TypeTelegramJoinRoom || r.kind == protocol.TypeTelegramLeaveRoom) && !text(fields["room_code"], &r.roomCode) {
		return r
	}
	if r.kind == protocol.TypeTelegramCreatePracticeRoom {
		var difficulty string
		if !text(fields["difficulty"], &difficulty) {
			return r
		}
		var known bool
		if r.difficulty, known = roomDifficulties[protocol.Difficulty(difficulty)]; !known {
			return r
		}
	}
	r.code = ""
	return r
}

func (s *Server) handleTelegram(w http.ResponseWriter, r *http.Request, route string) {
	if !s.checkOrigin(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		s.telegramRejected(w, route, nil, nil, protocol.ErrInvalidMessage, nil, nil)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTelegramRequestBytes))
	if err != nil {
		s.telegramRejected(w, route, nil, nil, protocol.ErrInvalidMessage, nil, nil)
		return
	}
	request := decodeTelegramRequest(raw, route)
	if request.code != "" {
		s.telegramRejected(w, route, request.id, nil, request.code, nil, nil)
		return
	}
	if s.options.TelegramVerifier == nil {
		s.telegramRejected(w, route, request.id, nil, protocol.ErrTelegramUnavailable, nil, nil)
		return
	}
	verified, err := s.options.TelegramVerifier.Verify(request.initData)
	if err != nil {
		s.telegramRejected(w, route, request.id, nil, protocol.ErrInvalidTelegramAuth, nil, nil)
		return
	}

	var roomAttr []slog.Attr
	if route == protocol.TypeTelegramJoinRoom || route == protocol.TypeTelegramLeaveRoom {
		roomAttr = roomCodeAttr(request.roomCode)
	}

	switch route {
	case protocol.TypeTelegramSession:
		session, found, err := s.telegramLookupSession(verified.User.ID)
		if err != nil {
			s.telegramRejected(w, route, request.id, nil, telegramError(err), nil, err)
			return
		}
		response := protocol.TelegramSessionResponse{
			Envelope:  protocol.Envelope{Version: protocol.Version, Type: protocol.TypeTelegramSession},
			CommandID: *request.id,
		}
		if found {
			token := session.Token
			roomCode := session.Identity.RoomCode
			playerID := session.Identity.PlayerID
			response.SessionToken = &token
			response.RoomCode = &roomCode
			response.PlayerID = &playerID
		}
		writeRegistration(w, http.StatusOK, response)

	case protocol.TypeTelegramLeaveRoom:
		departed, err := s.telegramLeaveRoom(verified.User.ID, request.roomCode)
		if err != nil {
			s.telegramRejected(w, route, request.id, roomAttr, telegramError(err), nil, err)
			return
		}
		writeRegistration(w, http.StatusOK, mutationResult(request.id, departed.Result, "", nil))

	case protocol.TypeTelegramCreateRoom, protocol.TypeTelegramCreatePracticeRoom, protocol.TypeTelegramJoinRoom:
		var result rooms.TelegramSessionResult
		switch route {
		case protocol.TypeTelegramCreateRoom:
			result, err = s.telegramCreateRoom(verified.User.ID, verified.DisplayName)
		case protocol.TypeTelegramCreatePracticeRoom:
			result, err = s.telegramCreatePracticeRoom(verified.User.ID, verified.DisplayName, request.difficulty)
		default:
			result, err = s.telegramJoinRoom(verified.User.ID, request.roomCode, verified.DisplayName)
		}
		if err != nil {
			var conflict *rooms.ConflictError
			if errors.As(err, &conflict) {
				s.telegramRejected(w, route, request.id, roomAttr, protocol.ErrAlreadyInRoom, conflict, nil)
				return
			}
			s.telegramRejected(w, route, request.id, roomAttr, telegramError(err), nil, err)
			return
		}
		status := http.StatusCreated
		if result.Reclaimed {
			status = http.StatusOK
		}
		writeRegistration(w, status, protocol.RegistrationResponse{
			Envelope:     protocol.Envelope{Version: protocol.Version, Type: protocol.TypeSessionCreated},
			CommandID:    *request.id,
			SessionToken: result.Session.Token,
			RoomCode:     result.Session.Identity.RoomCode,
			PlayerID:     result.Session.Identity.PlayerID,
		})
	}
}

func (s *Server) telegramLookupSession(telegramUserID int64) (rooms.Session, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manager.LookupTelegramSession(telegramUserID)
}

func (s *Server) telegramCreateRoom(telegramUserID int64, displayName string) (rooms.TelegramSessionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.manager.CreateTelegramSession(telegramUserID, displayName)
	if err == nil {
		if result.AutoLeft != nil {
			s.finishTelegramLeaveLocked(*result.AutoLeft)
		}
		s.log(slog.LevelInfo, "room created",
			slog.String("room_code", result.Session.Identity.RoomCode),
			slog.String("player_id", result.Session.Identity.PlayerID))
	}
	return result, err
}

func (s *Server) telegramCreatePracticeRoom(telegramUserID int64, displayName string, difficulty rooms.Difficulty) (rooms.TelegramSessionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.manager.CreateTelegramPracticeSession(telegramUserID, displayName, difficulty)
	if err == nil {
		if result.AutoLeft != nil {
			s.finishTelegramLeaveLocked(*result.AutoLeft)
		}
		s.log(slog.LevelInfo, "room created",
			slog.String("room_code", result.Session.Identity.RoomCode),
			slog.String("player_id", result.Session.Identity.PlayerID))
	}
	return result, err
}

func (s *Server) telegramJoinRoom(telegramUserID int64, code, displayName string) (rooms.TelegramSessionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.manager.JoinTelegramSession(telegramUserID, code, displayName)
	if err == nil {
		if result.AutoLeft != nil {
			s.finishTelegramLeaveLocked(*result.AutoLeft)
		}
		if !result.Reclaimed {
			if view, err := s.manager.ViewSession(result.Session.Token); err == nil {
				s.log(slog.LevelInfo, "room joined",
					slog.String("room_code", result.Session.Identity.RoomCode),
					slog.String("player_id", result.Session.Identity.PlayerID),
					slog.Int("members", len(view.Members)))
			}
			s.broadcastLocked(result.Session.Identity.RoomCode, nil)
		}
	}
	return result, err
}

func (s *Server) telegramLeaveRoom(telegramUserID int64, code string) (rooms.TelegramLeaveResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	departed, err := s.manager.LeaveTelegramSession(telegramUserID, code)
	if err == nil {
		s.finishTelegramLeaveLocked(departed)
	}
	return departed, err
}

// finishTelegramLeaveLocked closes any active WebSocket held by the departed
// seat with normal closure (1000), broadcasts room_updated to survivors, and
// updates bot/stand-in timers. It requires s.mu.
func (s *Server) finishTelegramLeaveLocked(departed rooms.TelegramLeaveResult) {
	if old := s.active[departed.Identity]; old != nil {
		delete(s.active, departed.Identity)
		s.endLocked(old, websocket.CloseNormalClosure, reasonLeft)
	}
	if departed.Result.Takeover != nil {
		s.log(slog.LevelInfo, "seat taken over",
			slog.String("room_code", departed.Result.RoomCode),
			slog.Int("seat", departed.Result.Takeover.Seat),
			slog.String("player_id", departed.Result.Takeover.PlayerID))
	}
	batch := s.fanOutLocked(nil, departed.Result, protocol.TypeRoomUpdated, nil, false)
	s.scheduleLocked(batch)
	s.botCommitLocked(departed.Result)
}

func (s *Server) telegramRejected(w http.ResponseWriter, route string, id *string, roomCode []slog.Attr, code protocol.ErrorCode, conflict *rooms.ConflictError, cause error) {
	level := slog.LevelInfo
	attrs := append([]slog.Attr{slog.String("route", route), slog.String("error", string(code))}, roomCode...)
	if code == protocol.ErrInternal {
		level = slog.LevelError
		if cause != nil {
			attrs = append(attrs, slog.String("cause", cause.Error()))
		}
	}
	s.log(level, "registration rejected", attrs...)
	writeTelegramError(w, id, code, conflict)
}

func telegramError(err error) protocol.ErrorCode {
	switch {
	case errors.Is(err, rooms.ErrInvalidName), errors.Is(err, rooms.ErrInvalidCommand):
		return protocol.ErrInvalidMessage
	case errors.Is(err, rooms.ErrRoomNotFound):
		return protocol.ErrRoomNotFound
	case errors.Is(err, rooms.ErrRoomFull):
		return protocol.ErrRoomFull
	case errors.Is(err, rooms.ErrRoomStarted):
		return protocol.ErrRoomStarted
	case errors.Is(err, rooms.ErrAlreadyInRoom):
		return protocol.ErrAlreadyInRoom
	}
	return protocol.ErrInternal
}

func writeTelegramError(w http.ResponseWriter, id *string, code protocol.ErrorCode, conflict *rooms.ConflictError) {
	status := http.StatusBadRequest
	switch code {
	case protocol.ErrInvalidTelegramAuth:
		status = http.StatusUnauthorized
	case protocol.ErrRoomNotFound:
		status = http.StatusNotFound
	case protocol.ErrRoomFull, protocol.ErrRoomStarted, protocol.ErrAlreadyInRoom:
		status = http.StatusConflict
	case protocol.ErrTelegramUnavailable:
		status = http.StatusServiceUnavailable
	case protocol.ErrInternal:
		status = http.StatusInternalServerError
	}
	body := commandResult(id, nil, code)
	if conflict != nil {
		roomCode := conflict.RoomCode
		roomRevision := conflict.RoomRevision
		body.RoomCode = &roomCode
		body.RoomRevision = &roomRevision
		if conflict.GameID != "" {
			gameID := conflict.GameID
			gameRevision := conflict.GameRevision
			body.GameID = &gameID
			body.GameRevision = &gameRevision
		}
	}
	writeRegistration(w, status, body)
}
