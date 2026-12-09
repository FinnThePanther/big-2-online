package telegram_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"big2online/backend/internal/rooms"
	"big2online/backend/internal/telegram"
)

const (
	testBotToken    = "123456789:SUPER_SECRET_BOT_TOKEN_FOR_TESTS_012345"
	otherBotToken   = "987654321:DIFFERENT_SECRET_BOT_TOKEN_FOR_TESTS_99"
	testSignatureV8 = "SENSITIVE_ED25519_SIGNATURE_TOKEN_ABCDEF0123456789"
)

func fixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

// signInitData builds a Telegram-compatible URL-encoded initData payload with a
// valid HMAC-SHA256 hash using the exact Telegram WebAppData derivation.
func signInitData(botToken string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)

	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+params[k])
	}
	dataCheckString := strings.Join(lines, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	secretKey := secretMAC.Sum(nil)

	sigMAC := hmac.New(sha256.New, secretKey)
	sigMAC.Write([]byte(dataCheckString))
	hashHex := hex.EncodeToString(sigMAC.Sum(nil))

	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(params[k]))
	}
	parts = append(parts, "hash="+hashHex)
	return strings.Join(parts, "&")
}

func TestNewVerifierConfig(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)

	t.Run("defaults match specification", func(t *testing.T) {
		if telegram.DefaultMaxAge != 24*time.Hour {
			t.Fatalf("DefaultMaxAge = %v; want %v", telegram.DefaultMaxAge, 24*time.Hour)
		}
		if telegram.DefaultMaxFutureSkew != 60*time.Second {
			t.Fatalf("DefaultMaxFutureSkew = %v; want %v", telegram.DefaultMaxFutureSkew, 60*time.Second)
		}
		if telegram.MaxInitDataBytes != 16384 {
			t.Fatalf("MaxInitDataBytes = %d; want 16384", telegram.MaxInitDataBytes)
		}
	})

	for _, tc := range []struct {
		name     string
		botToken string
		opts     telegram.Options
	}{
		{name: "empty bot token", botToken: "", opts: telegram.Options{Now: fixedClock(now)}},
		{name: "negative max age", botToken: testBotToken, opts: telegram.Options{MaxAge: -time.Second, Now: fixedClock(now)}},
		{name: "negative future skew", botToken: testBotToken, opts: telegram.Options{MaxFutureSkew: -time.Second, Now: fixedClock(now)}},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			v, err := telegram.NewVerifier(tc.botToken, tc.opts)
			if !errors.Is(err, telegram.ErrInvalidConfig) {
				t.Fatalf("NewVerifier() = %v, %v; want ErrInvalidConfig", v, err)
			}
			if v != nil {
				t.Fatalf("NewVerifier() returned non-nil verifier on error")
			}
		})
	}

	t.Run("zero options use defaults and nil Now uses wall clock", func(t *testing.T) {
		v, err := telegram.NewVerifier(testBotToken, telegram.Options{})
		if err != nil {
			t.Fatalf("NewVerifier() unexpected error: %v", err)
		}
		raw := signInitData(testBotToken, map[string]string{
			"auth_date": strconv.FormatInt(time.Now().UTC().Unix(), 10),
			"user":      `{"id":42,"first_name":"Alice"}`,
		})
		got, err := v.Verify(raw)
		if err != nil {
			t.Fatalf("Verify() unexpected error with default options: %v", err)
		}
		if got.User.ID != 42 || got.DisplayName != "Alice" {
			t.Fatalf("Verify() = %+v; want ID 42, DisplayName Alice", got)
		}
	})
}

