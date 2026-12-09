package httpapi_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
)

const (
	tgBotToken  = "123456789:SUPER_SECRET_BOT_TOKEN_FOR_HTTP_TESTS_01"
	tgSessionID = "44444444-4444-4444-8444-444444444444"
	tgCreateID  = "55555555-5555-4555-8555-555555555555"
	tgJoinID    = "66666666-6666-4666-8666-666666666666"
	tgPractID   = "77777777-7777-4777-8777-777777777777"
	tgLeaveID   = "88888888-8888-4888-8888-888888888888"
)

func signTelegramInitData(botToken string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k != "hash" {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+params[k])
	}
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	sigMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	sigMAC.Write([]byte(strings.Join(lines, "\n")))
	hashHex := hex.EncodeToString(sigMAC.Sum(nil))

	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(params[k]))
	}
	parts = append(parts, "hash="+hashHex)
	return strings.Join(parts, "&")
}

func makeUserInitData(now time.Time, userID int64, firstName string, extra map[string]string) string {
	userJSON, _ := json.Marshal(struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
	}{ID: userID, FirstName: firstName})
	params := map[string]string{
		"auth_date": strconv.FormatInt(now.Unix(), 10),
		"user":      string(userJSON),
	}
	for k, v := range extra {
		params[k] = v
	}
	return signTelegramInitData(tgBotToken, params)
}

func telegramHTTPServer(t *testing.T, now time.Time, configureVerifier bool, allowedOrigins []string) (*httptest.Server, *rooms.Manager, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	var verifier *telegram.Verifier
	if configureVerifier {
		var err error
		verifier, err = telegram.NewVerifier(tgBotToken, telegram.Options{Now: func() time.Time { return now }})
		must(t, err)
	}
	manager := rooms.New(rooms.Options{
		NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil },
		Now:     func() time.Time { return now },
	})
	sockets, err := live.New(manager, live.Options{
		AllowedOrigins:   allowedOrigins,
		Logger:           logger,
		TelegramVerifier: verifier,
	})
	must(t, err)
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	return server, manager, &logs
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	must(t, err)
	return string(b)
}

