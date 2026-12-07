package live_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

// logSink is a log destination that is safe to read while the server writes.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *logSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *logSink) logger() *slog.Logger { return slog.New(slog.NewJSONHandler(s, nil)) }

type record map[string]any

func (r record) msg() string { s, _ := r["msg"].(string); return s }

func (r record) str(t *testing.T, key string) string {
	t.Helper()
	s, ok := r[key].(string)
	if !ok {
		t.Fatalf("%s: %q is not a string: %v", r.msg(), key, r[key])
	}
	return s
}

func (r record) flag(t *testing.T, key string) bool {
	t.Helper()
	b, ok := r[key].(bool)
	if !ok {
		t.Fatalf("%s: %q is not a bool: %v", r.msg(), key, r[key])
	}
	return b
}

// num requires a JSON integer, not a float or a string.
func (r record) num(t *testing.T, key string) int64 {
	t.Helper()
	n, ok := r[key].(json.Number)
	if !ok {
		t.Fatalf("%s: %q is not a number: %v", r.msg(), key, r[key])
	}
	v, err := n.Int64()
	if err != nil {
		t.Fatalf("%s: %q is not an integer: %v", r.msg(), key, n)
	}
	return v
}

func (s *logSink) records(t *testing.T) []record {
	t.Helper()
	var out []record
	for _, line := range strings.Split(strings.TrimSpace(s.String()), "\n") {
		if line == "" {
			continue
		}
		d := json.NewDecoder(strings.NewReader(line))
		d.UseNumber()
		var r record
		if err := d.Decode(&r); err != nil {
			t.Fatalf("log line is not a JSON object: %q", line)
		}
		out = append(out, r)
	}
	return out
}

