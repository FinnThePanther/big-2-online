package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/telegram"
)

const testClientBotToken = "987654321:SUPER_SECRET_CLIENT_TOKEN_XYZ_99"

func TestNewClientValidationAndRedaction(t *testing.T) {
	cases := []struct {
		name  string
		token string
		opts  telegram.ClientOptions
	}{
		{"empty token", "", telegram.ClientOptions{}},
		{"whitespace token", "123:abc def", telegram.ClientOptions{}},
		{"negative timeout", testClientBotToken, telegram.ClientOptions{Timeout: -time.Second}},
		{"invalid base url scheme", testClientBotToken, telegram.ClientOptions{BaseURL: "ftp://api.telegram.org"}},
		{"base url with query", testClientBotToken, telegram.ClientOptions{BaseURL: "https://api.telegram.org?x=1"}},
		{"base url with userinfo", testClientBotToken, telegram.ClientOptions{BaseURL: "https://user:pass@api.telegram.org"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := telegram.NewClient(tc.token, tc.opts); !errors.Is(err, telegram.ErrInvalidConfig) {
				t.Fatalf("NewClient() error = %v, want ErrInvalidConfig", err)
			}
		})
	}

	client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
		BaseURL: "https://api.telegram.example/",
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient() unexpected error: %v", err)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("client configured", "client", *client)

	for _, output := range []string{
		fmt.Sprint(*client),
		fmt.Sprintf("%#v", *client),
		logBuf.String(),
	} {
		if strings.Contains(output, testClientBotToken) {
			t.Fatalf("formatted/logged client leaked bot token: %s", output)
		}
		if !strings.Contains(output, "[REDACTED]") {
			t.Fatalf("formatted/logged client missing [REDACTED]: %s", output)
		}
	}
}

func TestSavePreparedInlineMessageRequestAndResponse(t *testing.T) {
	for _, allowTriplets := range []bool{false, true} {
		name := "triplets_disabled"
		wantTriplets := "Not allowed"
		if allowTriplets {
			name = "triplets_enabled"
			wantTriplets = "Allowed"
		}
		t.Run(name, func(t *testing.T) {
			var gotMethod, gotPath, gotContentType string
			var gotPayload map[string]any

			apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				gotContentType = r.Header.Get("Content-Type")
				if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
					t.Errorf("decode request body: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true,"result":{"id":"prep-msg-123","expiration_date":1735690200}}`))
			}))
			t.Cleanup(apiServer.Close)

			client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
				HTTPClient: apiServer.Client(),
				BaseURL:    apiServer.URL,
				Timeout:    2 * time.Second,
			})
			if err != nil {
				t.Fatalf("NewClient() error: %v", err)
			}

			prepared, err := client.SavePreparedInlineMessage(context.Background(), 42, telegram.InviteCard{
				Instance:      "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
				RoomCode:      "abcdef",
				PlayerCount:   2,
				AllowTriplets: allowTriplets,
				BotUsername:   "Big2TableBot",
				AppShortName:  "big2",
			})
			if err != nil {
				t.Fatalf("SavePreparedInlineMessage() error: %v", err)
			}
			if prepared.ID != "prep-msg-123" || prepared.ExpirationDate != 1735690200 {
				t.Fatalf("prepared = %+v, want {ID:prep-msg-123 ExpirationDate:1735690200}", prepared)
			}
			if gotMethod != http.MethodPost {
				t.Fatalf("method = %q, want POST", gotMethod)
			}
			wantPath := "/bot" + testClientBotToken + "/savePreparedInlineMessage"
			if gotPath != wantPath {
				t.Fatalf("path = %q, want %q", gotPath, wantPath)
			}
			if gotContentType != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", gotContentType)
			}
			if gotPayload["user_id"] != float64(42) {
				t.Fatalf("user_id = %v, want 42", gotPayload["user_id"])
			}
			if gotPayload["allow_user_chats"] != true ||
				gotPayload["allow_group_chats"] != true ||
				gotPayload["allow_bot_chats"] != false ||
				gotPayload["allow_channel_chats"] != false {
				t.Fatalf("chat flags = user:%v group:%v bot:%v channel:%v",
					gotPayload["allow_user_chats"], gotPayload["allow_group_chats"],
					gotPayload["allow_bot_chats"], gotPayload["allow_channel_chats"])
			}

			result := gotPayload["result"].(map[string]any)
			if result["type"] != "article" || result["id"] != "invite_ABCDEF_ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
				t.Fatalf("result type/id = %v/%v, want article/invite_ABCDEF_ABCDEFGHIJKLMNOPQRSTUVWXYZ", result["type"], result["id"])
			}
			if result["title"] != "Big 2 · Room ABCDEF" {
				t.Fatalf("title = %q", result["title"])
			}
			wantDesc := "2/4 players · Standalone triplets: " + wantTriplets
			if result["description"] != wantDesc {
				t.Fatalf("description = %q, want %q", result["description"], wantDesc)
			}

			content := result["input_message_content"].(map[string]any)
			wantText := "Big 2 Online — Room ABCDEF\nPlayers: 2/4\nStandalone triplets: " + wantTriplets
			if content["message_text"] != wantText {
				t.Fatalf("message_text = %q, want %q", content["message_text"], wantText)
			}
			if _, hasParseMode := content["parse_mode"]; hasParseMode {
				t.Fatalf("unexpected parse_mode in plain-text invite card: %v", content["parse_mode"])
			}
			preview := content["link_preview_options"].(map[string]any)
			if preview["is_disabled"] != true {
				t.Fatalf("link_preview_options.is_disabled = %v, want true", preview["is_disabled"])
			}

			markup := result["reply_markup"].(map[string]any)
			rows := markup["inline_keyboard"].([]any)
			button := rows[0].([]any)[0].(map[string]any)
			if button["text"] != "Join Table" {
				t.Fatalf("button text = %q, want Join Table", button["text"])
			}
			wantURL := "https://t.me/Big2TableBot/big2?startapp=room_ABCDEF"
			if button["url"] != wantURL {
				t.Fatalf("button url = %q, want %q", button["url"], wantURL)
			}
		})
	}
}

