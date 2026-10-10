package live

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

// maxRegistrationBytes matches the WebSocket application message limit.
const maxRegistrationBytes = 16 * 1024

// CreateRoom handles POST /rooms.
func (s *Server) CreateRoom(w http.ResponseWriter, r *http.Request) {
	s.register(w, r, protocol.TypeCreateRoom)
}

// JoinRoom handles POST /rooms/join.
func (s *Server) JoinRoom(w http.ResponseWriter, r *http.Request) {
	s.register(w, r, protocol.TypeJoinRoom)
}

// CreatePracticeRoom handles POST /rooms/practice.
func (s *Server) CreatePracticeRoom(w http.ResponseWriter, r *http.Request) {
	s.register(w, r, protocol.TypeCreatePracticeRoom)
}

// register checks Origin before reading anything, then the media type, size
// and strict shape, and only then touches the room manager.
func (s *Server) register(w http.ResponseWriter, r *http.Request, route string) {
	if !s.checkOrigin(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		s.registrationRejected(w, route, nil, nil, protocol.ErrInvalidMessage, nil)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRegistrationBytes))
	if err != nil {
		s.registrationRejected(w, route, nil, nil, protocol.ErrInvalidMessage, nil)
		return
	}
	request := decodeRegistration(raw, route)
	if request.code != "" {
		s.registrationRejected(w, route, request.id, nil, request.code, nil)
		return
	}
	var session rooms.Session
	switch route {
	case protocol.TypeCreateRoom:
		session, err = s.manager.CreateSession(request.displayName)
	case protocol.TypeCreatePracticeRoom:
		// No bot move is scheduled: no human is connected yet, and the first
		// authenticate schedules a waiting bot.
		session, err = s.manager.CreatePracticeSession(request.displayName, request.difficulty)
	default:
		session, err = s.joinSession(request.roomCode, request.displayName)
	}
	if err != nil {
		var roomCode []slog.Attr
		if route == protocol.TypeJoinRoom {
			roomCode = roomCodeAttr(request.roomCode)
		}
		s.registrationRejected(w, route, request.id, roomCode, registrationError(err), err)
		return
	}
	if route != protocol.TypeJoinRoom {
		s.log(slog.LevelInfo, "room created", slog.String("room_code", session.Identity.RoomCode), slog.String("player_id", session.Identity.PlayerID))
	}
	writeRegistration(w, http.StatusCreated, protocol.RegistrationResponse{
		Envelope:  protocol.Envelope{Version: protocol.Version, Type: protocol.TypeSessionCreated},
		CommandID: *request.id, SessionToken: session.Token,
		RoomCode: session.Identity.RoomCode, PlayerID: session.Identity.PlayerID,
	})
}

// joinSession notifies connected members under the same lock that orders
// presence events, so room_updated revisions cannot interleave out of order.
func (s *Server) joinSession(code, displayName string) (rooms.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := s.manager.JoinSession(code, displayName)
	if err == nil {
		if view, err := s.manager.ViewSession(session.Token); err == nil {
			s.log(slog.LevelInfo, "room joined", slog.String("room_code", session.Identity.RoomCode),
				slog.String("player_id", session.Identity.PlayerID), slog.Int("members", len(view.Members)))
		}
		s.broadcastLocked(session.Identity.RoomCode, nil)
	}
	return session, err
}

// registrationRejected logs the failed request, then replies. cause is the
// underlying failure and is logged only for an internal error.
func (s *Server) registrationRejected(w http.ResponseWriter, route string, id *string, roomCode []slog.Attr, code protocol.ErrorCode, cause error) {
	level := slog.LevelInfo
	attrs := append([]slog.Attr{slog.String("route", route), slog.String("error", string(code))}, roomCode...)
	if code == protocol.ErrInternal {
		level = slog.LevelError
		if cause != nil {
			attrs = append(attrs, slog.String("cause", cause.Error()))
		}
	}
	s.log(level, "registration rejected", attrs...)
	writeRegistrationError(w, id, code)
}

// roomCodeAttr names a requested room only if it is shaped like a room code, so
// arbitrary client text never reaches the log.
func roomCodeAttr(requested string) []slog.Attr {
	code := strings.ToUpper(strings.TrimSpace(requested))
	if len(code) != 6 || strings.Trim(code, "ABCDEFGHJKLMNPQRSTUVWXYZ23456789") != "" {
		return nil
	}
	return []slog.Attr{slog.String("room_code", code)}
}

func registrationError(err error) protocol.ErrorCode {
	switch {
	case errors.Is(err, rooms.ErrInvalidName):
		return protocol.ErrInvalidMessage
	case errors.Is(err, rooms.ErrRoomNotFound):
		return protocol.ErrRoomNotFound
	case errors.Is(err, rooms.ErrRoomFull):
		return protocol.ErrRoomFull
	case errors.Is(err, rooms.ErrRoomStarted):
		return protocol.ErrRoomStarted
	}
	return protocol.ErrInternal
}

func writeRegistrationError(w http.ResponseWriter, id *string, code protocol.ErrorCode) {
	status := http.StatusBadRequest
	switch code {
	case protocol.ErrRoomNotFound:
		status = http.StatusNotFound
	case protocol.ErrRoomFull, protocol.ErrRoomStarted:
		status = http.StatusConflict
	case protocol.ErrInternal:
		status = http.StatusInternalServerError
	}
	writeRegistration(w, status, commandResult(id, nil, code))
}

func writeRegistration(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
