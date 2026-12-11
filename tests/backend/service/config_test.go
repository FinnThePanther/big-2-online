package service_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"big2online/backend/internal/service"
)

func TestLoadConfigDefaultsAndValidatesPort(t *testing.T) {
	for _, tc := range []struct {
		name string
		port string
		want string
	}{
		{name: "unset or empty", want: "8080"},
		{name: "minimum", port: "1", want: "1"},
		{name: "maximum", port: "65535", want: "65535"},
		{name: "leading zeroes", port: "08080", want: "08080"},
		{name: "zero", port: "0"},
		{name: "above maximum", port: "65536"},
		{name: "overflow", port: "99999999999999999999999999999"},
		{name: "negative", port: "-1"},
		{name: "positive sign", port: "+8080"},
		{name: "whitespace", port: " 8080"},
		{name: "fraction", port: "8080.0"},
		{name: "service name", port: "http"},
		{name: "unicode digits", port: "８０８０"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := service.LoadConfig(func(key string) string {
				switch key {
				case "PORT":
					return tc.port
				case "WS_ALLOWED_ORIGINS", "TELEGRAM_BOT_TOKEN", "TELEGRAM_BOT_USERNAME", "TELEGRAM_APP_SHORT_NAME", "TELEGRAM_WEBHOOK_SECRET":
					return ""
				default:
					t.Fatalf("unexpected environment control %q", key)
					return ""
				}
			})
			if tc.want == "" {
				if err == nil {
					t.Fatalf("LoadConfig accepted invalid PORT %q", tc.port)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig(%q) = %#v, %v; want Port %q and no error", tc.port, config, err, tc.want)
			}
			gotPort, parseErr := strconv.Atoi(config.Port)
			wantPort, _ := strconv.Atoi(tc.want)
			if parseErr != nil || gotPort != wantPort {
				t.Fatalf("LoadConfig(%q).Port = %q; want decimal port %q", tc.port, config.Port, tc.want)
			}
		})
	}
}

