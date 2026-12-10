package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	// DefaultBotAPIBaseURL is the default Telegram Bot API origin.
	DefaultBotAPIBaseURL = "https://api.telegram.org"
	// DefaultBotAPITimeout bounds outbound Telegram Bot API requests.
	DefaultBotAPITimeout = 5 * time.Second
	// MaxBotAPIResponseBytes caps Bot API HTTP response reads at 64 KiB.
	MaxBotAPIResponseBytes = 64 * 1024
)

// ErrBotAPI reports a failed, invalid, timed-out, or rejected Telegram Bot API call.
var ErrBotAPI = errors.New("telegram bot API request failed")

// ClientOptions configures a Bot API Client. Zero values fall back to
// DefaultBotAPIBaseURL, DefaultBotAPITimeout, and a default *http.Client.
type ClientOptions struct {
	HTTPClient *http.Client
	BaseURL    string
	Timeout    time.Duration
}

// PreparedInlineMessage is the subset of Telegram's PreparedInlineMessage
// returned by savePreparedInlineMessage.
type PreparedInlineMessage struct {
	ID             string `json:"id"`
	ExpirationDate int64  `json:"expiration_date"`
}

// InviteCard describes an unstarted lobby invite card sent to
// savePreparedInlineMessage.
type InviteCard struct {
	RoomCode      string
	PlayerCount   int
	AllowTriplets bool
	BotUsername   string
	AppShortName  string
}

// Client calls Telegram Bot API methods over net/http while keeping the bot
// token redacted from formatting, logs, and errors.
type Client struct {
	botToken   string
	baseURL    string
	timeout    time.Duration
	httpClient *http.Client
}

// NewClient constructs a Bot API Client.
func NewClient(botToken string, opts ClientOptions) (*Client, error) {
	if botToken == "" || strings.IndexFunc(botToken, unicode.IsSpace) != -1 {
		return nil, fmt.Errorf("%w: bot token must be non-empty without whitespace", ErrInvalidConfig)
	}
	if opts.Timeout < 0 {
		return nil, fmt.Errorf("%w: timeout must not be negative", ErrInvalidConfig)
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = DefaultBotAPITimeout
	}
	baseURL := strings.TrimRight(opts.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultBotAPIBaseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("%w: invalid bot API base URL", ErrInvalidConfig)
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	return &Client{
		botToken:   botToken,
		baseURL:    baseURL,
		timeout:    timeout,
		httpClient: httpClient,
	}, nil
}

// String redacts the bot token so formatting cannot leak secrets.
func (c Client) String() string {
	return fmt.Sprintf("Client{BotToken:[REDACTED], BaseURL:%q, Timeout:%s}", c.baseURL, c.timeout)
}

// GoString redacts the bot token so %#v formatting cannot leak secrets.
func (c Client) GoString() string {
	return c.String()
}

// LogValue redacts the bot token in structured slog output.
func (c Client) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("bot_token", "[REDACTED]"),
		slog.String("base_url", c.baseURL),
		slog.Duration("timeout", c.timeout),
	)
}

// DirectLink builds the canonical Telegram Mini App Direct Link for roomCode.
func DirectLink(botUsername, appShortName, roomCode string) string {
	code := strings.ToUpper(strings.TrimSpace(roomCode))
	return fmt.Sprintf("https://t.me/%s/%s?startapp=room_%s", botUsername, appShortName, url.QueryEscape(code))
}

type savePreparedInlineMessageRequest struct {
	UserID            int64                    `json:"user_id"`
	Result            inlineQueryResultArticle `json:"result"`
	AllowUserChats    bool                     `json:"allow_user_chats"`
	AllowBotChats     bool                     `json:"allow_bot_chats"`
	AllowGroupChats   bool                     `json:"allow_group_chats"`
	AllowChannelChats bool                     `json:"allow_channel_chats"`
}

type inlineQueryResultArticle struct {
	Type                string                  `json:"type"`
	ID                  string                  `json:"id"`
	Title               string                  `json:"title"`
	Description         string                  `json:"description"`
	InputMessageContent inputTextMessageContent `json:"input_message_content"`
	ReplyMarkup         inlineKeyboardMarkup    `json:"reply_markup"`
}

type inputTextMessageContent struct {
	MessageText        string             `json:"message_text"`
	LinkPreviewOptions linkPreviewOptions `json:"link_preview_options"`
}

type linkPreviewOptions struct {
	IsDisabled bool `json:"is_disabled"`
}

type inlineKeyboardMarkup struct {
	InlineKeyboard [][]inlineKeyboardButton `json:"inline_keyboard"`
}

type inlineKeyboardButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type preparedInlineMessageAPIResponse struct {
	OK          bool                   `json:"ok"`
	Result      *PreparedInlineMessage `json:"result"`
	ErrorCode   int                    `json:"error_code"`
	Description string                 `json:"description"`
}

// SavePreparedInlineMessage prepares a single-user Telegram inline invite card
// for an unstarted Big 2 lobby.
func (c *Client) SavePreparedInlineMessage(ctx context.Context, userID int64, card InviteCard) (PreparedInlineMessage, error) {
	if c == nil {
		return PreparedInlineMessage{}, ErrInvalidConfig
	}
	if ctx == nil {
		ctx = context.Background()
	}
	code := strings.ToUpper(strings.TrimSpace(card.RoomCode))
	if userID <= 0 || code == "" || card.PlayerCount < 1 || card.PlayerCount > 4 || card.BotUsername == "" || card.AppShortName == "" {
		return PreparedInlineMessage{}, fmt.Errorf("%w: invalid prepared invite arguments", ErrInvalidConfig)
	}

	tripletsLabel := "Not allowed"
	if card.AllowTriplets {
		tripletsLabel = "Allowed"
	}
	directLink := DirectLink(card.BotUsername, card.AppShortName, code)
	body := savePreparedInlineMessageRequest{
		UserID: userID,
		Result: inlineQueryResultArticle{
			Type:        "article",
			ID:          "invite_" + code,
			Title:       fmt.Sprintf("Big 2 · Room %s", code),
			Description: fmt.Sprintf("%d/4 players · Standalone triplets: %s", card.PlayerCount, tripletsLabel),
			InputMessageContent: inputTextMessageContent{
				MessageText: fmt.Sprintf("Big 2 Online — Room %s\nPlayers: %d/4\nStandalone triplets: %s", code, card.PlayerCount, tripletsLabel),
				LinkPreviewOptions: linkPreviewOptions{
					IsDisabled: true,
				},
			},
			ReplyMarkup: inlineKeyboardMarkup{
				InlineKeyboard: [][]inlineKeyboardButton{
					{
						{
							Text: "Join Table",
							URL:  directLink,
						},
					},
				},
			},
		},
		AllowUserChats:    true,
		AllowBotChats:     false,
		AllowGroupChats:   true,
		AllowChannelChats: false,
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return PreparedInlineMessage{}, fmt.Errorf("%w: encode request", ErrBotAPI)
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	endpoint := c.baseURL + "/bot" + c.botToken + "/savePreparedInlineMessage"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return PreparedInlineMessage{}, fmt.Errorf("%w: build request", ErrBotAPI)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return PreparedInlineMessage{}, c.sanitizeTransportError(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBotAPIResponseBytes+1))
	if err != nil {
		return PreparedInlineMessage{}, c.sanitizeTransportError(err)
	}
	if len(raw) > MaxBotAPIResponseBytes {
		return PreparedInlineMessage{}, fmt.Errorf("%w: response exceeded %d bytes", ErrBotAPI, MaxBotAPIResponseBytes)
	}

	var decoded preparedInlineMessageAPIResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return PreparedInlineMessage{}, fmt.Errorf("%w: invalid response JSON (status %d)", ErrBotAPI, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || !decoded.OK {
		return PreparedInlineMessage{}, fmt.Errorf("%w: status %d (code %d)", ErrBotAPI, resp.StatusCode, decoded.ErrorCode)
	}
	if decoded.Result == nil || decoded.Result.ID == "" || decoded.Result.ExpirationDate <= 0 {
		return PreparedInlineMessage{}, fmt.Errorf("%w: incomplete prepared message payload", ErrBotAPI)
	}
	return *decoded.Result, nil
}

// sanitizeTransportError strips *url.Error wrappers and redacts the bot token
// so neither request URLs nor credentials can appear in returned errors or logs.
func (c *Client) sanitizeTransportError(err error) error {
	for {
		var urlErr *url.Error
		if !errors.As(err, &urlErr) {
			break
		}
		if urlErr.Err == nil {
			return fmt.Errorf("%w: transport error", ErrBotAPI)
		}
		err = urlErr.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrBotAPI, context.DeadlineExceeded)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrBotAPI, context.Canceled)
	}
	msg := strings.ReplaceAll(err.Error(), c.botToken, "[REDACTED]")
	msg = strings.ReplaceAll(msg, url.PathEscape(c.botToken), "[REDACTED]")
	return fmt.Errorf("%w: %s", ErrBotAPI, msg)
}
