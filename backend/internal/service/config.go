package service

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"unicode"

	"big2online/backend/internal/live"
)

// TelegramConfig contains optional Telegram bot runtime configuration.
type TelegramConfig struct {
	BotToken      string `json:"-"`
	BotUsername   string
	AppShortName  string
	WebhookSecret string `json:"-"`
}

func (c TelegramConfig) redactedWebhookSecret() string {
	if c.WebhookSecret == "" {
		return ""
	}
	return "[REDACTED]"
}

// String redacts secrets so formatting cannot leak credentials.
func (c TelegramConfig) String() string {
	return fmt.Sprintf("TelegramConfig{BotToken:[REDACTED], BotUsername:%q, AppShortName:%q, WebhookSecret:%q}", c.BotUsername, c.AppShortName, c.redactedWebhookSecret())
}

// GoString redacts secrets so %#v formatting cannot leak credentials.
func (c TelegramConfig) GoString() string {
	return c.String()
}

// LogValue redacts secrets in structured slog output.
func (c TelegramConfig) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("bot_token", "[REDACTED]"),
		slog.String("bot_username", c.BotUsername),
		slog.String("app_short_name", c.AppShortName),
		slog.String("webhook_secret", c.redactedWebhookSecret()),
	)
}

// Config contains the service's process-environment configuration.
type Config struct {
	Port           string
	AllowedOrigins []string
	Telegram       *TelegramConfig
}

