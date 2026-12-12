package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
)

const tgInviteID = "99999999-9999-4999-8999-999999999999"

type inviteTestEnv struct {
	server    *httptest.Server
	manager   *rooms.Manager
	logs      *bytes.Buffer
	nowMu     sync.Mutex
	now       time.Time
	botCalls  atomic.Int32
	botMu     sync.Mutex
	lastReq   map[string]any
	botStatus int
	botBody   string
	botDelay  time.Duration
}

func newInviteTestEnv(t *testing.T, configureClient bool, allowedOrigins []string) *inviteTestEnv {
	t.Helper()
	env := &inviteTestEnv{
		logs:      &bytes.Buffer{},
		now:       time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC),
		botStatus: http.StatusOK,
	}
	getNow := func() time.Time {
		env.nowMu.Lock()
		defer env.nowMu.Unlock()
		return env.now
	}

	botServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := env.botCalls.Add(1)
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		env.botMu.Lock()
		env.lastReq = payload
		status := env.botStatus
		body := env.botBody
		delay := env.botDelay
		env.botMu.Unlock()

		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != "" {
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":"prep-%d","expiration_date":%d}}`, n, getNow().Add(10*time.Minute).Unix())
	}))
	t.Cleanup(botServer.Close)

	verifier, err := telegram.NewVerifier(tgBotToken, telegram.Options{Now: getNow})
	must(t, err)

	opts := live.Options{
		AllowedOrigins:   allowedOrigins,
		Logger:           slog.New(slog.NewJSONHandler(env.logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		TelegramVerifier: verifier,
		Now:              getNow,
	}
	if configureClient {
		client, err := telegram.NewClient(tgBotToken, telegram.ClientOptions{
			HTTPClient: botServer.Client(),
			BaseURL:    botServer.URL,
			Timeout:    200 * time.Millisecond,
		})
		must(t, err)
		opts.TelegramClient = client
		opts.TelegramBotUsername = "Big2TableBot"
		opts.TelegramAppShortName = "big2"
	}

	env.manager = rooms.New(rooms.Options{
		NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil },
		Now:     getNow,
	})
	sockets, err := live.New(env.manager, opts)
	must(t, err)
	env.server = httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); env.server.Close() })
	return env
}

func (e *inviteTestEnv) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func (e *inviteTestEnv) currentTime() time.Time {
	e.nowMu.Lock()
	defer e.nowMu.Unlock()
	return e.now
}

func (e *inviteTestEnv) postInvite(t *testing.T, initData, roomCode string) (*http.Response, []byte) {
	t.Helper()
	body := fmt.Sprintf(
		`{"version":3,"type":"telegram_prepare_invite","command_id":"%s","init_data":%s,"room_code":%s}`,
		tgInviteID, jsonString(t, initData), jsonString(t, roomCode),
	)
	resp, err := e.server.Client().Post(e.server.URL+"/telegram/rooms/invite", "application/json", strings.NewReader(body))
	must(t, err)
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, err = buf.ReadFrom(resp.Body)
	must(t, err)
	return resp, buf.Bytes()
}

func TestTelegramPrepareInviteGuardsAndUnconfigured(t *testing.T) {
	env := newInviteTestEnv(t, true, []string{"https://allowed.example"})
	initData := makeUserInitData(env.currentTime(), 42, "Ada", nil)
	validBody := fmt.Sprintf(
		`{"version":3,"type":"telegram_prepare_invite","command_id":"%s","init_data":%s,"room_code":"ABCDEF"}`,
		tgInviteID, jsonString(t, initData),
	)

	// Disallowed Origin returns 403 before reading body.
	req, err := http.NewRequest(http.MethodPost, env.server.URL+"/telegram/rooms/invite", strings.NewReader(validBody))
	must(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := env.server.Client().Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed Origin status = %d, want 403", resp.StatusCode)
	}

	// Non-JSON content type returns 400 invalid_message.
	resp, err = env.server.Client().Post(env.server.URL+"/telegram/rooms/invite", "text/plain", strings.NewReader(validBody))
	must(t, err)
	var rejected protocol.CommandResult
	must(t, json.NewDecoder(resp.Body).Decode(&rejected))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || rejected.Error == nil || rejected.Error.Code != protocol.ErrInvalidMessage {
		t.Fatalf("non-JSON response = %d %+v, want 400 invalid_message", resp.StatusCode, rejected)
	}

	// Extra unknown key rejected as 400 invalid_message.
	extraKey := fmt.Sprintf(
		`{"version":3,"type":"telegram_prepare_invite","command_id":"%s","init_data":%s,"room_code":"ABCDEF","extra":"x"}`,
		tgInviteID, jsonString(t, initData),
	)
	resp, err = env.server.Client().Post(env.server.URL+"/telegram/rooms/invite", "application/json", strings.NewReader(extraKey))
	must(t, err)
	rejected = protocol.CommandResult{}
	must(t, json.NewDecoder(resp.Body).Decode(&rejected))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || rejected.Error == nil || rejected.Error.Code != protocol.ErrInvalidMessage {
		t.Fatalf("extra key response = %d %+v, want 400 invalid_message", resp.StatusCode, rejected)
	}

	// Invalid init_data returns 401 invalid_telegram_auth.
	resp, raw := env.postInvite(t, "auth_date=1&user=%7B%7D&hash="+strings.Repeat("0", 64), "ABCDEF")
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusUnauthorized || rejected.Error == nil || rejected.Error.Code != protocol.ErrInvalidTelegramAuth {
		t.Fatalf("invalid initData = %d %+v, want 401 invalid_telegram_auth", resp.StatusCode, rejected)
	}

	// Unconfigured TelegramClient returns 503 telegram_unavailable.
	unconfigured := newInviteTestEnv(t, false, nil)
	resp, raw = unconfigured.postInvite(t, initData, "ABCDEF")
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusServiceUnavailable || rejected.Error == nil || rejected.Error.Code != protocol.ErrTelegramUnavailable {
		t.Fatalf("unconfigured client = %d %+v, want 503 telegram_unavailable", resp.StatusCode, rejected)
	}
}

