package protocol_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/protocol"
)

const commandID = "11111111-1111-4111-8111-111111111111"
const joinCommandID = "22222222-2222-4222-8222-222222222222"
const practiceCommandID = "33333333-3333-4333-8333-333333333333"
const tgSessionCommandID = "44444444-4444-4444-8444-444444444444"
const tgCreateCommandID = "55555555-5555-4555-8555-555555555555"
const tgJoinCommandID = "66666666-6666-4666-8666-666666666666"
const tgPracticeCommandID = "77777777-7777-4777-8777-777777777777"
const tgLeaveCommandID = "88888888-8888-4888-8888-888888888888"
const tgInviteCommandID = "99999999-9999-4999-8999-999999999999"
const syntheticInitData = "auth_date=1735689600&user=%7B%22id%22%3A42%2C%22first_name%22%3A%22Ada%22%7D&hash=0000000000000000000000000000000000000000000000000000000000000000"
const sessionToken = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
const joinToken = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
const practiceToken = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCA"

func envelope(kind string) protocol.Envelope {
	return protocol.Envelope{Version: protocol.Version, Type: kind}
}

func command(kind string) protocol.Command {
	return protocol.Command{Envelope: envelope(kind), CommandID: commandID}
}

func roomCommand(kind string) protocol.RoomMutationCommand {
	return protocol.RoomMutationCommand{Command: command(kind), ExpectedRoomRevision: 5}
}

func gameCommand(kind string) protocol.GameCommand {
	return protocol.GameCommand{Command: command(kind), GameID: "game-opaque-a", ExpectedGameRevision: 1}
}

func pointer[T any](value T) *T { return &value }

func human(id, name string, ready, connected bool) protocol.Member {
	return protocol.Member{PlayerID: id, DisplayName: name, Ready: ready, Connected: connected, Kind: protocol.KindHuman}
}

