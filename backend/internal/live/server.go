// Package live owns process-local WebSocket connections for existing memberships.
package live

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

type Options struct {
	AllowedOrigins        []string
	AuthenticationTimeout time.Duration
	PingInterval          time.Duration
	PongTimeout           time.Duration
	WriteTimeout          time.Duration
	CloseGrace            time.Duration
}

type Server struct {
	manager *rooms.Manager
	options Options
	// mu serializes admission, claims, application scheduling and presence.
	// Its lock order is always Server.mu then the rooms manager lock.
	mu           sync.Mutex
	stopping     bool
	all          map[*connection]bool
	pending      map[net.Conn]bool
	active       map[rooms.Identity]*connection
	handlers     sync.WaitGroup
	finished     chan struct{}
	stopOnce     sync.Once
	cleanupError error
	scheduling   bool
	batches      [][]delivery
}

// Each batch captures one transaction's complete output before enqueue can
// trigger newer presence transactions. Messages for one peer reserve FIFO space
// together (in particular, private result followed by the corresponding event).
type delivery struct {
	peer     *connection
	messages []output
}

func New(manager *rooms.Manager, options Options) (*Server, error) {
	if manager == nil {
		return nil, errors.New("missing room manager")
	}
	for _, value := range options.AllowedOrigins {
		if _, err := parseOrigin(value); err != nil {
			return nil, err
		}
	}
	options.AllowedOrigins = append([]string(nil), options.AllowedOrigins...)
	for _, setting := range []struct {
		value    *time.Duration
		fallback time.Duration
	}{
		{&options.AuthenticationTimeout, 5 * time.Second}, {&options.PingInterval, 20 * time.Second},
		{&options.PongTimeout, 10 * time.Second}, {&options.WriteTimeout, 5 * time.Second}, {&options.CloseGrace, time.Second},
	} {
		if *setting.value < 0 {
			return nil, errors.New("invalid WebSocket timing")
		}
		if *setting.value == 0 {
			*setting.value = setting.fallback
		}
	}
	s := &Server{manager: manager, options: options, all: map[*connection]bool{}, pending: map[net.Conn]bool{}, active: map[rooms.Identity]*connection{}, finished: make(chan struct{})}
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		http.Error(w, "Service is shutting down", http.StatusServiceUnavailable)
		return
	}
	// Reserve before upgrading. Closing admission under this same lock makes
	// Wait safe even while an upgrade is still in flight.
	s.handlers.Add(1)
	s.mu.Unlock()
	defer s.handlers.Done()
	upgrade := &upgradeWriter{ResponseWriter: w, server: s}
	upgrader := websocket.Upgrader{CheckOrigin: s.checkOrigin, HandshakeTimeout: s.options.WriteTimeout}
	ws, err := upgrader.Upgrade(upgrade, r, nil)
	if err != nil {
		s.mu.Lock()
		delete(s.pending, upgrade.socket)
		s.mu.Unlock()
		return
	}
	c := newConnection(s, ws)
	s.mu.Lock()
	delete(s.pending, upgrade.socket)
	s.all[c] = true
	if s.stopping {
		s.endLocked(c, websocket.CloseGoingAway)
	}
	s.mu.Unlock()
	c.run()
	s.mu.Lock()
	delete(s.all, c)
	s.mu.Unlock()
}

// Gorilla hijacks before writing the handshake. Track that physical socket so
// shutdown can interrupt a stalled upgrade as well as an established socket.
type upgradeWriter struct {
	http.ResponseWriter
	server *Server
	socket net.Conn
}

func (w *upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("WebSocket hijacking unavailable")
	}
	conn, buffer, err := hijacker.Hijack()
	if err != nil {
		return nil, nil, err
	}
	w.socket = conn
	w.server.mu.Lock()
	stopping := w.server.stopping
	if !stopping {
		w.server.pending[conn] = true
	}
	w.server.mu.Unlock()
	if stopping {
		w.server.closeNetwork(conn)
		return nil, nil, errors.New("WebSocket admission closed")
	}
	return conn, buffer, nil
}

