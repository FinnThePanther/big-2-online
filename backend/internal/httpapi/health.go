package httpapi

import (
	"encoding/json"
	"net/http"
)

// Handler returns the HTTP routes served by the backend.
func Handler(sockets http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Status string `json:"status"`
		}{Status: "ok"})
	})
	if sockets != nil {
		mux.Handle("GET /ws", sockets)
	}
	return mux
}