func TestVerifyValidPayloads(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	authTime := now.Add(-5 * time.Minute)
	v, err := telegram.NewVerifier(testBotToken, telegram.Options{Now: fixedClock(now)})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	t.Run("minimal valid payload", func(t *testing.T) {
		raw := signInitData(testBotToken, map[string]string{
			"auth_date": strconv.FormatInt(authTime.Unix(), 10),
			"user":      `{"id":1001,"first_name":"Finn"}`,
		})
		got, err := v.Verify(raw)
		if err != nil {
			t.Fatalf("Verify() error = %v", err)
		}
		if got.User.ID != 1001 || got.User.FirstName != "Finn" || got.User.LastName != "" || got.User.Username != "" || got.User.PhotoURL != "" {
			t.Fatalf("unexpected User: %+v", got.User)
		}
		if got.DisplayName != "Finn" {
			t.Fatalf("DisplayName = %q; want %q", got.DisplayName, "Finn")
		}
		if !got.AuthDate.Equal(authTime) || got.AuthDate.Location() != time.UTC {
			t.Fatalf("AuthDate = %v; want UTC %v", got.AuthDate, authTime)
		}
		if got.StartParam != "" || got.ChatType != "" || got.ChatInstance != "" {
			t.Fatalf("unexpected optional fields: %+v", got)
		}
	})

	t.Run("full payload with extra Telegram keys and unknown user fields", func(t *testing.T) {
		raw := signInitData(testBotToken, map[string]string{
			"auth_date":     strconv.FormatInt(authTime.Unix(), 10),
			"chat_instance": "-1234567890123456789",
			"chat_type":     "group",
			"query_id":      "AAHdF6IQAAAAAN0XohDhrOrc",
			"signature":     testSignatureV8,
			"start_param":   "room_ABCD12",
			"user": `{"id":9007199254740993,"first_name":"Alex","last_name":"Chen","username":"alex_chen",` +
				`"photo_url":"https://t.me/i/userpic/320/alex.jpg","language_code":"en","is_premium":true,"allows_write_to_pm":true}`,
		})
		got, err := v.Verify(raw)
		if err != nil {
			t.Fatalf("Verify() error = %v", err)
		}
		wantUser := telegram.User{
			ID:        9007199254740993,
			FirstName: "Alex",
			LastName:  "Chen",
			Username:  "alex_chen",
			PhotoURL:  "https://t.me/i/userpic/320/alex.jpg",
		}
		if got.User != wantUser {
			t.Fatalf("User = %+v; want %+v", got.User, wantUser)
		}
		if got.DisplayName != "Alex Chen" {
			t.Fatalf("DisplayName = %q; want %q", got.DisplayName, "Alex Chen")
		}
		if got.StartParam != "room_ABCD12" || got.ChatType != "group" || got.ChatInstance != "-1234567890123456789" {
			t.Fatalf("optional fields = (%q, %q, %q)", got.StartParam, got.ChatType, got.ChatInstance)
		}
	})

	t.Run("percent-encoded and plus-encoded values decode consistently", func(t *testing.T) {
		userJSON := `{"id":77,"first_name":"Mary Jane","last_name":"O'Connor & Co"}`
		raw := signInitData(testBotToken, map[string]string{
			"auth_date":   strconv.FormatInt(authTime.Unix(), 10),
			"start_param": "a+b c",
			"user":        userJSON,
		})
		got, err := v.Verify(raw)
		if err != nil {
			t.Fatalf("Verify() error = %v", err)
		}
		if got.User.FirstName != "Mary Jane" || got.User.LastName != "O'Connor & Co" {
			t.Fatalf("decoded User = %+v", got.User)
		}
		if got.StartParam != "a+b c" {
			t.Fatalf("StartParam = %q; want %q", got.StartParam, "a+b c")
		}
	})

	t.Run("null optional user fields decode as empty strings", func(t *testing.T) {
		raw := signInitData(testBotToken, map[string]string{
			"auth_date": strconv.FormatInt(authTime.Unix(), 10),
			"user":      `{"id":88,"first_name":"Sam","last_name":null,"username":null,"photo_url":null}`,
		})
		got, err := v.Verify(raw)
		if err != nil {
			t.Fatalf("Verify() error = %v", err)
		}
		if got.User.LastName != "" || got.User.Username != "" || got.User.PhotoURL != "" || got.DisplayName != "Sam" {
			t.Fatalf("unexpected decoded result: %+v", got)
		}
	})

	t.Run("exact MaxInitDataBytes payload and unsorted query order succeed", func(t *testing.T) {
		base := signInitData(testBotToken, map[string]string{
			"auth_date": strconv.FormatInt(authTime.Unix(), 10),
			"user":      `{"id":99,"first_name":"Max"}`,
		})
		// Add an extra signed field sized so total encoded length equals MaxInitDataBytes.
		padLen := telegram.MaxInitDataBytes - len(base) - len("&pad=")
		exact := signInitData(testBotToken, map[string]string{
			"auth_date": strconv.FormatInt(authTime.Unix(), 10),
			"user":      `{"id":99,"first_name":"Max"}`,
			"pad":       strings.Repeat("p", padLen),
		})
		if len(exact) != telegram.MaxInitDataBytes {
			t.Fatalf("fixture len = %d; want %d", len(exact), telegram.MaxInitDataBytes)
		}
		// Reverse parameter order so hash comes first.
		parts := strings.Split(exact, "&")
		slices.Reverse(parts)
		reordered := strings.Join(parts, "&")

		got, err := v.Verify(reordered)
		if err != nil {
			t.Fatalf("Verify(exact max size, reversed order) error = %v", err)
		}
		if got.User.ID != 99 || got.DisplayName != "Max" {
			t.Fatalf("unexpected result: %+v", got)
		}
	})

	t.Run("nil verifier returns ErrInvalidConfig", func(t *testing.T) {
		var nilVerifier *telegram.Verifier
		if _, err := nilVerifier.Verify("auth_date=1&hash=" + strings.Repeat("a", 64)); !errors.Is(err, telegram.ErrInvalidConfig) {
			t.Fatalf("nil Verifier.Verify() error = %v; want ErrInvalidConfig", err)
		}
	})
}

