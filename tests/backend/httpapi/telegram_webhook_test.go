package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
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
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
)

const tgWebhookSecret = "whsec_TEST_SECRET_TOKEN_987654321"

type recordedBotCall struct {
	Method  string
	Payload map[string]any
}

type webhookTestEnv struct {
	server     *httptest.Server
	manager    *rooms.Manager
	logs       *bytes.Buffer
	nowMu      sync.Mutex
	now        time.Time
	botMu      sync.Mutex
	botCalls   []recordedBotCall
	botStatus  int
	botBody    string
	botDelay   time.Duration
	callCount  atomic.Int32
	tokenCount atomic.Int32
}

func newWebhookTestEnv(t *testing.T, webhookSecret string, allowedOrigins []string) *webhookTestEnv {
	t.Helper()
	env := &webhookTestEnv{
		logs:      &bytes.Buffer{},
		now:       time.Date(2026, 12, 10, 17, 30, 0, 0, time.UTC),
		botStatus: http.StatusOK,
	}
	getNow := func() time.Time {
		env.nowMu.Lock()
		defer env.nowMu.Unlock()
		return env.now
	}

	botServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.callCount.Add(1)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)

		env.botMu.Lock()
		env.botCalls = append(env.botCalls, recordedBotCall{Method: method, Payload: payload})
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
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(botServer.Close)

	verifier, err := telegram.NewVerifier(tgBotToken, telegram.Options{Now: getNow})
	must(t, err)
	client, err := telegram.NewClient(tgBotToken, telegram.ClientOptions{
		HTTPClient: botServer.Client(),
		BaseURL:    botServer.URL,
		Timeout:    150 * time.Millisecond,
	})
	must(t, err)

	env.manager = rooms.New(rooms.Options{
		NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil },
		GenerateToken: func() (string, error) {
			env.tokenCount.Add(1)
			var entropy [32]byte
			if _, err := rand.Read(entropy[:]); err != nil {
				return "", err
			}
			return base64.RawURLEncoding.EncodeToString(entropy[:]), nil
		},
		Now: getNow,
	})
	sockets, err := live.New(env.manager, live.Options{
		AllowedOrigins:        allowedOrigins,
		Logger:                slog.New(slog.NewJSONHandler(env.logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		TelegramVerifier:      verifier,
		TelegramClient:        client,
		TelegramBotUsername:   "Big2TableBot",
		TelegramAppShortName:  "big2",
		TelegramWebhookSecret: webhookSecret,
		Now:                   getNow,
	})
	must(t, err)
	env.server = httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); env.server.Close() })
	return env
}

func (e *webhookTestEnv) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func (e *webhookTestEnv) calls() []recordedBotCall {
	e.botMu.Lock()
	defer e.botMu.Unlock()
	copied := make([]recordedBotCall, len(e.botCalls))
	copy(copied, e.botCalls)
	return copied
}

func (e *webhookTestEnv) postWebhook(t *testing.T, body string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.server.URL+"/telegram/webhook", strings.NewReader(body))
	must(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.server.Client().Do(req)
	must(t, err)
	raw, err := io.ReadAll(resp.Body)
	must(t, err)
	_ = resp.Body.Close()
	return resp, string(raw)
}

