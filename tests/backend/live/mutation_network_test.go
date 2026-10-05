package live_test

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"github.com/gorilla/websocket"
)

func TestMutationQueueOverflowPublishesCommittedStateBeforeCleanup(t *testing.T) {
	m, sessions := room(t, 2)
	sockets, err := live.New(m, live.Options{WriteTimeout: 2 * time.Second})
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
	before, _ := authenticate(t, peer, sessions[1].Token)
	event(t, stalled, "room_updated")
	gate.arm()
	raw, _ := intent("sync_state", "")
	send(t, stalled, raw)
	select {
	case <-gate.entered:
	case <-time.After(readBudget):
		t.Fatal("application writer did not reach external network gate")
	}
	// The blocked result has one snapshot pending. Fifteen more read pairs
	// leave 31 queued messages. A mutation's result/event pair must overflow
	// the 32-message bound during delivery, rather than during preceding reads.
	// Same-socket FIFO guarantees fill completion without timing assumptions.
	for range 15 {
		raw, _ = intent("sync_state", "")
		send(t, stalled, raw)
	}
	raw, mutationID := intent("set_ready", roomFields(before.RoomRevision, `,"ready":true`))
	start := time.Now()
	must(t, stalled.WriteMessage(websocket.TextMessage, []byte(raw)))
	changed, encoded := event(t, peer, "room_updated")
	privatePayload(t, encoded, nil, sessions)
	want := before
	want.RoomRevision++
	want.Members = append(want.Members[:0:0], before.Members...)
	want.Members[0].Ready = true
	if !reflect.DeepEqual(changed, want) {
		t.Fatalf("cleanup overtook or replaced committed mutation: %+v, want %+v", changed, want)
	}
	disconnected, encoded := event(t, peer, "room_updated")
	privatePayload(t, encoded, nil, sessions)
	want.RoomRevision++
	want.Members[0].Connected = false
	if !reflect.DeepEqual(disconnected, want) {
		t.Fatalf("overflow cleanup lost readiness or emitted wrong revision: %+v, want %+v", disconnected, want)
	}
	if time.Since(start) >= time.Second {
		t.Fatal("mutation queue overflow waited for network write timeout")
	}
	// Healthy clients retain command access, and no third cleanup transition
	// or delayed older mutation may leak into their output stream.
	p := &commandPeers{m: m, sessions: sessions, clients: []*websocket.Conn{nil, peer}, states: []protocol.RoomState{{}, disconnected}}
	p.unchanged(t)
	p.mutate(t, 1, "set_ready", roomFields(disconnected.RoomRevision, `,"ready":true`), "room_updated")
	p.unchanged(t)
	// The actor never received its queued mutation result. Reconnect after a
	// newer peer mutation and recover the committed original intent.
	replacement := dial(t, url, nil)
	current, _ := authenticate(t, replacement, sessions[0].Token)
	p.clients[0], p.states[0] = replacement, current
	p.states[1], _ = event(t, peer, "room_updated")
	send(t, replacement, raw)
	r := intentResult(t, replacement, "accepted", "", mutationID, sessions)
	checkContext(t, r, changed) // original pre-disconnect result, not current revision.
	recovered, encoded := event(t, replacement, "state_snapshot")
	privatePayload(t, encoded, nil, sessions)
	if !reflect.DeepEqual(recovered, current) {
		t.Fatal("uncertain delivery retry lost current authority")
	}
	p.unchanged(t)
}
