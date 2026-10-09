package live_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

const commandID = "11111111-1111-4111-8111-111111111111"
const readBudget = 2 * time.Second

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func room(t *testing.T, count int) (*rooms.Manager, []rooms.Session) {
	t.Helper()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil }})
	host, err := m.CreateSession(" Åda 🐾 ")
	must(t, err)
	sessions := []rooms.Session{host}
	for i := 1; i < count; i++ {
		s, err := m.JoinSession(host.Identity.RoomCode, "Guest")
		must(t, err)
		sessions = append(sessions, s)
	}
	return m, sessions
}

func serve(t *testing.T, m *rooms.Manager, options live.Options) string {
	t.Helper()
	sockets, err := live.New(m, options)
	must(t, err)
	httpServer := httptest.NewServer(sockets)
	t.Cleanup(func() { must(t, sockets.Close()); httpServer.Close() })
	return "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/ws"
}

func dial(t *testing.T, url string, headers http.Header) *websocket.Conn {
	t.Helper()
	c, response, err := websocket.DefaultDialer.Dial(url, headers)
	if response != nil {
		response.Body.Close()
	}
	must(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func send(t *testing.T, c *websocket.Conn, raw string) {
	t.Helper()
	must(t, c.SetWriteDeadline(time.Now().Add(readBudget)))
	must(t, c.WriteMessage(websocket.TextMessage, []byte(raw)))
}

func command(kind string, fields string) string {
	return `{"version":2,"type":"` + kind + `","command_id":"` + commandID + `"` + fields + `}`
}

func read(t *testing.T, c *websocket.Conn) (map[string]json.RawMessage, []byte) {
	t.Helper()
	must(t, c.SetReadDeadline(time.Now().Add(readBudget)))
	kind, raw, err := c.ReadMessage()
	must(t, err)
	if kind != websocket.TextMessage {
		t.Fatalf("application output has frame type %d", kind)
	}
	var envelope map[string]json.RawMessage
	must(t, json.Unmarshal(raw, &envelope))
	if string(envelope["version"]) != "2" {
		t.Fatalf("output missing version 2: %s", raw)
	}
	return envelope, raw
}

func result(t *testing.T, c *websocket.Conn, status string, code protocol.ErrorCode, correlation *string, allowUncorrelated ...bool) protocol.CommandResult {
	t.Helper()
	fields, raw := read(t, c)
	return checkResult(t, fields, raw, status, code, correlation, allowUncorrelated...)
}

func checkResult(t *testing.T, fields map[string]json.RawMessage, raw []byte, status string, code protocol.ErrorCode, correlation *string, allowUncorrelated ...bool) protocol.CommandResult {
	t.Helper()
	for _, field := range []string{"type", "command_id", "status", "room_code", "room_revision", "game_id", "game_revision", "error"} {
		if _, ok := fields[field]; !ok {
			t.Fatalf("result omitted required %s: %s", field, raw)
		}
	}
	var r protocol.CommandResult
	must(t, json.Unmarshal(raw, &r))
	correlated := reflect.DeepEqual(r.CommandID, correlation) || (len(allowUncorrelated) > 0 && allowUncorrelated[0] && r.CommandID == nil)
	if r.Type != "command_result" || r.Status != status || !correlated {
		t.Fatalf("unexpected result: %s", raw)
	}
	if code == "" {
		if r.Error != nil {
			t.Fatalf("accepted result has error: %s", raw)
		}
	} else if r.Error == nil || r.Error.Code != code || r.Error.Message == "" {
		t.Fatalf("want error %s, got %s", code, raw)
	}
	if r.Error != nil && code != protocol.ErrInvalidPlay {
		// reason is always serialized and is null outside invalid_play.
		var wire struct {
			Error map[string]json.RawMessage `json:"error"`
		}
		must(t, json.Unmarshal(raw, &wire))
		if reason, ok := wire.Error["reason"]; !ok || string(reason) != "null" {
			t.Fatalf("%s error reason = %s (present %t), want null: %s", code, reason, ok, raw)
		}
	}
	return r
}

func id() *string { value := commandID; return &value }

func event(t *testing.T, c *websocket.Conn, kind string) (protocol.RoomState, []byte) {
	t.Helper()
	_, raw := read(t, c)
	var e protocol.StateEvent
	must(t, json.Unmarshal(raw, &e))
	if e.Type != kind {
		t.Fatalf("want next event %s, got %s", kind, raw)
	}
	var shape struct {
		State map[string]json.RawMessage `json:"state"`
	}
	must(t, json.Unmarshal(raw, &shape))
	for _, field := range []string{"room_code", "host_id", "self_player_id", "members", "rules", "started", "room_revision", "game"} {
		if _, ok := shape.State[field]; !ok {
			t.Fatalf("state omitted required %s: %s", field, raw)
		}
	}
	return e.State, raw
}

func recovery(t *testing.T, c *websocket.Conn) (protocol.RoomState, []byte) {
	t.Helper()
	r := result(t, c, "accepted", "", id())
	state, raw := event(t, c, "state_snapshot")
	if r.RoomCode == nil || *r.RoomCode != state.RoomCode || r.RoomRevision == nil || *r.RoomRevision != state.RoomRevision {
		t.Fatalf("result and following snapshot have different room context: %+v / %+v", r, state)
	}
	if state.Game == nil {
		if r.GameID != nil || r.GameRevision != nil {
			t.Fatal("lobby result invented game context")
		}
	} else if r.GameID == nil || *r.GameID != state.Game.GameID || r.GameRevision == nil || *r.GameRevision != state.Game.GameRevision {
		t.Fatal("game result and snapshot have different game context")
	}
	return state, raw
}

func authenticate(t *testing.T, c *websocket.Conn, token string) (protocol.RoomState, []byte) {
	t.Helper()
	encoded, err := json.Marshal(token)
	must(t, err)
	send(t, c, command("authenticate", `,"session_token":`+string(encoded)))
	return recovery(t, c)
}

func syncState(t *testing.T, c *websocket.Conn) protocol.RoomState {
	t.Helper()
	send(t, c, command("sync_state", ""))
	s, _ := recovery(t, c)
	return s
}

func closed(t *testing.T, c *websocket.Conn, code int) {
	t.Helper()
	must(t, c.SetReadDeadline(time.Now().Add(readBudget)))
	_, _, err := c.ReadMessage()
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != code {
		t.Fatalf("want close %d, got %v", code, err)
	}
}

func invalidSession(t *testing.T, c *websocket.Conn, correlation *string, secrets []string) {
	t.Helper()
	fields, raw := read(t, c)
	r := checkResult(t, fields, raw, "rejected", protocol.ErrInvalidSession, correlation)
	if r.RoomCode != nil || r.RoomRevision != nil || r.GameID != nil || r.GameRevision != nil {
		t.Fatalf("invalid session disclosed membership context: %+v", r)
	}
	for _, secret := range secrets {
		if secret != "" && strings.Contains(string(raw), secret) {
			t.Fatal("invalid session error disclosed credential or membership")
		}
	}
	privatePayload(t, raw, nil, nil)
	if _, ok := fields["state"]; ok {
		t.Fatal("invalid session result exposed state")
	}
	closed(t, c, 4003)
}

// Inspect the complete network payload, so an accidental additional hidden
// field cannot escape the typed DTO assertions.
func privatePayload(t *testing.T, raw []byte, own []protocol.Card, sessions []rooms.Session) {
	t.Helper()
	for _, s := range sessions {
		digest := sha256.Sum256([]byte(s.Token))
		digestJSON, err := json.Marshal(digest)
		must(t, err)
		for _, forbidden := range []string{s.Token, string(digestJSON), hex.EncodeToString(digest[:]), base64.StdEncoding.EncodeToString(digest[:]), base64.RawURLEncoding.EncodeToString(digest[:])} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatal("network snapshot disclosed a credential or digest")
			}
		}
	}
	var tree any
	must(t, json.Unmarshal(raw, &tree))
	want, got := map[protocol.Card]int{}, map[protocol.Card]int{}
	for _, c := range own {
		want[c]++
	}
	var walk func(any)
	walk = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			rank, rankOK := value["rank"].(float64)
			suit, suitOK := value["suit"].(float64)
			if rankOK && suitOK {
				got[protocol.Card{Rank: cards.Rank(rank), Suit: cards.Suit(suit)}]++
			}
			for _, child := range value {
				walk(child)
			}
		case []any:
			for _, child := range value {
				walk(child)
			}
		}
	}
	walk(tree)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("complete network snapshot contains hidden/extra cards or omits own cards")
	}
}

func lookup(t *testing.T, m *rooms.Manager, code string) rooms.Snapshot {
	t.Helper()
	s, err := m.Lookup(code)
	must(t, err)
	return s
}
