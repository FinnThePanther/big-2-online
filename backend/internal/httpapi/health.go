package httpapi

import (
	"encoding/json"
	"net/http"

	"big2online/backend/internal/live"
)

// TelegramPublicConfig holds the non-secret Telegram Mini App identifiers
// exposed by GET /config.
type TelegramPublicConfig struct {
	BotUsername  string `json:"bot_username"`
	AppShortName string `json:"app_short_name"`
}

// Options configures optional HTTP handler behavior.
type Options struct {
	Telegram *TelegramPublicConfig
}

// Handler returns the HTTP routes served by the backend. A nil sockets server
// serves only the health and public configuration endpoints.
func Handler(sockets *live.Server, opts ...Options) http.Handler {
	var options Options
	for _, opt := range opts {
		options = opt
	}
	var telegram *TelegramPublicConfig
	if options.Telegram != nil {
		copyValue := *options.Telegram
		telegram = &copyValue
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Status string `json:"status"`
		}{Status: "ok"})
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Telegram *TelegramPublicConfig `json:"telegram"`
		}{Telegram: telegram})
	})
	if sockets != nil {
		mux.Handle("GET /ws", sockets)
		mux.HandleFunc("POST /rooms", sockets.CreateRoom)
		mux.HandleFunc("POST /rooms/join", sockets.JoinRoom)
		mux.HandleFunc("POST /rooms/practice", sockets.CreatePracticeRoom)
		mux.HandleFunc("POST /telegram/session", sockets.TelegramSession)
		mux.HandleFunc("POST /telegram/rooms", sockets.TelegramCreateRoom)
		mux.HandleFunc("POST /telegram/rooms/join", sockets.TelegramJoinRoom)
		mux.HandleFunc("POST /telegram/rooms/practice", sockets.TelegramCreatePracticeRoom)
		mux.HandleFunc("POST /telegram/session/leave", sockets.TelegramLeaveRoom)
		mux.HandleFunc("POST /telegram/rooms/invite", sockets.TelegramPrepareInvite)
		mux.HandleFunc("POST /telegram/webhook", sockets.TelegramWebhook)
	}
	return mux
}
