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
	"sync"
	"time"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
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

// TelegramPrepareInvite handles POST /telegram/rooms/invite.
func (s *Server) TelegramPrepareInvite(w http.ResponseWriter, r *http.Request) {
	s.handleTelegram(w, r, protocol.TypeTelegramPrepareInvite)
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
	case protocol.TypeTelegramJoinRoom, protocol.TypeTelegramLeaveRoom, protocol.TypeTelegramPrepareInvite:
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
	if (r.kind == protocol.TypeTelegramJoinRoom || r.kind == protocol.TypeTelegramLeaveRoom || r.kind == protocol.TypeTelegramPrepareInvite) && !text(fields["room_code"], &r.roomCode) {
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
	if s.options.TelegramVerifier == nil ||
		(route == protocol.TypeTelegramPrepareInvite && (s.options.TelegramClient == nil || s.options.TelegramBotUsername == "" || s.options.TelegramAppShortName == "")) {
		s.telegramRejected(w, route, request.id, nil, protocol.ErrTelegramUnavailable, nil, nil)
		return
	}
	verified, err := s.options.TelegramVerifier.Verify(request.initData)
	if err != nil {
		s.telegramRejected(w, route, request.id, nil, protocol.ErrInvalidTelegramAuth, nil, nil)
		return
	}

	var roomAttr []slog.Attr
	if route == protocol.TypeTelegramJoinRoom || route == protocol.TypeTelegramLeaveRoom || route == protocol.TypeTelegramPrepareInvite {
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

	case protocol.TypeTelegramPrepareInvite:
		info, err := s.telegramInviteRoom(verified.User.ID, request.roomCode)
		if err != nil {
			s.telegramRejected(w, route, request.id, roomAttr, telegramError(err), nil, err)
			return
		}
		if !s.inviteLimiter.allow(verified.User.ID) {
			s.log(slog.LevelInfo, "telegram invite rate limited", slog.String("room_code", info.RoomCode))
			writeTelegramError(w, request.id, protocol.ErrTelegramUnavailable, nil)
			return
		}
		prepared, err := s.options.TelegramClient.SavePreparedInlineMessage(r.Context(), verified.User.ID, telegram.InviteCard{
			RoomCode:      info.RoomCode,
			Instance:      info.Instance,
			PlayerCount:   info.PlayerCount,
			AllowTriplets: info.AllowTriplets,
			BotUsername:   s.options.TelegramBotUsername,
			AppShortName:  s.options.TelegramAppShortName,
		})
		if err != nil {
			s.log(slog.LevelWarn, "telegram invite preparation failed",
				slog.String("room_code", info.RoomCode),
				slog.String("error", err.Error()))
			writeTelegramError(w, request.id, protocol.ErrTelegramUnavailable, nil)
			return
		}
		writeRegistration(w, http.StatusOK, protocol.TelegramPrepareInviteResponse{
			Envelope:          protocol.Envelope{Version: protocol.Version, Type: protocol.TypeTelegramPrepareInvite},
			CommandID:         *request.id,
			PreparedMessageID: prepared.ID,
			ExpirationDate:    prepared.ExpirationDate,
		})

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

func (s *Server) telegramInviteRoom(telegramUserID int64, code string) (rooms.TelegramInviteInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manager.TelegramInviteRoom(telegramUserID, code)
}

const (
	inviteRateLimitMax    = 5
	inviteRateLimitWindow = 60 * time.Second
)

type inviteRateLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	events    map[int64][]time.Time
	lastSweep time.Time
}

func newInviteRateLimiter(now func() time.Time) *inviteRateLimiter {
	return &inviteRateLimiter{
		now:    now,
		events: map[int64][]time.Time{},
	}
}

func (l *inviteRateLimiter) allow(userID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-inviteRateLimitWindow)

	if len(l.events) > 64 && now.Sub(l.lastSweep) >= inviteRateLimitWindow {
		for id, timestamps := range l.events {
			kept := filterAfter(timestamps, cutoff)
			if len(kept) == 0 {
				delete(l.events, id)
			} else {
				l.events[id] = kept
			}
		}
		l.lastSweep = now
	}

	kept := filterAfter(l.events[userID], cutoff)
	if len(kept) >= inviteRateLimitMax {
		l.events[userID] = kept
		return false
	}
	l.events[userID] = append(kept, now)
	return true
}

func filterAfter(timestamps []time.Time, cutoff time.Time) []time.Time {
	kept := timestamps[:0]
	for _, ts := range timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	return kept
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
