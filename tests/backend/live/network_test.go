package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"github.com/gorilla/websocket"
)

func TestHeartbeatRequiresMatchingPongRatherThanApplicationTraffic(t *testing.T) {
	for _, mode := range []string{"matching", "unrelated pong", "missing pong"} {
		t.Run(mode, func(t *testing.T) {
			m, sessions := room(t, 2)
			url := serve(t, m, live.Options{PingInterval: 40 * time.Millisecond, PongTimeout: 100 * time.Millisecond})
			peer := dial(t, url, nil)
			authenticate(t, peer, sessions[1].Token)
			c := dial(t, url, nil)
			state, _ := authenticate(t, c, sessions[0].Token)
			peerState, _ := event(t, peer, "room_updated")
			// Keep the healthy peer's real reader running so its default
			// Ping handler can answer while we await the tested client's loss.
			type peerRead struct {
				raw []byte
				err error
			}
			peerOutput, peerDone := make(chan peerRead, 1), make(chan struct{})
			go func() {
				defer close(peerDone)
				peer.SetReadDeadline(time.Now().Add(readBudget))
				_, raw, err := peer.ReadMessage()
				peerOutput <- peerRead{raw, err}
			}()
			defer func() { peer.Close(); <-peerDone }()
			pingCount := 0
			c.SetPingHandler(func(payload string) error {
				pingCount++
				if mode == "missing pong" {
					return nil
				}
				pong := payload
				if mode == "unrelated pong" {
					pong += "-not-matching"
				}
				if err := c.WriteControl(websocket.PongMessage, []byte(pong), time.Now().Add(readBudget)); err != nil {
					return err
				}
				if mode == "matching" && pingCount == 3 {
					return c.WriteMessage(websocket.TextMessage, []byte(command("sync_state", "")))
				}
				return nil
			})
			if mode == "matching" {
				refreshed, _ := recovery(t, c) // Reading services Ping/Pong while idle.
				if pingCount < 3 || !reflect.DeepEqual(refreshed, state) {
					t.Fatal("idle responsive client disconnected or mutated state")
				}
				return
			}
			// Actual commands continue during the failed health check. Their
			// results must not refresh the outstanding matching-Pong deadline.
			stop, done := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				ticker := time.NewTicker(15 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-stop:
						return
					case <-ticker.C:
						if err := c.WriteMessage(websocket.TextMessage, []byte(command("sync_state", ""))); err != nil {
							return
						}
					}
				}
			}()
			defer func() { close(stop); c.Close(); <-done }()
			must(t, c.SetReadDeadline(time.Now().Add(readBudget)))
			start := time.Now()
			for {
				_, _, err := c.ReadMessage()
				if err == nil {
					continue
				}
				var timeout net.Error
				if errors.As(err, &timeout) && timeout.Timeout() {
					t.Fatal("application traffic or unrelated Pong kept failed heartbeat alive")
				}
				break
			}
			if pingCount == 0 || time.Since(start) > time.Second {
				t.Fatal("health timeout was not bounded by injected timings")
			}
			observed := <-peerOutput
			must(t, observed.err)
			var update struct {
				Type  string             `json:"type"`
				State protocol.RoomState `json:"state"`
			}
			must(t, json.Unmarshal(observed.raw, &update))
			if update.Type != "room_updated" {
				t.Fatalf("heartbeat cleanup emitted unexpected event: %s", observed.raw)
			}
			disconnected := update.State
			peerState.RoomRevision++
			peerState.Members[0].Connected = false
			if !reflect.DeepEqual(disconnected, peerState) {
				t.Fatal("failed heartbeat did not clean up exactly affected presence")
			}
		})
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