func TestVerifySignatureAndCheckOrder(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	v, err := telegram.NewVerifier(testBotToken, telegram.Options{Now: fixedClock(now)})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	otherVerifier, err := telegram.NewVerifier(otherBotToken, telegram.Options{Now: fixedClock(now)})
	if err != nil {
		t.Fatalf("NewVerifier(other) error = %v", err)
	}

	valid := signInitData(testBotToken, map[string]string{
		"auth_date":   strconv.FormatInt(now.Unix(), 10),
		"start_param": "ABCD12",
		"signature":   testSignatureV8,
		"user":        `{"id":55,"first_name":"Alice"}`,
	})

	t.Run("wrong bot token returns ErrInvalidSignature", func(t *testing.T) {
		_, err := otherVerifier.Verify(valid)
		if !errors.Is(err, telegram.ErrInvalidSignature) {
			t.Fatalf("Verify() error = %v; want ErrInvalidSignature", err)
		}
	})

	t.Run("tampered start_param returns ErrInvalidSignature", func(t *testing.T) {
		tampered := strings.Replace(valid, "ABCD12", "ZZZZ99", 1)
		_, err := v.Verify(tampered)
		if !errors.Is(err, telegram.ErrInvalidSignature) {
			t.Fatalf("Verify() error = %v; want ErrInvalidSignature", err)
		}
	})

	t.Run("tampered signature field invalidates HMAC", func(t *testing.T) {
		tampered := strings.Replace(valid, testSignatureV8, "TAMPERED_SIGNATURE_VALUE", 1)
		_, err := v.Verify(tampered)
		if !errors.Is(err, telegram.ErrInvalidSignature) {
			t.Fatalf("Verify() error = %v; want ErrInvalidSignature", err)
		}
	})

	t.Run("tampered user id returns ErrInvalidSignature", func(t *testing.T) {
		tampered := strings.Replace(valid, "55", "56", 1)
		_, err := v.Verify(tampered)
		if !errors.Is(err, telegram.ErrInvalidSignature) {
			t.Fatalf("Verify() error = %v; want ErrInvalidSignature", err)
		}
	})

	t.Run("signature check runs before expiration and user JSON parsing", func(t *testing.T) {
		expiredAndBroken := signInitData(otherBotToken, map[string]string{
			"auth_date": strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 10),
			"user":      `not-even-json`,
		})
		_, err := v.Verify(expiredAndBroken)
		if !errors.Is(err, telegram.ErrInvalidSignature) {
			t.Fatalf("Verify() error = %v; want ErrInvalidSignature before expiry/JSON checks", err)
		}
	})

	t.Run("expiration check runs before user JSON parsing", func(t *testing.T) {
		signedExpiredBrokenUser := signInitData(testBotToken, map[string]string{
			"auth_date": strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 10),
			"user":      `not-even-json`,
		})
		_, err := v.Verify(signedExpiredBrokenUser)
		if !errors.Is(err, telegram.ErrExpiredInitData) {
			t.Fatalf("Verify() error = %v; want ErrExpiredInitData before user JSON check", err)
		}
	})
}

