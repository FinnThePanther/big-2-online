package live

import (
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

type output struct {
	value     any
	closeCode int
}

type pong struct {
	payload  string
	received time.Time
}

type connection struct {
	server       *Server
	ws           *websocket.Conn
	queue        chan output
	done         chan struct{}
	closeCode    chan int
	readFinished chan struct{}
	authReady    chan struct{}
	pongs        chan pong
	healthMu     sync.Mutex
	pingPayload  string
	pingStart    time.Time
	pingEnd      time.Time
	claim        rooms.Connection
	// Membership and lifecycle fields below are protected by server.mu.
	authenticated bool
	rejecting     bool
	ending        bool
	opened        time.Time
}

func newConnection(s *Server, ws *websocket.Conn) *connection {
	c := &connection{server: s, ws: ws, queue: make(chan output, 32), done: make(chan struct{}), closeCode: make(chan int, 1), readFinished: make(chan struct{}), authReady: make(chan struct{}), pongs: make(chan pong, 1), opened: time.Now()}
	ws.SetReadLimit(protocol.MaxMessageBytes)
	ws.SetPongHandler(func(payload string) error {
		received := time.Now()
		c.healthMu.Lock()
		matching := payload == c.pingPayload && payload != "" && !received.Before(c.pingStart) && received.Before(c.pingEnd)
		c.healthMu.Unlock()
		if !matching {
			return nil
		}
		select {
		case c.pongs <- pong{payload, received}:
		default:
		}
		return nil
	})
	// The reader's default close handler performs network writes. It is safe
	// concurrently with our application writer and always bounded.
	ws.SetCloseHandler(func(code int, text string) error {
		return ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(s.options.WriteTimeout))
	})
	return c
}

func (c *connection) run() {
	var workers sync.WaitGroup
	for _, work := range []func(){c.writeLoop, c.heartbeat, c.closeLoop} {
		workers.Add(1)
		go func() { defer workers.Done(); work() }()
	}
	c.readLoop()
	close(c.readFinished)
	s := c.server
	s.mu.Lock()
	s.endLocked(c, websocket.CloseGoingAway)
	s.mu.Unlock()
	workers.Wait()
}

func (s *Server) enqueueLocked(c *connection, messages ...output) bool {
	if c.ending {
		return false
	}
	// Reserve the whole recovery pair so no partial accepted result survives an
	// overflowing queue. Only scheduling under this lock adds application output.
	if len(c.queue)+len(messages) > cap(c.queue) {
		s.endLocked(c, websocket.CloseTryAgainLater)
		return false
	}
	for _, message := range messages {
		c.queue <- message
	}
	return true
}

func (c *connection) readLoop() {
	for {
		kind, raw, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		s := c.server
		s.mu.Lock()
		if c.ending || c.rejecting || s.stopping {
			s.mu.Unlock()
			continue
		}
		if kind != websocket.TextMessage {
			s.endLocked(c, protocol.CloseUnsupportedData)
			s.mu.Unlock()
			continue
		}
		cmd := decodeCommand(raw, c.authenticated)
		c.processLocked(cmd)
		s.mu.Unlock()
	}
}

func (c *connection) rejectLocked(id *string, view *rooms.PlayerView, code protocol.ErrorCode, closeCode int) {
	if closeCode != 0 {
		c.rejecting = true
	}
	c.server.enqueueLocked(c, output{value: commandResult(id, view, code), closeCode: closeCode})
}

func (c *connection) recoverLocked(id *string, view rooms.PlayerView) bool {
	return c.server.enqueueLocked(c, output{value: commandResult(id, &view, "")}, output{value: stateEvent(protocol.TypeStateSnapshot, view)})
}