func TestLoadConfigValidatesExactAllowedOrigins(t *testing.T) {
	for _, tc := range []struct {
		name    string
		raw     string
		want    []string
		invalid bool
	}{
		{name: "no extra origins"},
		{name: "exact origins with whitespace", raw: " https://game.example, http://localhost:5173 ", want: []string{"https://game.example", "http://localhost:5173"}},
		{name: "null", raw: "null", invalid: true},
		{name: "wildcard", raw: "https://*.example", invalid: true},
		{name: "missing scheme", raw: "game.example", invalid: true},
		{name: "non HTTP scheme", raw: "ws://game.example", invalid: true},
		{name: "missing host", raw: "https://", invalid: true},
		{name: "invalid port", raw: "https://game.example:invalid", invalid: true},
		{name: "userinfo", raw: "https://name@game.example", invalid: true},
		{name: "path", raw: "https://game.example/game", invalid: true},
		{name: "trailing slash", raw: "https://game.example/", invalid: true},
		{name: "query", raw: "https://game.example?key=value", invalid: true},
		{name: "fragment", raw: "https://game.example#game", invalid: true},
		{name: "empty entry", raw: "https://game.example,,http://localhost:5173", invalid: true},
		{name: "trailing comma", raw: "https://game.example,", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := service.LoadConfig(func(key string) string {
				switch key {
				case "PORT":
					return "8080"
				case "WS_ALLOWED_ORIGINS":
					return tc.raw
				case "TELEGRAM_BOT_TOKEN", "TELEGRAM_BOT_USERNAME", "TELEGRAM_APP_SHORT_NAME", "TELEGRAM_WEBHOOK_SECRET":
					return ""
				default:
					t.Fatalf("unexpected environment control %q", key)
					return ""
				}
			})
			if tc.invalid {
				if err == nil {
					t.Fatalf("LoadConfig accepted invalid origin list %q", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(config.AllowedOrigins) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(config.AllowedOrigins, tc.want) {
				t.Fatalf("AllowedOrigins = %#v; want %#v", config.AllowedOrigins, tc.want)
			}
		})
	}
}

func TestLoadConfigTelegram(t *testing.T) {
	const (
		validToken         = "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
		validUsername      = "Big2_Table_Bot"
		validShortName     = "Big2_Play"
		validWebhookSecret = "whsec_A1b2C3-d4E5f6_7890"
		sentinelToken      = "987654321:SUPER_SECRET_SENTINEL_TOKEN_VALUE"
		sentinelWebhook    = "SUPER_SECRET_WEBHOOK_SENTINEL_VALUE_99"
	)

	t.Run("all unset disables Telegram", func(t *testing.T) {
		config, err := service.LoadConfig(func(key string) string {
			switch key {
			case "PORT":
				return "8080"
			case "WS_ALLOWED_ORIGINS", "TELEGRAM_BOT_TOKEN", "TELEGRAM_BOT_USERNAME", "TELEGRAM_APP_SHORT_NAME", "TELEGRAM_WEBHOOK_SECRET":
				return ""
			default:
				t.Fatalf("unexpected environment control %q", key)
				return ""
			}
		})
		if err != nil {
			t.Fatalf("LoadConfig() error = %v; want nil", err)
		}
		if config.Telegram != nil {
			t.Fatalf("LoadConfig().Telegram = %#v; want nil", config.Telegram)
		}
	})

	for _, tc := range []struct {
		name          string
		token         string
		username      string
		shortName     string
		webhookSecret string
	}{
		{
			name:      "standard mixed casing preserved",
			token:     validToken,
			username:  validUsername,
			shortName: validShortName,
		},
		{
			name:          "with webhook secret",
			token:         validToken,
			username:      validUsername,
			shortName:     validShortName,
			webhookSecret: validWebhookSecret,
		},
		{
			name:          "minimum boundary lengths and uppercase suffix",
			token:         "1:a",
			username:      "a_BOT",
			shortName:     "a_1",
			webhookSecret: "x",
		},
		{
			name:          "maximum boundary lengths",
			token:         "123456789012:AbCdEf0123456789_-XyZ",
			username:      "A" + strings.Repeat("b", 28) + "bot",
			shortName:     strings.Repeat("s", 30),
			webhookSecret: strings.Repeat("A1_-", 64),
		},
	} {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			config, err := service.LoadConfig(func(key string) string {
				switch key {
				case "PORT":
					return "8080"
				case "WS_ALLOWED_ORIGINS":
					return ""
				case "TELEGRAM_BOT_TOKEN":
					return tc.token
				case "TELEGRAM_BOT_USERNAME":
					return tc.username
				case "TELEGRAM_APP_SHORT_NAME":
					return tc.shortName
				case "TELEGRAM_WEBHOOK_SECRET":
					return tc.webhookSecret
				default:
					t.Fatalf("unexpected environment control %q", key)
					return ""
				}
			})
			if err != nil {
				t.Fatalf("LoadConfig() error = %v; want nil", err)
			}
			want := &service.TelegramConfig{
				BotToken:      tc.token,
				BotUsername:   tc.username,
				AppShortName:  tc.shortName,
				WebhookSecret: tc.webhookSecret,
			}
			if !reflect.DeepEqual(config.Telegram, want) {
				t.Fatalf("Telegram = %#v; want %#v", config.Telegram, want)
			}
		})
	}

	for _, tc := range []struct {
		name          string
		token         string
		username      string
		shortName     string
		webhookSecret string
	}{
		// Partial subsets.
		{name: "only token", token: sentinelToken},
		{name: "only username", username: validUsername},
		{name: "only short name", shortName: validShortName},
		{name: "only webhook secret", webhookSecret: sentinelWebhook},
		{name: "webhook secret with partial telegram config", token: sentinelToken, username: validUsername, webhookSecret: sentinelWebhook},
		{name: "missing short name", token: sentinelToken, username: validUsername},
		{name: "missing username", token: sentinelToken, shortName: validShortName},
		{name: "missing token", username: validUsername, shortName: validShortName},
		{name: "whitespace-only token alone", token: "   "},
		{name: "whitespace-only webhook secret alone", webhookSecret: "   "},

		// Malformed tokens.
		{name: "token missing colon", token: "123456SECRET_NO_COLON", username: validUsername, shortName: validShortName},
		{name: "token empty id", token: ":SECRET_NO_ID", username: validUsername, shortName: validShortName},
		{name: "token zero id", token: "000:SECRET_ZERO_ID", username: validUsername, shortName: validShortName},
		{name: "token non-digit id", token: "12a34:SECRET_BAD_ID", username: validUsername, shortName: validShortName},
		{name: "token empty secret", token: "123456:", username: validUsername, shortName: validShortName},
		{name: "token extra colon", token: "123456:abc:def", username: validUsername, shortName: validShortName},
		{name: "token invalid secret char", token: "123456:abc/def", username: validUsername, shortName: validShortName},
		{name: "token leading space", token: " " + sentinelToken, username: validUsername, shortName: validShortName},
		{name: "token trailing newline", token: sentinelToken + "\n", username: validUsername, shortName: validShortName},
		{name: "token inner space", token: "123456:abc def", username: validUsername, shortName: validShortName},

		// Malformed usernames.
		{name: "username leading @", token: sentinelToken, username: "@Big2_Bot", shortName: validShortName},
		{name: "username too short", token: sentinelToken, username: "abot", shortName: validShortName},
		{name: "username too long", token: sentinelToken, username: "A" + strings.Repeat("b", 29) + "bot", shortName: validShortName},
		{name: "username starts with digit", token: sentinelToken, username: "1big2bot", shortName: validShortName},
		{name: "username starts with underscore", token: sentinelToken, username: "_big2bot", shortName: validShortName},
		{name: "username consecutive underscores", token: sentinelToken, username: "big2__bot", shortName: validShortName},
		{name: "username missing bot suffix", token: sentinelToken, username: "big2_game", shortName: validShortName},
		{name: "username hyphen", token: sentinelToken, username: "big2-bot", shortName: validShortName},
		{name: "username whitespace", token: sentinelToken, username: " Big2_Bot", shortName: validShortName},

		// Malformed short names.
		{name: "short name too short", token: sentinelToken, username: validUsername, shortName: "ab"},
		{name: "short name too long", token: sentinelToken, username: validUsername, shortName: strings.Repeat("a", 31)},
		{name: "short name hyphen", token: sentinelToken, username: validUsername, shortName: "big-2"},
		{name: "short name whitespace", token: sentinelToken, username: validUsername, shortName: "big2 "},

		// Malformed webhook secrets.
		{name: "webhook secret too long", token: sentinelToken, username: validUsername, shortName: validShortName, webhookSecret: strings.Repeat("a", 257)},
		{name: "webhook secret invalid char", token: sentinelToken, username: validUsername, shortName: validShortName, webhookSecret: sentinelWebhook + "/bad"},
		{name: "webhook secret colon", token: sentinelToken, username: validUsername, shortName: validShortName, webhookSecret: "abc:def"},
		{name: "webhook secret leading space", token: sentinelToken, username: validUsername, shortName: validShortName, webhookSecret: " " + sentinelWebhook},
		{name: "webhook secret trailing newline", token: sentinelToken, username: validUsername, shortName: validShortName, webhookSecret: sentinelWebhook + "\n"},
		{name: "webhook secret inner space", token: sentinelToken, username: validUsername, shortName: validShortName, webhookSecret: "abc def"},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			_, err := service.LoadConfig(func(key string) string {
				switch key {
				case "PORT":
					return "8080"
				case "WS_ALLOWED_ORIGINS":
					return ""
				case "TELEGRAM_BOT_TOKEN":
					return tc.token
				case "TELEGRAM_BOT_USERNAME":
					return tc.username
				case "TELEGRAM_APP_SHORT_NAME":
					return tc.shortName
				case "TELEGRAM_WEBHOOK_SECRET":
					return tc.webhookSecret
				default:
					t.Fatalf("unexpected environment control %q", key)
					return ""
				}
			})
			if err == nil {
				t.Fatalf("LoadConfig accepted invalid Telegram configuration (%s)", tc.name)
			}
			if trimmed := strings.TrimSpace(tc.token); trimmed != "" && strings.Contains(err.Error(), trimmed) {
				t.Fatalf("LoadConfig error leaked raw bot token: %v", err)
			}
			if trimmed := strings.TrimSpace(tc.webhookSecret); trimmed != "" && strings.Contains(err.Error(), trimmed) {
				t.Fatalf("LoadConfig error leaked raw webhook secret: %v", err)
			}
		})
	}

	t.Run("TelegramConfig redacts BotToken and WebhookSecret in formatting and slog", func(t *testing.T) {
		cfg := service.TelegramConfig{
			BotToken:      sentinelToken,
			BotUsername:   validUsername,
			AppShortName:  validShortName,
			WebhookSecret: sentinelWebhook,
		}
		for _, rendered := range []string{fmt.Sprint(cfg), fmt.Sprintf("%#v", cfg)} {
			if strings.Contains(rendered, sentinelToken) || strings.Contains(rendered, sentinelWebhook) {
				t.Fatalf("formatted TelegramConfig leaked secret: %s", rendered)
			}
			if !strings.Contains(rendered, validUsername) || !strings.Contains(rendered, validShortName) {
				t.Fatalf("formatted TelegramConfig omitted public fields: %s", rendered)
			}
		}
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		logger.Info("loaded", "telegram", cfg)
		if strings.Contains(buf.String(), sentinelToken) || strings.Contains(buf.String(), sentinelWebhook) {
			t.Fatalf("slog output leaked secret: %s", buf.String())
		}
		marshaled, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("json.Marshal(TelegramConfig) error = %v", err)
		}
		if strings.Contains(string(marshaled), sentinelToken) || strings.Contains(string(marshaled), sentinelWebhook) {
			t.Fatalf("json.Marshal(TelegramConfig) leaked secret: %s", marshaled)
		}
	})
}
