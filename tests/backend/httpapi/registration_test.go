package httpapi_test

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"github.com/gorilla/websocket"
)

const (
	createID   = "11111111-1111-4111-8111-111111111111"
	joinID     = "22222222-2222-4222-8222-222222222222"
	practiceID = "33333333-3333-4333-8333-333333333333"
	wsBudget   = 2 * time.Second
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// registrationServer serves the real handler over a real live server and a
// real room manager.
func registrationServer(t *testing.T, managerOptions rooms.Options, liveOptions live.Options) (*httptest.Server, *rooms.Manager) {
	t.Helper()
	manager := rooms.New(managerOptions)
	sockets, err := live.New(manager, liveOptions)
	must(t, err)
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	return server, manager
}

type registrationRequest struct {
	path        string
	body        string
	contentType string // "" means application/json; "none" omits the header
	origin      string
}

func post(t *testing.T, server *httptest.Server, r registrationRequest) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, server.URL+r.path, strings.NewReader(r.body))
	must(t, err)
	switch r.contentType {
	case "":
		request.Header.Set("Content-Type", "application/json")
	case "none":
	default:
		request.Header.Set("Content-Type", r.contentType)
	}
	if r.origin != "" {
		request.Header.Set("Origin", r.origin)
	}
	response, err := server.Client().Do(request)
	must(t, err)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	must(t, err)
	return response, raw
}

func requireJSONNoStore(t *testing.T, response *http.Response) {
	t.Helper()
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", response.Header.Get("Content-Type"))
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func object(t *testing.T, raw []byte, keys ...string) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("body is not a JSON object: %s", raw)
	}
	var got []string
	for key := range fields {
		got = append(got, key)
	}
	if len(got) != len(keys) {
		t.Fatalf("body keys = %v, want exactly %v: %s", got, keys, raw)
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			t.Fatalf("body omitted required %s: %s", key, raw)
		}
	}
	return fields
}

func text(t *testing.T, fields map[string]json.RawMessage, key string) string {
	t.Helper()
	var value string
	if err := json.Unmarshal(fields[key], &value); err != nil {
		t.Fatalf("%s is not a string: %s", key, fields[key])
	}
	return value
}

type created struct{ token, roomCode, playerID string }

func requireCreated(t *testing.T, response *http.Response, raw []byte, commandID string) created {
	t.Helper()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", response.StatusCode, raw)
	}
	requireJSONNoStore(t, response)
	fields := object(t, raw, "version", "type", "command_id", "session_token", "room_code", "player_id")
	if string(fields["version"]) != "3" || text(t, fields, "type") != "session_created" || text(t, fields, "command_id") != commandID {
		t.Fatalf("wrong session_created envelope or correlation: %s", raw)
	}
	c := created{text(t, fields, "session_token"), text(t, fields, "room_code"), text(t, fields, "player_id")}
	if c.token == "" || c.roomCode == "" || c.playerID == "" {
		t.Fatalf("session_created has an empty credential or identity: %s", raw)
	}
	return c
}

func requireRejected(t *testing.T, response *http.Response, raw []byte, status int, code string, commandID *string, checkCorrelation bool) {
	t.Helper()
	if response.StatusCode != status {
		t.Errorf("status = %d, want %d: %s", response.StatusCode, status, raw)
	}
	requireJSONNoStore(t, response)
	fields := object(t, raw, "version", "type", "command_id", "status", "room_code", "room_revision", "game_id", "game_revision", "error")
	if string(fields["version"]) != "3" || text(t, fields, "type") != "command_result" || text(t, fields, "status") != "rejected" {
		t.Errorf("not a rejected command_result: %s", raw)
	}
	for _, key := range []string{"room_code", "room_revision", "game_id", "game_revision"} {
		if string(fields[key]) != "null" {
			t.Errorf("%s = %s, want null context", key, fields[key])
		}
	}
	if checkCorrelation {
		want := "null"
		if commandID != nil {
			want = `"` + *commandID + `"`
		}
		if string(fields["command_id"]) != want {
			t.Errorf("command_id = %s, want %s", fields["command_id"], want)
		}
	}
	var failure struct{ Code, Message string }
	if err := json.Unmarshal(fields["error"], &failure); err != nil || failure.Code != code || failure.Message == "" {
		t.Errorf("error = %s, want code %s with a message", fields["error"], code)
	}
	// reason is a required field that registration errors always send as null.
	var errorFields map[string]json.RawMessage
	if err := json.Unmarshal(fields["error"], &errorFields); err != nil || string(errorFields["reason"]) != "null" {
		t.Errorf("error = %s, want reason: null", fields["error"])
	}
}

