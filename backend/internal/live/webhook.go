package live

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"big2online/backend/internal/telegram"
)

const (
	telegramWebhookSecretHeader = "X-Telegram-Bot-Api-Secret-Token"
	maxTelegramWebhookBytes     = 64 * 1024
	telegramWebhookTimeout      = 5 * time.Second
)

// TelegramWebhook handles POST /telegram/webhook updates from Telegram Bot API.
// Browser Origin checks are intentionally skipped on this server-to-server
// route; requests are authenticated with X-Telegram-Bot-Api-Secret-Token.
func (s *Server) TelegramWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.options.TelegramWebhookSecret == "" ||
		s.options.TelegramClient == nil ||
		s.options.TelegramBotUsername == "" ||
		s.options.TelegramAppShortName == "" {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	if !s.validTelegramWebhookSecret(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "Unsupported Media Type", http.StatusUnsupportedMediaType)
		return
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTelegramWebhookBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			http.Error(w, "Request Entity Too Large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}

	update, err := telegram.DecodeWebhookUpdate(raw)
	if err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), telegramWebhookTimeout)
	defer cancel()

	switch {
	case update.Chosen != nil:
		s.notifier.Bind(s.manager, *update.Chosen)
	case update.Message != nil:
		s.handleTelegramWebhookMessage(ctx, update.Message)
	case update.InlineQuery != nil:
		s.handleTelegramWebhookInlineQuery(ctx, update.InlineQuery)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *Server) validTelegramWebhookSecret(r *http.Request) bool {
	values := r.Header.Values(telegramWebhookSecretHeader)
	if len(values) != 1 || values[0] == "" {
		return false
	}
	providedDigest := sha256.Sum256([]byte(values[0]))
	expectedDigest := sha256.Sum256([]byte(s.options.TelegramWebhookSecret))
	return subtle.ConstantTimeCompare(providedDigest[:], expectedDigest[:]) == 1
}

func (s *Server) handleTelegramWebhookMessage(ctx context.Context, msg *telegram.WebhookMessage) {
	if msg.Chat.Type != "private" || msg.Chat.ID == 0 {
		return
	}
	matched, roomCode := telegram.ParseStartCommand(msg.Text, s.options.TelegramBotUsername)
	if !matched {
		return
	}

	var (
		text   string
		button telegram.InlineButton
	)
	if roomCode != "" {
		text = fmt.Sprintf("Join Big 2 Online — Room %s.", roomCode)
		button = telegram.InlineButton{
			Text: "Join Table",
			URL:  telegram.DirectLink(s.options.TelegramBotUsername, s.options.TelegramAppShortName, roomCode),
		}
	} else {
		text = "Play Big 2 Online with friends or bots right inside Telegram."
		button = telegram.InlineButton{
			Text: "Play Big 2",
			URL:  telegram.AppDirectLink(s.options.TelegramBotUsername, s.options.TelegramAppShortName),
		}
	}

	if err := s.options.TelegramClient.SendMessage(ctx, telegram.SendMessageRequest{
		ChatID:             msg.Chat.ID,
		Text:               text,
		DisableLinkPreview: true,
		InlineKeyboard:     [][]telegram.InlineButton{{button}},
	}); err != nil {
		s.log(slog.LevelWarn, "telegram webhook sendMessage failed", slog.String("error", err.Error()))
	}
}

func (s *Server) handleTelegramWebhookInlineQuery(ctx context.Context, query *telegram.WebhookInlineQuery) {
	if query.ID == "" || query.From.ID <= 0 {
		return
	}

	results, button := s.resolveTelegramInlineQuery(query.From)
	if err := s.options.TelegramClient.AnswerInlineQuery(ctx, telegram.AnswerInlineQueryRequest{
		InlineQueryID: query.ID,
		Results:       results,
		CacheTime:     0,
		IsPersonal:    true,
		Button:        button,
	}); err != nil {
		s.log(slog.LevelWarn, "telegram webhook answerInlineQuery failed", slog.String("error", err.Error()))
	}
}

func (s *Server) resolveTelegramInlineQuery(from telegram.WebhookUser) ([]telegram.InviteCard, *telegram.InlineQueryResultsButton) {
	s.mu.Lock()
	defer s.mu.Unlock()

	status, found, err := s.manager.LookupTelegramRoom(from.ID)
	if err != nil {
		s.log(slog.LevelWarn, "telegram inline room lookup failed", slog.String("error", err.Error()))
		return nil, nil
	}
	if found && !status.Complete {
		if !status.Started && status.PlayerCount < 4 {
			return []telegram.InviteCard{{
				RoomCode:      status.RoomCode,
				Instance:      status.Instance,
				PlayerCount:   status.PlayerCount,
				AllowTriplets: status.AllowTriplets,
				BotUsername:   s.options.TelegramBotUsername,
				AppShortName:  s.options.TelegramAppShortName,
			}}, nil
		}
		return nil, &telegram.InlineQueryResultsButton{
			Text:           fmt.Sprintf("Open your active table (%s)", status.RoomCode),
			StartParameter: "room_" + status.RoomCode,
		}
	}

	if !s.inlineCreateLimiter.allow(from.ID) {
		s.log(slog.LevelInfo, "telegram inline lobby creation rate limited")
		return nil, nil
	}

	displayName, err := telegram.DeriveDisplayName(from.ToUser())
	if err != nil {
		s.log(slog.LevelWarn, "telegram inline display name derivation failed", slog.String("error", err.Error()))
		return nil, nil
	}

	created, err := s.manager.CreateTelegramInlineLobby(from.ID, displayName)
	if err != nil {
		s.log(slog.LevelWarn, "telegram inline lobby creation failed", slog.String("error", err.Error()))
		return nil, nil
	}
	if created.AutoLeft != nil {
		s.finishTelegramLeaveLocked(*created.AutoLeft)
	}
	s.log(slog.LevelInfo, "room created",
		slog.String("room_code", created.Room.RoomCode),
		slog.String("source", "telegram_inline"))

	return []telegram.InviteCard{{
		RoomCode:      created.Room.RoomCode,
		Instance:      created.Room.Instance,
		PlayerCount:   created.Room.PlayerCount,
		AllowTriplets: created.Room.AllowTriplets,
		BotUsername:   s.options.TelegramBotUsername,
		AppShortName:  s.options.TelegramAppShortName,
	}}, nil
}
