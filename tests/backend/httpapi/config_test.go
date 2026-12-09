package httpapi_test

import (
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"big2online/backend/internal/httpapi"
)

func TestPublicConfigEndpoint(t *testing.T) {
	t.Run("disabled returns null telegram", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/config", nil)
		request.Header.Set("Origin", "https://unlisted.example")
		response := httptest.NewRecorder()

		httpapi.Handler(nil).ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("GET /config status = %d; want %d", response.Code, http.StatusOK)
		}
		mediaType, _, err := mime.ParseMediaType(response.Header().Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			t.Fatalf("GET /config Content-Type = %q; want application/json", response.Header().Get("Content-Type"))
		}
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET /config Cache-Control = %q; want no-store", got)
		}
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET /config body is not valid JSON: %v", err)
		}
		if len(body) != 1 {
			t.Fatalf("GET /config keys = %#v; want only telegram", body)
		}
		value, ok := body["telegram"]
		if !ok || value != nil {
			t.Fatalf("GET /config telegram = %#v (present=%v); want null", value, ok)
		}
	})

	t.Run("enabled returns only public bot identifiers", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/config", nil)
		request.Header.Set("Origin", "https://unlisted.example")
		response := httptest.NewRecorder()

		httpapi.Handler(nil, httpapi.Options{
			Telegram: &httpapi.TelegramPublicConfig{
				BotUsername:  "Big2_Table_Bot",
				AppShortName: "Big2_Play",
			},
		}).ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("GET /config status = %d; want %d", response.Code, http.StatusOK)
		}
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET /config Cache-Control = %q; want no-store", got)
		}
		raw := response.Body.String()
		if strings.Contains(strings.ToLower(raw), "token") {
			t.Fatalf("GET /config body unexpectedly mentioned token: %s", raw)
		}
		var body struct {
			Telegram map[string]string `json:"telegram"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET /config body is not valid JSON: %v", err)
		}
		if len(body.Telegram) != 2 ||
			body.Telegram["bot_username"] != "Big2_Table_Bot" ||
			body.Telegram["app_short_name"] != "Big2_Play" {
			t.Fatalf("GET /config telegram = %#v; want bot_username and app_short_name only", body.Telegram)
		}
	})
}