func TestVerifyAuthDateWindow(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)

	t.Run("default 24h max age and 60s future skew boundaries", func(t *testing.T) {
		v, err := telegram.NewVerifier(testBotToken, telegram.Options{Now: fixedClock(now)})
		if err != nil {
			t.Fatalf("NewVerifier() error = %v", err)
		}
		for _, tc := range []struct {
			name    string
			offset  time.Duration
			wantErr error
		}{
			{name: "exact now", offset: 0},
			{name: "exact max age boundary", offset: -24 * time.Hour},
			{name: "one second past max age", offset: -24*time.Hour - time.Second, wantErr: telegram.ErrExpiredInitData},
			{name: "exact future skew boundary", offset: 60 * time.Second},
			{name: "one second past future skew", offset: 61 * time.Second, wantErr: telegram.ErrExpiredInitData},
		} {
			t.Run(tc.name, func(t *testing.T) {
				raw := signInitData(testBotToken, map[string]string{
					"auth_date": strconv.FormatInt(now.Add(tc.offset).Unix(), 10),
					"user":      `{"id":10,"first_name":"Pat"}`,
				})
				_, err := v.Verify(raw)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Verify(offset=%v) error = %v; want %v", tc.offset, err, tc.wantErr)
				}
			})
		}
	})

	t.Run("custom max age and future skew", func(t *testing.T) {
		v, err := telegram.NewVerifier(testBotToken, telegram.Options{
			MaxAge:        2 * time.Hour,
			MaxFutureSkew: 5 * time.Second,
			Now:           fixedClock(now),
		})
		if err != nil {
			t.Fatalf("NewVerifier() error = %v", err)
		}
		for _, tc := range []struct {
			name    string
			offset  time.Duration
			wantErr error
		}{
			{name: "at custom max age", offset: -2 * time.Hour},
			{name: "past custom max age", offset: -2*time.Hour - time.Second, wantErr: telegram.ErrExpiredInitData},
			{name: "at custom future skew", offset: 5 * time.Second},
			{name: "past custom future skew", offset: 6 * time.Second, wantErr: telegram.ErrExpiredInitData},
		} {
			t.Run(tc.name, func(t *testing.T) {
				raw := signInitData(testBotToken, map[string]string{
					"auth_date": strconv.FormatInt(now.Add(tc.offset).Unix(), 10),
					"user":      `{"id":10,"first_name":"Pat"}`,
				})
				_, err := v.Verify(raw)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Verify(offset=%v) error = %v; want %v", tc.offset, err, tc.wantErr)
				}
			})
		}
	})
}

