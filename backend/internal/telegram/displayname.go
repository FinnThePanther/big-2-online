package telegram

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"big2online/backend/internal/rooms"
)

const maxDisplayNameCodePoints = 32

// DeriveDisplayName produces a normalized Big 2 display name from Telegram user
// metadata, falling back to username and then "Player <id>".
func DeriveDisplayName(user User) (string, error) {
	first := sanitizeSegment(user.FirstName)
	last := sanitizeSegment(user.LastName)

	var candidate string
	switch {
	case first != "" && last != "":
		candidate = first + " " + last
	case first != "":
		candidate = first
	case last != "":
		candidate = last
	}
	candidate = truncateCodePoints(candidate, maxDisplayNameCodePoints)

	if candidate == "" {
		username := sanitizeSegment(user.Username)
		username = strings.TrimSpace(strings.TrimLeft(username, "@"))
		candidate = truncateCodePoints(username, maxDisplayNameCodePoints)
	}

	if candidate == "" {
		candidate = fmt.Sprintf("Player %d", user.ID)
	}

	return rooms.NormalizeDisplayName(candidate)
}

// sanitizeSegment replaces runs of Unicode whitespace (including tab/CR/LF)
// with a single ASCII space, drops remaining control characters, preserves
// emoji and other valid non-control Unicode runes, and trims outer whitespace.
func sanitizeSegment(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	hasOutput := false
	pendingSpace := false

	for _, r := range strings.ToValidUTF8(raw, "") {
		if unicode.IsSpace(r) {
			if hasOutput {
				pendingSpace = true
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		b.WriteRune(r)
		hasOutput = true
	}

	return b.String()
}

func truncateCodePoints(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	count := 0
	for i := range s {
		if count == limit {
			return strings.TrimSpace(s[:i])
		}
		count++
	}
	return s
}