func TestTelegramPrepareInviteEligibilityAndCardData(t *testing.T) {
	env := newInviteTestEnv(t, true, nil)
	hostInit := makeUserInitData(env.currentTime(), 101, "Ada", nil)
	guestInit := makeUserInitData(env.currentTime(), 202, "Bob", nil)
	outsiderInit := makeUserInitData(env.currentTime(), 303, "Eve", nil)

	hostRes, err := env.manager.CreateTelegramSession(101, "Ada")
	must(t, err)
	code := hostRes.Session.Identity.RoomCode

	// Outsider cannot prepare an invite for an existing room (404 room_not_found).
	resp, raw := env.postInvite(t, outsiderInit, code)
	var rejected protocol.CommandResult
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusNotFound || rejected.Error == nil || rejected.Error.Code != protocol.ErrRoomNotFound {
		t.Fatalf("outsider = %d %+v, want 404 room_not_found", resp.StatusCode, rejected)
	}

	// Seated member requesting a wrong room code gets 404 room_not_found.
	resp, raw = env.postInvite(t, hostInit, "ZZZZZZ")
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusNotFound || rejected.Error == nil || rejected.Error.Code != protocol.ErrRoomNotFound {
		t.Fatalf("wrong room code = %d %+v, want 404 room_not_found", resp.StatusCode, rejected)
	}

	// Guest joins and host enables triplets; non-host guest can prepare invite with updated count and rules.
	_, err = env.manager.JoinTelegramSession(202, code, "Bob")
	must(t, err)
	must(t, env.manager.SetRules(code, hostRes.Session.Identity.PlayerID, combinations.Rules{AllowTriplets: true}))

	resp, raw = env.postInvite(t, guestInit, strings.ToLower(code))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("guest prepare status = %d, body = %s", resp.StatusCode, raw)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", resp.Header.Get("Cache-Control"))
	}
	var okResp protocol.TelegramPrepareInviteResponse
	must(t, json.Unmarshal(raw, &okResp))
	if okResp.Version != protocol.Version || okResp.Type != protocol.TypeTelegramPrepareInvite || okResp.CommandID != tgInviteID {
		t.Fatalf("unexpected response envelope: %+v", okResp)
	}
	if okResp.PreparedMessageID != "prep-1" || okResp.ExpirationDate <= env.currentTime().Unix() {
		t.Fatalf("unexpected prepared payload: %+v", okResp)
	}

	env.botMu.Lock()
	last := env.lastReq
	env.botMu.Unlock()
	if last["user_id"] != float64(202) {
		t.Fatalf("bot API user_id = %v, want 202", last["user_id"])
	}
	result := last["result"].(map[string]any)
	info, err := env.manager.TelegramInviteRoom(202, code)
	must(t, err)
	if result["id"] != "invite_"+code+"_"+info.Instance || info.Instance == "" {
		t.Fatalf("prepared result ID = %v", result["id"])
	}
	content := result["input_message_content"].(map[string]any)
	wantText := fmt.Sprintf("Big 2 Online — Room %s\nPlayers: 2/4\nStandalone triplets: Allowed", code)
	if content["message_text"] != wantText {
		t.Fatalf("message_text = %q, want %q", content["message_text"], wantText)
	}

	// Fill remaining 2 seats -> 4/4 lobby returns 409 room_full without calling Bot API.
	_, err = env.manager.JoinSession(code, "Cy")
	must(t, err)
	_, err = env.manager.JoinSession(code, "Dee")
	must(t, err)

	callsBeforeFull := env.botCalls.Load()
	resp, raw = env.postInvite(t, hostInit, code)
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusConflict || rejected.Error == nil || rejected.Error.Code != protocol.ErrRoomFull {
		t.Fatalf("full lobby = %d %+v, want 409 room_full", resp.StatusCode, rejected)
	}
	if env.botCalls.Load() != callsBeforeFull {
		t.Fatalf("full lobby should not call Bot API")
	}

	// Started room (practice room) returns 409 room_started without calling Bot API.
	practiceRes, err := env.manager.CreateTelegramPracticeSession(404, "Cy", rooms.Easy)
	must(t, err)
	practiceInit := makeUserInitData(env.currentTime(), 404, "Cy", nil)
	callsBeforeStarted := env.botCalls.Load()
	resp, raw = env.postInvite(t, practiceInit, practiceRes.Session.Identity.RoomCode)
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusConflict || rejected.Error == nil || rejected.Error.Code != protocol.ErrRoomStarted {
		t.Fatalf("started room = %d %+v, want 409 room_started", resp.StatusCode, rejected)
	}
	if env.botCalls.Load() != callsBeforeStarted {
		t.Fatalf("started room should not call Bot API")
	}
}

