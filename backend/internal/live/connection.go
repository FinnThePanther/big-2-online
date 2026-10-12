package live

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"big2online/backend/internal/game"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

type output struct {
	value     any
	closeCode int
	reason    string
	terminal  bool
}

type connection struct {
	server       *Server
	ws           *websocket.Conn
	queue        chan output
	done         chan struct{}
	closeCode    chan int
	readFinished chan struct{}
	authReady    chan struct{}
	claim        rooms.Connection
	// Membership and lifecycle fields below are protected by server.mu.
	authenticated bool
	departing     bool
	rejecting     bool
	ending        bool
	endCode       int
	endReason     string
	opened        time.Time
	id            int64
	// The outstanding heartbeat payload ("" when none) and its deadline.
	heartbeatPending string
	heartbeatExpires time.Time
}

func newConnection(s *Server, ws *websocket.Conn) *connection {
	c := &connection{server: s, ws: ws, queue: make(chan output, 32), done: make(chan struct{}), closeCode: make(chan int, 1), readFinished: make(chan struct{}), authReady: make(chan struct{}), opened: time.Now()}
	ws.SetReadLimit(protocol.MaxMessageBytes)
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
	reason := c.readLoop()
	close(c.readFinished)
	s := c.server
	s.mu.Lock()
	s.endLocked(c, websocket.CloseGoingAway, reason)
	s.mu.Unlock()
	workers.Wait()
}

func (s *Server) enqueueLocked(c *connection, messages ...output) bool {
	if c.ending {
		return false
	}
	// Reserve the whole result/event pair so no partial accepted result survives an
	// overflowing queue. Only scheduling under this lock adds application output.
	if len(c.queue)+len(messages) > cap(c.queue) {
		s.endLocked(c, websocket.CloseTryAgainLater, reasonQueueOverflow)
		return false
	}
	for _, message := range messages {
		c.queue <- message
	}
	return true
}

// readLoop returns why reading ended: a close frame from the client, or a failure.
func (c *connection) readLoop() string {
	for {
		kind, raw, err := c.ws.ReadMessage()
		if err != nil {
			var closeError *websocket.CloseError
			if errors.As(err, &closeError) {
				return reasonClientClosed
			}
			return reasonReadError
		}
		s := c.server
		s.mu.Lock()
		if c.ending || c.rejecting || s.stopping {
			s.mu.Unlock()
			continue
		}
		if kind != websocket.TextMessage {
			s.endLocked(c, protocol.CloseUnsupportedData, reasonUnsupportedData)
			s.mu.Unlock()
			continue
		}
		cmd := decodeCommand(raw, c.authenticated)
		c.processLocked(cmd)
		s.mu.Unlock()
	}
}

// rejectLocked replies with an error and, when closeCode is set, closes the
// connection for reason once the reply is written.
func (c *connection) rejectLocked(id *string, view *rooms.PlayerView, code protocol.ErrorCode, closeCode int, reason string) {
	if closeCode != 0 {
		c.rejecting = true
	}
	c.server.enqueueLocked(c, output{value: commandResult(id, view, code), closeCode: closeCode, reason: reason})
}

// rejectCommandLocked logs a command from an authenticated connection, then
// rejects it. Anonymous traffic is not logged per frame.
func (c *connection) rejectCommandLocked(cmd command, view *rooms.PlayerView, code protocol.ErrorCode, closeCode int, reason string) {
	if c.authenticated {
		var ctx []slog.Attr
		if view != nil {
			ctx = viewAttrs(*view)
		}
		c.logCommandLocked(cmd, code, nil, ctx)
	}
	c.rejectLocked(cmd.id, view, code, closeCode, reason)
}

func (c *connection) recoverLocked(cmd command, view rooms.PlayerView) bool {
	c.logCommandLocked(cmd, "", nil, append(viewAttrs(view), slog.Bool("changed", false), slog.Bool("replay", false)))
	return c.server.enqueueLocked(c, output{value: commandResult(cmd.id, &view, "")}, output{value: stateEvent(protocol.TypeStateSnapshot, view)})
}

