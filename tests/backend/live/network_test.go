package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"github.com/gorilla/websocket"
)

// heartbeatClient stands in for a browser behind a proxy. Like Cloudflare's
// edge, the gorilla default Ping handler answers protocol Pings on its behalf;
// only the JSON heartbeat is answered (or not) by the injected echo function.
type heartbeatClient struct {
	conn       *websocket.Conn
	writeMu    sync.Mutex // gorilla allows one concurrent writer
	heartbeats chan []byte
	frames     chan []byte // every non-heartbeat frame, in arrival order
	done       chan error
}

func startHeartbeatClient(conn *websocket.Conn, echo func(payload string) []string) *heartbeatClient {
	h := &heartbeatClient{conn: conn, heartbeats: make(chan []byte, 256), frames: make(chan []byte, 256), done: make(chan error, 1)}
	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				h.done <- err
				return
			}
			var frame struct {
				Type    string `json:"type"`
				Payload string `json:"payload"`
			}
			if json.Unmarshal(raw, &frame) != nil || frame.Type != protocol.TypeHeartbeat {
				h.frames <- raw
				continue
			}
			h.heartbeats <- raw
			for _, payload := range echo(frame.Payload) {
				quoted, _ := json.Marshal(payload)
				h.write(`{"version":2,"type":"heartbeat","payload":` + string(quoted) + `}`)
			}
		}
	}()
	return h
}

func (h *heartbeatClient) write(raw string) error {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.conn.SetWriteDeadline(time.Now().Add(readBudget))
	return h.conn.WriteMessage(websocket.TextMessage, []byte(raw))
}

func (h *heartbeatClient) next(t *testing.T, from chan []byte) []byte {
	t.Helper()
	select {
	case raw := <-from:
		return raw
	case err := <-h.done:
		t.Fatalf("connection ended while awaiting a frame: %v", err)
	case <-time.After(readBudget):
		t.Fatal("timed out awaiting a frame")
	}
	return nil
}

func echoExactly(payload string) []string { return []string{payload} }

func stateEvent(t *testing.T, raw []byte, kind string) protocol.RoomState {
	t.Helper()
	var e protocol.StateEvent
	must(t, json.Unmarshal(raw, &e))
	if e.Type != kind {
		t.Fatalf("want %s, got %s", kind, raw)
	}
	return e.State
}

func TestMissedHeartbeatCutsOnlyTheDeadClient(t *testing.T) {
	modes := map[string]func(string) []string{
		"silent":                   func(string) []string { return nil },
		"wrong payload":            func(payload string) []string { return []string{payload + "-stale"} },
		"application traffic only": func(string) []string { return nil },
	}
	for mode, echo := range modes {
		t.Run(mode, func(t *testing.T) {
			m, sessions := room(t, 2)
			sink := &logSink{}
			url := serve(t, m, live.Options{Logger: sink.logger(), HeartbeatInterval: 40 * time.Millisecond, HeartbeatTimeout: 100 * time.Millisecond})
			peerConn := dial(t, url, nil)
			authenticate(t, peerConn, sessions[1].Token)
			peer := startHeartbeatClient(peerConn, echoExactly)
			deadConn := dial(t, url, nil)
			authenticate(t, deadConn, sessions[0].Token)
			dead := startHeartbeatClient(deadConn, echo)
			joined := stateEvent(t, peer.next(t, peer.frames), "room_updated")
			if mode == "application traffic only" {
				// Commands keep arriving; their results must not stand in for the echo.
				stop, stopped := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(stopped)
					ticker := time.NewTicker(15 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-stop:
							return
						case <-ticker.C:
							if dead.write(command("sync_state", "")) != nil {
								return
							}
						}
					}
				}()
				defer func() { close(stop); <-stopped }()
			}
			select {
			case err := <-dead.done:
				var closeErr *websocket.CloseError
				if !errors.As(err, &closeErr) || closeErr.Code != websocket.CloseGoingAway {
					t.Fatalf("want close 1001, got %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("unanswered heartbeat did not end the connection within interval + timeout + slack")
			}
			records := waitForLog(t, sink, "heartbeat timeout close", func(records []record) bool {
				return len(where(records, func(r record) bool { return r.msg() == "connection closed" })) > 0
			})
			closes := where(records, func(r record) bool { return r.msg() == "connection closed" })
			if len(closes) != 1 || closes[0].str(t, "reason") != "heartbeat_timeout" || closes[0].num(t, "close_code") != websocket.CloseGoingAway {
				t.Fatalf("want one heartbeat_timeout close, got %v", closes)
			}

			// Frames reach the peer in order, so a sync_state round trip proves
			// the dead client's departure produced exactly one presence update.
			must(t, peer.write(command("sync_state", "")))
			var frames [][]byte
			for {
				raw := peer.next(t, peer.frames)
				frames = append(frames, raw)
				if strings.Contains(string(raw), `"state_snapshot"`) {
					break
				}
			}
			if len(frames) != 3 {
				t.Fatalf("peer received %d frames, want room_updated, result, snapshot: %s", len(frames), frames)
			}
			want := joined
			want.RoomRevision++
			want.Members = append(protocol.List[protocol.Member](nil), joined.Members...)
			want.Members[0].Connected = false
			if got := stateEvent(t, frames[0], "room_updated"); !reflect.DeepEqual(got, want) {
				t.Fatalf("presence update = %+v, want only member 0 disconnected at revision+1: %+v", got, want)
			}
		})
	}
}