func TestVerifyMalformedInputs(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	nowStr := strconv.FormatInt(now.Unix(), 10)
	v, err := telegram.NewVerifier(testBotToken, telegram.Options{Now: fixedClock(now)})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	valid := signInitData(testBotToken, map[string]string{
		"auth_date": nowStr,
		"user":      `{"id":1,"first_name":"Ana"}`,
	})
	fakeHash := strings.Repeat("a", 64)

	oversizedExact := valid + "&pad=" + strings.Repeat("x", telegram.MaxInitDataBytes+1-len(valid)-len("&pad="))
	if len(oversizedExact) != telegram.MaxInitDataBytes+1 {
		t.Fatalf("oversizedExact len = %d; want %d", len(oversizedExact), telegram.MaxInitDataBytes+1)
	}

	queryCases := []struct {
		name string
		raw  string
	}{
		{name: "empty input", raw: ""},
		{name: "exceeds max byte limit by one", raw: oversizedExact},
		{name: "invalid UTF-8", raw: "auth_date=" + nowStr + "&user=\xff&hash=" + fakeHash},
		{name: "leading ampersand", raw: "&" + valid},
		{name: "trailing ampersand", raw: valid + "&"},
		{name: "empty segment double ampersand", raw: strings.Replace(valid, "&", "&&", 1)},
		{name: "pair missing equals", raw: "barekey&" + valid},
		{name: "empty key", raw: "=val&" + valid},
		{name: "invalid percent encoding in key", raw: "%ZZ=1&" + valid},
		{name: "invalid percent encoding in value", raw: "x=%ZZ&" + valid},
		{name: "decoded invalid UTF-8 value", raw: "x=%FF&" + valid},
		{name: "raw semicolon separator", raw: "auth_date=" + nowStr + ";hash=" + fakeHash},
		{name: "duplicate hash key", raw: valid + "&hash=" + fakeHash},
		{name: "duplicate auth_date key", raw: valid + "&auth_date=" + nowStr},
		{name: "duplicate user key", raw: valid + "&user=%7B%7D"},
		{name: "duplicate percent-encoded key", raw: "foo=1&%66oo=2&" + valid},
		{name: "missing hash", raw: "auth_date=" + nowStr + "&user=%7B%22id%22%3A1%2C%22first_name%22%3A%22A%22%7D"},
		{name: "short hash", raw: "auth_date=" + nowStr + "&hash=abcd"},
		{name: "uppercase hex hash", raw: "auth_date=" + nowStr + "&hash=" + strings.Repeat("A", 64)},
		{name: "non-hex 64-char hash", raw: "auth_date=" + nowStr + "&hash=" + strings.Repeat("g", 64)},
		{name: "missing auth_date", raw: "user=%7B%22id%22%3A1%2C%22first_name%22%3A%22A%22%7D&hash=" + fakeHash},
		{name: "zero auth_date", raw: "auth_date=0&hash=" + fakeHash},
		{name: "leading zero auth_date", raw: "auth_date=0" + nowStr + "&hash=" + fakeHash},
		{name: "negative auth_date", raw: "auth_date=-10&hash=" + fakeHash},
		{name: "plus-signed auth_date", raw: "auth_date=+100&hash=" + fakeHash},
		{name: "whitespace auth_date", raw: "auth_date=%20" + nowStr + "&hash=" + fakeHash},
		{name: "non-numeric auth_date", raw: "auth_date=abc&hash=" + fakeHash},
		{name: "overflow auth_date", raw: "auth_date=99999999999999999999999999999&hash=" + fakeHash},
	}

	for _, tc := range queryCases {
		t.Run("query/"+tc.name, func(t *testing.T) {
			_, err := v.Verify(tc.raw)
			if !errors.Is(err, telegram.ErrMalformedInitData) {
				t.Fatalf("Verify() error = %v; want ErrMalformedInitData", err)
			}
		})
	}

	userCases := []struct {
		name   string
		params map[string]string
	}{
		{
			name:   "missing user parameter",
			params: map[string]string{"auth_date": nowStr},
		},
		{
			name:   "empty user parameter",
			params: map[string]string{"auth_date": nowStr, "user": ""},
		},
		{
			name:   "non-object user JSON",
			params: map[string]string{"auth_date": nowStr, "user": `[1,2]`},
		},
		{
			name:   "null user JSON",
			params: map[string]string{"auth_date": nowStr, "user": `null`},
		},
		{
			name:   "trailing JSON token",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":"A"}{}`},
		},
		{
			name:   "duplicate top-level JSON key",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"id":2,"first_name":"A"}`},
		},
		{
			name:   "duplicate nested JSON key",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":"A","extra":{"k":1,"k":2}}`},
		},
		{
			name:   "missing user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"first_name":"A"}`},
		},
		{
			name:   "zero user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":0,"first_name":"A"}`},
		},
		{
			name:   "negative user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":-5,"first_name":"A"}`},
		},
		{
			name:   "float user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1.5,"first_name":"A"}`},
		},
		{
			name:   "exponent user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1e5,"first_name":"A"}`},
		},
		{
			name:   "string user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":"123","first_name":"A"}`},
		},
		{
			name:   "null user id",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":null,"first_name":"A"}`},
		},
		{
			name:   "missing first_name",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1}`},
		},
		{
			name:   "null first_name",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":null}`},
		},
		{
			name:   "numeric first_name",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":123}`},
		},
		{
			name:   "numeric last_name",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":"A","last_name":123}`},
		},
		{
			name:   "boolean username",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":"A","username":true}`},
		},
		{
			name:   "array photo_url",
			params: map[string]string{"auth_date": nowStr, "user": `{"id":1,"first_name":"A","photo_url":[]}`},
		},
	}

	for _, tc := range userCases {
		t.Run("user/"+tc.name, func(t *testing.T) {
			raw := signInitData(testBotToken, tc.params)
			_, err := v.Verify(raw)
			if !errors.Is(err, telegram.ErrMalformedInitData) {
				t.Fatalf("Verify() error = %v; want ErrMalformedInitData", err)
			}
		})
	}
}