func lookup(t *testing.T, manager *rooms.Manager, code string) rooms.Snapshot {
	t.Helper()
	snapshot, err := manager.Lookup(code)
	must(t, err)
	return snapshot
}

func dialSocket(t *testing.T, server *httptest.Server) *websocket.Conn {
	t.Helper()
	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if response != nil {
		response.Body.Close()
	}
	must(t, err)
	t.Cleanup(func() { conn.Close() })
	return conn
}

func readSocket(t *testing.T, conn *websocket.Conn) (string, rooms.Snapshot, []byte) {
	t.Helper()
	must(t, conn.SetReadDeadline(time.Now().Add(wsBudget)))
	_, raw, err := conn.ReadMessage()
	must(t, err)
	var message struct {
		Type   string
		Status string
		State  struct {
			RoomCode     string `json:"room_code"`
			HostID       string `json:"host_id"`
			SelfPlayerID string `json:"self_player_id"`
			RoomRevision int64  `json:"room_revision"`
			Members      []struct {
				PlayerID    string `json:"player_id"`
				DisplayName string `json:"display_name"`
				Ready       bool
				Connected   bool
			}
		}
	}
	must(t, json.Unmarshal(raw, &message))
	kind := message.Type
	if kind == "command_result" {
		kind += "/" + message.Status
	}
	// Reuse Snapshot only as a compact carrier for the fields compared below.
	snapshot := rooms.Snapshot{Code: message.State.RoomCode, HostID: message.State.HostID, RoomRevision: message.State.RoomRevision}
	for _, m := range message.State.Members {
		snapshot.Members = append(snapshot.Members, rooms.Member{ID: m.PlayerID, DisplayName: m.DisplayName, Ready: m.Ready, Connected: m.Connected})
	}
	return kind, snapshot, raw
}

func authenticate(t *testing.T, conn *websocket.Conn, token string) rooms.Snapshot {
	t.Helper()
	state, _ := authenticateRaw(t, conn, token)
	return state
}

