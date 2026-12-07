package service_test

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

func TestRunClosesAllSocketsWhileHTTPDrains(t *testing.T) {
	for _, responsive := range []bool{true, false} {
		name := "responsive peers"
		if !responsive {
			name = "unresponsive peers"
		}
		t.Run(name, func(t *testing.T) {
			manager, sockets, session := newSockets(t)
			entered, released, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
			slow := heldHandler(entered, released, cancelled)
			routes := httpapi.Handler(sockets)
			listener := listen(t)
			run := startRunWithConnections(t, listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/slow" {
					slow.ServeHTTP(w, r)
					return
				}
				routes.ServeHTTP(w, r)
			}), sockets)
			member := dialSocket(t, listener.Addr().String())
			authenticateSocket(t, member, session.Token)
			anonymous := dialSocket(t, listener.Addr().String())
			response := request(t, run.client, "http://"+listener.Addr().String()+"/slow")
			await(t, entered, "HTTP request entering handler")
			closed := []<-chan socketClosure{
				watchSocketShutdown(t, member, responsive),
				watchSocketShutdown(t, anonymous, responsive),
			}
			started := time.Now()
			run.cancel()
			awaitWithin(t, listener.closed, "admission listener closing", time.Second)
			assertCannotConnect(t, listener.Addr().String())
			for index, result := range closed {
				got := awaitWithin(t, result, "WebSocket shutdown while HTTP is draining", 2*time.Second)
				if got.err != nil || got.code != websocket.CloseGoingAway {
					t.Fatalf("peer %d shutdown = close %d, %v; want close 1001 and closed TCP transport", index, got.code, got.err)
				}
			}
			select {
			case err := <-run.done:
				t.Fatalf("Run completed while HTTP request was still draining: %v", err)
			case <-cancelled:
				t.Fatal("WebSocket shutdown cancelled the draining HTTP request")
			default:
			}
			close(released)
			if got := await(t, response, "drained HTTP response"); got.err != nil || got.body != "finished" {
				t.Fatalf("HTTP response = %q, %v", got.body, got.err)
			}
			if err := await(t, run.done, "joined HTTP and socket shutdown"); err != nil {
				t.Fatalf("Run failed during expected socket cleanup: %v", err)
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("shutdown took %s with short socket grace and released HTTP request", elapsed)
			}
			assertMemberDisconnected(t, manager, session)
			for _, record := range readLogs(t, run.logs.String()) {
				if record["level"] == "ERROR" {
					t.Fatalf("normal socket shutdown logged an error: %#v", record)
				}
			}
		})
	}
}

func newSockets(t *testing.T) (*rooms.Manager, *live.Server, rooms.Session) {
	t.Helper()
	manager := rooms.New(rooms.Options{})
	session, err := manager.CreateSession("Host")
	if err != nil {
		t.Fatal(err)
	}
	sockets, err := live.New(manager, live.Options{
		AuthenticationTimeout: 3 * time.Second,
		HeartbeatInterval:     10 * time.Second,
		CloseGrace:            200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sockets.Close() })
	return manager, sockets, session
}

func dialSocket(t *testing.T, address string) *websocket.Conn {
	t.Helper()
	return dialSocketWithHeaders(t, address, nil)
}

func dialSocketWithHeaders(t *testing.T, address string, headers http.Header) *websocket.Conn {
	t.Helper()
	conn, response, err := (&websocket.Dialer{HandshakeTimeout: time.Second}).Dial("ws://"+address+"/ws", headers)
	if response != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func authenticateSocket(t *testing.T, conn *websocket.Conn, token string) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{
		"version": 3, "type": "authenticate", "command_id": "a7b046be-0726-4c76-a4d1-6f8658901870", "session_token": token,
	}); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	if err := conn.ReadJSON(&result); err != nil {
		t.Fatal(err)
	}
	if result.Type != "command_result" || result.Status != "accepted" {
		t.Fatalf("authentication result = %#v", result)
	}
	var snapshot struct {
		Type string `json:"type"`
	}
	if err := conn.ReadJSON(&snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Type != "state_snapshot" {
		t.Fatalf("authentication recovery event = %#v", snapshot)
	}
}

type socketClosure struct {
	code int
	err  error
}

func watchSocketShutdown(t *testing.T, conn *websocket.Conn, responsive bool) <-chan socketClosure {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn.SetCloseHandler(func(code int, text string) error {
		if responsive {
			return conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
		}
		return nil
	})
	result := make(chan socketClosure, 1)
	go func() {
		_, _, err := conn.ReadMessage()
		var closeError *websocket.CloseError
		if !errors.As(err, &closeError) {
			result <- socketClosure{err: fmt.Errorf("expected close frame: %w", err)}
			return
		}
		// A close frame alone does not prove the hijacked TCP resource was released.
		_, err = io.ReadAll(conn.UnderlyingConn())
		result <- socketClosure{code: closeError.Code, err: err}
	}()
	return result
}

func assertSocketTransportClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		_, _, err := conn.ReadMessage()
		if err == nil {
			continue
		}
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			t.Fatal("upgraded socket survived service completion")
		}
		break
	}
	if _, err := io.ReadAll(conn.UnderlyingConn()); err != nil {
		t.Fatalf("socket TCP transport remains open after service completion: %v", err)
	}
}

func assertMemberDisconnected(t *testing.T, manager *rooms.Manager, session rooms.Session) {
	t.Helper()
	view, err := manager.Lookup(session.Identity.RoomCode)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Members) != 1 || view.Members[0].Connected {
		t.Fatalf("Run completed before active member cleanup: %#v", view.Members)
	}
}