func TestTelegramHTTPGuardsValidationAndBodySize(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	server, _, _ := telegramHTTPServer(t, now, true, []string{"https://allowed.example"})
	validInit := makeUserInitData(now, 42, "Ada", nil)

	routes := []struct {
		path      string
		validBody string
	}{
		{"/telegram/session", fmt.Sprintf(`{"version":3,"type":"telegram_session","command_id":"%s","init_data":%s}`, tgSessionID, jsonString(t, validInit))},
		{"/telegram/rooms", fmt.Sprintf(`{"version":3,"type":"telegram_create_room","command_id":"%s","init_data":%s}`, tgCreateID, jsonString(t, validInit))},
		{"/telegram/rooms/practice", fmt.Sprintf(`{"version":3,"type":"telegram_create_practice_room","command_id":"%s","init_data":%s,"difficulty":"easy"}`, tgPractID, jsonString(t, validInit))},
		{"/telegram/rooms/join", fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"ABCDEF"}`, tgJoinID, jsonString(t, validInit))},
		{"/telegram/session/leave", fmt.Sprintf(`{"version":3,"type":"telegram_leave_room","command_id":"%s","init_data":%s,"room_code":"ABCDEF"}`, tgLeaveID, jsonString(t, validInit))},
	}

	// Origin rejection returns plain 403 before decoding body on every Telegram route.
	for _, rt := range routes {
		resp, _ := post(t, server, registrationRequest{path: rt.path, body: "{", contentType: "text/plain", origin: "https://evil.example"})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s evil origin status = %d, want 403", rt.path, resp.StatusCode)
		}
	}

	// Missing Content-Type -> 400 invalid_message.
	resp, raw := post(t, server, registrationRequest{path: "/telegram/session", body: routes[0].validBody, contentType: "none"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing content-type status = %d, want 400", resp.StatusCode)
	}
	requireJSONNoStore(t, resp)
	requireErrorCode(t, raw, protocol.ErrInvalidMessage)

	// Strict JSON checks: duplicate keys, display_name override, wrong route type, unknown command, unsupported version, oversized > 32 KiB.
	for _, tc := range []struct {
		name     string
		path     string
		body     string
		wantCode protocol.ErrorCode
	}{
		{"duplicate key", "/telegram/session", fmt.Sprintf(`{"version":3,"type":"telegram_session","type":"telegram_session","command_id":"%s","init_data":%s}`, tgSessionID, jsonString(t, validInit)), protocol.ErrInvalidMessage},
		{"client display_name rejected", "/telegram/rooms", fmt.Sprintf(`{"version":3,"type":"telegram_create_room","command_id":"%s","init_data":%s,"display_name":"Custom"}`, tgCreateID, jsonString(t, validInit)), protocol.ErrInvalidMessage},
		{"wrong telegram type for route", "/telegram/rooms", routes[0].validBody, protocol.ErrInvalidMessage},
		{"non-telegram type is unknown_command", "/telegram/rooms", fmt.Sprintf(`{"version":3,"type":"create_room","command_id":"%s","init_data":%s}`, tgCreateID, jsonString(t, validInit)), protocol.ErrUnknownCommand},
		{"unsupported version", "/telegram/session", fmt.Sprintf(`{"version":2,"type":"telegram_session","command_id":"%s","init_data":%s}`, tgSessionID, jsonString(t, validInit)), protocol.ErrUnsupportedVersion},
		{"invalid difficulty", "/telegram/rooms/practice", fmt.Sprintf(`{"version":3,"type":"telegram_create_practice_room","command_id":"%s","init_data":%s,"difficulty":"medium"}`, tgPractID, jsonString(t, validInit)), protocol.ErrInvalidMessage},
		{"oversized over 32KiB", "/telegram/session", fmt.Sprintf(`{"version":3,"type":"telegram_session","command_id":"%s","init_data":"%s"}`, tgSessionID, strings.Repeat("a", 33*1024)), protocol.ErrInvalidMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, raw := post(t, server, registrationRequest{path: tc.path, body: tc.body})
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", resp.StatusCode, raw)
			}
			requireJSONNoStore(t, resp)
			requireErrorCode(t, raw, tc.wantCode)
		})
	}

	// A valid ~16 KiB initData payload (over the anonymous 16 KiB body limit once JSON-wrapped) succeeds under the 32 KiB Telegram cap.
	largeInit := makeUserInitData(now, 999, "LargePayload", map[string]string{"pad": strings.Repeat("x", 16200)})
	if len(largeInit) > telegram.MaxInitDataBytes {
		t.Fatalf("test fixture largeInit=%d exceeds MaxInitDataBytes=%d", len(largeInit), telegram.MaxInitDataBytes)
	}
	largeBody := fmt.Sprintf(`{"version":3,"type":"telegram_session","command_id":"%s","init_data":%s}`, tgSessionID, jsonString(t, largeInit))
	if len(largeBody) <= protocol.MaxMessageBytes {
		t.Fatalf("expected JSON-wrapped body > 16 KiB, got %d", len(largeBody))
	}
	resp, raw = post(t, server, registrationRequest{path: "/telegram/session", body: largeBody})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("large valid initData status = %d, want 200: %s", resp.StatusCode, raw)
	}
}

func TestTelegramUnconfigured503AndInvalidAuth401RedactSecrets(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)

	// 1) Unconfigured server returns 503 telegram_unavailable with correlated command_id.
	unconfigured, _, _ := telegramHTTPServer(t, now, false, nil)
	body := fmt.Sprintf(`{"version":3,"type":"telegram_session","command_id":"%s","init_data":"anything"}`, tgSessionID)
	resp, raw := post(t, unconfigured, registrationRequest{path: "/telegram/session", body: body})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured status = %d, want 503: %s", resp.StatusCode, raw)
	}
	requireJSONNoStore(t, resp)
	requireErrorCode(t, raw, protocol.ErrTelegramUnavailable)
	fields := object(t, raw, "version", "type", "command_id", "status", "room_code", "room_revision", "game_id", "game_revision", "error")
	if text(t, fields, "command_id") != tgSessionID {
		t.Fatalf("uncorrelated command_id on 503: %s", raw)
	}

	// 2) Auth failures return 401 invalid_telegram_auth BEFORE room lookup and redact all secrets.
	server, manager, logs := telegramHTTPServer(t, now, true, nil)
	existing, err := manager.CreateSession("WebHost")
	must(t, err)

	tampered := makeUserInitData(now, 42, "Ada", map[string]string{"signature": "SECRET_SIG_MARKER_999"}) + "0"
	expired := makeUserInitData(now.Add(-25*time.Hour), 42, "Ada", nil)

	for _, tc := range []struct {
		name     string
		initData string
	}{
		{"empty init_data", ""},
		{"malformed query", "not-a-query-pair"},
		{"tampered signature", tampered},
		{"expired auth_date", expired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reqBody := fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"%s"}`,
				tgJoinID, jsonString(t, tc.initData), existing.Identity.RoomCode)
			resp, raw := post(t, server, registrationRequest{path: "/telegram/rooms/join", body: reqBody})
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401: %s", resp.StatusCode, raw)
			}
			requireJSONNoStore(t, resp)
			requireErrorCode(t, raw, protocol.ErrInvalidTelegramAuth)
			// Verify secrets never appear in response body or logs.
			combined := string(raw) + "\n" + logs.String()
			for _, secret := range []string{tgBotToken, "SECRET_SIG_MARKER_999", tampered, expired} {
				if secret != "" && strings.Contains(combined, secret) {
					t.Fatalf("leaked secret %q in response/logs", secret)
				}
			}
		})
	}
	// Verify 401 invalid_telegram_auth also precedes 404 room_not_found on missing rooms.
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/join",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"NOPE99"}`, tgJoinID, jsonString(t, tampered)),
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid initData on missing room status = %d, want 401: %s", resp.StatusCode, raw)
	}
	requireErrorCode(t, raw, protocol.ErrInvalidTelegramAuth)
}

