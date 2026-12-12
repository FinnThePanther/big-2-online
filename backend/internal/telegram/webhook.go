package telegram

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// ErrMalformedWebhookUpdate reports invalid UTF-8, non-object JSON, or
// syntactically malformed Telegram webhook payloads.
var ErrMalformedWebhookUpdate = errors.New("malformed telegram webhook update")

type ChosenInlineResult struct {
	ResultID  string `json:"result_id"`
	MessageID string `json:"inline_message_id"`
}

// WebhookUpdate captures the Telegram Bot API Update fields handled by Big 2.
// Unknown fields are intentionally tolerated so future Telegram Bot API
// additions do not break webhook decoding.
type WebhookUpdate struct {
	Chosen      *ChosenInlineResult `json:"chosen_inline_result"`
	UpdateID    int64               `json:"update_id"`
	Message     *WebhookMessage     `json:"message"`
	InlineQuery *WebhookInlineQuery `json:"inline_query"`
}

// WebhookMessage captures the Telegram Message fields used by private /start.
type WebhookMessage struct {
	MessageID int64        `json:"message_id"`
	From      *WebhookUser `json:"from"`
	Chat      WebhookChat  `json:"chat"`
	Text      string       `json:"text"`
}

// WebhookChat identifies the chat where a Telegram message originated.
type WebhookChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// WebhookInlineQuery captures an incoming Telegram inline_query update.
type WebhookInlineQuery struct {
	ID    string      `json:"id"`
	From  WebhookUser `json:"from"`
	Query string      `json:"query"`
}

// WebhookUser captures Telegram User metadata delivered inside webhook updates.
type WebhookUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// ToUser converts WebhookUser into the shared User representation used by
// DeriveDisplayName.
func (u WebhookUser) ToUser() User {
	return User{
		ID:        u.ID,
		FirstName: u.FirstName,
		LastName:  u.LastName,
		Username:  u.Username,
	}
}

// DecodeWebhookUpdate decodes a single UTF-8 JSON object into a WebhookUpdate
// while allowing unknown fields from future Bot API versions.
func DecodeWebhookUpdate(raw []byte) (WebhookUpdate, error) {
	if !utf8.Valid(raw) {
		return WebhookUpdate{}, ErrMalformedWebhookUpdate
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return WebhookUpdate{}, ErrMalformedWebhookUpdate
	}
	var update WebhookUpdate
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if err := decoder.Decode(&update); err != nil {
		return WebhookUpdate{}, ErrMalformedWebhookUpdate
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return WebhookUpdate{}, ErrMalformedWebhookUpdate
	}
	return update, nil
}

// ParseStartCommand checks whether text starts with /start or
// /start@<botUsername> (case-insensitive) and extracts an optional room_<CODE>
// argument (1 to 16 ASCII letters or digits, normalized to uppercase).
func ParseStartCommand(text, botUsername string) (matched bool, roomCode string) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false, ""
	}
	cmd := fields[0]
	if !strings.EqualFold(cmd, "/start") && (botUsername == "" || !strings.EqualFold(cmd, "/start@"+botUsername)) {
		return false, ""
	}
	if len(fields) >= 2 {
		if code, ok := parseStartRoomParam(fields[1]); ok {
			return true, code
		}
	}
	return true, ""
}

func parseStartRoomParam(raw string) (string, bool) {
	if len(raw) < len("room_")+1 || len(raw) > len("room_")+16 {
		return "", false
	}
	if !strings.EqualFold(raw[:len("room_")], "room_") {
		return "", false
	}
	code := raw[len("room_"):]
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return "", false
		}
	}
	return strings.ToUpper(code), true
}
