package live_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"github.com/gorilla/websocket"
)

type invalidFixture struct {
	Name      string             `json:"name"`
	Transport string             `json:"transport"`
	Raw       string             `json:"raw"`
	ErrorCode protocol.ErrorCode `json:"error_code"`
	CloseCode *int               `json:"close_code"`
}

func fixtures(t *testing.T) (map[string]json.RawMessage, []invalidFixture) {
	t.Helper()
	raw, err := os.ReadFile("../../protocol/fixtures.json")
	must(t, err)
	var data struct {
		Commands map[string]json.RawMessage `json:"commands"`
		Invalid  []invalidFixture           `json:"invalid"`
	}
	must(t, json.Unmarshal(raw, &data))
	return data.Commands, data.Invalid
}

func TestStructuralRejectionsDoNotMutateAndLeaveSocketUsable(t *testing.T) {
	_, invalid := fixtures(t)
	type example struct {
		name, raw    string
		code         protocol.ErrorCode
		uncorrelated bool
	}
	var cases []example
	for _, f := range invalid {
		if f.Transport == "websocket" && f.CloseCode == nil {
			cases = append(cases, example{f.Name, f.Raw, f.ErrorCode, f.Name == "malformed_json" || f.Name == "missing_command_id"})
		}
	}
	invalidMessage := protocol.ErrInvalidMessage
	cases = append(cases,
		example{"client identity cannot override token", command("authenticate", `,"session_token":"@valid-token@","player_id":"other-player","room_code":"OTHER","seat":3`), invalidMessage, false},
		example{"non-object", `[]`, invalidMessage, true},
		example{"trailing JSON", command("sync_state", "") + ` {}`, invalidMessage, true},
		example{"null command id", `{"version":2,"type":"sync_state","command_id":null}`, invalidMessage, true},
		example{"malformed UUID", `{"version":2,"type":"sync_state","command_id":"not-a-uuid"}`, invalidMessage, true},
		example{"fractional version", `{"version":1.5,"type":"sync_state","command_id":"` + commandID + `"}`, invalidMessage, false},
		example{"null version", `{"version":null,"type":"sync_state","command_id":"` + commandID + `"}`, invalidMessage, false},
		example{"string version", `{"version":"2","type":"sync_state","command_id":"` + commandID + `"}`, invalidMessage, false},
		example{"null type", `{"version":2,"type":null,"command_id":"` + commandID + `"}`, invalidMessage, false},
		// An echo is not a command: it carries exactly version, type and a non-empty
		// string payload. Like any malformed frame, a rejection is correlated only by
		// a valid command_id.
		example{"heartbeat missing payload", `{"version":2,"type":"heartbeat"}`, invalidMessage, true},
		example{"heartbeat empty payload", `{"version":2,"type":"heartbeat","payload":""}`, invalidMessage, true},
		example{"heartbeat non-string payload", `{"version":2,"type":"heartbeat","payload":7}`, invalidMessage, true},
		example{"heartbeat extra key", `{"version":2,"type":"heartbeat","payload":"1","extra":true}`, invalidMessage, true},
		example{"heartbeat with command id", `{"version":2,"type":"heartbeat","payload":"1","command_id":"` + commandID + `"}`, invalidMessage, false},
		example{"null ready", command("set_ready", `,"expected_room_revision":1,"ready":null`), invalidMessage, false},
		example{"string ready", command("set_ready", `,"expected_room_revision":1,"ready":"true"`), invalidMessage, false},
		example{"missing ready", command("set_ready", `,"expected_room_revision":1`), invalidMessage, false},
		example{"revision zero", command("leave_room", `,"expected_room_revision":0`), invalidMessage, false},
		example{"revision above safe integer", command("start_game", `,"expected_room_revision":9007199254740992`), invalidMessage, false},
		example{"fractional revision", command("set_ready", `,"expected_room_revision":1.5,"ready":false`), invalidMessage, false},
		example{"string revision", command("set_ready", `,"expected_room_revision":"1","ready":false`), invalidMessage, false},
		example{"null rules", command("set_rules", `,"expected_room_revision":1,"rules":null`), invalidMessage, false},
		example{"missing nested rule", command("set_rules", `,"expected_room_revision":1,"rules":{}`), invalidMessage, false},
		example{"duplicate nested rule", command("set_rules", `,"expected_room_revision":1,"rules":{"allow_triplets":false,"allow_triplets":true}`), invalidMessage, false},
		example{"unknown nested rule", command("set_rules", `,"expected_room_revision":1,"rules":{"allow_triplets":false,"house_rule":true}`), invalidMessage, false},
		example{"null nested rule", command("set_rules", `,"expected_room_revision":1,"rules":{"allow_triplets":null}`), invalidMessage, false},
		example{"missing game revision", command("pass", `,"game_id":"opaque"`), invalidMessage, false},
		example{"empty game id", command("pass", `,"game_id":"","expected_game_revision":1`), invalidMessage, false},
		example{"null game id", command("pass", `,"game_id":null,"expected_game_revision":1`), invalidMessage, false},
		example{"add_bot missing difficulty", command("add_bot", `,"expected_room_revision":1`), invalidMessage, false},
		example{"add_bot extra key", command("add_bot", `,"expected_room_revision":1,"difficulty":"easy","display_name":"Ace"`), invalidMessage, false},
		example{"remove_bot missing player id", command("remove_bot", `,"expected_room_revision":1`), invalidMessage, false},
		example{"remove_bot non-string player id", command("remove_bot", `,"expected_room_revision":1,"player_id":7`), invalidMessage, false},
		example{"remove_bot empty player id", command("remove_bot", `,"expected_room_revision":1,"player_id":""`), invalidMessage, false},
		example{"rematch missing game id", command("request_rematch", ``), invalidMessage, false},
		example{"rematch empty game id", command("request_rematch", `,"game_id":""`), invalidMessage, false},
		example{"rematch room revision", command("request_rematch", `,"game_id":"opaque","expected_room_revision":1`), invalidMessage, false},
		example{"return_to_lobby missing game id", command("return_to_lobby", ``), invalidMessage, false},
		example{"return_to_lobby empty game id", command("return_to_lobby", `,"game_id":""`), invalidMessage, false},
		example{"return_to_lobby game revision", command("return_to_lobby", `,"game_id":"opaque","expected_game_revision":1`), invalidMessage, false},
		example{"rematch_with_difficulty missing difficulty", command("rematch_with_difficulty", `,"game_id":"opaque"`), invalidMessage, false},
		example{"rematch_with_difficulty unknown difficulty", command("rematch_with_difficulty", `,"game_id":"opaque","difficulty":"medium"`), invalidMessage, false},
		example{"rematch_with_difficulty empty game id", command("rematch_with_difficulty", `,"game_id":"","difficulty":"hard"`), invalidMessage, false},
		example{"rematch_with_difficulty room revision", command("rematch_with_difficulty", `,"game_id":"opaque","difficulty":"hard","expected_room_revision":1`), invalidMessage, false},
		example{"negative game revision", command("pass", `,"game_id":"opaque","expected_game_revision":-1`), invalidMessage, false},
		example{"null cards", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":null`), invalidMessage, false},
		example{"null card", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[null]`), invalidMessage, false},
		example{"missing card suit", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":1}]`), invalidMessage, false},
		example{"duplicate card key", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":1,"rank":2,"suit":1}]`), invalidMessage, false},
		example{"unknown card key", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":1,"suit":1,"owner":"other"}]`), invalidMessage, false},
		example{"rank outside enum", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":14,"suit":1}]`), invalidMessage, false},
		example{"suit outside enum", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":1,"suit":0}]`), invalidMessage, false},
		example{"fractional card rank", command("play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":1.5,"suit":1}]`), invalidMessage, false},
		example{"invalid UTF8", command("pass", `,"game_id":"`+string([]byte{0xff})+`","expected_game_revision":1`), invalidMessage, false},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, sessions := room(t, 1)
			c := dial(t, serve(t, m, live.Options{}), nil)
			before, _ := authenticate(t, c, sessions[0].Token)
			send(t, c, strings.ReplaceAll(tc.raw, "@valid-token@", sessions[0].Token))
			correlation := id()
			if tc.uncorrelated {
				correlation = nil
			}
			// Invalid JSON/duplicates/UTF8 can make correlation unavailable.
			// If the server can extract an ID, it must still be the supplied ID.
			r := result(t, c, "rejected", tc.code, correlation, true)
			if strings.Contains(r.Error.Message, tc.raw) || strings.Contains(r.Error.Message, sessions[0].Token) {
				t.Fatal("error echoes private/raw input")
			}
			if !reflect.DeepEqual(syncState(t, c), before) {
				t.Fatal("malformed command mutated state or stranded socket")
			}
		})
	}
}

func TestValidMutationBoundaryValuesReachSemanticValidation(t *testing.T) {
	m, sessions := room(t, 1)
	p := connectCommands(t, m, sessions, serve(t, m, live.Options{}))
	// The safe integer maximum and Unicode opaque game IDs are valid wire
	// values. A lobby rejects them semantically rather than as invalid JSON.
	p.reject(t, 0, "set_ready", roomFields(9007199254740991, `,"ready":false`), protocol.ErrStaleRoomRevision, true)
	p.reject(t, 0, "pass", `,"game_id":"游戏","expected_game_revision":9007199254740991`, protocol.ErrGameNotStarted, false)
	p.reject(t, 0, "play", `,"game_id":"opaque","expected_game_revision":1,"cards":[{"rank":13,"suit":4}]`, protocol.ErrGameNotStarted, false)
}

func TestTransportClosuresAndByteLimitIncludingFragments(t *testing.T) {
	_, invalid := fixtures(t)
	unsupportedClose := 4002
	for _, tc := range []struct{ name, version string }{
		{"unsupported_version_zero", "0"},
		{"unsupported_version_negative", "-1"},
		{"unsupported_version_above_revision_limit", "9007199254740992"},
	} {
		invalid = append(invalid, invalidFixture{
			Name: tc.name, Transport: "websocket",
			Raw:       `{"version":` + tc.version + `,"type":"sync_state","command_id":"` + commandID + `"}`,
			ErrorCode: protocol.ErrUnsupportedVersion, CloseCode: &unsupportedClose,
		})
	}
	for _, f := range invalid {
		if f.ErrorCode != protocol.ErrUnsupportedVersion && f.Name != "binary_input" {
			continue
		}
		t.Run(f.Name, func(t *testing.T) {
			m, sessions := room(t, 1)
			c := dial(t, serve(t, m, live.Options{}), nil)
			authenticate(t, c, sessions[0].Token)
			if f.Name == "binary_input" {
				must(t, c.WriteMessage(websocket.BinaryMessage, []byte(f.Raw)))
				binaryClosed(t, c)
				return
			} else {
				send(t, c, f.Raw)
				result(t, c, "rejected", f.ErrorCode, id())
			}
			closed(t, c, *f.CloseCode)
		})
	}
	for _, fragmented := range []bool{false, true} {
		name := "single frame"
		if fragmented {
			name = "fragmented"
		}
		t.Run(name, func(t *testing.T) {
			m, sessions := room(t, 1)
			url := serve(t, m, live.Options{})
			d := websocket.Dialer{WriteBufferSize: 128}
			c, response, err := d.Dial(url, nil)
			if response != nil {
				response.Body.Close()
			}
			must(t, err)
			t.Cleanup(func() { c.Close() })
			authenticate(t, c, sessions[0].Token)
			valid := command("sync_state", "")
			send(t, c, valid+strings.Repeat(" ", 16384-len(valid)))
			recovery(t, c) // At-limit valid JSON must not be rejected.
			// 8,200 multibyte code points exceed 16KiB despite fewer runes.
			oversized := command("pass", `,"game_id":"`+strings.Repeat("é", 8200)+`","expected_game_revision":1`)
			if fragmented {
				writer, err := c.NextWriter(websocket.TextMessage)
				must(t, err)
				for start := 0; start < len(oversized); start += 100 {
					end := min(start+100, len(oversized))
					_, err = writer.Write([]byte(oversized[start:end]))
					must(t, err)
				}
				must(t, writer.Close())
			} else {
				send(t, c, oversized)
			}
			closed(t, c, 1009)
		})
	}
}
