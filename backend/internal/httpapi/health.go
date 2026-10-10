package httpapi

import (
	"encoding/json"
	"net/http"

	"big2online/backend/internal/live"
)

// Handler returns the HTTP routes served by the backend. A nil sockets server
// serves only the health check.
func Handler(sockets *live.Server) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Status string `json:"status"`
		}{Status: "ok"})
	})
	if sockets != nil {
		mux.Handle("GET /ws", sockets)
		mux.HandleFunc("POST /rooms", sockets.CreateRoom)
		mux.HandleFunc("POST /rooms/join", sockets.JoinRoom)
		mux.HandleFunc("POST /rooms/practice", sockets.CreatePracticeRoom)
	}
	return mux
}
