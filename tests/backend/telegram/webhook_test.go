package telegram_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"big2online/backend/internal/telegram"
)

func TestSendMessageRequestValidationAndErrors(t *testing.T) {
	t.Run("valid sendMessage payload", func(t *testing.T) {
		var gotPath string
		var gotPayload map[string]any

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
				t.Errorf("decode body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
		}))
		t.Cleanup(srv.Close)

		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			HTTPClient: srv.Client(),
			BaseURL:    srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}

		err = client.SendMessage(context.Background(), telegram.SendMessageRequest{
			ChatID:             12345,
			Text:               "Play Big 2 Online with friends or bots right inside Telegram.",
			DisableLinkPreview: true,
			InlineKeyboard: [][]telegram.InlineButton{{
				{Text: "Play Big 2", URL: telegram.AppDirectLink("Big2TableBot", "big2")},
			}},
		})
		if err != nil {
			t.Fatalf("SendMessage() error = %v", err)
		}
		if gotPath != "/bot"+testClientBotToken+"/sendMessage" {
			t.Fatalf("path = %q, want sendMessage endpoint", gotPath)
		}
		if gotPayload["chat_id"] != float64(12345) {
			t.Fatalf("chat_id = %v, want 12345", gotPayload["chat_id"])
		}
		if gotPayload["parse_mode"] != nil {
			t.Fatalf("parse_mode = %v, want omitted", gotPayload["parse_mode"])
		}
		preview := gotPayload["link_preview_options"].(map[string]any)
		if preview["is_disabled"] != true {
			t.Fatalf("link_preview_options.is_disabled = %v, want true", preview["is_disabled"])
		}
		markup := gotPayload["reply_markup"].(map[string]any)
		rows := markup["inline_keyboard"].([]any)
		button := rows[0].([]any)[0].(map[string]any)
		if button["text"] != "Play Big 2" || button["url"] != "https://t.me/Big2TableBot/big2" {
			t.Fatalf("button = %#v, want Play Big 2 -> AppDirectLink", button)
		}
	})

	t.Run("invalid arguments and upstream error redaction", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"bot was blocked"}`))
		}))
		t.Cleanup(srv.Close)

		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			HTTPClient: srv.Client(),
			BaseURL:    srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, req := range []telegram.SendMessageRequest{
			{ChatID: 0, Text: "hi"},
			{ChatID: 1, Text: "   "},
			{ChatID: 1, Text: "hi", InlineKeyboard: [][]telegram.InlineButton{{}}},
			{ChatID: 1, Text: "hi", InlineKeyboard: [][]telegram.InlineButton{{{Text: "Go", URL: ""}}}},
		} {
			if err := client.SendMessage(context.Background(), req); !errors.Is(err, telegram.ErrInvalidConfig) {
				t.Fatalf("SendMessage(%+v) error = %v, want ErrInvalidConfig", req, err)
			}
		}
		err = client.SendMessage(context.Background(), telegram.SendMessageRequest{ChatID: 1, Text: "hi"})
		if !errors.Is(err, telegram.ErrBotAPI) {
			t.Fatalf("upstream SendMessage error = %v, want ErrBotAPI", err)
		}
		if strings.Contains(err.Error(), testClientBotToken) {
			t.Fatalf("SendMessage error leaked bot token: %v", err)
		}
	})
}

func TestAnswerInlineQueryRequestValidationAndErrors(t *testing.T) {
	t.Run("open lobby card and explicit zero cache_time", func(t *testing.T) {
		var gotPath string
		var gotRaw []byte

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			var raw json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&raw)
			gotRaw = raw
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}))
		t.Cleanup(srv.Close)

		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			HTTPClient: srv.Client(),
			BaseURL:    srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}

		err = client.AnswerInlineQuery(context.Background(), telegram.AnswerInlineQueryRequest{
			InlineQueryID: "iq-1",
			Results: []telegram.InviteCard{{
				Instance:      "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
				RoomCode:      "ab12cd",
				PlayerCount:   3,
				AllowTriplets: true,
				BotUsername:   "Big2TableBot",
				AppShortName:  "big2",
			}},
			CacheTime:  0,
			IsPersonal: true,
		})
		if err != nil {
			t.Fatalf("AnswerInlineQuery() error = %v", err)
		}
		if gotPath != "/bot"+testClientBotToken+"/answerInlineQuery" {
			t.Fatalf("path = %q, want answerInlineQuery endpoint", gotPath)
		}
		var payload map[string]any
		if err := json.Unmarshal(gotRaw, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload["inline_query_id"] != "iq-1" {
			t.Fatalf("inline_query_id = %v, want iq-1", payload["inline_query_id"])
		}
		if v, exists := payload["cache_time"]; !exists || v != float64(0) {
			t.Fatalf("cache_time = %v (exists=%v), want explicit 0", v, exists)
		}
		if payload["is_personal"] != true {
			t.Fatalf("is_personal = %v, want true", payload["is_personal"])
		}
		if _, hasButton := payload["button"]; hasButton {
			t.Fatalf("unexpected button field: %v", payload["button"])
		}
		results := payload["results"].([]any)
		if len(results) != 1 {
			t.Fatalf("len(results) = %d, want 1", len(results))
		}
		card := results[0].(map[string]any)
		if card["id"] != "invite_AB12CD_ABCDEFGHIJKLMNOPQRSTUVWXYZ" || card["title"] != "Big 2 · Room AB12CD" {
			t.Fatalf("card header = %#v", card)
		}
		if card["description"] != "3/4 players · Standalone triplets: Allowed" {
			t.Fatalf("card description = %v", card["description"])
		}
	})

	t.Run("empty results serialize as JSON array with button", func(t *testing.T) {
		var gotPayload map[string]any

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotPayload)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}))
		t.Cleanup(srv.Close)

		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			HTTPClient: srv.Client(),
			BaseURL:    srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}

		err = client.AnswerInlineQuery(context.Background(), telegram.AnswerInlineQueryRequest{
			InlineQueryID: "iq-2",
			Results:       nil,
			CacheTime:     0,
			IsPersonal:    true,
			Button: &telegram.InlineQueryResultsButton{
				Text:           "Open your active table (ROOM99)",
				StartParameter: "room_ROOM99",
			},
		})
		if err != nil {
			t.Fatalf("AnswerInlineQuery() error = %v", err)
		}
		results, ok := gotPayload["results"].([]any)
		if !ok || len(results) != 0 {
			t.Fatalf("results = %#v, want empty JSON array []", gotPayload["results"])
		}
		button := gotPayload["button"].(map[string]any)
		if button["text"] != "Open your active table (ROOM99)" || button["start_parameter"] != "room_ROOM99" {
			t.Fatalf("button = %#v", button)
		}
	})

	t.Run("invalid arguments rejected", func(t *testing.T) {
		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			BaseURL: "https://api.telegram.example",
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, req := range []telegram.AnswerInlineQueryRequest{
			{InlineQueryID: ""},
			{InlineQueryID: "iq-1", CacheTime: -1},
			{InlineQueryID: "iq-1", Button: &telegram.InlineQueryResultsButton{Text: "", StartParameter: "room_ABC"}},
			{InlineQueryID: "iq-1", Button: &telegram.InlineQueryResultsButton{Text: "Open", StartParameter: "bad param!"}},
		} {
			if err := client.AnswerInlineQuery(context.Background(), req); !errors.Is(err, telegram.ErrInvalidConfig) {
				t.Fatalf("AnswerInlineQuery(%+v) error = %v, want ErrInvalidConfig", req, err)
			}
		}
	})
}

func TestDecodeWebhookUpdateAndParseStartCommand(t *testing.T) {
	t.Run("unknown fields tolerated", func(t *testing.T) {
		raw := []byte(`{"update_id":99,"future_field":{"nested":true},"message":{"message_id":1,"chat":{"id":42,"type":"private","extra":"ok"},"text":"/start room_ab12cd","entities":[{"type":"bot_command"}]}}`)
		update, err := telegram.DecodeWebhookUpdate(raw)
		if err != nil {
			t.Fatalf("DecodeWebhookUpdate() error = %v", err)
		}
		if update.UpdateID != 99 || update.Message == nil || update.Message.Chat.ID != 42 {
			t.Fatalf("update = %+v", update)
		}
	})

	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"array", []byte(`[]`)},
		{"null", []byte(`null`)},
		{"string", []byte(`"hello"`)},
		{"malformed json", []byte(`{"update_id":`)},
		{"trailing token", []byte(`{"update_id":1}{"update_id":2}`)},
		{"invalid utf8", []byte{0x7b, 0xff, 0x7d}},
	} {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if _, err := telegram.DecodeWebhookUpdate(tc.raw); !errors.Is(err, telegram.ErrMalformedWebhookUpdate) {
				t.Fatalf("DecodeWebhookUpdate(%q) error = %v, want ErrMalformedWebhookUpdate", tc.raw, err)
			}
		})
	}

	for _, tc := range []struct {
		text        string
		bot         string
		wantMatched bool
		wantCode    string
	}{
		{"/start", "Big2TableBot", true, ""},
		{"/START", "Big2TableBot", true, ""},
		{"/start@Big2TableBot", "Big2TableBot", true, ""},
		{"/start@big2tablebot room_ab12cd", "Big2TableBot", true, "AB12CD"},
		{"  /start   ROOM_9z8y  extra  ", "Big2TableBot", true, "9Z8Y"},
		{"/start room_" + strings.Repeat("a", 16), "Big2TableBot", true, strings.Repeat("A", 16)},
		{"/start room_" + strings.Repeat("a", 17), "Big2TableBot", true, ""},
		{"/start room_", "Big2TableBot", true, ""},
		{"/start room_bad-code", "Big2TableBot", true, ""},
		{"/start something_else", "Big2TableBot", true, ""},
		{"/start@OtherBot", "Big2TableBot", false, ""},
		{"/play", "Big2TableBot", false, ""},
		{"hello /start", "Big2TableBot", false, ""},
		{"", "Big2TableBot", false, ""},
	} {
		matched, code := telegram.ParseStartCommand(tc.text, tc.bot)
		if matched != tc.wantMatched || code != tc.wantCode {
			t.Errorf("ParseStartCommand(%q, %q) = (%v, %q), want (%v, %q)", tc.text, tc.bot, matched, code, tc.wantMatched, tc.wantCode)
		}
	}
}