func TestDisplayNameDerivation(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	v, err := telegram.NewVerifier(testBotToken, telegram.Options{Now: fixedClock(now)})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	for _, tc := range []struct {
		name     string
		userJSON string
		want     string
	}{
		{
			name:     "first and last name",
			userJSON: `{"id":1,"first_name":"Alice","last_name":"Chen"}`,
			want:     "Alice Chen",
		},
		{
			name:     "first name only",
			userJSON: `{"id":2,"first_name":"Alice"}`,
			want:     "Alice",
		},
		{
			name:     "last name only when first name empty",
			userJSON: `{"id":3,"first_name":"","last_name":"Tanaka"}`,
			want:     "Tanaka",
		},
		{
			name:     "collapses tabs newlines and unicode spaces and strips controls",
			userJSON: "{\"id\":4,\"first_name\":\"  Alice\\t\\n\\u0000Bob\\u007f  \",\"last_name\":\"\\u0007\\u0085Lee\\u00a0Jr \"}",
			want:     "Alice Bob Lee Jr",
		},
		{
			name:     "keeps emoji-only name and ZWJ emoji",
			userJSON: `{"id":5,"first_name":"🃏👨‍👩‍👧‍👦🔥"}`,
			want:     "🃏👨‍👩‍👧‍👦🔥",
		},
		{
			name:     "truncates combined name over 32 code points",
			userJSON: `{"id":6,"first_name":"AAAAAAAAAAAAAAAAAAAA","last_name":"BBBBBBBBBBBBBBBBBBBB"}`,
			want:     "AAAAAAAAAAAAAAAAAAAA BBBBBBBBBBB",
		},
		{
			name:     "trims trailing space created by 32-code-point truncation",
			userJSON: `{"id":7,"first_name":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","last_name":"Bob"}`,
			want:     "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		},
		{
			name:     "truncates multi-byte unicode cleanly at 32 code points",
			userJSON: fmt.Sprintf(`{"id":8,"first_name":%q}`, strings.Repeat("🃏", 40)),
			want:     strings.Repeat("🃏", 32),
		},
		{
			name:     "falls back to username stripping leading @ when names are control-only",
			userJSON: "{\"id\":9,\"first_name\":\"\\u0000\\u001f\",\"last_name\":\"\\t\\r\\n\",\"username\":\"@card_shark\"}",
			want:     "card_shark",
		},
		{
			name:     "truncates long username fallback to 32 code points",
			userJSON: fmt.Sprintf(`{"id":10,"first_name":"","username":%q}`, "@"+strings.Repeat("u", 40)),
			want:     strings.Repeat("u", 32),
		},
		{
			name:     "falls back to Player <id> when names and username are unusable",
			userJSON: "{\"id\":42001,\"first_name\":\"\\u0000\\u0007\",\"last_name\":\"   \",\"username\":\"\\u001b\"}",
			want:     "Player 42001",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := signInitData(testBotToken, map[string]string{
				"auth_date": strconv.FormatInt(now.Unix(), 10),
				"user":      tc.userJSON,
			})
			got, err := v.Verify(raw)
			if err != nil {
				t.Fatalf("Verify() error = %v", err)
			}
			if got.DisplayName != tc.want {
				t.Fatalf("DisplayName = %q (runes=%d); want %q (runes=%d)",
					got.DisplayName, utf8.RuneCountInString(got.DisplayName), tc.want, utf8.RuneCountInString(tc.want))
			}
			normalized, normErr := rooms.NormalizeDisplayName(got.DisplayName)
			if normErr != nil || normalized != got.DisplayName {
				t.Fatalf("rooms.NormalizeDisplayName(%q) = %q, %v; want unchanged valid name", got.DisplayName, normalized, normErr)
			}
		})
	}
}

