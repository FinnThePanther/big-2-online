package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"big2online/backend/internal/rooms"
)

type editPayload struct {
	MessageID string               `json:"inline_message_id"`
	Text      string               `json:"text"`
	Preview   linkPreviewOptions   `json:"link_preview_options"`
	Markup    inlineKeyboardMarkup `json:"reply_markup"`
}

func renderEdit(id string, state rooms.TableState, link string) editPayload {
	edit := editPayload{MessageID: id, Text: "Big 2 Online — Room " + state.Code + "\n", Preview: linkPreviewOptions{IsDisabled: true}}
	if state.Closed {
		edit.Text += "This table has ended."
		edit.Markup.InlineKeyboard = [][]inlineKeyboardButton{}
		return edit
	}
	names := make([]string, state.Count)
	for i, seat := range state.Seats[:state.Count] {
		names[i] = seat.Name
		if seat.Bot {
			names[i] += " (bot)"
		}
	}
	button := "Rejoin Table"
	switch {
	case state.Winner >= 0:
		edit.Text += "Game completed\nWinner: " + names[state.Winner]
		button = "Play Again / Rejoin"
	case state.Started:
		edit.Text += "Game in progress\n" + strings.Join(names, ", ")
	default:
		edit.Text += fmt.Sprintf("%d/4 players", state.Count)
		if state.Count == 4 {
			edit.Text += " · Table full"
		} else {
			button = "Join Table"
		}
		rule := "Not allowed"
		if state.AllowTriplets {
			rule = "Allowed"
		}
		edit.Text += "\n" + strings.Join(names, ", ") + "\nStandalone triplets: " + rule
	}
	edit.Markup.InlineKeyboard = [][]inlineKeyboardButton{{{Text: button, URL: link}}}
	return edit
}

// Do not return upstream descriptions or transport errors to the scheduler.
type editResult struct {
	invalid, retry bool
	pause          time.Duration
}

func (c *Client) editMessageText(ctx context.Context, edit editPayload) editResult {
	status, raw, err := c.postJSON(ctx, "editMessageText", edit)
	if err != nil {
		return editResult{retry: true}
	}
	var response struct {
		botAPIStatusResponse
		Parameters struct {
			RetryAfter int32 `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &response) == nil && status == 200 && !response.OK {
		status = response.ErrorCode
	}
	switch {
	case status == 429:
		return editResult{retry: true, pause: time.Duration(max(1, response.Parameters.RetryAfter)) * time.Second}
	case status >= 500:
		return editResult{retry: true}
	case status == 400 || status == 403:
		description := strings.ToLower(response.Description)
		for _, reason := range []string{
			"message_id_invalid", "message id is invalid", "message to edit not found",
			"message can't be edited", "message can not be edited", "message_cant_be_edited",
			"message_edit_time_expired", "message_author_required", "message was deleted",
		} {
			if strings.Contains(description, reason) {
				return editResult{invalid: true}
			}
		}
	}
	// Unchanged messages and other client errors both leave the binding intact.
	return editResult{}
}