func TestEchoedHeartbeatsKeepConnectionWithoutCommandSideEffects(t *testing.T) {
	m, sessions := room(t, 1)
	sink := &logSink{}
	url := serve(t, m, live.Options{Logger: sink.logger(), HeartbeatInterval: 40 * time.Millisecond, HeartbeatTimeout: 100 * time.Millisecond})
	conn := dial(t, url, nil)
	var pings atomic.Int32
	conn.SetPingHandler(func(string) error { pings.Add(1); return nil })
	state, _ := authenticate(t, conn, sessions[0].Token)
	client := startHeartbeatClient(conn, echoExactly)

	// Four heartbeats span more than one full HeartbeatTimeout, so a deadline
	// left running after an echo would already have closed the connection.
	payloads := map[string]bool{}
	for range 4 {
		var frame map[string]json.RawMessage
		must(t, json.Unmarshal(client.next(t, client.heartbeats), &frame))
		var payload string
		if len(frame) != 3 || string(frame["version"]) != "2" || string(frame["type"]) != `"heartbeat"` ||
			json.Unmarshal(frame["payload"], &payload) != nil || payload == "" || payloads[payload] {
			t.Fatalf("heartbeat is not exactly a v2 frame with a fresh payload: %v", frame)
		}
		payloads[payload] = true
	}
	select {
	case err := <-client.done:
		t.Fatalf("echoing client was disconnected: %v", err)
	default:
	}

	// Had an echo produced a result, it would precede the sync_state result.
	must(t, client.write(command("sync_state", "")))
	var resultFrame map[string]json.RawMessage
	raw := client.next(t, client.frames)
	must(t, json.Unmarshal(raw, &resultFrame))
	checkResult(t, resultFrame, raw, "accepted", "", id())
	if refreshed := stateEvent(t, client.next(t, client.frames), "state_snapshot"); !reflect.DeepEqual(refreshed, state) {
		t.Fatal("echoing heartbeats changed room state or revision")
	}
	if pings.Load() != 0 {
		t.Fatal("server sent a protocol Ping")
	}
	records := waitForLog(t, sink, "sync_state command line", func(records []record) bool {
		return len(where(records, func(r record) bool { return r["command"] == "sync_state" })) > 0
	})
	var commands []any
	for _, r := range where(records, func(r record) bool { return strings.HasPrefix(r.msg(), "command ") }) {
		commands = append(commands, r.msg()+" "+fmt.Sprint(r["command"]))
	}
	if want := []any{"command accepted sync_state"}; !reflect.DeepEqual(commands, want) {
		t.Fatalf("heartbeats must not be logged as commands: %v", commands)
	}
}

// writeGate substitutes only the external network Write boundary. Membership,
// transport readers/writers, queues, and healthy peers all execute real code.
type writeGate struct {
	net.Conn
	mu        sync.Mutex
	armed     bool
	deadline  time.Time
	entered   chan struct{}
	closed    chan struct{}
	enterOnce sync.Once
	closeOnce sync.Once
}

func (g *writeGate) arm() { g.mu.Lock(); g.armed = true; g.mu.Unlock() }

func (g *writeGate) SetWriteDeadline(deadline time.Time) error {
	g.mu.Lock()
	g.deadline = deadline
	g.mu.Unlock()
	return g.Conn.SetWriteDeadline(deadline)
}

func (g *writeGate) Write(data []byte) (int, error) {
	g.mu.Lock()
	armed, deadline := g.armed, g.deadline
	g.mu.Unlock()
	if !armed {
		return g.Conn.Write(data)
	}
	g.enterOnce.Do(func() { close(g.entered) })
	var timeout <-chan time.Time
	if !deadline.IsZero() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case <-g.closed:
		return 0, net.ErrClosed
	case <-timeout:
		return 0, writeTimeout{}
	}
}

func (g *writeGate) Close() error {
	g.closeOnce.Do(func() { close(g.closed) })
	return g.Conn.Close()
}

type writeTimeout struct{}

func (writeTimeout) Error() string   { return "external network write timed out" }
func (writeTimeout) Timeout() bool   { return true }
func (writeTimeout) Temporary() bool { return true }

type gatedListener struct {
	net.Listener
	first    chan *writeGate
	armFirst bool
	once     sync.Once
}