// waitForLog polls until done accepts the current records. Connection-closed
// lines are written after the handler exits, so there is nothing to wait on
// except the log itself.
func waitForLog(t *testing.T, s *logSink, what string, done func([]record) bool) []record {
	t.Helper()
	deadline := time.Now().Add(3 * readBudget)
	for {
		records := s.records(t)
		if done(records) {
			return records
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; log so far:\n%s", what, s.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func where(records []record, keep func(record) bool) []record {
	var out []record
	for _, r := range records {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

func register(t *testing.T, server *httptest.Server, path, body string) map[string]string {
	t.Helper()
	response, err := http.Post(server.URL+path, "application/json", strings.NewReader(body))
	must(t, err)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	must(t, err)
	var fields map[string]any
	must(t, json.Unmarshal(raw, &fields))
	out := map[string]string{}
	for k, v := range fields {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func registrationBody(kind, extra string) string {
	return `{"version":3,"type":"` + kind + `","command_id":"` + commandID + `"` + extra + `}`
}

func closeCleanly(c *websocket.Conn) {
	_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(readBudget))
	c.Close()
}

func TestObservabilityTracesAGameByRoomCodeWithoutPrivateData(t *testing.T) {
	deck, hands, plays := winningDeck()
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return deck, nil }})
	sink := &logSink{}
	sockets, err := live.New(m, live.Options{Logger: sink.logger()})
	must(t, err)
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"

	// Registration goes over HTTP: those lines are produced only by the handlers.
	names := []string{"Zephyrine", "Quillon", "Marisol", "Bartholomew"}
	created := register(t, server, "/rooms", registrationBody("create_room", `,"display_name":"`+names[0]+`"`))
	code := created["room_code"]
	sessions := []rooms.Session{{Token: created["session_token"], Identity: rooms.Identity{RoomCode: code, PlayerID: created["player_id"]}}}
	for _, name := range names[1:] {
		joined := register(t, server, "/rooms/join", registrationBody("join_room", `,"room_code":"`+code+`","display_name":"`+name+`"`))
		sessions = append(sessions, rooms.Session{Token: joined["session_token"], Identity: rooms.Identity{RoomCode: code, PlayerID: joined["player_id"]}})
	}
	register(t, server, "/rooms/join", registrationBody("join_room", `,"room_code":"ZZZZZZ","display_name":"Ottoline"`))

	// An anonymous socket with a bogus credential: closed, one line in total.
	const bogusToken = "bogus-credential-0123456789"
	anonymous := dial(t, url, nil)
	send(t, anonymous, command("authenticate", `,"session_token":"`+bogusToken+`"`))
	invalidSession(t, anonymous, id(), nil)

	p := connectCommands(t, m, sessions, url)
	p.hands = hands
	p.mutate(t, 0, "set_rules", roomFields(p.states[0].RoomRevision, `,"rules":{"allow_triplets":true}`), "room_updated")
	for i := range sessions {
		p.mutate(t, i, "set_ready", roomFields(p.states[i].RoomRevision, `,"ready":true`), "room_updated")
	}
	p.mutate(t, 0, "start_game", roomFields(p.states[0].RoomRevision, ""), "game_started")

	// Replacement: a second socket for a live player takes over from the first.
	replaced := p.clients[0]
	p.clients[0] = dial(t, url, nil)
	p.states[0], _ = authenticate(t, p.clients[0], sessions[0].Token)
	closed(t, replaced, 4001)

	// One INFO rejection (a private card played out of turn) and one WARN one.
	outOfTurn, err := json.Marshal([]protocol.Card{hands[1][0]})
	must(t, err)
	p.reject(t, 1, "play", gameFields(p.states[1], `,"cards":`+string(outOfTurn)), protocol.ErrNotYourTurn, false)
	p.reject(t, 1, "frobnicate", "", protocol.ErrUnknownCommand, false)

	// A normal close followed by a reconnect with the same credential.
	closeCleanly(p.clients[3])
	p.clients[3] = nil
	for i := 0; i < 3; i++ {
		p.states[i], _ = event(t, p.clients[i], "room_updated")
	}
	p.clients[3] = dial(t, url, nil)
	p.states[3], _ = authenticate(t, p.clients[3], sessions[3].Token)
	for i := 0; i < 3; i++ {
		p.states[i], _ = event(t, p.clients[i], "room_updated")
	}

	allPlays := slices.Clone(plays)
	for n, play := range plays {
		encoded, err := json.Marshal(play)
		must(t, err)
		p.public = slices.Clone(play)
		p.hands[0] = p.hands[0][len(play):]
		p.mutate(t, 0, "play", gameFields(p.states[0], `,"cards":`+string(encoded)), "state_updated")
		if n == len(plays)-1 {
			break
		}
		for actor := 1; actor <= 3; actor++ {
			if actor == 3 {
				p.public = nil
			}
			p.mutate(t, actor, "pass", gameFields(p.states[actor], ""), "state_updated")
		}
	}
	allPlays = append(allPlays, playOutRemainingSeats(t, p)...)
	finalRev := p.states[0].Game.GameRevision

	// Connections: 4 initial + anonymous + reconnect + replacement.
	for _, c := range p.clients {
		closeCleanly(c)
	}
	const connections = 7
	records := waitForLog(t, sink, "a connection closed line per socket", func(rs []record) bool {
		return len(where(rs, func(r record) bool { return r.msg() == "connection closed" })) == connections
	})

	trace := where(records, func(r record) bool { return r["room_code"] == code })
	checkGameTrace(t, trace, sessions, allPlays, finalRev)
	checkConnections(t, records, trace, sessions)
	checkRejections(t, records, trace, sessions)
	checkNoPrivateData(t, sink.String(), records, sessions, names, bogusToken, allPlays)

	// The unknown-room registration is the only registration failure.
	failed := where(records, func(r record) bool { return r.msg() == "registration rejected" })
	if len(failed) != 1 || failed[0]["level"] != "INFO" || failed[0].str(t, "route") != "join_room" ||
		failed[0].str(t, "error") != "room_not_found" || failed[0].str(t, "room_code") != "ZZZZZZ" {
		t.Fatalf("want one INFO registration rejected for the unknown room, got %v", failed)
	}
}

// AC9: the room's lines read as a story, and AC1 fields hold on the lines the
// story is made of.
func checkGameTrace(t *testing.T, trace []record, sessions []rooms.Session, plays [][]protocol.Card, finalRev int64) {
	t.Helper()
	isPlayOrPass := func(r record) bool {
		return r.msg() == "command accepted" && (r["command"] == "play" || r["command"] == "pass")
	}
	var story []record
	for _, r := range trace {
		switch {
		case r.msg() == "room created", r.msg() == "room joined", r.msg() == "player connected",
			r.msg() == "game started", r.msg() == "game completed", isPlayOrPass(r):
			story = append(story, r)
		}
	}
	var names []string
	for _, r := range story {
		names = append(names, r.msg())
	}
	// Prefix: created, 3 joined, 4 connected, started. Then the two mid-game
	// connections (replacement and reconnect) may land anywhere before the
	// nine play/pass lines and completion.
	prefix := []string{"room created", "room joined", "room joined", "room joined", "player connected", "player connected", "player connected", "player connected", "game started"}
	if len(names) < len(prefix) || !slices.Equal(names[:len(prefix)], prefix) {
		t.Fatalf("room trace starts %v, want %v", names, prefix)
	}
	var rest []string
	midGame := 0
	for _, name := range names[len(prefix):] {
		if name == "player connected" {
			midGame++
			continue
		}
		rest = append(rest, name)
	}
	want := append(slices.Repeat([]string{"command accepted"}, int(finalRev-1)), "game completed")
	if midGame != 2 || !slices.Equal(rest, want) {
		t.Fatalf("after game started: %d mid-game connections and %v, want 2 and %v", midGame, rest, want)
	}

	created, started, completed := story[0], story[len(prefix)-1], story[len(story)-1]
	if created["level"] != "INFO" || created.str(t, "player_id") != sessions[0].Identity.PlayerID {
		t.Fatalf("room created: %v", created)
	}
	for i := 1; i <= 3; i++ {
		joined := story[i]
		if joined["level"] != "INFO" || joined.str(t, "player_id") != sessions[i].Identity.PlayerID || joined.num(t, "members") != int64(i+1) {
			t.Fatalf("room joined #%d: %v", i, joined)
		}
	}
	gameID := started.str(t, "game_id")
	if started["level"] != "INFO" || gameID == "" || started.num(t, "game_revision") != 1 || !started.flag(t, "allow_triplets") {
		t.Fatalf("game started: %v", started)
	}
	if completed["level"] != "INFO" || completed.str(t, "game_id") != gameID ||
		completed.str(t, "winner") != sessions[0].Identity.PlayerID || completed.num(t, "game_revision") != finalRev {
		t.Fatalf("game completed: %v", completed)
	}

	// start_game is accepted immediately before the game starts, and the winning
	// play immediately before it completes.
	for i, r := range trace {
		var previous record
		if i > 0 {
			previous = trace[i-1]
		}
		if r.msg() == "game started" && (previous["msg"] != "command accepted" || previous["command"] != "start_game") {
			t.Fatalf("game started preceded by %v", previous)
		}
		if r.msg() == "game completed" && (previous["msg"] != "command accepted" || previous["command"] != "play") {
			t.Fatalf("game completed preceded by %v", previous)
		}
	}

	// One accepted line per play/pass, in order, with strictly increasing
	// revisions and the whole public context.
	var last int64
	var played int
	for _, r := range story {
		if !isPlayOrPass(r) {
			continue
		}
		revision := r.num(t, "game_revision")
		if revision <= last || r.str(t, "game_id") != gameID {
			t.Fatalf("game_revision %d after %d (game %v): %v", revision, last, r["game_id"], r)
		}
		last = revision
		if r["level"] != "INFO" || r.str(t, "command_id") == "" || r.num(t, "room_revision") < 1 || !r.flag(t, "changed") || r.flag(t, "replay") {
			t.Fatalf("command accepted: %v", r)
		}
		_ = r.num(t, "conn_id")
		if r["command"] == "pass" {
			if _, ok := r["cards"]; ok {
				t.Fatalf("pass carries cards: %v", r)
			}
			continue
		}
		wantCards := make([]any, len(plays[played]))
		for i, c := range plays[played] {
			wantCards[i] = map[string]any{"rank": json.Number(fmt.Sprint(int(c.Rank))), "suit": json.Number(fmt.Sprint(int(c.Suit)))}
		}
		if fmt.Sprint(r["cards"]) != fmt.Sprint(wantCards) {
			t.Fatalf("play %d logged cards %v, want %v", played, r["cards"], wantCards)
		}
		played++
	}
	if played != len(plays) {
		t.Fatalf("logged %d accepted plays, want %d", played, len(plays))
	}
}

// AC3/AC4/AC5: connection lines join up by conn_id, with the right reasons.
func checkConnections(t *testing.T, all, trace []record, sessions []rooms.Session) {
	t.Helper()
	closes := where(all, func(r record) bool { return r.msg() == "connection closed" })
	byConn := map[int64]record{}
	for _, r := range closes {
		if _, dup := byConn[r.num(t, "conn_id")]; dup {
			t.Fatalf("two connection closed lines for one connection: %v", r)
		}
		byConn[r.num(t, "conn_id")] = r
		if r["level"] != "INFO" || r.num(t, "duration_ms") < 0 {
			t.Fatalf("connection closed: %v", r)
		}
		_ = r.num(t, "close_code")
	}

	// Anonymous: exactly one line, no per-frame traffic.
	anonymous := where(closes, func(r record) bool { return !r.flag(t, "authenticated") })
	if len(anonymous) != 1 || anonymous[0].str(t, "reason") != "invalid_session" || anonymous[0].num(t, "close_code") != 4003 {
		t.Fatalf("anonymous socket: %v", anonymous)
	}
	if _, ok := anonymous[0]["room_code"]; ok {
		t.Fatalf("anonymous close names a room: %v", anonymous[0])
	}
	anonymousID := anonymous[0].num(t, "conn_id")
	own := where(all, func(r record) bool {
		n, ok := r["conn_id"].(json.Number)
		return ok && n.String() == fmt.Sprint(anonymousID)
	})
	if len(own) != 1 {
		t.Fatalf("anonymous socket wrote %d lines, want 1: %v", len(own), own)
	}

	connected := where(trace, func(r record) bool { return r.msg() == "player connected" })
	if len(connected) != 6 {
		t.Fatalf("got %d player connected lines, want 6", len(connected))
	}
	seen := map[int64]bool{}
	for _, r := range connected {
		if r["level"] != "INFO" || seen[r.num(t, "conn_id")] {
			t.Fatalf("player connected: %v", r)
		}
		seen[r.num(t, "conn_id")] = true
	}
	for _, r := range connected[:4] {
		if r.flag(t, "replaced") {
			t.Fatalf("first connection replaced something: %v", r)
		}
	}

	// Replacement of player 0: the new socket says replaced=true, the old one
	// closes with reason replaced and the code the client saw.
	var replacement, oldZero record
	for _, r := range connected[4:] {
		if r.str(t, "player_id") == sessions[0].Identity.PlayerID {
			replacement = r
		}
	}
	if replacement == nil || !replacement.flag(t, "replaced") {
		t.Fatalf("no replaced=true connection for player 0: %v", connected[4:])
	}
	oldZero = byConn[connected[0].num(t, "conn_id")]
	if oldZero.str(t, "reason") != "replaced" || oldZero.num(t, "close_code") != 4001 || !oldZero.flag(t, "authenticated") ||
		oldZero.str(t, "player_id") != sessions[0].Identity.PlayerID || oldZero.str(t, "room_code") != sessions[0].Identity.RoomCode {
		t.Fatalf("replaced socket closed as %v", oldZero)
	}

	// Player 3 closed normally and came back with replaced=false.
	var returned record
	for _, r := range connected[4:] {
		if r.str(t, "player_id") == sessions[3].Identity.PlayerID {
			returned = r
		}
	}
	oldThree := byConn[connected[3].num(t, "conn_id")]
	if returned == nil || returned.flag(t, "replaced") || oldThree.str(t, "reason") != "client_closed" ||
		oldThree.str(t, "player_id") != sessions[3].Identity.PlayerID {
		t.Fatalf("reconnect of player 3: returned %v, old socket %v", returned, oldThree)
	}

	// Commands carry the conn_id of the socket that sent them (AC3).
	for _, r := range trace {
		if r.msg() == "command accepted" && r["command"] == "play" && r.str(t, "player_id") == sessions[0].Identity.PlayerID && r.num(t, "conn_id") != replacement.num(t, "conn_id") {
			t.Fatalf("play from player 0 logged on another connection: %v", r)
		}
	}
}

// AC6: levels follow the error code; a rejected play logs a count, not cards.
func checkRejections(t *testing.T, all, trace []record, sessions []rooms.Session) {
	t.Helper()
	rejected := where(trace, func(r record) bool { return r.msg() == "command rejected" })
	byError := map[string]record{}
	for _, r := range rejected {
		byError[r.str(t, "error")] = r
	}
	notYourTurn, unknown := byError["not_your_turn"], byError["unknown_command"]
	if notYourTurn == nil || unknown == nil {
		t.Fatalf("missing rejection lines: %v", rejected)
	}
	if notYourTurn["level"] != "INFO" || notYourTurn["command"] != "play" || notYourTurn.num(t, "card_count") != 1 ||
		notYourTurn.str(t, "player_id") != sessions[1].Identity.PlayerID || notYourTurn.str(t, "command_id") == "" ||
		notYourTurn.str(t, "game_id") == "" || notYourTurn.num(t, "room_revision") < 1 {
		t.Fatalf("not_your_turn rejection: %v", notYourTurn)
	}
	if _, ok := notYourTurn["cards"]; ok {
		t.Fatalf("rejected play logged cards: %v", notYourTurn)
	}
	if unknown["level"] != "WARN" || unknown.str(t, "player_id") != sessions[1].Identity.PlayerID {
		t.Fatalf("unknown_command rejection: %v", unknown)
	}
	_ = unknown.num(t, "conn_id")
	for _, r := range all {
		if r["level"] == "ERROR" {
			t.Fatalf("unexpected ERROR line in a healthy game: %v", r)
		}
	}
}

// AC2: scan the entire raw log, not just the lines asserted above.
func checkNoPrivateData(t *testing.T, raw string, records []record, sessions []rooms.Session, names []string, bogusToken string, plays [][]protocol.Card) {
	t.Helper()
	secrets := append([]string{bogusToken}, names...)
	secrets = append(secrets, "Ottoline", "frobnicate")
	for _, s := range sessions {
		secrets = append(secrets, s.Token)
	}
	lower := strings.ToLower(raw)
	for _, secret := range secrets {
		if strings.Contains(lower, strings.ToLower(secret)) {
			t.Fatalf("log contains %q", secret)
		}
	}
	cardLines := 0
	var walk func(any, bool)
	walk = func(value any, inCards bool) {
		switch value := value.(type) {
		case map[string]any:
			_, hasRank := value["rank"]
			_, hasSuit := value["suit"]
			if (hasRank || hasSuit) && !inCards {
				t.Fatalf("card-shaped value outside a cards field: %v", value)
			}
			for key, child := range value {
				switch key {
				case "hand", "hand_counts", "display_name", "session_token", "token":
					t.Fatalf("forbidden key %q in log", key)
				}
				walk(child, inCards)
			}
		case []any:
			for _, child := range value {
				walk(child, inCards)
			}
		}
	}
	for _, r := range records {
		for key, value := range r {
			if key != "cards" {
				walk(value, false)
				continue
			}
			if _, ok := value.([]any); !ok || r.msg() != "command accepted" || r["command"] != "play" {
				t.Fatalf("cards logged on %v", r)
			}
			cardLines++
			walk(value, true)
		}
	}
	if cardLines != len(plays) {
		t.Fatalf("cards appear on %d lines, want only the %d accepted plays", cardLines, len(plays))
	}
}
