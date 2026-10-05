package httpapi_test

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

func TestHealth(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	response := httptest.NewRecorder()

	httpapi.Handler(nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("GET /health status = %d, want %d", response.Code, http.StatusOK)
	}

	mediaType, _, err := mime.ParseMediaType(response.Header().Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		t.Fatalf("GET /health Content-Type = %q, want application/json", response.Header().Get("Content-Type"))
	}

	var body struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET /health body is not valid JSON: %v", err)
	}
	if body.Status != "ok" {
		t.Errorf("GET /health status field = %q, want ok", body.Status)
	}
}

func TestHandlerRoutesLiveSockets(t *testing.T) {
	sockets, err := live.New(rooms.New(rooms.Options{}), live.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sockets.Close() })
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(server.Close)
	conn, response, err := (&websocket.Dialer{HandshakeTimeout: time.Second}).Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if response != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatalf("GET /ws upgrade: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0}); err != nil {
		t.Fatal(err)
	}
	kind, payload, err := conn.ReadMessage()
	if err == nil {
		// Transport errors may send a private rejected result before closing.
		var result struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Error  struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if kind != websocket.TextMessage || json.Unmarshal(payload, &result) != nil || result.Type != "command_result" || result.Status != "rejected" || result.Error.Code != "invalid_message" {
			t.Fatalf("/ws binary rejection = %q; want optional rejected invalid_message result", payload)
		}
		_, _, err = conn.ReadMessage()
	}
	var closeError *websocket.CloseError
	if !errors.As(err, &closeError) || closeError.Code != websocket.CloseUnsupportedData {
		t.Fatalf("/ws binary frame close = %v; want live handler close 1003", err)
	}
}

func TestHandlerWithoutSocketsServesOnlyHealth(t *testing.T) {
	server := httptest.NewServer(httpapi.Handler(nil))
	t.Cleanup(server.Close)
	for _, route := range []struct{ method, path string }{{http.MethodGet, "/ws"}, {http.MethodPost, "/rooms"}, {http.MethodPost, "/rooms/join"}} {
		request, err := http.NewRequest(route.method, server.URL+route.path, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s without a live server = %d; want 404", route.method, route.path, response.StatusCode)
		}
	}
}