func (l *gatedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	var result net.Conn = c
	l.once.Do(func() {
		gate := &writeGate{Conn: c, entered: make(chan struct{}), closed: make(chan struct{})}
		if l.armFirst {
			gate.arm()
		}
		result = gate
		l.first <- gate
	})
	return result, nil
}

func TestShutdownInterruptsPendingUpgradeWithinCloseGrace(t *testing.T) {
	m, _ := room(t, 1)
	sockets, err := live.New(m, live.Options{CloseGrace: 50 * time.Millisecond, WriteTimeout: 2 * time.Second})
	must(t, err)
	httpServer := httptest.NewUnstartedServer(sockets)
	listener := &gatedListener{Listener: httpServer.Listener, first: make(chan *writeGate, 1), armFirst: true}
	httpServer.Listener = listener
	httpServer.Start()
	dialResult, dialFinished := make(chan error, 1), make(chan struct{})
	t.Cleanup(func() {
		err := sockets.Close()
		httpServer.Close()
		<-dialFinished
		must(t, err)
	})
	go func() {
		defer close(dialFinished)
		dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
		c, response, err := dialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/ws", nil)
		if response != nil {
			response.Body.Close()
		}
		if c != nil {
			c.Close()
		}
		dialResult <- err
	}()
	var gate *writeGate
	select {
	case gate = <-listener.first:
	case <-time.After(readBudget):
		t.Fatal("server did not accept pending upgrade")
	}
	select {
	case <-gate.entered:
	case <-time.After(readBudget):
		t.Fatal("upgrade handshake did not reach gated network write")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	must(t, sockets.Shutdown(ctx))
	if time.Since(start) >= 500*time.Millisecond {
		t.Fatal("shutdown waited for handshake write timeout rather than close grace")
	}
	select {
	case err := <-dialResult:
		if err == nil {
			t.Fatal("interrupted pending upgrade unexpectedly succeeded")
		}
	case <-time.After(readBudget):
		t.Fatal("pending client dial did not terminate after shutdown")
	}
	select {
	case <-gate.closed:
	default:
		t.Fatal("pending upgrade network was not closed")
	}
	if _, err := gate.Conn.Write([]byte("closed-network-probe")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("pending upgrade retained an open physical socket: %v", err)
	}
}

func TestStalledWritesCannotBlockHealthyPeerAndAreBounded(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		name := "write deadline"
		writeTimeout := 100 * time.Millisecond
		if overflow {
			name = "32-message queue overflow"
			writeTimeout = 2 * time.Second
		}
		t.Run(name, func(t *testing.T) {
			m, sessions := room(t, 2)
			sockets, err := live.New(m, live.Options{WriteTimeout: writeTimeout})
			must(t, err)
			httpServer := httptest.NewUnstartedServer(sockets)
			listener := &gatedListener{Listener: httpServer.Listener, first: make(chan *writeGate, 1)}
			httpServer.Listener = listener
			httpServer.Start()
			t.Cleanup(func() { must(t, sockets.Close()); httpServer.Close() })
			url := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/ws"
			stalled := dial(t, url, nil)
			var gate *writeGate
			select {
			case gate = <-listener.first:
			case <-time.After(readBudget):
				t.Fatal("server did not accept gated connection")
			}
			authenticate(t, stalled, sessions[0].Token)
			peer := dial(t, url, nil)
			peerState, _ := authenticate(t, peer, sessions[1].Token)
			event(t, stalled, "room_updated")
			gate.arm()
			send(t, stalled, command("sync_state", ""))
			select {
			case <-gate.entered:
			case <-time.After(readBudget):
				t.Fatal("application writer did not reach external gate")
			}
			if overflow {
				// While one network write is stalled, another member can read
				// authoritative state before any overflow/disconnect cleanup.
				if !reflect.DeepEqual(syncState(t, peer), peerState) {
					t.Fatal("stalled write blocked or mutated healthy peer")
				}
				// The blocked first result leaves its snapshot pending. Sixteen
				// more pairs require33 pending messages, just above the bound.
				for range 16 {
					if err := stalled.WriteMessage(websocket.TextMessage, []byte(command("sync_state", ""))); err != nil {
						break
					}
				}
			}
			start := time.Now()
			disconnected, _ := event(t, peer, "room_updated")
			if overflow && time.Since(start) > time.Second {
				t.Fatal("queue overflow waited for two-second write deadline instead of isolating client")
			}
			peerState.RoomRevision++
			peerState.Members[0].Connected = false
			if !reflect.DeepEqual(disconnected, peerState) || !reflect.DeepEqual(syncState(t, peer), peerState) {
				t.Fatal("stalled writer blocked healthy progress or cleaned up wrong membership")
			}
			// A physically blocked network cannot guarantee delivery of its
			// attempted1013 frame; bounded isolation is the observable contract.
		})
	}
}
