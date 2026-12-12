// Package live owns process-local WebSocket connections for existing memberships.
package live

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	mathrand "math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- Only the type of Options.BotRand; the default source is seeded from crypto/rand in bots.go.
	"net"
	"net/http"
	"sync"
	"time"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
	"github.com/gorilla/websocket"
)

type Options struct {
	AllowedOrigins        []string
	AuthenticationTimeout time.Duration
	HeartbeatInterval     time.Duration
	HeartbeatTimeout      time.Duration
	WriteTimeout          time.Duration
	CloseGrace            time.Duration
	// Logger receives the operational event log. Nil discards it.
	Logger *slog.Logger
	// TelegramVerifier verifies signed Telegram Mini App initData for /telegram/*
	// HTTP endpoints. Nil causes those endpoints to return 503 telegram_unavailable.
	TelegramVerifier *telegram.Verifier
	// TelegramClient calls Telegram Bot API methods for /telegram/rooms/invite.
	// Nil causes invite preparation to return 503 telegram_unavailable.
	TelegramClient *telegram.Client
	// TelegramBotUsername and TelegramAppShortName build Direct Link URLs for
	// Telegram invite cards and webhook replies. Empty values cause invite
	// preparation and webhook requests to return 503.
	TelegramBotUsername  string
	TelegramAppShortName string
	// TelegramWebhookSecret authenticates POST /telegram/webhook requests via
	// X-Telegram-Bot-Api-Secret-Token. Empty disables the webhook endpoint (503).
	TelegramWebhookSecret string
	// Now supplies the clock for per-user Telegram rate limiting. Nil uses time.Now.
	Now func() time.Time
	// BotDelay returns one bot move's thinking delay. Nil draws uniformly from
	// [800ms, 1600ms] using BotRand. The delay does not depend on difficulty.
	BotDelay func() time.Duration
	// AfterFunc runs f after d on its own goroutine and returns stop, which
	// reports whether it stopped f before f started (time.Timer.Stop semantics).
	// Nil uses time.AfterFunc.
	AfterFunc func(d time.Duration, f func()) (stop func() bool)
	// BotRand is the bots' random source. It is used only under the server lock.
	// Nil uses ChaCha8 seeded from crypto/rand.
	BotRand *mathrand.Rand
}

// Reasons recorded on "connection closed". The first cause that ends a
// connection wins.
const (
	reasonClientClosed       = "client_closed"
	reasonReadError          = "read_error"
	reasonHeartbeatTimeout   = "heartbeat_timeout"
	reasonWriteError         = "write_error"
	reasonQueueOverflow      = "queue_overflow"
	reasonReplaced           = "replaced"
	reasonInvalidSession     = "invalid_session"
	reasonAuthTimeout        = "auth_timeout"
	reasonLeft               = "left"
	reasonUnsupportedData    = "unsupported_data"
	reasonUnsupportedVersion = "unsupported_version"
	reasonShutdown           = "shutdown"
)

