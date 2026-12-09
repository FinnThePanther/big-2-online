package live_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
	"github.com/gorilla/websocket"
)

const liveTgBotToken = "987654321:LIVE_WS_TEST_BOT_TOKEN_SECRET_000111222"

func signLiveInitData(now time.Time, userID int64, firstName string) string {
	userJSON, _ := json.Marshal(struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
	}{ID: userID, FirstName: firstName})
	params := map[string]string{
		"auth_date": strconv.FormatInt(now.Unix(), 10),
		"user":      string(userJSON),
	}
	keys := []string{"auth_date", "user"}
	slices.Sort(keys)
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = k + "=" + params[k]
	}
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(liveTgBotToken))
	sigMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	sigMAC.Write([]byte(strings.Join(lines, "\n")))
	hashHex := hex.EncodeToString(sigMAC.Sum(nil))
	return fmt.Sprintf("auth_date=%s&user=%s&hash=%s", url.QueryEscape(params["auth_date"]), url.QueryEscape(params["user"]), hashHex)
}

func postJSON(t *testing.T, server *httptest.Server, path, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
	must(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := server.Client().Do(req)
	must(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	must(t, err)
	return resp.StatusCode, raw
}

func TestTelegramCrossDeviceTakeoverRevokedTokenAndMixedRoomPrivacy(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	verifier, err := telegram.NewVerifier(liveTgBotToken, telegram.Options{Now: func() time.Time { return now }})
	must(t, err)
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil }})
	sockets, err := live.New(m, live.Options{TelegramVerifier: verifier})
	must(t, err)
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"

	initAda := signLiveInitData(now, 4201, "Ada")
	initAdaJSON, _ := json.Marshal(initAda)

	// 1) Telegram user creates a room via HTTP.
	status, raw := postJSON(t, server, "/telegram/rooms",
		fmt.Sprintf(`{"version":3,"type":"telegram_create_room","command_id":"%s","init_data":%s}`, commandID, initAdaJSON))
	if status != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", status, raw)
	}
	var created protocol.RegistrationResponse
	must(t, json.Unmarshal(raw, &created))

	// 2) Device 1 authenticates over WebSocket and receives state_snapshot with NO telegram_user_id exposed.
	dev1 := dial(t, wsURL, nil)
	send(t, dev1, command("authenticate", `,"session_token":"`+created.SessionToken+`"`))
	_, _ = read(t, dev1) // accepted command_result
	_, snapRaw := read(t, dev1)
	if strings.Contains(string(snapRaw), "telegram") || strings.Contains(string(snapRaw), "4201") {
		t.Fatalf("state_snapshot exposed telegram metadata: %s", snapRaw)
	}

	// 3) Anonymous web player joins via POST /rooms/join and connects WebSocket; dev1 sees room_updated.
	webStatus, webRaw := postJSON(t, server, "/rooms/join",
		fmt.Sprintf(`{"version":3,"type":"join_room","command_id":"22222222-2222-4222-8222-222222222222","room_code":"%s","display_name":"Web Guest"}`, created.RoomCode))
	if webStatus != http.StatusCreated {
		t.Fatalf("web join status = %d: %s", webStatus, webRaw)
	}
	var webReg protocol.RegistrationResponse
	must(t, json.Unmarshal(webRaw, &webReg))
	_, _ = read(t, dev1) // room_updated for web guest join

	webWS := dial(t, wsURL, nil)
	send(t, webWS, command("authenticate", `,"session_token":"`+webReg.SessionToken+`"`))
	_, _ = read(t, webWS) // accepted
	_, _ = read(t, webWS) // state_snapshot
	_, _ = read(t, dev1)  // room_updated for web guest presence

	// 3b) A second Telegram user joins via POST /telegram/rooms/join; both connected sockets receive room_updated (AC4).
	initGrace := signLiveInitData(now, 4202, "Grace")
	initGraceJSON, _ := json.Marshal(initGrace)
	status, raw = postJSON(t, server, "/telegram/rooms/join",
		fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"22222222-2222-4222-8222-222222222223","init_data":%s,"room_code":"%s"}`, initGraceJSON, created.RoomCode))
	if status != http.StatusCreated {
		t.Fatalf("second telegram join status = %d, want 201: %s", status, raw)
	}
	_, beforeTakeoverRaw := read(t, dev1)
	var beforeTakeover protocol.StateEvent
	must(t, json.Unmarshal(beforeTakeoverRaw, &beforeTakeover))
	if beforeTakeover.Type != protocol.TypeRoomUpdated || len(beforeTakeover.State.Members) != 3 {
		t.Fatalf("dev1 did not receive room_updated for telegram join: %s", beforeTakeoverRaw)
	}
	_, webJoinEvRaw := read(t, webWS)
	var webJoinEv protocol.StateEvent
	must(t, json.Unmarshal(webJoinEvRaw, &webJoinEv))
	if webJoinEv.Type != protocol.TypeRoomUpdated || len(webJoinEv.State.Members) != 3 {
		t.Fatalf("webWS did not receive room_updated for telegram join: %s", webJoinEvRaw)
	}

	// 4) Device 2 calls POST /telegram/session AND same-room POST /telegram/rooms/join -> gets rotated token;
	// dev1 stays open until dev2 authenticates and webWS receives NO room_updated (AC5).
	status, raw = postJSON(t, server, "/telegram/session",
		fmt.Sprintf(`{"version":3,"type":"telegram_session","command_id":"33333333-3333-4333-8333-333333333333","init_data":%s}`, initAdaJSON))
	if status != http.StatusOK {
		t.Fatalf("lookup status = %d: %s", status, raw)
	}
	var lookup protocol.TelegramSessionResponse
	must(t, json.Unmarshal(raw, &lookup))
	if lookup.SessionToken == nil || *lookup.SessionToken == created.SessionToken {
		t.Fatalf("lookup did not return a rotated session_token: %s", raw)
	}
	status, raw = postJSON(t, server, "/telegram/rooms/join",
		fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"33333333-3333-4333-8333-333333333334","init_data":%s,"room_code":"%s"}`, initAdaJSON, created.RoomCode))
	if status != http.StatusOK {
		t.Fatalf("reclaim status = %d, want 200: %s", status, raw)
	}
	var reclaimed protocol.RegistrationResponse
	must(t, json.Unmarshal(raw, &reclaimed))
	if reclaimed.SessionToken == *lookup.SessionToken {
		t.Fatalf("same-room reclaim did not rotate token")
	}

	// Verify dev1 is still live and webWS received no room_updated during lookup or reclaim.
	send(t, webWS, command("sync_state", ""))
	_, webSyncResRaw := read(t, webWS)
	var webSyncRes protocol.CommandResult
	must(t, json.Unmarshal(webSyncResRaw, &webSyncRes))
	if webSyncRes.Type != protocol.TypeCommandResult || webSyncRes.Status != protocol.StatusAccepted {
		t.Fatalf("unexpected frame before sync_state result on webWS (spurious room_updated?): %s", webSyncResRaw)
	}
	_, webSyncSnapRaw := read(t, webWS)
	var webSyncSnap protocol.StateEvent
	must(t, json.Unmarshal(webSyncSnapRaw, &webSyncSnap))
	if webSyncSnap.State.RoomRevision != beforeTakeover.State.RoomRevision {
		t.Fatalf("lookup/reclaim changed room_revision: %d -> %d", beforeTakeover.State.RoomRevision, webSyncSnap.State.RoomRevision)
	}

	send(t, dev1, command("sync_state", ""))
	_, _ = read(t, dev1) // accepted
	_, _ = read(t, dev1) // state_snapshot

	// 5) Device 2 authenticates with rotated token -> dev1 closes with 4001 seamlessly (no revision bump).
	dev2 := dial(t, wsURL, nil)
	send(t, dev2, command("authenticate", `,"session_token":"`+reclaimed.SessionToken+`"`))
	_, _ = read(t, dev2) // accepted
	_, dev2SnapRaw := read(t, dev2)
	var dev2Snap protocol.StateEvent
	must(t, json.Unmarshal(dev2SnapRaw, &dev2Snap))
	if dev2Snap.State.RoomRevision != beforeTakeover.State.RoomRevision {
		t.Fatalf("seamless replacement bumped room_revision: %d -> %d", beforeTakeover.State.RoomRevision, dev2Snap.State.RoomRevision)
	}

	must(t, dev1.SetReadDeadline(time.Now().Add(readBudget)))
	_, _, err = dev1.ReadMessage()
	if !websocket.IsCloseError(err, protocol.CloseReplaced) {
		t.Fatalf("dev1 close err = %v, want close 4001", err)
	}

	// 6) Attempting to reconnect with dev1's revoked token fails with invalid_session and close 4003.
	staleWS := dial(t, wsURL, nil)
	send(t, staleWS, command("authenticate", `,"session_token":"`+created.SessionToken+`"`))
	_, staleRaw := read(t, staleWS)
	var staleResult protocol.CommandResult
	must(t, json.Unmarshal(staleRaw, &staleResult))
	if staleResult.Status != protocol.StatusRejected || staleResult.Error == nil || staleResult.Error.Code != protocol.ErrInvalidSession {
		t.Fatalf("revoked token result = %s, want invalid_session", staleRaw)
	}
	must(t, staleWS.SetReadDeadline(time.Now().Add(readBudget)))
	_, _, err = staleWS.ReadMessage()
	if !websocket.IsCloseError(err, protocol.CloseInvalidSession) {
		t.Fatalf("revoked token close err = %v, want close 4003", err)
	}

	// 7) HTTP leave closes dev2 with 1000 normal closure and broadcasts room_updated to webWS.
	status, raw = postJSON(t, server, "/telegram/session/leave",
		fmt.Sprintf(`{"version":3,"type":"telegram_leave_room","command_id":"44444444-4444-4444-8444-444444444444","init_data":%s,"room_code":"%s"}`, initAdaJSON, created.RoomCode))
	if status != http.StatusOK {
		t.Fatalf("http leave status = %d: %s", status, raw)
	}
	must(t, dev2.SetReadDeadline(time.Now().Add(readBudget)))
	_, _, err = dev2.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("dev2 close after HTTP leave = %v, want close 1000", err)
	}
	_, survivorEventRaw := read(t, webWS)
	var survivorEvent protocol.StateEvent
	must(t, json.Unmarshal(survivorEventRaw, &survivorEvent))
	if survivorEvent.Type != protocol.TypeRoomUpdated || len(survivorEvent.State.Members) != 2 || survivorEvent.State.HostID != webReg.PlayerID {
		t.Fatalf("survivor did not receive post-leave room_updated: %s", survivorEventRaw)
	}
}

