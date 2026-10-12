package live

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

type command struct {
	mutation  rooms.Command
	kind      string
	id        *string
	token     string
	payload   string
	code      protocol.ErrorCode
	closeCode int
}

// decodeCommand checks JSON ambiguity before interpreting any credentials or
// dispatch fields. A duplicate key anywhere invalidates the whole command.
func decodeCommand(raw []byte, authenticated bool) command {
	c := command{code: protocol.ErrInvalidMessage}
	fields, ok := strictObject(raw)
	if !ok {
		return c
	}
	var identifier string
	if json.Unmarshal(fields["command_id"], &identifier) == nil && uuid(identifier) {
		c.id = &identifier
	}
	if json.Unmarshal(fields["type"], &c.kind) != nil || c.kind == "" {
		return c
	}
	// Credential absence/type errors have canonical invalid-session precedence.
	if c.kind == protocol.TypeAuthenticate {
		if json.Unmarshal(fields["session_token"], &c.token) != nil || c.token == "" {
			c.code, c.closeCode = protocol.ErrInvalidSession, protocol.CloseInvalidSession
			return c
		}
	}
	if !authenticated && c.kind != protocol.TypeAuthenticate {
		c.code, c.closeCode = protocol.ErrInvalidSession, protocol.CloseInvalidSession
		return c
	}
	version := bytes.TrimSpace(fields["version"])
	if !integerSyntax(version) {
		return c
	}
	if !bytes.Equal(version, []byte(strconv.Itoa(protocol.Version))) {
		c.code, c.closeCode = protocol.ErrUnsupportedVersion, protocol.CloseUnsupportedVersion
		return c
	}
	if c.kind == protocol.TypeHeartbeat {
		// The echo carries exactly version, type and a non-empty string payload. A
		// rejection is correlated only by a valid command_id, which is itself an
		// extra key here.
		if shape(fields, []string{"version", "type", "payload"}) && text(fields["payload"], &c.payload) && c.payload != "" {
			c.code = ""
		}
		return c
	}
	if c.id == nil {
		return c
	}
	keys := []string{"version", "type", "command_id"}
	valid := true
	switch c.kind {
	case protocol.TypeAuthenticate:
		keys = append(keys, "session_token")
	case protocol.TypeSyncState:
	case protocol.TypeSetReady, protocol.TypeSetRules, protocol.TypeLeaveRoom, protocol.TypeStartGame:
		keys = append(keys, "expected_room_revision")
		_, valid = integer(fields["expected_room_revision"], 1, protocol.MaxRevision)
		if c.kind == protocol.TypeSetReady {
			keys = append(keys, "ready")
			valid = valid && boolean(fields["ready"])
		}
		if c.kind == protocol.TypeSetRules {
			keys = append(keys, "rules")
			var rules map[string]json.RawMessage
			valid = valid && json.Unmarshal(fields["rules"], &rules) == nil && shape(rules, []string{"allow_triplets"}) && boolean(rules["allow_triplets"])
		}
	case protocol.TypeAddBot, protocol.TypeRemoveBot:
		keys = append(keys, "expected_room_revision")
		_, valid = integer(fields["expected_room_revision"], 1, protocol.MaxRevision)
		if c.kind == protocol.TypeAddBot {
			keys = append(keys, "difficulty")
			var difficulty string
			valid = valid && text(fields["difficulty"], &difficulty)
			_, known := roomDifficulties[protocol.Difficulty(difficulty)]
			valid = valid && known
		} else {
			keys = append(keys, "player_id")
			var target string
			valid = valid && text(fields["player_id"], &target) && target != ""
		}
	case protocol.TypePlay, protocol.TypePass:
		keys = append(keys, "game_id", "expected_game_revision")
		var gameID string
		_, valid = integer(fields["expected_game_revision"], 1, protocol.MaxRevision)
		valid = valid && json.Unmarshal(fields["game_id"], &gameID) == nil && gameID != ""
		if c.kind == protocol.TypePlay {
			keys = append(keys, "cards")
			var cards []json.RawMessage
			valid = valid && json.Unmarshal(fields["cards"], &cards) == nil && cards != nil
			for _, card := range cards {
				var fields map[string]json.RawMessage
				if json.Unmarshal(card, &fields) != nil || !shape(fields, []string{"rank", "suit"}) {
					valid = false
					break
				}
				_, rank := integer(fields["rank"], 1, 13)
				_, suit := integer(fields["suit"], 1, 4)
				valid = valid && rank && suit
			}
		}
	case protocol.TypeRequestRematch, protocol.TypeReturnToLobby:
		keys = append(keys, "game_id")
		var gameID string
		valid = json.Unmarshal(fields["game_id"], &gameID) == nil && gameID != ""
	case protocol.TypeRematchWithDifficulty:
		keys = append(keys, "game_id", "difficulty")
		var gameID, difficulty string
		valid = json.Unmarshal(fields["game_id"], &gameID) == nil && gameID != "" && text(fields["difficulty"], &difficulty)
		_, known := roomDifficulties[protocol.Difficulty(difficulty)]
		valid = valid && known
	default:
		c.code = protocol.ErrUnknownCommand
		return c
	}
	if valid && shape(fields, keys) {
		c.code = ""
		// Decode only after the complete strict shape/range checks succeeded.
		var payload struct {
			RoomRevision int64           `json:"expected_room_revision"`
			GameRevision int64           `json:"expected_game_revision"`
			GameID       string          `json:"game_id"`
			Ready        bool            `json:"ready"`
			Rules        protocol.Rules  `json:"rules"`
			Cards        []protocol.Card `json:"cards"`
			PlayerID     string          `json:"player_id"`
			Difficulty   string          `json:"difficulty"`
		}
		if json.Unmarshal(raw, &payload) != nil {
			c.code = protocol.ErrInvalidMessage
			return c
		}
		c.mutation = rooms.Command{
			ExpectedRoomRevision: payload.RoomRevision,
			ExpectedGameRevision: payload.GameRevision,
			GameID:               payload.GameID, Ready: payload.Ready,
			Rules: combinations.Rules{AllowTriplets: payload.Rules.AllowTriplets},
		}
		switch c.kind {
		case protocol.TypeSetReady:
			c.mutation.Kind = rooms.SetReady
		case protocol.TypeSetRules:
			c.mutation.Kind = rooms.SetRules
		case protocol.TypeLeaveRoom:
			c.mutation.Kind = rooms.LeaveRoom
		case protocol.TypeStartGame:
			c.mutation.Kind = rooms.StartGame
		case protocol.TypePlay:
			c.mutation.Kind = rooms.Play
		case protocol.TypePass:
			c.mutation.Kind = rooms.Pass
		case protocol.TypeRequestRematch:
			c.mutation.Kind = rooms.RequestRematch
		case protocol.TypeReturnToLobby:
			c.mutation.Kind = rooms.ReturnToLobby
		case protocol.TypeRematchWithDifficulty:
			c.mutation.Kind, c.mutation.Difficulty = rooms.RematchWithDifficulty, roomDifficulties[protocol.Difficulty(payload.Difficulty)]
		case protocol.TypeAddBot:
			c.mutation.Kind, c.mutation.Difficulty = rooms.AddBot, roomDifficulties[protocol.Difficulty(payload.Difficulty)]
		case protocol.TypeRemoveBot:
			c.mutation.Kind, c.mutation.TargetID = rooms.RemoveBot, payload.PlayerID
		}
		if c.mutation.Kind != 0 {
			c.mutation.ID = *c.id
		}
		for _, card := range payload.Cards {
			c.mutation.Cards = append(c.mutation.Cards, cards.Card{Rank: card.Rank, Suit: card.Suit})
		}
	}
	return c
}

