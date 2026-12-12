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
	Instance      string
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

// AppDirectLink builds the base Telegram Mini App Direct Link without a startapp
// parameter.
func AppDirectLink(botUsername, appShortName string) string {
	return fmt.Sprintf("https://t.me/%s/%s", botUsername, appShortName)
}

// DirectLink builds the canonical Telegram Mini App Direct Link for roomCode.
func DirectLink(botUsername, appShortName, roomCode string) string {
	code := strings.ToUpper(strings.TrimSpace(roomCode))
	return fmt.Sprintf("https://t.me/%s/%s?startapp=room_%s", botUsername, appShortName, url.QueryEscape(code))
}

// InlineButton describes one URL button inside a Telegram inline keyboard row.
type InlineButton struct {
	Text string
	URL  string
}

// SendMessageRequest describes a plain-text Telegram Bot API sendMessage call.
type SendMessageRequest struct {
	ChatID             int64
	Text               string
	DisableLinkPreview bool
	InlineKeyboard     [][]InlineButton
}

// InlineQueryResultsButton describes a button shown above inline query results
// that opens the bot in private chat with StartParameter.
type InlineQueryResultsButton struct {
	Text           string `json:"text"`
	StartParameter string `json:"start_parameter"`
}

// AnswerInlineQueryRequest describes a Telegram Bot API answerInlineQuery call.
type AnswerInlineQueryRequest struct {
	InlineQueryID string
	Results       []InviteCard
	CacheTime     int
	IsPersonal    bool
	Button        *InlineQueryResultsButton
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

type botAPIStatusResponse struct {
	OK          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
}

type sendMessagePayload struct {
	ChatID             int64                 `json:"chat_id"`
	Text               string                `json:"text"`
	LinkPreviewOptions *linkPreviewOptions   `json:"link_preview_options,omitempty"`
	ReplyMarkup        *inlineKeyboardMarkup `json:"reply_markup,omitempty"`
}

type answerInlineQueryPayload struct {
	InlineQueryID string                     `json:"inline_query_id"`
	Results       []inlineQueryResultArticle `json:"results"`
	CacheTime     int                        `json:"cache_time"`
	IsPersonal    bool                       `json:"is_personal"`
	Button        *InlineQueryResultsButton  `json:"button,omitempty"`
}

func buildInviteArticle(card InviteCard) (inlineQueryResultArticle, error) {
	code := strings.ToUpper(strings.TrimSpace(card.RoomCode))
	if !validInstance(card.Instance) || len(code) != 6 || card.PlayerCount < 1 || card.PlayerCount > 4 || card.BotUsername == "" || card.AppShortName == "" {
		return inlineQueryResultArticle{}, fmt.Errorf("%w: invalid invite card arguments", ErrInvalidConfig)
	}
	tripletsLabel := "Not allowed"
	if card.AllowTriplets {
		tripletsLabel = "Allowed"
	}
	directLink := DirectLink(card.BotUsername, card.AppShortName, code)
	return inlineQueryResultArticle{
		Type:        "article",
		ID:          "invite_" + code + "_" + card.Instance,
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
	}, nil
}

// SavePreparedInlineMessage prepares a single-user Telegram inline invite card
// for an unstarted Big 2 lobby.
func (c *Client) SavePreparedInlineMessage(ctx context.Context, userID int64, card InviteCard) (PreparedInlineMessage, error) {
	if c == nil {
		return PreparedInlineMessage{}, ErrInvalidConfig
	}
	if userID <= 0 {
		return PreparedInlineMessage{}, fmt.Errorf("%w: invalid prepared invite arguments", ErrInvalidConfig)
	}
	article, err := buildInviteArticle(card)
	if err != nil {
		return PreparedInlineMessage{}, fmt.Errorf("%w: invalid prepared invite arguments", ErrInvalidConfig)
	}
	body := savePreparedInlineMessageRequest{
		UserID:            userID,
		Result:            article,
		AllowUserChats:    true,
		AllowBotChats:     false,
		AllowGroupChats:   true,
		AllowChannelChats: false,
	}

	statusCode, raw, err := c.postJSON(ctx, "savePreparedInlineMessage", body)
	if err != nil {
		return PreparedInlineMessage{}, err
	}

	var decoded preparedInlineMessageAPIResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return PreparedInlineMessage{}, fmt.Errorf("%w: invalid response JSON (status %d)", ErrBotAPI, statusCode)
	}
	if statusCode != http.StatusOK || !decoded.OK {
		return PreparedInlineMessage{}, fmt.Errorf("%w: status %d (code %d)", ErrBotAPI, statusCode, decoded.ErrorCode)
	}
	if decoded.Result == nil || decoded.Result.ID == "" || decoded.Result.ExpirationDate <= 0 {
		return PreparedInlineMessage{}, fmt.Errorf("%w: incomplete prepared message payload", ErrBotAPI)
	}
	return *decoded.Result, nil
}