func TestTelegramHTTPLeaveMidGameTriggersBotTakeoverAndSchedulesBotMove(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	verifier, err := telegram.NewVerifier(liveTgBotToken, telegram.Options{Now: func() time.Time { return now }})
	must(t, err)
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil }})
	sockets, err := live.New(m, live.Options{
		TelegramVerifier: verifier,
		BotDelay:         func() time.Duration { return 10 * time.Millisecond },
	})
	must(t, err)
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"

	initAda := signLiveInitData(now, 5101, "Ada")
	initAdaJSON, _ := json.Marshal(initAda)

	// Seat 0 (Ada, Telegram, holds 3 of Diamonds so she opens) + 3 web players.
	status, raw := postJSON(t, server, "/telegram/rooms",
		fmt.Sprintf(`{"version":3,"type":"telegram_create_room","command_id":"%s","init_data":%s}`, commandID, initAdaJSON))
	if status != http.StatusCreated {
		t.Fatalf("create status = %d: %s", status, raw)
	}
	var ada protocol.RegistrationResponse
	must(t, json.Unmarshal(raw, &ada))

	var guests [3]rooms.Session
	for i := range guests {
		s, err := m.JoinSession(ada.RoomCode, fmt.Sprintf("Web%d", i+1))
		must(t, err)
		guests[i] = s
		must(t, m.SetReady(ada.RoomCode, s.Identity.PlayerID, true))
	}
	must(t, m.SetReady(ada.RoomCode, ada.PlayerID, true))
	must(t, m.Start(ada.RoomCode, ada.PlayerID))

	// Connect Ada and Guest 1.
	adaWS := dial(t, wsURL, nil)
	send(t, adaWS, command("authenticate", `,"session_token":"`+ada.SessionToken+`"`))
	_, _ = read(t, adaWS)
	_, _ = read(t, adaWS)

	guestWS := dial(t, wsURL, nil)
	send(t, guestWS, command("authenticate", `,"session_token":"`+guests[0].Token+`"`))
	_, _ = read(t, guestWS)
	_, _ = read(t, guestWS)
	_, _ = read(t, adaWS) // presence room_updated

	// Ada leaves mid-game over HTTP while on turn (seat 0):
	// 1) adaWS closes with 1000
	// 2) guestWS gets room_updated showing Bot Ace at seat 0
	// 3) Bot Ace plays the opening move automatically (state_updated with game_revision 2)
	// 4) Ada trying to rejoin gets 409 room_started
	status, raw = postJSON(t, server, "/telegram/session/leave",
		fmt.Sprintf(`{"version":3,"type":"telegram_leave_room","command_id":"55555555-5555-4555-8555-555555555555","init_data":%s,"room_code":"%s"}`, initAdaJSON, ada.RoomCode))
	if status != http.StatusOK {
		t.Fatalf("mid-game leave status = %d: %s", status, raw)
	}
	must(t, adaWS.SetReadDeadline(time.Now().Add(readBudget)))
	_, _, err = adaWS.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("adaWS close err = %v, want 1000", err)
	}

	_, takeoverRaw := read(t, guestWS)
	var takeover protocol.StateEvent
	must(t, json.Unmarshal(takeoverRaw, &takeover))
	if takeover.Type != protocol.TypeRoomUpdated || takeover.State.Members[0].Kind != protocol.KindBot {
		t.Fatalf("expected bot takeover room_updated, got: %s", takeoverRaw)
	}

	_, botMoveRaw := read(t, guestWS)
	var botMove protocol.StateEvent
	must(t, json.Unmarshal(botMoveRaw, &botMove))
	if botMove.Type != protocol.TypeStateUpdated || botMove.State.Game == nil || botMove.State.Game.GameRevision != 2 {
		t.Fatalf("expected takeover bot opening move state_updated rev 2, got: %s", botMoveRaw)
	}

	status, raw = postJSON(t, server, "/telegram/rooms/join",
		fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"66666666-6666-4666-8666-666666666666","init_data":%s,"room_code":"%s"}`, initAdaJSON, ada.RoomCode))
	if status != http.StatusConflict {
		t.Fatalf("rejoin after explicit mid-game leave status = %d, want 409: %s", status, raw)
	}
	var rej protocol.CommandResult
	must(t, json.Unmarshal(raw, &rej))
	if rej.Error == nil || rej.Error.Code != protocol.ErrRoomStarted {
		t.Fatalf("rejoin after explicit mid-game leave error = %s, want room_started", raw)
	}
}

func TestTelegramFinishedRoomAutoLeaveClosesActiveWebSocket(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	verifier, err := telegram.NewVerifier(liveTgBotToken, telegram.Options{Now: func() time.Time { return now }})
	must(t, err)
	m := rooms.New(rooms.Options{NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil }})
	sockets, err := live.New(m, live.Options{
		TelegramVerifier: verifier,
		BotDelay:         func() time.Duration { return 5 * time.Millisecond },
	})
	must(t, err)
	server := httptest.NewServer(httpapi.Handler(sockets))
	t.Cleanup(func() { must(t, sockets.Close()); server.Close() })
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"

	initAda := signLiveInitData(now, 6101, "Ada")
	initAdaJSON, _ := json.Marshal(initAda)

	// Start a solo Telegram practice game and complete it quickly via fast-forward or playing out.
	status, raw := postJSON(t, server, "/telegram/rooms/practice",
		fmt.Sprintf(`{"version":3,"type":"telegram_create_practice_room","command_id":"%s","init_data":%s,"difficulty":"easy"}`, commandID, initAdaJSON))
	if status != http.StatusCreated {
		t.Fatalf("practice status = %d: %s", status, raw)
	}
	var practice protocol.RegistrationResponse
	must(t, json.Unmarshal(raw, &practice))

	// Connect Ada on Device 1 and play out seat 0's hand (3..7D, 8..QD, KD, AD, 2D) so bots fast-forward to Complete!
	adaWS := dial(t, wsURL, nil)
	send(t, adaWS, command("authenticate", `,"session_token":"`+practice.SessionToken+`"`))
	_, _ = read(t, adaWS) // accepted
	_, snapRaw := read(t, adaWS)
	var state protocol.StateEvent
	must(t, json.Unmarshal(snapRaw, &state))

	// Drive seat 0 legally (play opening 3D / lowest single when leading, pass when following) until the game completes.
	for step := 1; !state.State.Game.Complete; step++ {
		if state.State.Game.Turn != 0 {
			_, evRaw := read(t, adaWS)
			var ev protocol.StateEvent
			must(t, json.Unmarshal(evRaw, &ev))
			if ev.Type == protocol.TypeStateUpdated || ev.Type == protocol.TypeGameCompleted {
				state = ev
			}
			continue
		}
		cmdID := fmt.Sprintf("11111111-1111-4111-8111-%012d", step)
		if state.State.Game.CurrentPlay.Type == 0 {
			card := state.State.Game.Hand[0]
			if state.State.Game.Opening {
				card = protocol.Card{Rank: cards.Three, Suit: cards.Diamonds}
			}
			cardsJSON, _ := json.Marshal([]protocol.Card{card})
			send(t, adaWS, fmt.Sprintf(`{"version":3,"type":"play","command_id":"%s","game_id":"%s","expected_game_revision":%d,"cards":%s}`,
				cmdID, state.State.Game.GameID, state.State.Game.GameRevision, cardsJSON))
		} else {
			send(t, adaWS, fmt.Sprintf(`{"version":3,"type":"pass","command_id":"%s","game_id":"%s","expected_game_revision":%d}`,
				cmdID, state.State.Game.GameID, state.State.Game.GameRevision))
		}
		_, resRaw := read(t, adaWS) // accepted command_result
		var res protocol.CommandResult
		must(t, json.Unmarshal(resRaw, &res))
		if res.Status != protocol.StatusAccepted {
			t.Fatalf("unexpected rejected move at step %d: %s", step, resRaw)
		}
		_, evRaw := read(t, adaWS)
		must(t, json.Unmarshal(evRaw, &state))
	}

	// Now Ada taps another room's invite link from Device 2: finished practice room auto-leaves and closes adaWS with 1000!
	otherRoom, err := m.CreateSession("Friend")
	must(t, err)
	status, raw = postJSON(t, server, "/telegram/rooms/join",
		fmt.Sprintf(`{"version":3,"type":"telegram_join_room","command_id":"77777777-7777-4777-8777-777777777777","init_data":%s,"room_code":"%s"}`, initAdaJSON, otherRoom.Identity.RoomCode))
	if status != http.StatusCreated {
		t.Fatalf("join other room after finished practice status = %d, want 201: %s", status, raw)
	}
	must(t, adaWS.SetReadDeadline(time.Now().Add(readBudget)))
	_, _, err = adaWS.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("adaWS close after finished-room auto-leave = %v, want 1000", err)
	}
	if _, err := m.Lookup(practice.RoomCode); err != rooms.ErrRoomNotFound {
		t.Fatalf("finished practice room was not deleted on auto-leave: err=%v", err)
	}
}