func decodeJSON(t *testing.T, encoded []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(encoded, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

// Compare complete objects rather than decoding expected JSON into DTOs, which
// would ignore accidental new fields and make wire privacy regressions invisible.
func assertJSON(t *testing.T, payload any, expected json.RawMessage) []byte {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decodeJSON(t, encoded), decodeJSON(t, expected)) {
		t.Fatalf("wire JSON = %s\nwant fixture = %s", encoded, expected)
	}
	return encoded
}

// Every nested object is inspected, including fields outside the intended hand.
func assertPrivateState(t *testing.T, encoded []byte, allowed []protocol.Card) {
	t.Helper()
	for _, token := range []string{sessionToken, joinToken} {
		digest := sha256.Sum256([]byte(token))
		digestArray, err := json.Marshal(digest)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{token, string(digestArray), hex.EncodeToString(digest[:]), base64.StdEncoding.EncodeToString(digest[:]), base64.RawURLEncoding.EncodeToString(digest[:])} {
			if strings.Contains(string(encoded), secret) {
				t.Fatal("complete state event exposed a credential or digest")
			}
		}
	}
	want, got := map[protocol.Card]int{}, map[protocol.Card]int{}
	for _, card := range allowed {
		want[card]++
	}
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			var rank, suit float64
			var rankOK, suitOK bool
			for key, child := range value {
				normalized := strings.ReplaceAll(strings.ToLower(key), "_", "")
				switch normalized {
				case "sessiontoken", "tokendigest", "credential", "credentials", "hands", "opponenthands", "telegramuserid", "initdata":
					t.Fatalf("state event contains private field %q", key)
				case "rank":
					rank, rankOK = child.(float64)
				case "suit":
					suit, suitOK = child.(float64)
				}
				visit(child)
			}
			if rankOK && suitOK {
				got[protocol.Card{Rank: cards.Rank(rank), Suit: cards.Suit(suit)}]++
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	visit(decodeJSON(t, encoded))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("complete state card inventory = %v; want only own/public cards %v", got, want)
	}
}

func TestMessagesMatchSharedWireFixtures(t *testing.T) {
	data, err := os.ReadFile("../../protocol/fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	fixtures := make(map[string]map[string]json.RawMessage)
	// The invalid section is documentation, not a runtime validation test.
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	for _, section := range []string{"registration_requests", "telegram_requests", "commands", "registration_responses", "telegram_responses", "events"} {
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(root[section], &entries); err != nil {
			t.Fatal(err)
		}
		fixtures[section] = entries
	}
	for _, operation := range []string{"create_room", "join_room", "create_practice_room"} {
		t.Run("registration_correlation/"+operation, func(t *testing.T) {
			request := decodeJSON(t, fixtures["registration_requests"][operation]).(map[string]any)
			response := decodeJSON(t, fixtures["registration_responses"][operation]).(map[string]any)
			requestID, requestOK := request["command_id"].(string)
			responseID, responseOK := response["command_id"].(string)
			if !requestOK || !responseOK || requestID == "" || requestID != responseID {
				t.Fatalf("registration response command_id = %q, want request command_id %q", responseID, requestID)
			}
		})
	}
	for _, pair := range []struct{ request, response string }{
		{"telegram_session", "telegram_session_active"},
		{"telegram_session", "telegram_session_empty"},
		{"telegram_create_room", "telegram_create_room"},
		{"telegram_join_room", "telegram_join_room"},
		{"telegram_create_practice_room", "telegram_create_practice_room"},
		{"telegram_leave_room", "telegram_leave_room"},
		{"telegram_prepare_invite", "telegram_prepare_invite"},
	} {
		t.Run("telegram_correlation/"+pair.response, func(t *testing.T) {
			request := decodeJSON(t, fixtures["telegram_requests"][pair.request]).(map[string]any)
			response := decodeJSON(t, fixtures["telegram_responses"][pair.response]).(map[string]any)
			requestID, requestOK := request["command_id"].(string)
			responseID, responseOK := response["command_id"].(string)
			if !requestOK || !responseOK || requestID == "" || requestID != responseID {
				t.Fatalf("telegram response command_id = %q, want request command_id %q", responseID, requestID)
			}
		})
	}

	lobby := protocol.RoomState{RoomCode: "ABCDEF", HostID: "player-a", SelfPlayerID: "player-a",
		Members: protocol.List[protocol.Member]{
			human("player-a", "Åda 🐾", false, true),
			human("player-b", "Åda 🐾", false, false),
		}, RoomRevision: 2}
	withBot := lobby
	withBot.Members = append(append(protocol.List[protocol.Member](nil), lobby.Members...),
		protocol.Member{PlayerID: "player-c", DisplayName: "Bot Ace", Ready: true, Kind: protocol.KindBot, Difficulty: pointer(protocol.DifficultyEasy)},
		protocol.Member{PlayerID: "player-d", DisplayName: "Bot King", Ready: true, Kind: protocol.KindBot, Difficulty: pointer(protocol.DifficultyHard)})
	withBot.RoomRevision = 3
	// An intentionally unsorted 13-card own hand protects preservation of order.
	own := protocol.List[protocol.Card]{
		{Rank: cards.Two, Suit: cards.Diamonds}, {Rank: cards.Three, Suit: cards.Diamonds},
		{Rank: cards.Four, Suit: cards.Diamonds}, {Rank: cards.Five, Suit: cards.Diamonds},
		{Rank: cards.Six, Suit: cards.Diamonds}, {Rank: cards.Seven, Suit: cards.Diamonds},
		{Rank: cards.Eight, Suit: cards.Diamonds}, {Rank: cards.Nine, Suit: cards.Diamonds},
		{Rank: cards.Ten, Suit: cards.Diamonds}, {Rank: cards.Jack, Suit: cards.Diamonds},
		{Rank: cards.Queen, Suit: cards.Diamonds}, {Rank: cards.King, Suit: cards.Diamonds},
		{Rank: cards.Ace, Suit: cards.Diamonds},
	}
	opening := protocol.GameState{GameID: "game-opaque-a", GameRevision: 1, Seat: 0, Hand: own,
		HandCounts: [4]int{13, 13, 13, 13}, Turn: 0, LastPlayer: -1, Opening: true, Winner: -1}
	move := opening
	move.GameRevision, move.Turn, move.LastPlayer, move.Opening = 2, 1, 0, false
	move.Hand = append(protocol.List[protocol.Card]{own[0]}, own[2:]...)
	move.HandCounts = [4]int{12, 13, 13, 13}
	move.CurrentPlay = protocol.Combination{Type: combinations.Single, Cards: protocol.List[protocol.Card]{{Rank: cards.Three, Suit: cards.Diamonds}}}
	reset := move
	reset.GameRevision, reset.Turn, reset.CurrentPlay = 5, 0, protocol.Combination{}
	complete := reset
	complete.GameRevision, complete.Hand, complete.HandCounts = 50, nil, [4]int{0, 0, 0, 13}
	complete.Turn, complete.LastPlayer, complete.Complete, complete.Winner = -1, 2, true, 0
	complete.Placements = protocol.List[int]{0, 1, 2, 3}
	complete.CurrentPlay = protocol.Combination{Type: combinations.Single, Cards: protocol.List[protocol.Card]{{Rank: cards.Two, Suit: cards.Diamonds}}}
	members := protocol.List[protocol.Member]{
		human("player-a", "Åda 🐾", true, true),
		human("player-b", "Åda 🐾", true, true),
		human("player-c", "Cy", true, true),
		human("player-d", "Dee", true, true),
	}
	state := func(game protocol.GameState, revision int64) protocol.RoomState {
		return protocol.RoomState{RoomCode: "ABCDEF", HostID: "player-a", SelfPlayerID: "player-a", Members: members, Started: true, RoomRevision: revision, Game: &game}
	}
	// Seat 1 is on turn in the move, disconnected, and played for by a bot.
	// stand_in is a required member field on every member, true here.
	moveState := state(move, 10)
	moveState.Members = append(protocol.List[protocol.Member](nil), members...)
	moveState.Members[1].Connected, moveState.Members[1].StandIn = false, true
	recovery := state(reset, 16)
	recovery.Members = append(protocol.List[protocol.Member](nil), members...)
	recovery.Members[3].Connected = false
	accepted := protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(commandID), Status: protocol.StatusAccepted,
		RoomCode: pointer("ABCDEF"), RoomRevision: pointer(int64(10)), GameID: pointer("game-opaque-a"), GameRevision: pointer(int64(2))}
	acceptedLobby := protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(commandID), Status: protocol.StatusAccepted, RoomCode: pointer("ABCDEF"), RoomRevision: pointer(int64(2))}
	rejected := protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(commandID), Status: protocol.StatusRejected,
		RoomCode: pointer("ABCDEF"), RoomRevision: pointer(int64(13)), GameID: pointer("game-opaque-a"), GameRevision: pointer(int64(5)),
		Error: &protocol.Error{Code: protocol.ErrStaleGameRevision, Message: "Recover current state before retrying."}}
	rejectedPlay := rejected
	rejectedPlay.Error = &protocol.Error{Code: protocol.ErrInvalidPlay, Message: "The play is invalid.", Reason: pointer(protocol.ReasonTripletsDisabled)}

	tests := []struct {
		section, name string
		payload       any
		allowed       []protocol.Card
	}{
		{"registration_requests", "create_room", protocol.CreateRoomRequest{Command: command(protocol.TypeCreateRoom), DisplayName: "Åda 🐾"}, nil},
		{"registration_requests", "join_room", protocol.JoinRoomRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeJoinRoom), CommandID: joinCommandID}, RoomCode: "ABCDEF", DisplayName: "Åda 🐾"}, nil},
		{"registration_requests", "create_practice_room", protocol.CreatePracticeRoomRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeCreatePracticeRoom), CommandID: practiceCommandID}, DisplayName: "Åda 🐾", Difficulty: protocol.DifficultyHard}, nil},
		{"telegram_requests", "telegram_session", protocol.TelegramSessionRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeTelegramSession), CommandID: tgSessionCommandID}, InitData: syntheticInitData}, nil},
		{"telegram_requests", "telegram_create_room", protocol.TelegramCreateRoomRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeTelegramCreateRoom), CommandID: tgCreateCommandID}, InitData: syntheticInitData}, nil},
		{"telegram_requests", "telegram_join_room", protocol.TelegramJoinRoomRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeTelegramJoinRoom), CommandID: tgJoinCommandID}, InitData: syntheticInitData, RoomCode: "ABCDEF"}, nil},
		{"telegram_requests", "telegram_create_practice_room", protocol.TelegramCreatePracticeRoomRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeTelegramCreatePracticeRoom), CommandID: tgPracticeCommandID}, InitData: syntheticInitData, Difficulty: protocol.DifficultyHard}, nil},
		{"telegram_requests", "telegram_leave_room", protocol.TelegramLeaveRoomRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeTelegramLeaveRoom), CommandID: tgLeaveCommandID}, InitData: syntheticInitData, RoomCode: "ABCDEF"}, nil},
		{"telegram_requests", "telegram_prepare_invite", protocol.TelegramPrepareInviteRequest{Command: protocol.Command{Envelope: envelope(protocol.TypeTelegramPrepareInvite), CommandID: tgInviteCommandID}, InitData: syntheticInitData, RoomCode: "ABCDEF"}, nil},
		{"commands", "authenticate", protocol.AuthenticateCommand{Command: command(protocol.TypeAuthenticate), SessionToken: sessionToken}, nil},
		{"commands", "set_ready", protocol.SetReadyCommand{RoomMutationCommand: roomCommand(protocol.TypeSetReady), Ready: false}, nil},
		{"commands", "set_rules", protocol.SetRulesCommand{RoomMutationCommand: roomCommand(protocol.TypeSetRules), Rules: protocol.Rules{AllowTriplets: true}}, nil},
		{"commands", "leave_room", protocol.LeaveRoomCommand(roomCommand(protocol.TypeLeaveRoom)), nil},
		{"commands", "start_game", protocol.StartGameCommand(roomCommand(protocol.TypeStartGame)), nil},
		{"commands", "play", protocol.PlayCommand{GameCommand: gameCommand(protocol.TypePlay), Cards: protocol.List[protocol.Card]{{Rank: cards.Three, Suit: cards.Diamonds}}}, nil},
		{"commands", "pass", protocol.PassCommand(gameCommand(protocol.TypePass)), nil},
		// request_rematch carries only game_id: no room or game revision precondition.
		{"commands", "request_rematch", struct {
			protocol.Command
			GameID string `json:"game_id"`
		}{command(protocol.TypeRequestRematch), "game-opaque-a"}, nil},
		{"commands", "return_to_lobby", protocol.ReturnToLobbyCommand{Command: command(protocol.TypeReturnToLobby), GameID: "game-opaque-a"}, nil},
		{"commands", "rematch_with_difficulty", protocol.RematchWithDifficultyCommand{Command: command(protocol.TypeRematchWithDifficulty), GameID: "game-opaque-a", Difficulty: protocol.DifficultyHard}, nil},
		{"commands", "add_bot", protocol.AddBotCommand{RoomMutationCommand: roomCommand(protocol.TypeAddBot), Difficulty: protocol.DifficultyHard}, nil},
		{"commands", "remove_bot", protocol.RemoveBotCommand{RoomMutationCommand: roomCommand(protocol.TypeRemoveBot), PlayerID: "player-c"}, nil},
		{"commands", "sync_state", protocol.SyncStateCommand(command(protocol.TypeSyncState)), nil},
		{"commands", "heartbeat", protocol.Heartbeat{Envelope: envelope(protocol.TypeHeartbeat), Payload: "7"}, nil},
		{"registration_responses", "create_room", protocol.RegistrationResponse{Envelope: envelope(protocol.TypeSessionCreated), CommandID: commandID, SessionToken: sessionToken, RoomCode: "ABCDEF", PlayerID: "player-a"}, nil},
		{"registration_responses", "join_room", protocol.RegistrationResponse{Envelope: envelope(protocol.TypeSessionCreated), CommandID: joinCommandID, SessionToken: joinToken, RoomCode: "ABCDEF", PlayerID: "player-b"}, nil},
		{"registration_responses", "create_practice_room", protocol.RegistrationResponse{Envelope: envelope(protocol.TypeSessionCreated), CommandID: practiceCommandID, SessionToken: practiceToken, RoomCode: "ABCDEF", PlayerID: "player-a"}, nil},
		{"telegram_responses", "telegram_session_active", protocol.TelegramSessionResponse{Envelope: envelope(protocol.TypeTelegramSession), CommandID: tgSessionCommandID, SessionToken: pointer(sessionToken), RoomCode: pointer("ABCDEF"), PlayerID: pointer("player-a")}, nil},
		{"telegram_responses", "telegram_session_empty", protocol.TelegramSessionResponse{Envelope: envelope(protocol.TypeTelegramSession), CommandID: tgSessionCommandID}, nil},
		{"telegram_responses", "telegram_create_room", protocol.RegistrationResponse{Envelope: envelope(protocol.TypeSessionCreated), CommandID: tgCreateCommandID, SessionToken: sessionToken, RoomCode: "ABCDEF", PlayerID: "player-a"}, nil},
		{"telegram_responses", "telegram_join_room", protocol.RegistrationResponse{Envelope: envelope(protocol.TypeSessionCreated), CommandID: tgJoinCommandID, SessionToken: joinToken, RoomCode: "ABCDEF", PlayerID: "player-b"}, nil},
		{"telegram_responses", "telegram_create_practice_room", protocol.RegistrationResponse{Envelope: envelope(protocol.TypeSessionCreated), CommandID: tgPracticeCommandID, SessionToken: practiceToken, RoomCode: "ABCDEF", PlayerID: "player-a"}, nil},
		{"telegram_responses", "telegram_leave_room", protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(tgLeaveCommandID), Status: protocol.StatusAccepted, RoomCode: pointer("ABCDEF"), RoomRevision: pointer(int64(3))}, nil},
		{"telegram_responses", "telegram_prepare_invite", protocol.TelegramPrepareInviteResponse{Envelope: envelope(protocol.TypeTelegramPrepareInvite), CommandID: tgInviteCommandID, PreparedMessageID: "msg-prepared-1", ExpirationDate: 1735690200}, nil},
		{"events", "lobby", protocol.StateEvent{Envelope: envelope(protocol.TypeStateSnapshot), State: lobby}, nil},
		{"events", "room_updated", protocol.StateEvent{Envelope: envelope(protocol.TypeRoomUpdated), State: withBot}, nil},
		{"events", "game_started", protocol.StateEvent{Envelope: envelope(protocol.TypeGameStarted), State: state(opening, 9)}, own},
		{"events", "move", protocol.StateEvent{Envelope: envelope(protocol.TypeStateUpdated), State: moveState}, append(append([]protocol.Card{}, move.Hand...), protocol.Card{Rank: cards.Three, Suit: cards.Diamonds})},
		{"events", "trick_reset", protocol.StateEvent{Envelope: envelope(protocol.TypeStateUpdated), State: state(reset, 13)}, move.Hand},
		{"events", "game_completed", protocol.StateEvent{Envelope: envelope(protocol.TypeGameCompleted), State: state(complete, 58)}, []protocol.Card{{Rank: cards.Two, Suit: cards.Diamonds}}},
		{"events", "recovery", protocol.StateEvent{Envelope: envelope(protocol.TypeStateSnapshot), State: recovery}, move.Hand},
		{"events", "accepted", accepted, nil},
		{"events", "accepted_lobby", acceptedLobby, nil},
		{"events", "rejected", rejected, nil},
		{"events", "rejected_invalid_play", rejectedPlay, nil},
		{"events", "registration_rejected", protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(joinCommandID), Status: protocol.StatusRejected, Error: &protocol.Error{Code: protocol.ErrRoomFull, Message: "The room is full."}}, nil},
		{"events", "telegram_conflict", protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(tgJoinCommandID), Status: protocol.StatusRejected, RoomCode: pointer("ABCDEF"), RoomRevision: pointer(int64(5)), Error: &protocol.Error{Code: protocol.ErrAlreadyInRoom, Message: "You already hold a seat in another room."}}, nil},
		{"events", "telegram_auth_rejected", protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(tgSessionCommandID), Status: protocol.StatusRejected, Error: &protocol.Error{Code: protocol.ErrInvalidTelegramAuth, Message: "The Telegram authentication payload is invalid or expired."}}, nil},
		{"events", "telegram_unavailable", protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), CommandID: pointer(tgSessionCommandID), Status: protocol.StatusRejected, Error: &protocol.Error{Code: protocol.ErrTelegramUnavailable, Message: "Telegram authentication is not configured on this server."}}, nil},
		{"events", "heartbeat", protocol.Heartbeat{Envelope: envelope(protocol.TypeHeartbeat), Payload: "7"}, nil},
		{"events", "uncorrelated_error", protocol.CommandResult{Envelope: envelope(protocol.TypeCommandResult), Status: protocol.StatusRejected, Error: &protocol.Error{Code: protocol.ErrInvalidMessage, Message: "The message is malformed."}}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.section+"/"+tc.name, func(t *testing.T) {
			expected, ok := fixtures[tc.section][tc.name]
			if !ok {
				t.Fatal("missing shared fixture")
			}
			encoded := assertJSON(t, tc.payload, expected)
			if _, ok := tc.payload.(protocol.StateEvent); ok {
				assertPrivateState(t, encoded, tc.allowed)
			}
		})
		delete(fixtures[tc.section], tc.name)
	}
	for section, remaining := range fixtures {
		if len(remaining) != 0 {
			t.Fatalf("unexercised %s fixtures: %v", section, remaining)
		}
	}
}

func TestEmptyListsAndDomainEnumWireValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		list any
	}{
		{"empty cards", protocol.List[protocol.Card]{}},
		{"nil members", protocol.List[protocol.Member](nil)},
	} {
		t.Run(tc.name, func(t *testing.T) { assertJSON(t, tc.list, json.RawMessage(`[]`)) })
	}
	// Variables, unlike untyped constants, make accidental parallel numeric types
	// a compile error. Numeric mappings are checked against hand-written wire JSON.
	ranks := []cards.Rank{cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven, cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen, cards.King, cards.Ace, cards.Two}
	wireCards := protocol.List[protocol.Card]{}
	for _, rank := range ranks {
		wireCards = append(wireCards, protocol.Card{Rank: rank, Suit: cards.Diamonds})
	}
	assertJSON(t, wireCards, json.RawMessage(`[{"rank":1,"suit":1},{"rank":2,"suit":1},{"rank":3,"suit":1},{"rank":4,"suit":1},{"rank":5,"suit":1},{"rank":6,"suit":1},{"rank":7,"suit":1},{"rank":8,"suit":1},{"rank":9,"suit":1},{"rank":10,"suit":1},{"rank":11,"suit":1},{"rank":12,"suit":1},{"rank":13,"suit":1}]`))
	wireCards = protocol.List[protocol.Card]{}
	for _, suit := range []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts, cards.Spades} {
		wireCards = append(wireCards, protocol.Card{Rank: cards.Three, Suit: suit})
	}
	assertJSON(t, wireCards, json.RawMessage(`[{"rank":1,"suit":1},{"rank":1,"suit":2},{"rank":1,"suit":3},{"rank":1,"suit":4}]`))
	var wireCombinations []protocol.Combination
	for _, kind := range []combinations.Type{combinations.Invalid, combinations.Single, combinations.Pair, combinations.Triplet, combinations.Straight, combinations.Flush, combinations.FullHouse, combinations.FourOfAKind, combinations.StraightFlush} {
		wireCombinations = append(wireCombinations, protocol.Combination{Type: kind})
	}
	assertJSON(t, wireCombinations, json.RawMessage(`[{"type":0,"cards":[]},{"type":1,"cards":[]},{"type":2,"cards":[]},{"type":3,"cards":[]},{"type":4,"cards":[]},{"type":5,"cards":[]},{"type":6,"cards":[]},{"type":7,"cards":[]},{"type":8,"cards":[]}]`))
}