// LoadConfig validates PORT, optional exact browser WebSocket origins,
// and optional Telegram bot configuration.
func LoadConfig(getenv func(string) string) (Config, error) {
	port := getenv("PORT")
	if port == "" {
		port = "8080"
	}
	for _, digit := range port {
		if digit < '0' || digit > '9' {
			return Config{}, fmt.Errorf("PORT must contain decimal digits representing 1 through 65535")
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return Config{}, fmt.Errorf("PORT must contain decimal digits representing 1 through 65535")
	}
	origins, err := live.ParseOrigins(getenv("WS_ALLOWED_ORIGINS"))
	if err != nil {
		return Config{}, fmt.Errorf("WS_ALLOWED_ORIGINS must contain exact HTTP(S) origins")
	}
	telegram, err := loadTelegramConfig(getenv)
	if err != nil {
		return Config{}, err
	}
	return Config{
		Port:           strconv.FormatUint(number, 10),
		AllowedOrigins: origins,
		Telegram:       telegram,
	}, nil
}

func loadTelegramConfig(getenv func(string) string) (*TelegramConfig, error) {
	token := getenv("TELEGRAM_BOT_TOKEN")
	username := getenv("TELEGRAM_BOT_USERNAME")
	shortName := getenv("TELEGRAM_APP_SHORT_NAME")
	webhookSecret := getenv("TELEGRAM_WEBHOOK_SECRET")

	if token == "" && username == "" && shortName == "" && webhookSecret == "" {
		return nil, nil
	}
	if token == "" || username == "" || shortName == "" {
		var missing []string
		if token == "" {
			missing = append(missing, "TELEGRAM_BOT_TOKEN")
		}
		if username == "" {
			missing = append(missing, "TELEGRAM_BOT_USERNAME")
		}
		if shortName == "" {
			missing = append(missing, "TELEGRAM_APP_SHORT_NAME")
		}
		return nil, fmt.Errorf("incomplete Telegram configuration: missing %s (set all three Telegram variables or leave all unset)", strings.Join(missing, ", "))
	}

	if err := validateTelegramBotToken(token); err != nil {
		return nil, err
	}
	if err := validateTelegramBotUsername(username); err != nil {
		return nil, err
	}
	if err := validateTelegramAppShortName(shortName); err != nil {
		return nil, err
	}
	if webhookSecret != "" {
		if err := validateTelegramWebhookSecret(webhookSecret); err != nil {
			return nil, err
		}
	}

	return &TelegramConfig{
		BotToken:      token,
		BotUsername:   username,
		AppShortName:  shortName,
		WebhookSecret: webhookSecret,
	}, nil
}

func validateTelegramBotToken(token string) error {
	if containsSpace(token) {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN must match <bot_id>:<secret> without whitespace")
	}
	botID, secret, ok := strings.Cut(token, ":")
	if !ok || botID == "" || secret == "" {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN must match <bot_id>:<secret> without whitespace")
	}
	hasNonZero := false
	for i := 0; i < len(botID); i++ {
		c := botID[i]
		if c < '0' || c > '9' {
			return fmt.Errorf("TELEGRAM_BOT_TOKEN must match <bot_id>:<secret> without whitespace")
		}
		if c != '0' {
			hasNonZero = true
		}
	}
	if !hasNonZero {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN must match <bot_id>:<secret> without whitespace")
	}
	for i := 0; i < len(secret); i++ {
		c := secret[i]
		if !isASCIILetter(c) && !isASCIIDigit(c) && c != '_' && c != '-' {
			return fmt.Errorf("TELEGRAM_BOT_TOKEN must match <bot_id>:<secret> without whitespace")
		}
	}
	return nil
}

func validateTelegramBotUsername(username string) error {
	if containsSpace(username) || strings.HasPrefix(username, "@") {
		return fmt.Errorf("TELEGRAM_BOT_USERNAME must be 5 to 32 ASCII letters, digits, or underscores, start with a letter, have no leading @ or consecutive underscores, and end with bot")
	}
	if len(username) < 5 || len(username) > 32 || !isASCIILetter(username[0]) || strings.Contains(username, "__") {
		return fmt.Errorf("TELEGRAM_BOT_USERNAME must be 5 to 32 ASCII letters, digits, or underscores, start with a letter, have no leading @ or consecutive underscores, and end with bot")
	}
	for i := 0; i < len(username); i++ {
		c := username[i]
		if !isASCIILetter(c) && !isASCIIDigit(c) && c != '_' {
			return fmt.Errorf("TELEGRAM_BOT_USERNAME must be 5 to 32 ASCII letters, digits, or underscores, start with a letter, have no leading @ or consecutive underscores, and end with bot")
		}
	}
	if !strings.HasSuffix(strings.ToLower(username), "bot") {
		return fmt.Errorf("TELEGRAM_BOT_USERNAME must be 5 to 32 ASCII letters, digits, or underscores, start with a letter, have no leading @ or consecutive underscores, and end with bot")
	}
	return nil
}

func validateTelegramAppShortName(shortName string) error {
	if containsSpace(shortName) || len(shortName) < 3 || len(shortName) > 30 {
		return fmt.Errorf("TELEGRAM_APP_SHORT_NAME must be 3 to 30 ASCII letters, digits, or underscores without whitespace")
	}
	for i := 0; i < len(shortName); i++ {
		c := shortName[i]
		if !isASCIILetter(c) && !isASCIIDigit(c) && c != '_' {
			return fmt.Errorf("TELEGRAM_APP_SHORT_NAME must be 3 to 30 ASCII letters, digits, or underscores without whitespace")
		}
	}
	return nil
}

func validateTelegramWebhookSecret(secret string) error {
	if containsSpace(secret) || len(secret) < 1 || len(secret) > 256 {
		return fmt.Errorf("TELEGRAM_WEBHOOK_SECRET must be 1 to 256 ASCII letters, digits, underscores, or hyphens without whitespace")
	}
	for i := 0; i < len(secret); i++ {
		c := secret[i]
		if !isASCIILetter(c) && !isASCIIDigit(c) && c != '_' && c != '-' {
			return fmt.Errorf("TELEGRAM_WEBHOOK_SECRET must be 1 to 256 ASCII letters, digits, underscores, or hyphens without whitespace")
		}
	}
	return nil
}

func containsSpace(value string) bool {
	return strings.IndexFunc(value, unicode.IsSpace) != -1
}

func isASCIILetter(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}