func TestRoomsNormalizeDisplayNameExport(t *testing.T) {
	got, err := rooms.NormalizeDisplayName("  Alice  ")
	if err != nil || got != "Alice" {
		t.Fatalf("NormalizeDisplayName() = %q, %v; want %q, nil", got, err, "Alice")
	}
	for _, bad := range []string{"", "   ", "a\x00b", strings.Repeat("x", 33)} {
		if _, err := rooms.NormalizeDisplayName(bad); !errors.Is(err, rooms.ErrInvalidName) {
			t.Fatalf("NormalizeDisplayName(%q) error = %v; want ErrInvalidName", bad, err)
		}
	}
}

func TestSecretRedaction(t *testing.T) {
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	v, err := telegram.NewVerifier(testBotToken, telegram.Options{Now: fixedClock(now)})
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(testBotToken))
	derivedKeyHex := hex.EncodeToString(secretMAC.Sum(nil))

	for _, rendered := range []string{
		fmt.Sprint(v),
		fmt.Sprintf("%#v", v),
		fmt.Sprint(*v),
		fmt.Sprintf("%#v", *v),
	} {
		if strings.Contains(rendered, testBotToken) || strings.Contains(rendered, derivedKeyHex) {
			t.Fatalf("formatted Verifier leaked secret: %s", rendered)
		}
		if !strings.Contains(rendered, "[REDACTED]") {
			t.Fatalf("formatted Verifier missing [REDACTED]: %s", rendered)
		}
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("verifier", "ptr", v, "val", *v)
	logged := buf.String()
	if strings.Contains(logged, testBotToken) || strings.Contains(logged, derivedKeyHex) {
		t.Fatalf("slog output leaked secret: %s", logged)
	}
	if !strings.Contains(logged, "[REDACTED]") {
		t.Fatalf("slog output missing [REDACTED]: %s", logged)
	}

	// Ensure no error path echoes raw initData, hash, signature, or bot token.
	if _, cfgErr := telegram.NewVerifier(testBotToken, telegram.Options{MaxAge: -time.Second}); cfgErr == nil {
		t.Fatalf("expected ErrInvalidConfig for negative MaxAge")
	} else if strings.Contains(cfgErr.Error(), testBotToken) || strings.Contains(cfgErr.Error(), derivedKeyHex) {
		t.Fatalf("NewVerifier error %q leaked bot token or derived key", cfgErr.Error())
	}

	tampered := signInitData(otherBotToken, map[string]string{
		"auth_date": strconv.FormatInt(now.Unix(), 10),
		"signature": testSignatureV8,
		"user":      `{"id":1,"first_name":"SecretUserNameXYZ"}`,
	})
	expired := signInitData(testBotToken, map[string]string{
		"auth_date": strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 10),
		"signature": testSignatureV8,
		"user":      `{"id":1,"first_name":"SecretUserNameXYZ"}`,
	})
	malformed := "auth_date=bad&signature=" + testSignatureV8 + "&user=SecretUserNameXYZ&hash=" + strings.Repeat("b", 64)

	extractHash := func(raw string) string {
		for _, part := range strings.Split(raw, "&") {
			if val, ok := strings.CutPrefix(part, "hash="); ok {
				return val
			}
		}
		return ""
	}

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{name: "tampered", raw: tampered},
		{name: "expired", raw: expired},
		{name: "malformed", raw: malformed},
	} {
		t.Run("error/"+tc.name, func(t *testing.T) {
			_, err := v.Verify(tc.raw)
			if err == nil {
				t.Fatalf("expected error for %s payload", tc.name)
			}
			msg := err.Error()
			hashVal := extractHash(tc.raw)
			if hashVal == "" {
				t.Fatalf("test fixture %s missing hash", tc.name)
			}
			for _, sensitive := range []string{
				testBotToken,
				otherBotToken,
				derivedKeyHex,
				testSignatureV8,
				"SecretUserNameXYZ",
				hashVal,
				tc.raw,
			} {
				if strings.Contains(msg, sensitive) {
					t.Fatalf("error %q leaked sensitive substring %q", msg, sensitive)
				}
			}
		})
	}
}