// processLocked stores only an opaque claim; token bytes remain transient in the
// current decoded command and never enter the connection registry or output.
func (c *connection) processLocked(cmd command) {
	s := c.server
	if c.authenticated {
		if s.active[c.claim.Identity()] != c {
			s.endLocked(c, protocol.CloseReplaced)
			return
		}
		if _, err := s.manager.ViewConnection(c.claim); err != nil {
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
			return
		}
	}
	if cmd.code != "" {
		var view *rooms.PlayerView
		if c.authenticated && cmd.code != protocol.ErrInvalidSession {
			current, err := s.manager.ViewConnection(c.claim)
			if err == nil {
				view = &current
			}
		}
		c.rejectLocked(cmd.id, view, cmd.code, cmd.closeCode)
		return
	}
	if cmd.kind == protocol.TypeAuthenticate {
		if c.authenticated {
			identity, err := s.manager.RestoreSession(cmd.token)
			if err != nil || identity != c.claim.Identity() {
				c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
				return
			}
			view, err := s.manager.ViewConnection(c.claim)
			if err != nil {
				c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
				return
			}
			c.recoverLocked(cmd.id, view)
			return
		}
		if time.Since(c.opened) >= s.options.AuthenticationTimeout {
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
			return
		}
		identity, err := s.manager.RestoreSession(cmd.token)
		if err != nil {
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
			return
		}
		old := s.active[identity]
		replacing := false
		if old != nil {
			_, err := s.manager.ViewConnection(old.claim)
			replacing = err == nil
		}
		claim, view, err := s.manager.ConnectSession(cmd.token)
		if err != nil {
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
			return
		}
		c.claim, c.authenticated = claim, true
		s.active[claim.Identity()] = c
		close(c.authReady)
		if old != nil {
			s.endLocked(old, protocol.CloseReplaced)
		}
		if c.recoverLocked(cmd.id, view) && !replacing {
			s.broadcastLocked(view.Code, c)
		}
		return
	}
	view, err := s.manager.ViewConnection(c.claim)
	if err != nil {
		c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
		return
	}
	if cmd.kind == protocol.TypeSyncState {
		c.recoverLocked(cmd.id, view)
		return
	}
	c.rejectLocked(cmd.id, &view, protocol.ErrInternal, 0)
}

func (c *connection) writeLoop() {
	s := c.server
	for {
		select {
		case <-c.done:
			return
		case message := <-c.queue:
			s.mu.Lock()
			valid := !c.ending && !s.stopping && (!c.authenticated || s.active[c.claim.Identity()] == c)
			if valid && c.authenticated && message.closeCode != protocol.CloseInvalidSession {
				if _, err := s.manager.ViewConnection(c.claim); err != nil {
					c.rejectLocked(nil, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
					valid = false
				}
			}
			s.mu.Unlock()
			if !valid {
				continue
			}
			raw, err := json.Marshal(message.value)
			if err == nil {
				err = c.ws.SetWriteDeadline(time.Now().Add(s.options.WriteTimeout))
			}
			if err == nil {
				err = c.ws.WriteMessage(websocket.TextMessage, raw)
			}
			if err != nil || message.closeCode != 0 {
				code := message.closeCode
				if code == 0 {
					code = websocket.CloseGoingAway
				}
				s.mu.Lock()
				s.endLocked(c, code)
				s.mu.Unlock()
				return
			}
		}
	}
}

func (c *connection) closeLoop() {
	code := <-c.closeCode
	grace := c.server.options.CloseGrace
	if code == websocket.CloseTryAgainLater {
		grace = min(grace, 20*time.Millisecond)
	}
	deadline := time.Now().Add(grace)
	// Even if an application write is blocked, control attempt and forced close
	// finish within grace. No registry lock is held while waiting for the network.
	c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), deadline)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-c.readFinished:
	case <-timer.C:
	}
	c.server.closeSocket(c)
}

func (c *connection) heartbeat() {
	s := c.server
	opening := time.NewTimer(time.Until(c.opened.Add(s.options.AuthenticationTimeout)))
	defer opening.Stop()
	select {
	case <-c.done:
		return
	case <-opening.C:
		s.mu.Lock()
		if !c.authenticated {
			if !c.ending && !c.rejecting {
				c.rejectLocked(nil, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession)
			}
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	case <-c.authReady:
	}
	ticker := time.NewTicker(s.options.PingInterval)
	defer ticker.Stop()
	var sequence uint64
	var pending string
	var sent, expires time.Time
	var deadline <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-c.done:
			return
		case pong := <-c.pongs:
			if pending != "" && pong.payload == pending && !pong.received.Before(sent) && pong.received.Before(expires) {
				pending, deadline = "", nil
				c.healthMu.Lock()
				c.pingPayload = ""
				c.healthMu.Unlock()
				if timer != nil {
					timer.Stop()
				}
			}
		case <-deadline:
			s.mu.Lock()
			s.endLocked(c, websocket.CloseGoingAway)
			s.mu.Unlock()
			return
		case <-ticker.C:
			if pending != "" {
				continue
			}
			sequence++
			pending = strconv.FormatUint(sequence, 10)
			sent = time.Now()
			expires = sent.Add(s.options.PongTimeout)
			c.healthMu.Lock()
			c.pingPayload, c.pingStart, c.pingEnd = pending, sent, expires
			c.healthMu.Unlock()
			if err := c.ws.WriteControl(websocket.PingMessage, []byte(pending), time.Now().Add(s.options.WriteTimeout)); err != nil {
				s.mu.Lock()
				s.endLocked(c, websocket.CloseGoingAway)
				s.mu.Unlock()
				return
			}
			timer = time.NewTimer(time.Until(expires))
			deadline = timer.C
		}
	}
}