func TestTelegramPrepareInviteNoCachingRateLimitAndUpstreamErrors(t *testing.T) {
	env := newInviteTestEnv(t, true, nil)
	hostRes, err := env.manager.CreateTelegramSession(101, "Ada")
	must(t, err)
	code := hostRes.Session.Identity.RoomCode
	_, err = env.manager.JoinTelegramSession(202, code, "Bob")
	must(t, err)

	hostInit := makeUserInitData(env.currentTime(), 101, "Ada", nil)
	guestInit := makeUserInitData(env.currentTime(), 202, "Bob", nil)

	// 5 consecutive calls succeed with distinct IDs (no caching).
	seenIDs := map[string]bool{}
	for i := 0; i < 5; i++ {
		resp, raw := env.postInvite(t, hostInit, code)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d status = %d, body = %s", i+1, resp.StatusCode, raw)
		}
		var okResp protocol.TelegramPrepareInviteResponse
		must(t, json.Unmarshal(raw, &okResp))
		if seenIDs[okResp.PreparedMessageID] {
			t.Fatalf("duplicate prepared_message_id %q (responses must not be cached)", okResp.PreparedMessageID)
		}
		seenIDs[okResp.PreparedMessageID] = true
	}

	// 6th call within 60s is rate-limited with 503 telegram_unavailable without hitting Bot API.
	callsBeforeLimit := env.botCalls.Load()
	resp, raw := env.postInvite(t, hostInit, code)
	var rejected protocol.CommandResult
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusServiceUnavailable || rejected.Error == nil || rejected.Error.Code != protocol.ErrTelegramUnavailable {
		t.Fatalf("rate-limited = %d %+v, want 503 telegram_unavailable", resp.StatusCode, rejected)
	}
	if env.botCalls.Load() != callsBeforeLimit {
		t.Fatalf("rate-limited call should not call Bot API")
	}

	// Another Telegram user in the same room is unaffected by user 101's limit.
	resp, raw = env.postInvite(t, guestInit, code)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other user status = %d, body = %s", resp.StatusCode, raw)
	}

	// Advancing clock by 60s re-allows user 101.
	env.advance(60 * time.Second)
	resp, raw = env.postInvite(t, hostInit, code)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post-window status = %d, body = %s", resp.StatusCode, raw)
	}

	// Upstream Bot API failure returns 503 telegram_unavailable and never leaks token or init_data.
	env.botMu.Lock()
	env.botStatus = http.StatusTooManyRequests
	env.botBody = `{"ok":false,"error_code":429,"description":"Too Many Requests"}`
	env.botMu.Unlock()

	resp, raw = env.postInvite(t, hostInit, code)
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusServiceUnavailable || rejected.Error == nil || rejected.Error.Code != protocol.ErrTelegramUnavailable {
		t.Fatalf("upstream 429 = %d %+v, want 503 telegram_unavailable", resp.StatusCode, rejected)
	}

	// Upstream timeout returns 503 telegram_unavailable.
	env.botMu.Lock()
	env.botStatus = http.StatusOK
	env.botBody = ""
	env.botDelay = 350 * time.Millisecond
	env.botMu.Unlock()

	resp, raw = env.postInvite(t, hostInit, code)
	rejected = protocol.CommandResult{}
	must(t, json.Unmarshal(raw, &rejected))
	if resp.StatusCode != http.StatusServiceUnavailable || rejected.Error == nil || rejected.Error.Code != protocol.ErrTelegramUnavailable {
		t.Fatalf("upstream timeout = %d %+v, want 503 telegram_unavailable", resp.StatusCode, rejected)
	}

	logOutput := env.logs.String()
	if strings.Contains(logOutput, tgBotToken) || strings.Contains(logOutput, hostInit) {
		t.Fatalf("logs leaked secret bot token or raw init_data: %s", logOutput)
	}
}
