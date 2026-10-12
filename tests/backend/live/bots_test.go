package live_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
)

// memberObjects returns the exact member objects of a freshly synced state, so
// absent fields and null-versus-empty values are visible.
func memberObjects(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	var wire struct {
		State struct {
			Members []map[string]any `json:"members"`
		} `json:"state"`
	}
	must(t, json.Unmarshal(raw, &wire))
	return wire.State.Members
}

// AC1, AC3, AC5: the host's add and remove each produce an accepted result and
// then one room_updated for every connected human, and the wire carries
// kind/difficulty on every member with an explicit null for humans.
func TestAddAndRemoveBotBroadcastToEveryHumanWithExactMemberFields(t *testing.T) {
	m, sessions := room(t, 2)
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	humans := func(i int) map[string]any {
		return map[string]any{"player_id": sessions[i].Identity.PlayerID, "display_name": p.states[0].Members[i].DisplayName, "ready": false, "connected": true, "kind": "human", "difficulty": nil, "stand_in": false}
	}

	p.mutate(t, 0, "add_bot", roomFields(p.states[0].RoomRevision, `,"difficulty":"easy"`), "room_updated")

	send(t, p.clients[1], command("sync_state", ""))
	_, raw := recovery(t, p.clients[1])
	bot := p.states[1].Members[2]
	wantMembers := []map[string]any{
		humans(0), humans(1),
		{"player_id": bot.PlayerID, "display_name": "Bot Ace", "ready": true, "connected": false, "kind": "bot", "difficulty": "easy", "stand_in": false},
	}
	if got := memberObjects(t, raw); !reflect.DeepEqual(got, wantMembers) || bot.PlayerID == "" {
		t.Fatalf("members after add_bot = %v, want %v", got, wantMembers)
	}

	p.mutate(t, 0, "remove_bot", roomFields(p.states[0].RoomRevision, `,"player_id":"`+bot.PlayerID+`"`), "room_updated")
	for _, state := range p.states {
		if len(state.Members) != 2 || state.Members[0].PlayerID != sessions[0].Identity.PlayerID || state.Members[1].PlayerID != sessions[1].Identity.PlayerID {
			t.Fatalf("members after remove_bot = %+v, want the two humans", state.Members)
		}
	}
}

// AC7, AC9: the domain rejections reach the client as the documented codes, and
// a client-named target cannot be a human (the security-relevant case).
func TestBotCommandRejectionsMapToWireErrorsWithoutChangingState(t *testing.T) {
	t.Run("remove_bot naming a human", func(t *testing.T) {
		m, sessions := room(t, 2)
		p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
		p.reject(t, 0, "remove_bot", roomFields(p.states[0].RoomRevision, `,"player_id":"`+sessions[1].Identity.PlayerID+`"`), protocol.ErrInvalidMessage, false)
	})
	t.Run("add_bot to a full room", func(t *testing.T) {
		m, sessions := room(t, 4)
		p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
		p.reject(t, 0, "add_bot", roomFields(p.states[0].RoomRevision, `,"difficulty":"easy"`), protocol.ErrRoomFull, false)
	})
}

// AC12: the last human leaving a room that still has bots ends the room, so the
// departed token is dead, with the same accepted-then-close-1000 shape as any
// leave.
func TestLastHumanLeavingARoomWithBotsRevokesTheirToken(t *testing.T) {
	m, sessions := room(t, 1)
	url := serve(t, m, live.Options{})
	p := connectCommands(t, m, sessions, url)
	p.mutate(t, 0, "add_bot", roomFields(p.states[0].RoomRevision, `,"difficulty":"easy"`), "room_updated")

	raw, id := intent("leave_room", roomFields(p.states[0].RoomRevision, ""))
	send(t, p.clients[0], raw)
	intentResult(t, p.clients[0], "accepted", "", id, sessions)
	closed(t, p.clients[0], 1000)

	attempt := dial(t, url, nil)
	raw, id = intent("authenticate", `,"session_token":"`+sessions[0].Token+`"`)
	send(t, attempt, raw)
	invalidSession(t, attempt, id, []string{sessions[0].Token, p.states[0].RoomCode})
}