type Server struct {
	notifier *telegram.Notifier
	manager  *rooms.Manager
	options  Options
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
	lastConnID   int64
	// moves holds at most one pending bot move per room code, and standIns at
	// most one stand-in wait. moveCalls counts the callbacks of both that have
	// not been stopped or returned.
	moves               map[string]*botMove
	standIns            map[string]*standInWait
	moveCalls           sync.WaitGroup
	inviteLimiter       *inviteRateLimiter
	inlineCreateLimiter *inviteRateLimiter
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
	if options.Logger == nil {
		options.Logger = slog.New(slog.DiscardHandler)
	}
	for _, setting := range []struct {
		value    *time.Duration
		fallback time.Duration
	}{
		{&options.AuthenticationTimeout, 5 * time.Second}, {&options.HeartbeatInterval, 20 * time.Second},
		{&options.HeartbeatTimeout, 10 * time.Second}, {&options.WriteTimeout, 5 * time.Second}, {&options.CloseGrace, time.Second},
	} {
		if *setting.value < 0 {
			return nil, errors.New("invalid WebSocket timing")
		}
		if *setting.value == 0 {
			*setting.value = setting.fallback
		}
	}
	if err := defaultBotOptions(&options); err != nil {
		return nil, err
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	s := &Server{
		manager:             manager,
		options:             options,
		all:                 map[*connection]bool{},
		pending:             map[net.Conn]bool{},
		active:              map[rooms.Identity]*connection{},
		moves:               map[string]*botMove{},
		standIns:            map[string]*standInWait{},
		finished:            make(chan struct{}),
		inviteLimiter:       newInviteRateLimiter(now),
		inlineCreateLimiter: newInviteRateLimiter(now),
	}
	if options.TelegramClient != nil && options.TelegramWebhookSecret != "" {
		s.notifier = telegram.NewNotifier(options.TelegramClient, options.TelegramBotUsername, options.TelegramAppShortName)
	}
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
	s.lastConnID++
	c.id = s.lastConnID
	s.all[c] = true
	if s.stopping {
		s.endLocked(c, websocket.CloseGoingAway, reasonShutdown)
	}
	s.mu.Unlock()
	c.run()
	s.mu.Lock()
	delete(s.all, c)
	s.log(slog.LevelInfo, "connection closed", append(c.attrs(),
		slog.Bool("authenticated", c.authenticated), slog.Int("close_code", c.endCode),
		slog.String("reason", c.endReason), slog.Int64("duration_ms", time.Since(c.opened).Milliseconds()))...)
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
		w.server.closeNetwork(conn, nil)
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
			s.endLocked(c, websocket.CloseGoingAway, reasonShutdown)
		}
		for code := range s.moves {
			s.cancelMoveLocked(code)
		}
		for code := range s.standIns {
			s.cancelStandInLocked(code)
		}
		s.mu.Unlock()
		if s.notifier != nil {
			s.notifier.Close()
		}
		handlersDone := make(chan struct{})
		go func() { s.handlers.Wait(); close(handlersDone) }()
		movesDone := make(chan struct{})
		go func() { s.moveCalls.Wait(); close(movesDone) }()
		go func() {
			timer := time.NewTimer(s.options.CloseGrace)
			defer timer.Stop()
			select {
			case <-timer.C:
				s.forceClose()
			case <-handlersDone:
			}
			<-handlersDone
			<-movesDone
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
		s.closeNetwork(conn, nil)
	}
}

func (s *Server) closeSocket(c *connection) {
	s.closeNetwork(c.ws.UnderlyingConn(), c)
}

// closeNetwork's connection is nil for a socket that was never upgraded.
func (s *Server) closeNetwork(conn net.Conn, c *connection) {
	if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.mu.Lock()
		s.cleanupError = errors.New("WebSocket cleanup failed")
		// OpError text names the peer address; log only its underlying cause.
		var opErr *net.OpError
		if errors.As(err, &opErr) {
			err = opErr.Err
		}
		attrs := []slog.Attr{slog.String("error", err.Error())}
		if c != nil {
			attrs = append(c.attrs(), attrs...)
		}
		s.log(slog.LevelError, "connection cleanup failed", attrs...)
		s.mu.Unlock()
	}
}

func (s *Server) cleanupResult() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanupError
}

// endLocked is idempotent: the first call fixes the close code and reason that
// "connection closed" reports. Cleanup precedes network I/O and cannot detach a
// replacement because both registry identity and manager generation are checked.
func (s *Server) endLocked(c *connection, code int, reason string) {
	if c.ending {
		return
	}
	c.ending = true
	c.endCode, c.endReason = code, reason
	close(c.done)
	c.closeCode <- code
	if c.authenticated && s.active[c.claim.Identity()] == c {
		delete(s.active, c.claim.Identity())
		changed, err := s.manager.DisconnectSession(c.claim)
		if err != nil && !errors.Is(err, rooms.ErrInvalidSession) && !errors.Is(err, rooms.ErrInactiveConnection) {
			s.cleanupError = errors.New("WebSocket membership cleanup failed")
			s.log(slog.LevelError, "membership cleanup failed", append(c.attrs(), slog.String("error", err.Error()))...)
		}
		if changed && !s.stopping {
			s.broadcastLocked(c.claim.Identity().RoomCode, c)
			s.standInResumeLocked(c.claim.Identity().RoomCode)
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
				s.endLocked(item.peer, websocket.ClosePolicyViolation, reasonInvalidSession)
				continue
			}
			s.enqueueLocked(item.peer, item.messages...)
		}
	}
}