func TestTelegramWebhookAuthMethodOriginAndPayloadValidation(t *testing.T) {
	t.Run("unconfigured webhook returns 503", func(t *testing.T) {
		env := newWebhookTestEnv(t, "", nil)
		resp, _ := env.postWebhook(t, `{"update_id":1}`, map[string]string{
			"Content-Type":                    "application/json",
			"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret,
		})
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", resp.StatusCode)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", resp.Header.Get("Cache-Control"))
		}
		if env.callCount.Load() != 0 {
			t.Fatalf("unexpected Bot API calls: %d", env.callCount.Load())
		}
	})

	env := newWebhookTestEnv(t, tgWebhookSecret, []string{"https://allowed.example"})

	t.Run("GET returns 405", func(t *testing.T) {
		resp, err := env.server.Client().Get(env.server.URL + "/telegram/webhook")
		must(t, err)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET status = %d, want 405", resp.StatusCode)
		}
	})

	t.Run("missing wrong and duplicate secret return 401", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			values []string
		}{
			{"missing", nil},
			{"empty", []string{""}},
			{"wrong", []string{"wrong-secret"}},
			{"different length", []string{"short"}},
			{"duplicate headers", []string{tgWebhookSecret, tgWebhookSecret}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req, err := http.NewRequest(http.MethodPost, env.server.URL+"/telegram/webhook", strings.NewReader(`{"update_id":1}`))
				must(t, err)
				req.Header.Set("Content-Type", "application/json")
				for _, v := range tc.values {
					req.Header.Add("X-Telegram-Bot-Api-Secret-Token", v)
				}
				resp, err := env.server.Client().Do(req)
				must(t, err)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusUnauthorized {
					t.Fatalf("status = %d, want 401", resp.StatusCode)
				}
			})
		}
	})

	t.Run("skips Origin check on webhook only", func(t *testing.T) {
		resp, body := env.postWebhook(t, `{"update_id":1}`, map[string]string{
			"Content-Type":                    "application/json",
			"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret,
			"Origin":                          "https://evil.example",
		})
		if resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
			t.Fatalf("webhook with evil Origin = %d %q, want 200 {\"ok\":true}", resp.StatusCode, body)
		}

		// Confirm Origin enforcement still holds on other /telegram/* endpoints.
		req, err := http.NewRequest(http.MethodPost, env.server.URL+"/telegram/rooms", strings.NewReader(`{}`))
		must(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		otherResp, err := env.server.Client().Do(req)
		must(t, err)
		_ = otherResp.Body.Close()
		if otherResp.StatusCode != http.StatusForbidden {
			t.Fatalf("/telegram/rooms with evil Origin = %d, want 403", otherResp.StatusCode)
		}
	})

	t.Run("content type size limit and malformed json", func(t *testing.T) {
		validAuth := func(ct string) map[string]string {
			h := map[string]string{"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret}
			if ct != "" {
				h["Content-Type"] = ct
			}
			return h
		}
		resp, _ := env.postWebhook(t, `{"update_id":1}`, validAuth("text/plain"))
		if resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("text/plain status = %d, want 415", resp.StatusCode)
		}

		oversized := `{"update_id":1,"pad":"` + strings.Repeat("x", 64*1024+16) + `"}`
		resp, _ = env.postWebhook(t, oversized, validAuth("application/json"))
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized status = %d, want 413", resp.StatusCode)
		}

		for _, bad := range []string{`not-json`, `[]`, `null`, `{"update_id":1}{}`} {
			resp, _ = env.postWebhook(t, bad, validAuth("application/json; charset=utf-8"))
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("malformed %q status = %d, want 400", bad, resp.StatusCode)
			}
		}
	})

	t.Run("ignored valid updates return 200 with zero Bot API calls", func(t *testing.T) {
		ignored := []string{
			`{}`,
			`{"update_id":2,"chosen_inline_result":{"result_id":"invite_ABCDEF","from":{"id":7},"query":""}}`,
			`{"update_id":3,"edited_message":{"message_id":1,"chat":{"id":7,"type":"private"},"text":"/start"}}`,
			`{"update_id":4,"message":{"message_id":2,"chat":{"id":-1001,"type":"group"},"text":"/start"}}`,
			`{"update_id":5,"message":{"message_id":3,"chat":{"id":-1002,"type":"supergroup"},"text":"/start@Big2TableBot"}}`,
			`{"update_id":6,"message":{"message_id":4,"chat":{"id":7,"type":"private"},"text":"hello"}}`,
		}
		for _, payload := range ignored {
			resp, body := env.postWebhook(t, payload, map[string]string{
				"Content-Type":                    "application/json",
				"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret,
			})
			if resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
				t.Fatalf("ignored payload %s -> %d %q, want 200", payload, resp.StatusCode, body)
			}
		}
		if env.callCount.Load() != 0 {
			t.Fatalf("expected 0 Bot API calls for ignored updates, got %d", env.callCount.Load())
		}
	})
}

