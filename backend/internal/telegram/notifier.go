package telegram

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"sync"
	"time"

	"big2online/backend/internal/rooms"
)

const (
	maxCards      = 8
	maxFinalEdits = 256
	lobbyDelay    = 500 * time.Millisecond
)

// Notifier owns the bindings and a single pending edit per message. Its lock
// protects scheduling only. Workers never hold it across HTTP or call rooms.
type Notifier struct {
	client      *Client
	bot, app    string
	ctx         context.Context
	cancel      context.CancelFunc
	workers     sync.WaitGroup
	mu          sync.Mutex
	tables      map[string][]*cardEdit
	messages    map[string]*cardEdit
	pending     editQueue
	finals      int
	pausedUntil time.Time
	wake        chan struct{}
	// A bounded digest history filters redeliveries after removal without retaining message IDs.
	retired     [maxFinalEdits][32]byte
	nextRetired int
}

type cardEdit struct {
	id       string
	state    rooms.TableState
	due      time.Time
	attempts int
	busy     bool
	evicted  bool
	index    int // heap index, -1 when idle or in flight
}

func NewNotifier(client *Client, bot, app string) *Notifier {
	ctx, cancel := context.WithCancel(context.Background())
	n := &Notifier{
		client: client, bot: bot, app: app, ctx: ctx, cancel: cancel,
		tables: make(map[string][]*cardEdit), messages: make(map[string]*cardEdit),
		wake: make(chan struct{}, 1),
	}
	for range 4 {
		n.workers.Go(n.run)
	}
	return n
}

func (n *Notifier) Close() {
	n.cancel()
	n.workers.Wait()
}

func validInstance(instance string) bool {
	return len(instance) == 26 && strings.Trim(instance, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

func (n *Notifier) Bind(manager *rooms.Manager, chosen ChosenInlineResult) {
	result, ok := strings.CutPrefix(chosen.ResultID, "invite_")
	code, instance, split := strings.Cut(result, "_")
	if !ok || !split || !validInstance(instance) || strings.TrimSpace(chosen.MessageID) == "" {
		return
	}
	manager.ObserveTable(code, instance, func(state rooms.TableState) {
		n.bind(chosen.MessageID, state)
	}, n.changed)
}

func (n *Notifier) bind(id string, state rooms.TableState) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ctx.Err() != nil || n.messages[id] != nil || slices.Contains(n.retired[:], sha256.Sum256([]byte(id))) {
		return
	}
	if state.Closed {
		if n.finals >= maxFinalEdits {
			return
		}
		n.finals++
	} else if cards := n.tables[state.Instance]; len(cards) == maxCards {
		n.remove(cards[0])
	}
	card := &cardEdit{id: id, state: state, index: -1}
	n.messages[id] = card
	if !state.Closed {
		n.tables[state.Instance] = append(n.tables[state.Instance], card)
	}
	n.schedule(card, time.Now())
}

func (n *Notifier) changed(state rooms.TableState) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ctx.Err() != nil {
		return
	}
	cards := n.tables[state.Instance]
	due := time.Now()
	if state.Closed {
		delete(n.tables, state.Instance)
	} else if !state.Started {
		due = due.Add(lobbyDelay)
	}
	for _, card := range cards {
		if card.state == state {
			continue
		}
		if state.Closed {
			if n.finals >= maxFinalEdits {
				n.remove(card)
				continue
			}
			n.finals++
		}
		card.state = state
		card.attempts = 0
		n.schedule(card, due)
	}
}

func (n *Notifier) remove(card *cardEdit) {
	if card.index >= 0 {
		heap.Remove(&n.pending, card.index)
	}
	if card.busy {
		// Keep the ID reserved until the worker returns, even if the
		// bounded redelivery history turns over during this request.
		card.evicted = true
	} else {
		n.retire(card.id)
	}
	if card.state.Closed {
		n.finals--
		return
	}
	key := card.state.Instance
	cards := n.tables[key]
	if i := slices.Index(cards, card); i >= 0 {
		cards = slices.Delete(cards, i, i+1)
		if len(cards) == 0 {
			delete(n.tables, key)
		} else {
			n.tables[key] = cards
		}
	}
}

func (n *Notifier) retire(id string) {
	delete(n.messages, id)
	n.retired[n.nextRetired] = sha256.Sum256([]byte(id))
	n.nextRetired = (n.nextRetired + 1) % len(n.retired)
}

func (n *Notifier) signal() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *Notifier) schedule(card *cardEdit, due time.Time) {
	card.due = due
	if card.busy {
		return
	}
	if card.index < 0 {
		heap.Push(&n.pending, card)
	} else {
		heap.Fix(&n.pending, card.index)
	}
	n.signal()
}

func (n *Notifier) run() {
	for n.ctx.Err() == nil {
		n.mu.Lock()
		if len(n.pending) == 0 {
			n.mu.Unlock()
			select {
			case <-n.ctx.Done():
				return
			case <-n.wake:
			}
			continue
		}
		card := n.pending[0]
		due := card.due
		if n.pausedUntil.After(due) {
			due = n.pausedUntil
		}
		if wait := time.Until(due); wait > 0 {
			n.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-n.ctx.Done():
				timer.Stop()
				return
			case <-n.wake:
				timer.Stop()
			case <-timer.C:
			}
			continue
		}
		heap.Pop(&n.pending)
		card.busy = true
		card.attempts++
		state := card.state
		if len(n.pending) > 0 {
			n.signal()
		}
		n.mu.Unlock()

		edit := renderEdit(card.id, state, DirectLink(n.bot, n.app, state.Code))
		result := n.client.editMessageText(n.ctx, edit)
		n.finish(card, result)
	}
}

func (n *Notifier) finish(card *cardEdit, result editResult) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	if until := now.Add(result.pause); result.pause > 0 && until.After(n.pausedUntil) {
		n.pausedUntil = until
	}
	if card.evicted {
		n.retire(card.id)
		return
	}
	card.busy = false
	switch {
	case result.invalid:
		n.remove(card)
	case card.attempts == 0: // a newer state replaced the in-flight content
		n.schedule(card, card.due)
	case result.retry && card.attempts < 3:
		delay := time.Second
		if card.attempts == 2 {
			delay = 3 * time.Second
		}
		if result.pause > 0 {
			delay = result.pause
		}
		n.schedule(card, now.Add(delay))
	case card.state.Closed:
		n.remove(card)
	}
}

// Keep delayed work ordered without spawning a timer or goroutine per card.
type editQueue []*cardEdit

func (q editQueue) Len() int           { return len(q) }
func (q editQueue) Less(i, j int) bool { return q[i].due.Before(q[j].due) }
func (q editQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i]; q[i].index = i; q[j].index = j }
func (q *editQueue) Push(value any) {
	card := value.(*cardEdit)
	card.index = len(*q)
	*q = append(*q, card)
}
func (q *editQueue) Pop() any {
	last := len(*q) - 1
	card := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	card.index = -1
	return card
}
