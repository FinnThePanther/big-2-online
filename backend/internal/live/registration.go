package live

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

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

// register checks Origin before reading anything, then the media type, size
// and strict shape, and only then touches the room manager.
func (s *Server) register(w http.ResponseWriter, r *http.Request, route string) {
	if !s.checkOrigin(r) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writeRegistrationError(w, nil, protocol.ErrInvalidMessage)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRegistrationBytes))
	if err != nil {
		writeRegistrationError(w, nil, protocol.ErrInvalidMessage)
		return
	}
	request := decodeRegistration(raw, route)
	if request.code != "" {
		writeRegistrationError(w, request.id, request.code)
		return
	}
	var session rooms.Session
	if route == protocol.TypeCreateRoom {
		session, err = s.manager.CreateSession(request.displayName)
	} else {
		session, err = s.joinSession(request.roomCode, request.displayName)
	}
	if err != nil {
		writeRegistrationError(w, request.id, registrationError(err))
		return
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
		s.broadcastLocked(session.Identity.RoomCode, nil)
	}
	return session, err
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