// SendMessage sends a plain-text Telegram message with optional inline URL buttons.
func (c *Client) SendMessage(ctx context.Context, req SendMessageRequest) error {
	if c == nil {
		return ErrInvalidConfig
	}
	if req.ChatID == 0 || strings.TrimSpace(req.Text) == "" {
		return fmt.Errorf("%w: invalid sendMessage arguments", ErrInvalidConfig)
	}
	payload := sendMessagePayload{
		ChatID: req.ChatID,
		Text:   req.Text,
	}
	if req.DisableLinkPreview {
		payload.LinkPreviewOptions = &linkPreviewOptions{IsDisabled: true}
	}
	if len(req.InlineKeyboard) > 0 {
		rows := make([][]inlineKeyboardButton, len(req.InlineKeyboard))
		for i, row := range req.InlineKeyboard {
			if len(row) == 0 {
				return fmt.Errorf("%w: empty inline keyboard row", ErrInvalidConfig)
			}
			buttons := make([]inlineKeyboardButton, len(row))
			for j, button := range row {
				if button.Text == "" || button.URL == "" {
					return fmt.Errorf("%w: invalid inline keyboard button", ErrInvalidConfig)
				}
				buttons[j] = inlineKeyboardButton(button)
			}
			rows[i] = buttons
		}
		payload.ReplyMarkup = &inlineKeyboardMarkup{InlineKeyboard: rows}
	}
	return c.postStatus(ctx, "sendMessage", payload)
}

// AnswerInlineQuery responds to a Telegram inline_query with zero or more
// invite cards and an optional InlineQueryResultsButton.
func (c *Client) AnswerInlineQuery(ctx context.Context, req AnswerInlineQueryRequest) error {
	if c == nil {
		return ErrInvalidConfig
	}
	if req.InlineQueryID == "" || req.CacheTime < 0 {
		return fmt.Errorf("%w: invalid answerInlineQuery arguments", ErrInvalidConfig)
	}
	if req.Button != nil {
		if req.Button.Text == "" || !validStartParameter(req.Button.StartParameter) {
			return fmt.Errorf("%w: invalid inline query results button", ErrInvalidConfig)
		}
	}
	articles := make([]inlineQueryResultArticle, 0, len(req.Results))
	for _, card := range req.Results {
		article, err := buildInviteArticle(card)
		if err != nil {
			return err
		}
		articles = append(articles, article)
	}
	payload := answerInlineQueryPayload{
		InlineQueryID: req.InlineQueryID,
		Results:       articles,
		CacheTime:     req.CacheTime,
		IsPersonal:    req.IsPersonal,
		Button:        req.Button,
	}
	return c.postStatus(ctx, "answerInlineQuery", payload)
}

func validStartParameter(param string) bool {
	if len(param) < 1 || len(param) > 64 {
		return false
	}
	for i := 0; i < len(param); i++ {
		c := param[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (c *Client) postStatus(ctx context.Context, method string, body any) error {
	statusCode, raw, err := c.postJSON(ctx, method, body)
	if err != nil {
		return err
	}
	var decoded botAPIStatusResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return fmt.Errorf("%w: invalid response JSON (status %d)", ErrBotAPI, statusCode)
	}
	if statusCode != http.StatusOK || !decoded.OK {
		return fmt.Errorf("%w: status %d (code %d)", ErrBotAPI, statusCode, decoded.ErrorCode)
	}
	return nil
}

func (c *Client) postJSON(ctx context.Context, method string, body any) (int, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: encode request", ErrBotAPI)
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	endpoint := c.baseURL + "/bot" + c.botToken + "/" + method
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: build request", ErrBotAPI)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, c.sanitizeTransportError(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBotAPIResponseBytes+1))
	if err != nil {
		return 0, nil, c.sanitizeTransportError(err)
	}
	if len(raw) > MaxBotAPIResponseBytes {
		return 0, nil, fmt.Errorf("%w: response exceeded %d bytes", ErrBotAPI, MaxBotAPIResponseBytes)
	}
	return resp.StatusCode, raw, nil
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