func TestSavePreparedInlineMessageErrorsAndTokenRedaction(t *testing.T) {
	validCard := telegram.InviteCard{
		Instance:     "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
		RoomCode:     "ABCDEF",
		PlayerCount:  1,
		BotUsername:  "Big2TableBot",
		AppShortName: "big2",
	}

	t.Run("invalid arguments", func(t *testing.T) {
		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.SavePreparedInlineMessage(context.Background(), 0, validCard); !errors.Is(err, telegram.ErrInvalidConfig) {
			t.Fatalf("userID=0 error = %v, want ErrInvalidConfig", err)
		}
		badCount := validCard
		badCount.PlayerCount = 5
		if _, err := client.SavePreparedInlineMessage(context.Background(), 42, badCount); !errors.Is(err, telegram.ErrInvalidConfig) {
			t.Fatalf("playerCount=5 error = %v, want ErrInvalidConfig", err)
		}
	})

	httpCases := []struct {
		name   string
		status int
		body   string
	}{
		{"http 500", http.StatusInternalServerError, `{"ok":false,"error_code":500,"description":"internal"}`},
		{"http 429", http.StatusTooManyRequests, `{"ok":false,"error_code":429,"description":"Too Many Requests"}`},
		{"ok false on 200", http.StatusOK, `{"ok":false,"error_code":400,"description":"Bad Request"}`},
		{"invalid json", http.StatusOK, `not-json`},
		{"missing id", http.StatusOK, `{"ok":true,"result":{"id":"","expiration_date":1735690200}}`},
		{"missing expiration", http.StatusOK, `{"ok":true,"result":{"id":"prep-1","expiration_date":0}}`},
		{"oversized body", http.StatusOK, `{"ok":true,"padding":"` + strings.Repeat("a", telegram.MaxBotAPIResponseBytes+64) + `"}`},
	}
	for _, tc := range httpCases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
				HTTPClient: srv.Client(),
				BaseURL:    srv.URL,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.SavePreparedInlineMessage(context.Background(), 42, validCard)
			if !errors.Is(err, telegram.ErrBotAPI) {
				t.Fatalf("error = %v, want ErrBotAPI", err)
			}
			if strings.Contains(err.Error(), testClientBotToken) {
				t.Fatalf("error leaked bot token: %v", err)
			}
		})
	}

	t.Run("timeout redacts url and token", func(t *testing.T) {
		block := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-block:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() { close(block); srv.Close() })

		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			HTTPClient: srv.Client(),
			BaseURL:    srv.URL,
			Timeout:    30 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.SavePreparedInlineMessage(context.Background(), 42, validCard)
		if !errors.Is(err, telegram.ErrBotAPI) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want ErrBotAPI wrapping DeadlineExceeded", err)
		}
		if strings.Contains(err.Error(), testClientBotToken) || strings.Contains(err.Error(), "/bot") {
			t.Fatalf("timeout error leaked URL/token: %v", err)
		}
	})

	t.Run("connection error strips url.Error and token", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		closedURL := srv.URL
		httpClient := srv.Client()
		srv.Close()

		client, err := telegram.NewClient(testClientBotToken, telegram.ClientOptions{
			HTTPClient: httpClient,
			BaseURL:    closedURL,
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.SavePreparedInlineMessage(context.Background(), 42, validCard)
		if !errors.Is(err, telegram.ErrBotAPI) {
			t.Fatalf("error = %v, want ErrBotAPI", err)
		}
		if strings.Contains(err.Error(), testClientBotToken) || strings.Contains(err.Error(), "savePreparedInlineMessage") {
			t.Fatalf("connection error leaked URL/token: %v", err)
		}
	})
}