func TestTelegramWebhookStartCommandReplies(t *testing.T) {
	env := newWebhookTestEnv(t, tgWebhookSecret, nil)
	headers := map[string]string{
		"Content-Type":                    "application/json",
		"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret,
	}

	cases := []struct {
		name       string
		text       string
		wantText   string
		wantButton string
		wantURL    string
	}{
		{
			name:       "plain start",
			text:       "/start",
			wantText:   "Play Big 2 Online with friends or bots right inside Telegram.",
			wantButton: "Play Big 2",
			wantURL:    "https://t.me/Big2TableBot/big2",
		},
		{
			name:       "mention with room param without probing existence",
			text:       "/start@big2tablebot room_ab12cd",
			wantText:   "Join Big 2 Online — Room AB12CD.",
			wantButton: "Join Table",
			wantURL:    "https://t.me/Big2TableBot/big2?startapp=room_AB12CD",
		},
		{
			name:       "unrecognized param falls back to plain launch",
			text:       "/start unknown_param",
			wantText:   "Play Big 2 Online with friends or bots right inside Telegram.",
			wantButton: "Play Big 2",
			wantURL:    "https://t.me/Big2TableBot/big2",
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"chat":{"id":777,"type":"private"},"text":%q}}`, 10+i, 10+i, tc.text)
			resp, body := env.postWebhook(t, payload, headers)
			if resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
				t.Fatalf("status=%d body=%q", resp.StatusCode, body)
			}
			calls := env.calls()
			last := calls[len(calls)-1]
			if last.Method != "sendMessage" {
				t.Fatalf("method = %q, want sendMessage", last.Method)
			}
			if last.Payload["chat_id"] != float64(777) || last.Payload["text"] != tc.wantText {
				t.Fatalf("payload = %#v, want chat_id=777 text=%q", last.Payload, tc.wantText)
			}
			preview := last.Payload["link_preview_options"].(map[string]any)
			if preview["is_disabled"] != true {
				t.Fatalf("link_preview_options.is_disabled = %v, want true", preview["is_disabled"])
			}
			button := last.Payload["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)[0].(map[string]any)
			if button["text"] != tc.wantButton || button["url"] != tc.wantURL {
				t.Fatalf("button = %#v, want %q -> %q", button, tc.wantButton, tc.wantURL)
			}
		})
	}
}

func TestTelegramWebhookInlineQueryLifecycleAndRateLimit(t *testing.T) {
	env := newWebhookTestEnv(t, tgWebhookSecret, nil)
	headers := map[string]string{
		"Content-Type":                    "application/json",
		"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret,
	}

	sendInline := func(t *testing.T, id string, userID int64, firstName, query string) recordedBotCall {
		t.Helper()
		payload := fmt.Sprintf(`{"update_id":100,"inline_query":{"id":%q,"from":{"id":%d,"first_name":%q},"query":%q}}`, id, userID, firstName, query)
		resp, body := env.postWebhook(t, payload, headers)
		if resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
			t.Fatalf("inline_query %s -> %d %q", id, resp.StatusCode, body)
		}
		calls := env.calls()
		return calls[len(calls)-1]
	}

	t.Run("creates tokenless lobby and reuses it across keystrokes", func(t *testing.T) {
		first := sendInline(t, "iq-create-1", 501, "Alice", "")
		if first.Method != "answerInlineQuery" {
			t.Fatalf("method = %q, want answerInlineQuery", first.Method)
		}
		if first.Payload["is_personal"] != true || first.Payload["cache_time"] != float64(0) {
			t.Fatalf("cache flags = is_personal:%v cache_time:%v", first.Payload["is_personal"], first.Payload["cache_time"])
		}
		results := first.Payload["results"].([]any)
		if len(results) != 1 {
			t.Fatalf("len(results) = %d, want 1", len(results))
		}
		card1 := results[0].(map[string]any)
		id1 := card1["id"].(string)
		if !strings.HasPrefix(id1, "invite_") {
			t.Fatalf("result id = %q, want invite_<CODE>_<INSTANCE>", id1)
		}
		roomCode := strings.Split(id1, "_")[1]

		// Second keystroke with query text reuses the exact same room.
		second := sendInline(t, "iq-create-2", 501, "Alice", "big2")
		card2 := second.Payload["results"].([]any)[0].(map[string]any)
		if card2["id"] != id1 {
			t.Fatalf("second query created a new room %v, want reused %q", card2["id"], id1)
		}
		if got := env.tokenCount.Load(); got != 0 {
			t.Fatalf("inline lobby creation generated %d bearer tokens, want 0", got)
		}

		// Host can reclaim their seat cleanly via JoinTelegramSession / LookupTelegramSession.
		reclaimed, err := env.manager.JoinTelegramSession(501, roomCode, "Alice")
		must(t, err)
		if !reclaimed.Reclaimed || reclaimed.Session.Identity.RoomCode != roomCode {
			t.Fatalf("reclaim = %+v, want Reclaimed in %s", reclaimed, roomCode)
		}
		view, err := env.manager.ViewSession(reclaimed.Session.Token)
		must(t, err)
		if len(view.Members) != 1 || view.Members[0].DisplayName != "Alice" {
			t.Fatalf("members = %+v, want [Alice]", view.Members)
		}

		// Add second player and enable triplets, verify inline card reflects updated state.
		_, err = env.manager.JoinSession(roomCode, "Bob")
		must(t, err)
		must(t, env.manager.SetRules(roomCode, reclaimed.Session.Identity.PlayerID, combinations.Rules{AllowTriplets: true}))

		third := sendInline(t, "iq-open-3", 501, "Alice", "play")
		card3 := third.Payload["results"].([]any)[0].(map[string]any)
		if card3["description"] != "2/4 players · Standalone triplets: Allowed" {
			t.Fatalf("description = %v", card3["description"])
		}
		msg := card3["input_message_content"].(map[string]any)
		wantBody := fmt.Sprintf("Big 2 Online — Room %s\nPlayers: 2/4\nStandalone triplets: Allowed", roomCode)
		if msg["message_text"] != wantBody {
			t.Fatalf("message_text = %q, want %q", msg["message_text"], wantBody)
		}
		button := card3["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)[0].(map[string]any)
		wantLink := fmt.Sprintf("https://t.me/Big2TableBot/big2?startapp=room_%s", roomCode)
		if button["text"] != "Join Table" || button["url"] != wantLink {
			t.Fatalf("button = %#v, want Join Table -> %s", button, wantLink)
		}
	})

	t.Run("full lobby returns empty results with InlineQueryResultsButton", func(t *testing.T) {
		created, err := env.manager.CreateTelegramSession(601, "Host")
		must(t, err)
		code := created.Session.Identity.RoomCode
		for _, name := range []string{"P2", "P3", "P4"} {
			_, err = env.manager.JoinSession(code, name)
			must(t, err)
		}

		call := sendInline(t, "iq-full", 601, "Host", "")
		results := call.Payload["results"].([]any)
		if len(results) != 0 {
			t.Fatalf("full lobby results = %v, want []", results)
		}
		button := call.Payload["button"].(map[string]any)
		if button["text"] != fmt.Sprintf("Open your active table (%s)", code) || button["start_parameter"] != "room_"+code {
			t.Fatalf("full lobby button = %#v", button)
		}
	})

	t.Run("started game returns empty results with InlineQueryResultsButton", func(t *testing.T) {
		created, err := env.manager.CreateTelegramPracticeSession(602, "Solo", rooms.Easy)
		must(t, err)
		code := created.Session.Identity.RoomCode

		call := sendInline(t, "iq-started", 602, "Solo", "")
		results := call.Payload["results"].([]any)
		if len(results) != 0 {
			t.Fatalf("started game results = %v, want []", results)
		}
		button := call.Payload["button"].(map[string]any)
		if button["text"] != fmt.Sprintf("Open your active table (%s)", code) || button["start_parameter"] != "room_"+code {
			t.Fatalf("started game button = %#v", button)
		}
	})

	t.Run("finished room auto-leaves and creates a fresh lobby", func(t *testing.T) {
		finishedCode := createCompletedTelegramRoom(t, env.manager, 603, "Winner")

		call := sendInline(t, "iq-finished", 603, "Winner", "")
		results := call.Payload["results"].([]any)
		if len(results) != 1 {
			t.Fatalf("finished room inline results = %v, want 1 new lobby card", results)
		}
		newCode := strings.Split(results[0].(map[string]any)["id"].(string), "_")[1]
		if newCode == finishedCode {
			t.Fatalf("expected a new room code after auto-leaving finished room %s", finishedCode)
		}
		if _, err := env.manager.Lookup(finishedCode); err == nil {
			t.Fatalf("expected bots-only finished room %s to be cleaned up on auto-leave", finishedCode)
		}
	})

	t.Run("creation rate limit caps 5 creations per 60s and resets after window", func(t *testing.T) {
		const userID int64 = 701
		for i := 1; i <= 5; i++ {
			call := sendInline(t, fmt.Sprintf("iq-rl-%d", i), userID, "RateUser", "")
			results := call.Payload["results"].([]any)
			if len(results) != 1 {
				t.Fatalf("creation %d len(results) = %d, want 1", i, len(results))
			}
			code := strings.Split(results[0].(map[string]any)["id"].(string), "_")[1]
			_, err := env.manager.LeaveTelegramSession(userID, code)
			must(t, err)
		}

		// 6th creation within 60s returns empty results and creates no room.
		limited := sendInline(t, "iq-rl-6", userID, "RateUser", "")
		if len(limited.Payload["results"].([]any)) != 0 {
			t.Fatalf("6th creation should be rate-limited, got %v", limited.Payload["results"])
		}
		if _, found, err := env.manager.LookupTelegramRoom(userID); err != nil || found {
			t.Fatalf("rate-limited user should not hold a room (found=%v err=%v)", found, err)
		}

		// After 61s, creation is allowed again.
		env.advance(61 * time.Second)
		afterWindow := sendInline(t, "iq-rl-7", userID, "RateUser", "")
		if len(afterWindow.Payload["results"].([]any)) != 1 {
			t.Fatalf("post-window creation len(results) = %d, want 1", len(afterWindow.Payload["results"].([]any)))
		}
	})
}

func TestTelegramWebhookUpstreamFailureStillReturns200AndRedactsSecrets(t *testing.T) {
	env := newWebhookTestEnv(t, tgWebhookSecret, nil)
	env.botMu.Lock()
	env.botStatus = http.StatusInternalServerError
	env.botBody = `{"ok":false,"error_code":500,"description":"upstream error"}`
	env.botMu.Unlock()

	headers := map[string]string{
		"Content-Type":                    "application/json",
		"X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret,
	}

	resp, body := env.postWebhook(t, `{"update_id":200,"message":{"message_id":1,"chat":{"id":888,"type":"private"},"text":"/start"}}`, headers)
	if resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
		t.Fatalf("upstream 500 on /start -> %d %q, want 200 {\"ok\":true}", resp.StatusCode, body)
	}

	env.botMu.Lock()
	env.botDelay = 400 * time.Millisecond // exceeds 150ms client timeout
	env.botMu.Unlock()

	resp, body = env.postWebhook(t, `{"update_id":201,"inline_query":{"id":"iq-timeout","from":{"id":889,"first_name":"Slow"},"query":""}}`, headers)
	if resp.StatusCode != http.StatusOK || body != `{"ok":true}` {
		t.Fatalf("upstream timeout on inline_query -> %d %q, want 200 {\"ok\":true}", resp.StatusCode, body)
	}

	logged := env.logs.String()
	if strings.Contains(logged, tgBotToken) || strings.Contains(logged, tgWebhookSecret) {
		t.Fatalf("logs leaked secret: %s", logged)
	}
	if !strings.Contains(logged, "telegram webhook sendMessage failed") || !strings.Contains(logged, "telegram webhook answerInlineQuery failed") {
		t.Fatalf("expected sanitized warning logs, got: %s", logged)
	}
}

func createCompletedTelegramRoom(t *testing.T, manager *rooms.Manager, userID int64, name string) string {
	t.Helper()
	created, err := manager.CreateTelegramPracticeSession(userID, name, rooms.Easy)
	must(t, err)
	code := created.Session.Identity.RoomCode
	claim, _, err := manager.ConnectSession(created.Session.Token)
	must(t, err)
	finishTable(t, manager, code, claim)
	return code
}

func finishTable(t *testing.T, manager *rooms.Manager, code string, claim rooms.Connection) {
	t.Helper()
	handChunks := [][]cards.Rank{
		{cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven},
		{cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen},
		{cards.King},
		{cards.Ace},
		{cards.Two},
	}
	suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
	for seat, suit := range suits {
		for ci, chunk := range handChunks {
			snap, err := manager.Lookup(code)
			must(t, err)
			playCards := make([]cards.Card, len(chunk))
			for i, r := range chunk {
				playCards[i] = cards.Card{Rank: r, Suit: suit}
			}
			cmd := rooms.Command{
				Kind:                 rooms.Play,
				GameID:               snap.GameID,
				ExpectedGameRevision: snap.GameRevision,
				Cards:                playCards,
			}
			if seat == 0 {
				_, err = manager.Execute(claim, cmd)
			} else {
				_, err = manager.ExecuteBot(code, snap.Members[seat].ID, cmd)
			}
			must(t, err)
			if seat == 2 && ci == len(handChunks)-1 {
				break
			}
			for other := seat + 1; other < 4; other++ {
				snap, err := manager.Lookup(code)
				must(t, err)
				pass := rooms.Command{
					Kind:                 rooms.Pass,
					GameID:               snap.GameID,
					ExpectedGameRevision: snap.GameRevision,
				}
				_, err = manager.ExecuteBot(code, snap.Members[other].ID, pass)
				must(t, err)
			}
		}
	}
	snap, err := manager.Lookup(code)
	must(t, err)
	if snap.Game == nil || !snap.Game.Complete {
		t.Fatalf("expected completed game in %s, got %+v", code, snap.Game)
	}
}

func TestPostedInviteLifecycle(t *testing.T) {
	env := newWebhookTestEnv(t, tgWebhookSecret, nil)
	post := func(body string) {
		t.Helper()
		response, _ := env.postWebhook(t, body, map[string]string{"Content-Type": "application/json", "X-Telegram-Bot-Api-Secret-Token": tgWebhookSecret})
		if response.StatusCode != 200 {
			t.Fatalf("webhook status %d", response.StatusCode)
		}
	}
	post(`{"inline_query":{"id":"invite","from":{"id":17,"first_name":"Ada"}}}`)
	result := env.calls()[0].Payload["results"].([]any)[0].(map[string]any)["id"].(string)
	status, found, err := env.manager.LookupTelegramRoom(17)
	must(t, err)
	code := status.RoomCode
	if !found || result != "invite_"+code+"_"+status.Instance || len(result) > 64 {
		t.Fatalf("inline result %q for %+v", result, status)
	}
	bind := func(result, id string) {
		post(fmt.Sprintf(`{"chosen_inline_result":{"result_id":%q,"inline_message_id":%q,"from":{"id":17}}}`, result, id))
	}
	bind("invite_"+code, "legacy")
	bind(result, "")
	bind(result+"!", "invalid")
	bind(result, "posted")
	bind(result, "posted")
	next := 1
	expect := func(id, text, button string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(env.calls()) <= next {
			if time.Now().After(deadline) {
				t.Fatalf("missing %q for %s, got %v", text, id, env.calls())
			}
			time.Sleep(time.Millisecond)
		}
		call := env.calls()[next]
		next++
		p := call.Payload
		if call.Method != "editMessageText" || p["inline_message_id"] != id || p["text"] != "Big 2 Online — Room "+code+"\n"+text || p["parse_mode"] != nil || p["link_preview_options"].(map[string]any)["is_disabled"] != true {
			t.Fatalf("unexpected edit: %+v", call)
		}
		keyboard := p["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
		if button == "" {
			if len(keyboard) != 0 {
				t.Fatalf("ended keyboard %v", keyboard)
			}
			return
		}
		if len(keyboard) != 1 || len(keyboard[0].([]any)) != 1 {
			t.Fatalf("keyboard %v", keyboard)
		}
		b := keyboard[0].([]any)[0].(map[string]any)
		if b["text"] != button || b["url"] != "https://t.me/Big2TableBot/big2?startapp=room_"+code {
			t.Fatalf("button %v", b)
		}
	}
	expect("posted", "1/4 players\nAda\nStandalone triplets: Not allowed", "Join Table")
	m := env.manager
	host, err := m.JoinTelegramSession(17, code, "Ada")
	must(t, err)
	claim, _, err := m.ConnectSession(host.Session.Token)
	must(t, err)
	command := func(kind rooms.CommandKind) {
		t.Helper()
		snap, err := m.Lookup(code)
		must(t, err)
		_, err = m.Execute(claim, rooms.Command{Kind: kind, ExpectedRoomRevision: snap.RoomRevision, GameID: snap.GameID, Difficulty: rooms.Easy, Ready: true, Rules: combinations.Rules{AllowTriplets: true}})
		must(t, err)
	}
	command(rooms.SetRules)
	must(t, m.Join(code, "web", "Web"))
	_, err = m.JoinTelegramSession(18, code, "Bob")
	must(t, err)
	command(rooms.AddBot)
	snap, err := m.Lookup(code)
	must(t, err)
	bot := snap.Members[3].DisplayName + " (bot)"
	expect("posted", "4/4 players · Table full\nAda, Web, Bob, "+bot+"\nStandalone triplets: Allowed", "Rejoin Table")
	_, err = m.LeaveTelegramSession(18, code)
	must(t, err)
	expect("posted", "3/4 players\nAda, Web, "+bot+"\nStandalone triplets: Allowed", "Join Table")
	must(t, m.Leave(code, "web"))
	command(rooms.AddBot)
	command(rooms.AddBot)
	command(rooms.SetReady)
	command(rooms.StartGame)
	snap, err = m.Lookup(code)
	must(t, err)
	names := "Ada"
	for _, member := range snap.Members[1:] {
		names += ", " + member.DisplayName + " (bot)"
	}
	expect("posted", "Game in progress\n"+names, "Rejoin Table")
	finishTable(t, m, code, claim)
	expect("posted", "Game completed\nWinner: Ada", "Play Again / Rejoin")
	command(rooms.RequestRematch)
	expect("posted", "Game in progress\n"+names, "Rejoin Table")
	finishTable(t, m, code, claim)
	expect("posted", "Game completed\nWinner: Ada", "Play Again / Rejoin")
	command(rooms.ReturnToLobby)
	expect("posted", "4/4 players · Table full\n"+names+"\nStandalone triplets: Allowed", "Rejoin Table")
	_, err = m.LeaveTelegramSession(17, code)
	must(t, err)
	expect("posted", "This table has ended.", "")
	bind(result, "late")
	expect("late", "This table has ended.", "")
}