// strictObject accepts exactly one UTF-8 JSON object without duplicate keys.
func strictObject(raw []byte) (map[string]json.RawMessage, bool) {
	if !utf8.Valid(raw) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := uniqueValue(d); err != nil {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	return fields, true
}

type registration struct {
	kind        string
	id          *string
	roomCode    string
	displayName string
	difficulty  rooms.Difficulty
	code        protocol.ErrorCode
}

// roomDifficulties maps each difficulty the wire accepts to its room value.
var roomDifficulties = map[protocol.Difficulty]rooms.Difficulty{
	protocol.DifficultyEasy: rooms.Easy,
	protocol.DifficultyHard: rooms.Hard,
}

// decodeRegistration applies decodeCommand's strictness and precedence to an
// anonymous HTTP registration. route is the registration type the endpoint
// accepts; another registration type is a malformed message, while any other
// type is an unknown command. Display-name rules belong to the room manager.
func decodeRegistration(raw []byte, route string) registration {
	r := registration{code: protocol.ErrInvalidMessage}
	fields, ok := strictObject(raw)
	if !ok {
		return r
	}
	var identifier string
	if json.Unmarshal(fields["command_id"], &identifier) == nil && uuid(identifier) {
		r.id = &identifier
	}
	if json.Unmarshal(fields["type"], &r.kind) != nil || r.kind == "" {
		return r
	}
	version := bytes.TrimSpace(fields["version"])
	if !integerSyntax(version) {
		return r
	}
	if !bytes.Equal(version, []byte(strconv.Itoa(protocol.Version))) {
		r.code = protocol.ErrUnsupportedVersion
		return r
	}
	if r.id == nil {
		return r
	}
	keys := []string{"version", "type", "command_id", "display_name"}
	switch r.kind {
	case protocol.TypeCreateRoom:
	case protocol.TypeJoinRoom:
		keys = append(keys, "room_code")
	case protocol.TypeCreatePracticeRoom:
		keys = append(keys, "difficulty")
	default:
		r.code = protocol.ErrUnknownCommand
		return r
	}
	if r.kind != route || !shape(fields, keys) || !text(fields["display_name"], &r.displayName) {
		return r
	}
	if r.kind == protocol.TypeJoinRoom && !text(fields["room_code"], &r.roomCode) {
		return r
	}
	if r.kind == protocol.TypeCreatePracticeRoom {
		var difficulty string
		if !text(fields["difficulty"], &difficulty) {
			return r
		}
		var known bool
		if r.difficulty, known = roomDifficulties[protocol.Difficulty(difficulty)]; !known {
			return r
		}
	}
	r.code = ""
	return r
}

// text decodes a JSON string and rejects null, which Unmarshal would accept.
func text(raw []byte, into *string) bool {
	return bytes.HasPrefix(raw, []byte(`"`)) && json.Unmarshal(raw, into) == nil
}

func shape(fields map[string]json.RawMessage, keys []string) bool {
	if len(fields) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			return false
		}
	}
	return true
}

func integer(raw []byte, low, high int64) (int64, bool) {
	if len(raw) == 0 || bytes.ContainsAny(raw, ".eE\"") {
		return 0, false
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	return n, err == nil && n >= low && n <= high
}

// Versions are integer discriminators, not revision counters. Classify even
// integers outside int64 without coercing fractions, strings or nulls.
func integerSyntax(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	if raw[0] == '-' {
		raw = raw[1:]
	}
	if len(raw) == 0 {
		return false
	}
	for _, digit := range raw {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func boolean(raw []byte) bool {
	return bytes.Equal(raw, []byte("true")) || bytes.Equal(raw, []byte("false"))
}

func uuid(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	decoded, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
	return err == nil && len(decoded) == 16
}

func uniqueValue(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, nested := token.(json.Delim)
	if !nested {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return errors.New("ambiguous JSON object")
			}
			seen[name] = true
			if err := uniqueValue(d); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := uniqueValue(d); err != nil {
				return err
			}
		}
	default:
		return errors.New("invalid JSON delimiter")
	}
	_, err = d.Token()
	return err
}
