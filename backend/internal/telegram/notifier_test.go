package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"big2online/backend/internal/rooms"
)

type editTransport func(context.Context, editPayload) (int, string)

func (f editTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	var edit editPayload
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
		return nil, err
	}
	status, body := f(r.Context(), edit)
	if status == 0 {
		return nil, context.DeadlineExceeded
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func testNotifier(t *testing.T, transport editTransport) *Notifier {
	t.Helper()
	c, err := NewClient("test", ClientOptions{HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	return NewNotifier(c, "bot", "app")
}

func TestEditRetryPolicy(t *testing.T) {
	for _, tc := range []struct {
		status   int
		body     string
		attempts int
		removed  bool
	}{
		{400, `{"description":"Bad Request: message is not modified"}`, 1, false},
		{400, `{"description":"Bad Request: MESSAGE_ID_INVALID"}`, 1, true},
		{400, `{"description":"Bad Request: message to edit not found"}`, 1, true},
		{400, `{"description":"Bad Request: message can't be edited"}`, 1, true},
		{400, `{"description":"Bad Request: invalid markup"}`, 1, false},
		{503, "unavailable", 3, false},
		{0, "timeout", 3, false},
		{429, `{"parameters":{"retry_after":2}}`, 3, false},
	} {
		t.Run(fmt.Sprint(tc.status, tc.body), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var times []time.Time
				n := testNotifier(t, func(ctx context.Context, e editPayload) (int, string) {
					times = append(times, time.Now())
					return tc.status, tc.body
				})
				defer n.Close()
				state := rooms.TableState{Instance: "test", Winner: -1}
				n.bind("a", state)
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if len(times) != tc.attempts || (n.messages["a"] == nil) != tc.removed {
					t.Fatalf("times %v, bindings %v", times, n.messages)
				}
				if tc.attempts == 3 {
					first := time.Second
					if tc.status == 429 {
						first = 2 * time.Second
					}
					if times[1].Sub(times[0]) != first || times[2].Sub(times[0]) != 4*time.Second {
						t.Fatalf("retry times %v", times)
					}
				}
				state.Started = true
				n.changed(state)
				synctest.Wait()
				if !tc.removed && len(times) != tc.attempts+1 || tc.removed && len(times) != tc.attempts {
					t.Fatalf("subsequent transition %v", times)
				}
			})
		})
	}
}

func TestGlobalPauseAndLatestEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		edits := make(chan editPayload, 10)
		n := testNotifier(t, func(ctx context.Context, e editPayload) (int, string) {
			edits <- e
			if !strings.Contains(e.Text, "ended") {
				return 429, `{"parameters":{"retry_after":5}}`
			}
			return 200, `{"ok":true}`
		})
		defer n.Close()
		state := rooms.TableState{Instance: "one", Winner: -1}
		n.bind("first", state)
		synctest.Wait()
		<-edits
		state.Started = true
		n.changed(state)
		state.Closed = true
		n.changed(state)
		n.bind("second", rooms.TableState{Closed: true, Instance: "two"})
		time.Sleep(5*time.Second - time.Millisecond)
		synctest.Wait()
		if len(edits) != 0 {
			t.Fatal("bypassed global pause")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(edits) != 2 || len(n.messages) != 0 || len(n.tables) != 0 || n.finals != 0 {
			t.Fatalf("edits %d, retained cards %v", len(edits), n.messages)
		}
		for range 2 {
			if !strings.Contains((<-edits).Text, "ended") {
				t.Fatal("sent stale state")
			}
		}
	})
}

func TestSlowEditsAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan editPayload, 16)
		release := make(chan struct{})
		n := testNotifier(t, func(ctx context.Context, e editPayload) (int, string) {
			started <- e
			select {
			case <-ctx.Done():
			case <-release:
			}
			return 200, `{"ok":true}`
		})
		defer n.Close()
		state := rooms.TableState{Instance: "one", Winner: -1}
		n.bind("first", state)
		synctest.Wait()
		state.Started = true
		n.changed(state)
		state.Winner = 0
		state.Count = 1
		state.Seats[0] = rooms.PublicSeat{Name: "Luna", Bot: true}
		n.changed(state)
		synctest.Wait()
		if len(started) != 1 {
			t.Fatalf("concurrent edit for one message")
		}
		<-started
		release <- struct{}{}
		synctest.Wait()
		if len(started) != 1 || !strings.HasSuffix((<-started).Text, "Winner: Luna (bot)") {
			t.Fatal("lost newest state")
		}
		for i := range maxFinalEdits + 1 {
			n.bind(fmt.Sprint(i), rooms.TableState{Closed: true})
		}
		synctest.Wait()
		if len(started) != 3 || n.finals != maxFinalEdits {
			t.Fatalf("workers or capacity exceeded: %d %d", len(started), n.finals)
		}
		// All workers are waiting for the HTTP request context to be canceled.
	})
}

func TestBindingsExpiryAndCodeReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		edits := make(chan editPayload, 32)
		n := testNotifier(t, func(ctx context.Context, e editPayload) (int, string) { edits <- e; return 200, `{"ok":true}` })
		defer n.Close()
		m := rooms.New(rooms.Options{GenerateCode: func() (string, error) { return "ABCDEF", nil }})
		create := func(name string) string {
			lobby, err := m.CreateTelegramInlineLobby(42, name)
			if err != nil {
				t.Fatal(err)
			}
			return "invite_ABCDEF_" + lobby.Room.Instance
		}
		result := create("Ada")
		bind := func(id string) { n.Bind(m, ChosenInlineResult{ResultID: result, MessageID: id}) }
		for i := range 8 {
			bind(fmt.Sprint(i))
		}
		synctest.Wait()
		bind("0")
		bind("8")
		synctest.Wait()
		if len(edits) != 9 || n.messages["0"] != nil || len(n.messages) != 8 {
			t.Fatal("duplicate or eviction policy")
		}
		for range 9 {
			<-edits
		}
		for i := range 2 {
			if err := m.Join("ABCDEF", fmt.Sprint(i), "guest"); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(499 * time.Millisecond)
		synctest.Wait()
		if len(edits) != 0 {
			t.Fatal("lobby edited early")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(edits) != 8 {
			t.Fatalf("coalesced edits %d", len(edits))
		}
		for range 8 {
			e := <-edits
			if e.MessageID == "0" || !strings.Contains(e.Text, "3/4 players") {
				t.Fatalf("unexpected edit %+v", e)
			}
		}
		time.Sleep(31 * time.Minute)
		if len(m.ExpireIdle()) != 1 {
			t.Fatal("expected expiry")
		}
		synctest.Wait()
		if len(edits) != 8 || len(n.messages) != 0 || len(n.tables) != 0 {
			t.Fatal("expiry cleanup")
		}
		for range 8 {
			if !strings.Contains((<-edits).Text, "ended") {
				t.Fatal("missing final edit")
			}
		}
		next := create("New roster")
		bind("stale")
		synctest.Wait()
		if len(edits) != 0 || next == result {
			t.Fatal("stale feedback reached reused room")
		}
		result = next
		bind("fresh")
		synctest.Wait()
		if len(edits) != 1 || !strings.Contains((<-edits).Text, "New roster") {
			t.Fatal("new room feedback missing")
		}
	})
}

func TestEvictionWhileEditing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		requests := make(chan struct{}, 4)
		n := testNotifier(t, func(ctx context.Context, e editPayload) (int, string) {
			if e.MessageID == "slow" {
				requests <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return 200, `{"ok":true}`
		})
		defer n.Close()
		state := rooms.TableState{Instance: "one", Winner: -1}
		n.bind("slow", state)
		synctest.Wait()
		// Evict the busy card and turn over the bounded redelivery history.
		for i := range maxCards + len(n.retired) {
			n.bind(fmt.Sprint(i), state)
		}
		n.bind("slow", state)
		synctest.Wait()
		if len(requests) != 1 {
			t.Fatal("duplicate started while evicted edit still in flight")
		}
		close(release)
		synctest.Wait()
		if n.messages["slow"] != nil {
			t.Fatal("evicted card remained bound")
		}
	})
}