// beginShutdown closes admission before starting Wait and disconnects every
// claim before scheduling any network close work.
func (s *Server) beginShutdown() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopping = true
		for c := range s.all {
			s.endLocked(c, websocket.CloseGoingAway)
		}
		s.mu.Unlock()
		handlersDone := make(chan struct{})
		go func() { s.handlers.Wait(); close(handlersDone) }()
		go func() {
			timer := time.NewTimer(s.options.CloseGrace)
			defer timer.Stop()
			select {
			case <-timer.C:
				s.forceClose()
			case <-handlersDone:
			}
			<-handlersDone
			// The grace/force worker finishes before completion becomes visible.
			close(s.finished)
		}()
	})
}

// Shutdown allows close handshakes, then joins all upgraded handlers/workers.
func (s *Server) Shutdown(ctx context.Context) error {
	s.beginShutdown()
	select {
	case <-s.finished:
		return s.cleanupResult()
	case <-ctx.Done():
		s.forceClose()
		return ctx.Err()
	}
}

// Close immediately forces all registered sockets and joins their workers.
func (s *Server) Close() error {
	s.beginShutdown()
	s.forceClose()
	<-s.finished
	return s.cleanupResult()
}

func (s *Server) forceClose() {
	s.mu.Lock()
	connections := make([]*connection, 0, len(s.all))
	for c := range s.all {
		connections = append(connections, c)
	}
	pending := make([]net.Conn, 0, len(s.pending))
	for conn := range s.pending {
		pending = append(pending, conn)
	}
	s.mu.Unlock()
	for _, c := range connections {
		s.closeSocket(c)
	}
	for _, conn := range pending {
		s.closeNetwork(conn)
	}
}

func (s *Server) closeSocket(c *connection) {
	s.closeNetwork(c.ws.UnderlyingConn())
}

func (s *Server) closeNetwork(conn net.Conn) {
	if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.mu.Lock()
		s.cleanupError = errors.New("WebSocket cleanup failed")
		s.mu.Unlock()
	}
}

func (s *Server) cleanupResult() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanupError
}

// endLocked is idempotent. Cleanup precedes network I/O and cannot detach a
// replacement because both registry identity and manager generation are checked.
func (s *Server) endLocked(c *connection, code int) {
	if c.ending {
		return
	}
	c.ending = true
	close(c.done)
	c.closeCode <- code
	if c.authenticated && s.active[c.claim.Identity()] == c {
		delete(s.active, c.claim.Identity())
		changed, err := s.manager.DisconnectSession(c.claim)
		if err != nil && !errors.Is(err, rooms.ErrInvalidSession) && !errors.Is(err, rooms.ErrInactiveConnection) {
			s.cleanupError = errors.New("WebSocket membership cleanup failed")
		}
		if changed && !s.stopping {
			s.broadcastLocked(c.claim.Identity().RoomCode, c)
		}
	}
}

func (s *Server) broadcastLocked(roomCode string, except *connection) {
	s.scheduleLocked(s.presenceLocked(roomCode, except))
}

// Capture at emission, not drain time: multiple overflowing peers can produce
// distinct presence revisions while an older mutation batch is being drained.
func (s *Server) presenceLocked(roomCode string, except *connection) []delivery {
	var batch []delivery
	for identity, peer := range s.active {
		if identity.RoomCode != roomCode || peer == except || peer.ending || peer.rejecting {
			continue
		}
		view, err := s.manager.ViewConnection(peer.claim)
		if err != nil {
			// Defer invalid-peer cleanup until this captured batch is drained;
			// its presence transition must follow the earlier transaction.
			batch = append(batch, delivery{peer: peer})
			continue
		}
		batch = append(batch, delivery{peer, []output{{value: stateEvent(protocol.TypeRoomUpdated, view)}}})
	}
	return batch
}

func (s *Server) scheduleLocked(batch []delivery) {
	s.batches = append(s.batches, batch)
	if s.scheduling {
		return
	}
	s.scheduling = true
	defer func() { s.scheduling = false }()
	for len(s.batches) > 0 {
		batch := s.batches[0]
		s.batches[0] = nil
		s.batches = s.batches[1:]
		for _, item := range batch {
			if len(item.messages) == 0 {
				s.endLocked(item.peer, websocket.ClosePolicyViolation)
				continue
			}
			s.enqueueLocked(item.peer, item.messages...)
		}
	}
}