// processLocked stores only an opaque claim; token bytes remain transient in the
// current decoded command and never enter the connection registry or output.
func (c *connection) processLocked(cmd command) {
	s := c.server
	if c.authenticated {
		if s.active[c.claim.Identity()] != c {
			s.endLocked(c, protocol.CloseReplaced, reasonReplaced)
			return
		}
		if _, err := s.manager.ViewConnection(c.claim); err != nil {
			c.rejectCommandLocked(cmd, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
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
		reason := reasonInvalidSession
		if cmd.closeCode == protocol.CloseUnsupportedVersion {
			reason = reasonUnsupportedVersion
		}
		c.rejectCommandLocked(cmd, view, cmd.code, cmd.closeCode, reason)
		return
	}
	if cmd.kind == protocol.TypeAuthenticate {
		if c.authenticated {
			identity, err := s.manager.RestoreSession(cmd.token)
			if err != nil || identity != c.claim.Identity() {
				c.rejectCommandLocked(cmd, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
				return
			}
			view, err := s.manager.ViewConnection(c.claim)
			if err != nil {
				c.rejectCommandLocked(cmd, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
				return
			}
			c.recoverLocked(cmd, view)
			return
		}
		if time.Since(c.opened) >= s.options.AuthenticationTimeout {
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonAuthTimeout)
			return
		}
		identity, err := s.manager.RestoreSession(cmd.token)
		if err != nil {
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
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
			c.rejectLocked(cmd.id, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
			return
		}
		c.claim, c.authenticated = claim, true
		s.active[claim.Identity()] = c
		close(c.authReady)
		if old != nil {
			s.endLocked(old, protocol.CloseReplaced, reasonReplaced)
		}
		s.log(slog.LevelInfo, "player connected", append(c.attrs(), slog.Bool("replaced", replacing))...)
		batch := []delivery{{c, []output{{value: commandResult(cmd.id, &view, "")}, {value: stateEvent(protocol.TypeStateSnapshot, view)}}}}
		if !replacing {
			batch = append(batch, s.presenceLocked(view.Code, c)...)
		}
		s.scheduleLocked(batch)
		// A returning stand-in has already been cleared; its pending move must not run.
		if move := s.moves[view.Code]; move != nil && move.playerID == claim.Identity().PlayerID {
			s.cancelMoveLocked(view.Code)
		}
		s.botResumeLocked(view.Code)
		return
	}
	if cmd.kind == protocol.TypeHeartbeat {
		// An echo is not a command: it never produces a result, log line or state
		// change. Only the outstanding payload received before its deadline counts.
		if c.heartbeatPending != "" && cmd.payload == c.heartbeatPending && time.Now().Before(c.heartbeatExpires) {
			c.heartbeatPending = ""
		}
		return
	}
	view, err := s.manager.ViewConnection(c.claim)
	if err != nil {
		c.rejectCommandLocked(cmd, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
		return
	}
	if cmd.kind == protocol.TypeSyncState {
		c.recoverLocked(cmd, view)
		return
	}
	c.mutateLocked(cmd)
}

func (c *connection) mutateLocked(cmd command) {
	s := c.server
	result, err := s.manager.Execute(c.claim, cmd.mutation)
	code := mutationError(err)
	if code == protocol.ErrInvalidSession {
		c.rejectCommandLocked(cmd, nil, code, protocol.CloseInvalidSession, reasonInvalidSession)
		return
	}
	ctx := []slog.Attr{slog.Int64("room_revision", result.RoomRevision)}
	if result.GameID != "" {
		ctx = append(ctx, slog.String("game_id", result.GameID), slog.Int64("game_revision", result.GameRevision))
	}
	var cause error
	if code == protocol.ErrInternal {
		cause = err
	}
	c.logCommandLocked(cmd, code, cause, append(ctx, slog.Bool("changed", result.Changed), slog.Bool("replay", result.Replay)))
	private := output{value: mutationResult(cmd.id, result, code, mutationReason(code, err))}
	batch := []delivery{{c, []output{private}}}
	if result.Left {
		// Membership is already revoked. Remove transport authority immediately,
		// but keep the FIFO writer alive solely for this terminal accepted result.
		delete(s.active, c.claim.Identity())
		c.departing, c.rejecting = true, true
		batch[0].messages[0].terminal = true
		batch[0].messages[0].closeCode = websocket.CloseNormalClosure
		batch[0].messages[0].reason = reasonLeft
	}
	kind := eventKind(cmd.mutation.Kind, result)
	recover := result.Replay || code == protocol.ErrStaleRoomRevision || code == protocol.ErrStaleGameRevision || code == protocol.ErrGameMismatch
	if code == "" && result.Changed && !result.Replay && len(result.Views) > 0 && result.Views[0].Game != nil {
		s.logGameLocked(kind, result)
	}
	if code == "" && result.Takeover != nil && !result.Replay {
		s.log(slog.LevelInfo, "seat taken over", slog.String("room_code", result.RoomCode), slog.Int("seat", result.Takeover.Seat), slog.String("player_id", result.Takeover.PlayerID))
	}
	batch = s.fanOutLocked(batch, result, kind, c, recover)
	s.scheduleLocked(batch)
	if code == "" && result.Changed && !result.Replay {
		s.botCommitLocked(result)
	}
}

// eventKind is the state event that announces a committed command's result.
func eventKind(command rooms.CommandKind, result rooms.CommandResult) string {
	kind := protocol.TypeRoomUpdated
	if command == rooms.StartGame {
		kind = protocol.TypeGameStarted
	} else if command == rooms.Play || command == rooms.Pass {
		kind = protocol.TypeStateUpdated
		if len(result.Views) > 0 && result.Views[0].Game != nil && result.Views[0].Game.Complete {
			kind = protocol.TypeGameCompleted
		}
	}
	if (command == rooms.RequestRematch || command == rooms.RematchWithDifficulty) && result.Changed && result.GameRevision == 1 {
		// A completed game never has revision 1, so this readiness started the next game.
		kind = protocol.TypeGameStarted
	}
	return kind
}

// fanOutLocked adds each connected member's state event to batch. The acting
// connection, whose private result is batch[0], gets its event in that same
// delivery; a nil actor (a bot move) has no private result.
func (s *Server) fanOutLocked(batch []delivery, result rooms.CommandResult, kind string, actor *connection, recover bool) []delivery {
	for _, view := range result.Views {
		peer := s.active[rooms.Identity{RoomCode: view.Code, PlayerID: view.SelfPlayerID}]
		if peer == nil || peer.ending || peer.rejecting {
			continue
		}
		if peer == actor {
			if recover {
				batch[0].messages = append(batch[0].messages, output{value: stateEvent(protocol.TypeStateSnapshot, view)})
			} else if result.Changed {
				batch[0].messages = append(batch[0].messages, output{value: stateEvent(kind, view)})
			}
		} else if result.Changed {
			batch = append(batch, delivery{peer, []output{{value: stateEvent(kind, view)}}})
		}
	}
	return batch
}

func mutationError(err error) protocol.ErrorCode {
	if err == nil {
		return ""
	}
	for _, mapping := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{rooms.ErrInvalidSession, protocol.ErrInvalidSession},
		{rooms.ErrInactiveConnection, protocol.ErrInvalidSession},
		{rooms.ErrRoomFull, protocol.ErrRoomFull},
		{rooms.ErrRoomStarted, protocol.ErrRoomStarted},
		{rooms.ErrForbidden, protocol.ErrForbidden},
		{rooms.ErrRoomNotReady, protocol.ErrRoomNotReady},
		{rooms.ErrGameNotStarted, protocol.ErrGameNotStarted},
		{rooms.ErrGameComplete, protocol.ErrGameComplete},
		{rooms.ErrGameNotComplete, protocol.ErrGameNotComplete},
		{rooms.ErrNotYourTurn, protocol.ErrNotYourTurn},
		{rooms.ErrInvalidPlay, protocol.ErrInvalidPlay},
		{rooms.ErrInvalidPass, protocol.ErrInvalidPass},
		{rooms.ErrStaleRoomRevision, protocol.ErrStaleRoomRevision},
		{rooms.ErrStaleGameRevision, protocol.ErrStaleGameRevision},
		{rooms.ErrGameMismatch, protocol.ErrGameMismatch},
		{rooms.ErrCommandIDConflict, protocol.ErrCommandIDConflict},
		{rooms.ErrInvalidCommand, protocol.ErrInvalidMessage},
	} {
		if errors.Is(err, mapping.err) {
			return mapping.code
		}
	}
	return protocol.ErrInternal
}

// mutationReason reports why an invalid_play was rejected. Every other code
// has no reason.
func mutationReason(code protocol.ErrorCode, err error) *protocol.Reason {
	var rejection *game.Rejection
	if code != protocol.ErrInvalidPlay || !errors.As(err, &rejection) {
		return nil
	}
	for _, mapping := range []struct {
		reason game.Reason
		wire   protocol.Reason
	}{
		{game.ReasonAlreadyPassed, protocol.ReasonAlreadyPassed},
		{game.ReasonInvalidCardCount, protocol.ReasonInvalidCardCount},
		{game.ReasonTripletsDisabled, protocol.ReasonTripletsDisabled},
		{game.ReasonNotACombination, protocol.ReasonNotACombination},
		{game.ReasonCardNotInHand, protocol.ReasonCardNotInHand},
		{game.ReasonMissingThreeOfDiamonds, protocol.ReasonMissingThreeOfDiamonds},
		{game.ReasonCardCountMismatch, protocol.ReasonCardCountMismatch},
		{game.ReasonDoesNotBeat, protocol.ReasonDoesNotBeat},
	} {
		if rejection.Reason == mapping.reason {
			return &mapping.wire
		}
	}
	return nil
}

func (c *connection) writeLoop() {
	s := c.server
	for {
		select {
		case <-c.done:
			return
		case message := <-c.queue:
			s.mu.Lock()
			terminal := c.departing && message.terminal && message.closeCode == websocket.CloseNormalClosure
			valid := !c.ending && !s.stopping && (terminal || (!c.departing && (!c.authenticated || s.active[c.claim.Identity()] == c)))
			if valid && !terminal && c.authenticated && message.closeCode != protocol.CloseInvalidSession {
				if _, err := s.manager.ViewConnection(c.claim); err != nil {
					c.rejectLocked(nil, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonInvalidSession)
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
				code, reason := message.closeCode, message.reason
				if err != nil {
					reason = reasonWriteError
				}
				if code == 0 {
					code = websocket.CloseGoingAway
				}
				s.mu.Lock()
				s.endLocked(c, code, reason)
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
				c.rejectLocked(nil, nil, protocol.ErrInvalidSession, protocol.CloseInvalidSession, reasonAuthTimeout)
			}
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	case <-c.authReady:
	}
	ticker := time.NewTicker(s.options.HeartbeatInterval)
	defer ticker.Stop()
	var sequence uint64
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
		case <-deadline:
			s.mu.Lock()
			// A satisfied heartbeat clears the pending payload before its deadline.
			if c.heartbeatPending != "" {
				s.endLocked(c, websocket.CloseGoingAway, reasonHeartbeatTimeout)
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			deadline = nil
		case <-ticker.C:
			s.mu.Lock()
			if c.heartbeatPending != "" {
				s.mu.Unlock()
				continue
			}
			sequence++
			payload := strconv.FormatUint(sequence, 10)
			// Heartbeats share the FIFO queue with all other application output.
			if !s.enqueueLocked(c, output{value: protocol.Heartbeat{Envelope: protocol.Envelope{Version: protocol.Version, Type: protocol.TypeHeartbeat}, Payload: payload}}) {
				s.mu.Unlock()
				return
			}
			c.heartbeatPending = payload
			c.heartbeatExpires = time.Now().Add(s.options.HeartbeatTimeout)
			s.mu.Unlock()
			if timer != nil {
				timer.Stop()
			}
			timer = time.NewTimer(s.options.HeartbeatTimeout)
			deadline = timer.C
		}
	}
}