func TestTelegramHTTPFlowsConflictsAndLeave(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	server, manager, logs := telegramHTTPServer(t, now, true, nil)
	initAda := makeUserInitData(now, 1001, "Ada", nil)
	initAdaRenamed := makeUserInitData(now, 1001, "Ada Renamed", nil)

	// Empty lookup -> 200 telegram_session with explicit nulls.
	resp, raw := post(t, server, registrationRequest{
		path: "/telegram/session",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_session","command_id":"%s","init_data":%s}`, tgSessionID, jsonString(t, initAda)),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty lookup status = %d, want 200: %s", resp.StatusCode, raw)
	}
	requireJSONNoStore(t, resp)
	emptyFields := object(t, raw, "version", "type", "command_id", "session_token", "room_code", "player_id")
	if text(t, emptyFields, "type") != protocol.TypeTelegramSession ||
		string(emptyFields["session_token"]) != "null" ||
		string(emptyFields["room_code"]) != "null" ||
		string(emptyFields["player_id"]) != "null" {
		t.Fatalf("empty lookup response = %s", raw)
	}

	// Create room -> 201 session_created.
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_create_room","command_id":"%s","init_data":%s}`, tgCreateID, jsonString(t, initAda)),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", resp.StatusCode, raw)
	}
	createdFields := object(t, raw, "version", "type", "command_id", "session_token", "room_code", "player_id")
	roomA := text(t, createdFields, "room_code")
	token1 := text(t, createdFields, "session_token")
	playerA := text(t, createdFields, "player_id")

	// Same-room join reclaims seat with HTTP 200 and rotated token, keeping DisplayName "Ada".
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/join",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"%s"}`, tgJoinID, jsonString(t, initAdaRenamed), strings.ToLower(roomA)),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("same-room reclaim status = %d, want 200: %s", resp.StatusCode, raw)
	}
	reclaimFields := object(t, raw, "version", "type", "command_id", "session_token", "room_code", "player_id")
	token2 := text(t, reclaimFields, "session_token")
	if token2 == token1 || text(t, reclaimFields, "player_id") != playerA {
		t.Fatalf("reclaim did not rotate token for same player: %s", raw)
	}
	snap, err := manager.Lookup(roomA)
	must(t, err)
	if snap.Members[0].DisplayName != "Ada" {
		t.Fatalf("display_name changed on reclaim: %q", snap.Members[0].DisplayName)
	}

	// Target-before-conflict on missing room B -> 404 room_not_found.
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/join",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"NOPE99"}`, tgJoinID, jsonString(t, initAda)),
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("join missing room status = %d, want 404: %s", resp.StatusCode, raw)
	}
	requireErrorCode(t, raw, protocol.ErrRoomNotFound)

	// Joinable room B -> 409 already_in_room carrying room A context.
	roomB, err := manager.CreateSession("Friend")
	must(t, err)
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/join",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"%s"}`, tgJoinID, jsonString(t, initAda), roomB.Identity.RoomCode),
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("conflict status = %d, want 409: %s", resp.StatusCode, raw)
	}
	requireErrorCode(t, raw, protocol.ErrAlreadyInRoom)
	conflictFields := object(t, raw, "version", "type", "command_id", "status", "room_code", "room_revision", "game_id", "game_revision", "error")
	if text(t, conflictFields, "room_code") != roomA || string(conflictFields["room_revision"]) != "1" ||
		string(conflictFields["game_id"]) != "null" || string(conflictFields["game_revision"]) != "null" {
		t.Fatalf("unexpected conflict context: %s", raw)
	}

	// Started-game conflict populates non-null game_id and game_revision on HTTP 409.
	initBob := makeUserInitData(now, 1002, "Bob", nil)
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/practice",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_create_practice_room","command_id":"%s","init_data":%s,"difficulty":"easy"}`, tgPractID, jsonString(t, initBob)),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("bob practice status = %d, want 201: %s", resp.StatusCode, raw)
	}
	bobPractice := object(t, raw, "version", "type", "command_id", "session_token", "room_code", "player_id")
	bobRoom := text(t, bobPractice, "room_code")
	bobSnap, err := manager.Lookup(bobRoom)
	must(t, err)
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/join",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"%s"}`, tgJoinID, jsonString(t, initBob), roomB.Identity.RoomCode),
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("started conflict status = %d, want 409: %s", resp.StatusCode, raw)
	}
	requireErrorCode(t, raw, protocol.ErrAlreadyInRoom)
	startedConflict := object(t, raw, "version", "type", "command_id", "status", "room_code", "room_revision", "game_id", "game_revision", "error")
	if text(t, startedConflict, "room_code") != bobRoom ||
		text(t, startedConflict, "game_id") != bobSnap.GameID ||
		string(startedConflict["game_revision"]) != strconv.FormatInt(bobSnap.GameRevision, 10) {
		t.Fatalf("started conflict omitted game context: %s", raw)
	}

	// Leave wrong room -> 404 room_not_found; leave room A -> 200 accepted CommandResult.
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/session/leave",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_leave_room","command_id":"%s","init_data":%s,"room_code":"%s"}`, tgLeaveID, jsonString(t, initAda), roomB.Identity.RoomCode),
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("leave wrong room status = %d, want 404: %s", resp.StatusCode, raw)
	}
	requireErrorCode(t, raw, protocol.ErrRoomNotFound)

	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/session/leave",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_leave_room","command_id":"%s","init_data":%s,"room_code":"%s"}`, tgLeaveID, jsonString(t, initAda), roomA),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("leave room A status = %d, want 200: %s", resp.StatusCode, raw)
	}
	leaveFields := object(t, raw, "version", "type", "command_id", "status", "room_code", "room_revision", "game_id", "game_revision", "error")
	if text(t, leaveFields, "status") != protocol.StatusAccepted || text(t, leaveFields, "room_code") != roomA ||
		string(leaveFields["room_revision"]) != "2" || string(leaveFields["game_id"]) != "null" || string(leaveFields["error"]) != "null" {
		t.Fatalf("unexpected leave response: %s", raw)
	}

	// Now joining room B succeeds with 201 session_created.
	resp, raw = post(t, server, registrationRequest{
		path: "/telegram/rooms/join",
		body: fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"%s","init_data":%s,"room_code":"%s"}`, tgJoinID, jsonString(t, initAda), roomB.Identity.RoomCode),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("join room B after leave status = %d, want 201: %s", resp.StatusCode, raw)
	}

	// Verify logs never leak raw initData, session tokens, or bot token.
	for _, secret := range []string{tgBotToken, initAda, initAdaRenamed, token1, token2} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("leaked secret %q in structured logs", secret)
		}
	}
}

func requireErrorCode(t *testing.T, raw []byte, want protocol.ErrorCode) {
	t.Helper()
	var result protocol.CommandResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("unmarshal CommandResult: %v (%s)", err, raw)
	}
	if result.Status != protocol.StatusRejected || result.Error == nil || result.Error.Code != want {
		t.Fatalf("result = %+v, want rejected error %q (%s)", result, want, raw)
	}
}