func authenticateRaw(t *testing.T, conn *websocket.Conn, token string) (rooms.Snapshot, []byte) {
	t.Helper()
	encoded, err := json.Marshal(token)
	must(t, err)
	must(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"version":3,"type":"authenticate","command_id":"`+createID+`","session_token":`+string(encoded)+`}`)))
	if kind, _, raw := readSocket(t, conn); kind != "command_result/accepted" {
		t.Fatalf("authenticate result = %s", raw)
	}
	kind, state, raw := readSocket(t, conn)
	if kind != "state_snapshot" {
		t.Fatalf("authenticate follow-up = %s, want state_snapshot", raw)
	}
	return state, raw
}

func TestCreateRoomRegistersUnreadyHostWhoseTokenAuthenticates(t *testing.T) {
	server, manager := registrationServer(t, rooms.Options{}, live.Options{})

	// No Origin header: non-browser clients are accepted (AC5).
	body := `{"version":3,"type":"create_room","command_id":"` + createID + `","display_name":"  Åda 🐾 "}`
	response, raw := post(t, server, registrationRequest{path: "/rooms", body: body})
	session := requireCreated(t, response, raw, createID)

	room := lookup(t, manager, session.roomCode)
	if room.Code != session.roomCode || room.HostID != session.playerID || room.Started || len(room.Members) != 1 {
		t.Fatalf("created room is not an unstarted single-member room hosted by the creator: %+v", room)
	}
	if member := room.Members[0]; member.ID != session.playerID || member.DisplayName != "Åda 🐾" || member.Ready {
		t.Fatalf("creator = %+v, want unready member with trimmed name", member)
	}

	// AC8: the returned credential works on the live transport.
	state := authenticate(t, dialSocket(t, server), session.token)
	if state.Code != session.roomCode || len(state.Members) != 1 || state.Members[0].ID != session.playerID {
		t.Fatalf("token authenticated into a different room or member: %+v", state)
	}
}

// DEV-124 AC1, AC2, AC5: the practice route answers like create_room, and the
// token it returns authenticates into a normal room whose game is already
// dealt, with the host in seat 0 and three Easy bots. Registration itself
// schedules no bot move; authenticating does, because a bot holds the 3 of
// diamonds in this deal.
func TestCreatePracticeRoomReturnsASessionIntoAStartedGameWithThreeBots(t *testing.T) {
	deck := make([]cards.Card, 52)
	for i, c := range cards.NewDeck() {
		deck[(i+1)%52] = c // seat 1, a bot, is dealt the 3 of diamonds
	}
	var scheduled atomic.Int64
	server, manager := registrationServer(t,
		rooms.Options{NewDeck: func() ([]cards.Card, error) { return slices.Clone(deck), nil }},
		live.Options{AfterFunc: func(time.Duration, func()) func() bool {
			scheduled.Add(1)
			return func() bool { return true }
		}})

	body := `{"version":3,"type":"create_practice_room","command_id":"` + practiceID + `","display_name":"  Åda 🐾 ","difficulty":"easy"}`
	response, raw := post(t, server, registrationRequest{path: "/rooms/practice", body: body})
	session := requireCreated(t, response, raw, practiceID)
	if scheduled.Load() != 0 {
		t.Fatalf("registration scheduled %d bot moves, want none before a human connects", scheduled.Load())
	}

	_, snapshot := authenticateRaw(t, dialSocket(t, server), session.token)
	var event protocol.StateEvent
	must(t, json.Unmarshal(snapshot, &event))
	state := event.State
	if state.RoomCode != session.roomCode || state.SelfPlayerID != session.playerID || state.HostID != session.playerID ||
		!state.Started || state.Game == nil || state.Game.GameRevision != 1 || state.Game.Seat != 0 || len(state.Members) != 4 || state.Rules.AllowTriplets {
		t.Fatalf("snapshot = %s, want a started game at revision 1 hosted by the caller in seat 0 with default rules", snapshot)
	}
	if human := state.Members[0]; human.PlayerID != session.playerID || human.DisplayName != "Åda 🐾" || human.Kind != protocol.KindHuman || human.Ready {
		t.Fatalf("seat 0 = %+v, want the unready human with the trimmed name", human)
	}
	for seat, name := range []string{"Bot Ace", "Bot King", "Bot Queen"} {
		bot := state.Members[seat+1]
		if bot.DisplayName != name || bot.Kind != protocol.KindBot || !bot.Ready || bot.Difficulty == nil || *bot.Difficulty != protocol.DifficultyEasy {
			t.Fatalf("seat %d = %+v, want ready Easy %s", seat+1, bot, name)
		}
	}
	if scheduled.Load() != 1 {
		t.Fatalf("authenticate scheduled %d bot moves, want the opening bot's one", scheduled.Load())
	}
	if room := lookup(t, manager, session.roomCode); !room.Started || room.GameRevision != 1 {
		t.Fatalf("room = %+v, want the game untouched until the move fires", room)
	}
}

// DEV-126 AC14: the practice route accepts "hard" and seats three Hard bots
// (the Easy path above shares everything else).
func TestCreatePracticeRoomAtHardDifficultySeatsThreeHardBots(t *testing.T) {
	server, _ := registrationServer(t, rooms.Options{}, live.Options{AfterFunc: func(time.Duration, func()) func() bool { return func() bool { return true } }})

	body := `{"version":3,"type":"create_practice_room","command_id":"` + practiceID + `","display_name":"Ada","difficulty":"hard"}`
	response, raw := post(t, server, registrationRequest{path: "/rooms/practice", body: body})
	session := requireCreated(t, response, raw, practiceID)

	_, snapshot := authenticateRaw(t, dialSocket(t, server), session.token)
	var event protocol.StateEvent
	must(t, json.Unmarshal(snapshot, &event))
	if len(event.State.Members) != 4 {
		t.Fatalf("snapshot = %s, want four members", snapshot)
	}
	for seat, bot := range event.State.Members[1:] {
		if bot.Kind != protocol.KindBot || bot.Difficulty == nil || *bot.Difficulty != protocol.DifficultyHard {
			t.Fatalf("seat %d = %+v, want a Hard bot", seat+1, bot)
		}
	}
}

func TestJoinRoomAppendsUnreadyMemberAndNotifiesConnectedMembersOnce(t *testing.T) {
	server, manager := registrationServer(t, rooms.Options{}, live.Options{})
	host, err := manager.CreateSession("Host")
	must(t, err)
	must(t, manager.SetReady(host.Identity.RoomCode, host.Identity.PlayerID, true))
	hostSocket := dialSocket(t, server)
	authenticate(t, hostSocket, host.Token)

	// Lowercase, whitespace-padded code and charset parameter on Content-Type.
	body := `{"version":3,"type":"join_room","command_id":"` + joinID + `","room_code":" \t` + strings.ToLower(host.Identity.RoomCode) + ` ","display_name":" Guest "}`
	response, raw := post(t, server, registrationRequest{path: "/rooms/join", body: body, contentType: "application/json; charset=utf-8"})
	joined := requireCreated(t, response, raw, joinID)
	if joined.roomCode != host.Identity.RoomCode || joined.playerID == host.Identity.PlayerID || joined.token == host.Token {
		t.Fatalf("join returned the host's room code/identity/credential or a non-canonical code: %+v", joined)
	}

	room := lookup(t, manager, host.Identity.RoomCode)
	if len(room.Members) != 2 || room.Members[0].ID != host.Identity.PlayerID || !room.Members[0].Ready ||
		room.Members[1].ID != joined.playerID || room.Members[1].DisplayName != "Guest" || room.Members[1].Ready || room.HostID != host.Identity.PlayerID {
		t.Fatalf("join must append an unready member and leave existing readiness/host unchanged: %+v", room)
	}

	// AC2a: the connected member gets exactly one complete room_updated.
	kind, state, event := readSocket(t, hostSocket)
	if kind != "room_updated" || state.Code != room.Code || state.RoomRevision != room.RoomRevision || len(state.Members) != 2 ||
		state.Members[1].ID != joined.playerID || state.Members[1].DisplayName != "Guest" || state.Members[1].Ready || state.Members[1].Connected ||
		!state.Members[0].Ready {
		t.Fatalf("connected member got %s, want room_updated with the new unready member at revision %d", event, room.RoomRevision)
	}
	if strings.Contains(string(event), joined.token) {
		t.Fatal("room_updated disclosed the joiner's credential")
	}
	requireQuiet := func(when string) {
		t.Helper()
		must(t, hostSocket.SetReadDeadline(time.Now().Add(200*time.Millisecond)))
		if _, extra, err := hostSocket.ReadMessage(); err == nil {
			t.Fatalf("%s produced an unexpected event: %s", when, extra)
		}
	}
	requireQuiet("accepted join (beyond its one room_updated)")

	// Rejected registrations and a create in another room must not notify.
	rejected := `{"version":3,"type":"join_room","command_id":"` + joinID + `","room_code":"` + host.Identity.RoomCode + `","display_name":"   "}`
	response, raw = post(t, server, registrationRequest{path: "/rooms/join", body: rejected})
	requireRejected(t, response, raw, http.StatusBadRequest, "invalid_message", nil, false)
	response, raw = post(t, server, registrationRequest{path: "/rooms", body: `{"version":3,"type":"create_room","command_id":"` + createID + `","display_name":"Other"}`})
	requireCreated(t, response, raw, createID)
	requireQuiet("rejected join and unrelated create")
}

type rejectionCase struct {
	name        string
	path        string
	body        string
	contentType string
	status      int
	code        string
	// commandID is the expected correlation; unchecked is for failures where
	// the protocol allows either correlation or null (undecodable or undecoded
	// bodies).
	commandID *string
	unchecked bool
}

func TestRegistrationRejectionsUseResultShapeAndCreateNoMembership(t *testing.T) {
	server, manager := registrationServer(t, rooms.Options{}, live.Options{})
	seed := func(name string, members int) []rooms.Session {
		host, err := manager.CreateSession(name)
		must(t, err)
		sessions := []rooms.Session{host}
		for len(sessions) < members {
			guest, err := manager.JoinSession(host.Identity.RoomCode, "Guest")
			must(t, err)
			sessions = append(sessions, guest)
		}
		return sessions
	}
	open, full, started := seed("Host", 1)[0], seed("Full", 4)[0], seed("Started", 4)
	for _, s := range started {
		must(t, manager.SetReady(s.Identity.RoomCode, s.Identity.PlayerID, true))
	}
	must(t, manager.Start(started[0].Identity.RoomCode, started[0].Identity.PlayerID))
	startedCode := started[0].Identity.RoomCode
	codes := []string{open.Identity.RoomCode, full.Identity.RoomCode, startedCode}

	ptr := func(s string) *string { return &s }
	create := func(fields string) string {
		return `{"version":3,"type":"create_room","command_id":"` + createID + `"` + fields + `}`
	}
	join := func(code, fields string) string {
		return `{"version":3,"type":"join_room","command_id":"` + joinID + `","room_code":"` + code + `"` + fields + `}`
	}
	validJoin := join(open.Identity.RoomCode, `,"display_name":"Late"`)
	practice := func(fields string) string {
		return `{"version":3,"type":"create_practice_room","command_id":"` + practiceID + `"` + fields + `}`
	}
	const bad, notFound = http.StatusBadRequest, http.StatusNotFound
	cases := []rejectionCase{
		{name: "unknown room", path: "/rooms/join", body: join("ZZZZZZ", `,"display_name":"Late"`), status: notFound, code: "room_not_found", commandID: ptr(joinID)},
		{name: "full room", path: "/rooms/join", body: join(full.Identity.RoomCode, `,"display_name":"Late"`), status: http.StatusConflict, code: "room_full", commandID: ptr(joinID)},
		{name: "started room", path: "/rooms/join", body: join(startedCode, `,"display_name":"Late"`), status: http.StatusConflict, code: "room_started", commandID: ptr(joinID)},
		{name: "name with control character", path: "/rooms/join", body: join(open.Identity.RoomCode, `,"display_name":"a\u0007b"`), status: bad, code: "invalid_message", commandID: ptr(joinID)},
		{name: "extra key", path: "/rooms/join", body: join(open.Identity.RoomCode, `,"display_name":"Late","admin":true`), status: bad, code: "invalid_message", commandID: ptr(joinID)},
		{name: "wrong-case key is not display_name", path: "/rooms", body: create(`,"Display_Name":"Late"`), status: bad, code: "invalid_message", commandID: ptr(createID)},
		{name: "missing display_name", path: "/rooms", body: create(""), status: bad, code: "invalid_message", commandID: ptr(createID)},
		{name: "missing room_code", path: "/rooms/join", body: `{"version":3,"type":"join_room","command_id":"` + joinID + `","display_name":"Late"}`, status: bad, code: "invalid_message", commandID: ptr(joinID)},
		{name: "non-string display_name", path: "/rooms", body: create(`,"display_name":7`), status: bad, code: "invalid_message", commandID: ptr(createID)},
		{name: "null room_code", path: "/rooms/join", body: `{"version":3,"type":"join_room","command_id":"` + joinID + `","room_code":null,"display_name":"Late"}`, status: bad, code: "invalid_message", commandID: ptr(joinID)},
		{name: "non-UUID command_id", path: "/rooms", body: `{"version":3,"type":"create_room","command_id":"not-a-uuid","display_name":"Late"}`, status: bad, code: "invalid_message"},
		{name: "missing command_id", path: "/rooms", body: `{"version":3,"type":"create_room","display_name":"Late"}`, status: bad, code: "invalid_message"},
		{name: "string version", path: "/rooms", body: `{"version":"1","type":"create_room","command_id":"` + createID + `","display_name":"Late"}`, status: bad, code: "invalid_message", commandID: ptr(createID)},
		{name: "version 1", path: "/rooms", body: `{"version":1,"type":"create_room","command_id":"` + createID + `","display_name":"Late"}`, status: bad, code: "unsupported_version", commandID: ptr(createID)},
		{name: "version precedence over shape", path: "/rooms", body: `{"version":1,"type":"create_room","command_id":"` + createID + `","extra":1}`, status: bad, code: "unsupported_version", commandID: ptr(createID)},
		{name: "unknown type", path: "/rooms", body: `{"version":3,"type":"delete_room","command_id":"` + createID + `","display_name":"Late"}`, status: bad, code: "unknown_command", commandID: ptr(createID)},
		{name: "websocket-only type", path: "/rooms", body: `{"version":3,"type":"authenticate","command_id":"` + createID + `","session_token":"x"}`, status: bad, code: "unknown_command", commandID: ptr(createID)},
		{name: "create_room posted to join route", path: "/rooms/join", body: create(`,"display_name":"Late"`), status: bad, code: "invalid_message", commandID: ptr(createID)},
		{name: "join_room posted to create route", path: "/rooms", body: validJoin, status: bad, code: "invalid_message", commandID: ptr(joinID)},
		// The practice route accepts only the strings "easy" and "hard"; anything else, including the removed "medium", is a shape error.
		{name: "practice difficulty medium", path: "/rooms/practice", body: practice(`,"display_name":"Late","difficulty":"medium"`), status: bad, code: "invalid_message", commandID: ptr(practiceID)},
		{name: "practice difficulty number", path: "/rooms/practice", body: practice(`,"display_name":"Late","difficulty":1`), status: bad, code: "invalid_message", commandID: ptr(practiceID)},
		{name: "practice difficulty missing", path: "/rooms/practice", body: practice(`,"display_name":"Late"`), status: bad, code: "invalid_message", commandID: ptr(practiceID)},
		{name: "create_practice_room posted to create route", path: "/rooms", body: practice(`,"display_name":"Late","difficulty":"easy"`), status: bad, code: "invalid_message", commandID: ptr(practiceID)},
		{name: "create_room posted to practice route", path: "/rooms/practice", body: create(`,"display_name":"Late"`), status: bad, code: "invalid_message", commandID: ptr(createID)},
		{name: "duplicate key", path: "/rooms", body: create(`,"display_name":"A","display_name":"B"`), status: bad, code: "invalid_message", unchecked: true},
		{name: "invalid UTF-8", path: "/rooms", body: create(`,"display_name":"` + "\xff" + `"`), status: bad, code: "invalid_message", unchecked: true},
		{name: "trailing data", path: "/rooms", body: create(`,"display_name":"Late"`) + ` {}`, status: bad, code: "invalid_message", unchecked: true},
		{name: "non-object", path: "/rooms", body: `[]`, status: bad, code: "invalid_message", unchecked: true},
		{name: "empty body", path: "/rooms", body: ``, status: bad, code: "invalid_message", unchecked: true},
		{name: "text/plain content type", path: "/rooms/join", body: validJoin, contentType: "text/plain", status: bad, code: "invalid_message", unchecked: true},
		{name: "json look-alike content type", path: "/rooms/join", body: validJoin, contentType: "application/jsonx", status: bad, code: "invalid_message", unchecked: true},
		{name: "missing content type", path: "/rooms", body: create(`,"display_name":"Late"`), contentType: "none", status: bad, code: "invalid_message", unchecked: true},
		// Valid JSON plus whitespace: only the 16 KiB cap can reject it.
		{name: "body over 16 KiB", path: "/rooms/join", body: validJoin + strings.Repeat(" ", 16385-len(validJoin)), status: bad, code: "invalid_message", unchecked: true},
	}
	// The shared fixture's invalid HTTP examples must also be rejected.
	fixtureBytes, err := os.ReadFile("../../protocol/fixtures.json")
	must(t, err)
	var fixtures struct {
		Invalid []struct {
			Name, Transport, Raw string
			ErrorCode            string `json:"error_code"`
		}
	}
	must(t, json.Unmarshal(fixtureBytes, &fixtures))
	for _, f := range fixtures.Invalid {
		if f.Transport != "http" {
			continue
		}
		path := "/rooms"
		id := createID
		switch {
		case strings.Contains(f.Raw, `"telegram_create_room"`):
			path = "/telegram/rooms"
			id = tgCreateID
		case strings.Contains(f.Raw, `"join_room"`):
			path = "/rooms/join"
		}
		cases = append(cases, rejectionCase{name: "fixture " + f.Name, path: path, body: f.Raw, status: bad, code: f.ErrorCode, commandID: ptr(id)})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := map[string]rooms.Snapshot{}
			for _, code := range codes {
				before[code] = lookup(t, manager, code)
			}
			response, raw := post(t, server, registrationRequest{path: tc.path, body: tc.body, contentType: tc.contentType})
			requireRejected(t, response, raw, tc.status, tc.code, tc.commandID, !tc.unchecked)
			for _, code := range codes {
				if after := lookup(t, manager, code); !reflect.DeepEqual(after, before[code]) {
					t.Errorf("rejected registration changed room %s: %+v -> %+v", code, before[code], after)
				}
			}
		})
	}
}

func TestRegistrationInternalFailureIsGenericAndCorrelated(t *testing.T) {
	server, _ := registrationServer(t, rooms.Options{GenerateToken: func() (string, error) { return "", errors.New("entropy device /dev/secret-failure") }}, live.Options{})
	for _, tc := range []struct{ path, id, body string }{
		{"/rooms", createID, `{"version":3,"type":"create_room","command_id":"` + createID + `","display_name":"Ada"}`},
		{"/rooms/practice", practiceID, `{"version":3,"type":"create_practice_room","command_id":"` + practiceID + `","display_name":"Ada","difficulty":"easy"}`},
	} {
		response, raw := post(t, server, registrationRequest{path: tc.path, body: tc.body})
		requireRejected(t, response, raw, http.StatusInternalServerError, "internal_error", &tc.id, true)
		for _, leaked := range []string{"secret-failure", "generation failed"} {
			if strings.Contains(string(raw), leaked) {
				t.Fatalf("POST %s internal_error disclosed raw internal error text %q: %s", tc.path, leaked, raw)
			}
		}
	}
}

func TestRegistrationAppliesWebSocketOriginPolicyBeforeDecoding(t *testing.T) {
	const allowed = "https://public.example:8443"
	server, manager := registrationServer(t, rooms.Options{}, live.Options{AllowedOrigins: []string{allowed}})
	host, err := manager.CreateSession("Host")
	must(t, err)
	code := host.Identity.RoomCode
	for _, tc := range []struct {
		name, origin string
		accepted     bool
	}{
		{"same host and port", server.URL, true},
		{"configured origin", allowed, true},
		{"foreign origin", "https://attacker.example", false},
		{"null origin", "null", false},
		{"malformed origin", "http://[", false},
		{"allowlist with different scheme", "http://public.example:8443", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := lookup(t, manager, code)
			join := `{"version":3,"type":"join_room","command_id":"` + joinID + `","room_code":"` + code + `","display_name":"Late"}`
			response, raw := post(t, server, registrationRequest{path: "/rooms/join", body: join, origin: tc.origin})
			if tc.accepted {
				requireCreated(t, response, raw, joinID)
				return
			}
			if response.StatusCode != http.StatusForbidden {
				t.Errorf("join status = %d, want 403: %s", response.StatusCode, raw)
			}
			if after := lookup(t, manager, code); !reflect.DeepEqual(after, before) {
				t.Errorf("origin-rejected join changed the room: %+v -> %+v", before, after)
			}
			// Rejected before the body or Content-Type is examined: a body that
			// would otherwise be 400 still yields 403, on both routes.
			for _, path := range []string{"/rooms", "/rooms/join", "/rooms/practice"} {
				response, raw = post(t, server, registrationRequest{path: path, body: "{", contentType: "text/plain", origin: tc.origin})
				if response.StatusCode != http.StatusForbidden {
					t.Errorf("POST %s with undecodable body status = %d, want 403: %s", path, response.StatusCode, raw)
				}
			}
		})
	}
	if members := lookup(t, manager, code).Members; len(members) != 3 {
		t.Errorf("only the two accepted origins should have joined: %+v", members)
	}
}
