// Package telegram verifies Telegram Mini App initData signatures and derives
// Big 2 display names using only the Go standard library and internal/rooms.
package telegram

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultMaxAge is the default maximum age of a Telegram auth_date timestamp.
	DefaultMaxAge = 24 * time.Hour
	// DefaultMaxFutureSkew is the default allowed clock skew for future auth_date values.
	DefaultMaxFutureSkew = 60 * time.Second
	// MaxInitDataBytes caps raw initData input length to match the protocol 16 KiB limit.
	MaxInitDataBytes = 16 * 1024
)

var (
	// ErrInvalidConfig reports invalid Verifier construction arguments.
	ErrInvalidConfig = errors.New("invalid telegram verifier configuration")
	// ErrMalformedInitData reports empty, oversized, or structurally invalid initData.
	ErrMalformedInitData = errors.New("malformed telegram initData")
	// ErrInvalidSignature reports an HMAC-SHA256 verification mismatch.
	ErrInvalidSignature = errors.New("invalid telegram initData signature")
	// ErrExpiredInitData reports an auth_date outside the configured validity window.
	ErrExpiredInitData = errors.New("expired telegram initData")
)

// Options configures a Verifier. Zero durations fall back to DefaultMaxAge and
// DefaultMaxFutureSkew, and a nil Now falls back to time.Now.
type Options struct {
	MaxAge        time.Duration
	MaxFutureSkew time.Duration
	Now           func() time.Time
}

// User contains verified Telegram Mini App WebAppUser fields.
type User struct {
	ID        int64
	FirstName string
	LastName  string
	Username  string
	PhotoURL  string
}

// InitData contains verified Telegram launch identity and context fields. It
// intentionally omits raw initData, hash, and signature values.
type InitData struct {
	User         User
	DisplayName  string
	AuthDate     time.Time
	StartParam   string
	ChatType     string
	ChatInstance string
}

// Verifier validates Telegram Mini App initData payloads using a derived
// HMAC-SHA256 secret key. It does not retain the raw bot token.
type Verifier struct {
	secretKey     [sha256.Size]byte
	maxAge        time.Duration
	maxFutureSkew time.Duration
	now           func() time.Time
}

// NewVerifier derives the Telegram WebAppData secret key once and returns a
// deterministic Verifier.
func NewVerifier(botToken string, opts Options) (*Verifier, error) {
	if botToken == "" {
		return nil, fmt.Errorf("%w: bot token must not be empty", ErrInvalidConfig)
	}
	if opts.MaxAge < 0 {
		return nil, fmt.Errorf("%w: max age must not be negative", ErrInvalidConfig)
	}
	if opts.MaxFutureSkew < 0 {
		return nil, fmt.Errorf("%w: max future skew must not be negative", ErrInvalidConfig)
	}

	maxAge := opts.MaxAge
	if maxAge == 0 {
		maxAge = DefaultMaxAge
	}
	maxFutureSkew := opts.MaxFutureSkew
	if maxFutureSkew == 0 {
		maxFutureSkew = DefaultMaxFutureSkew
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	mac := hmac.New(sha256.New, []byte("WebAppData"))
	mac.Write([]byte(botToken))
	var secretKey [sha256.Size]byte
	copy(secretKey[:], mac.Sum(nil))

	return &Verifier{
		secretKey:     secretKey,
		maxAge:        maxAge,
		maxFutureSkew: maxFutureSkew,
		now:           now,
	}, nil
}

// String redacts the derived key so formatting cannot leak secrets.
func (v Verifier) String() string {
	return fmt.Sprintf("Verifier{SecretKey:[REDACTED], MaxAge:%s, MaxFutureSkew:%s}", v.maxAge, v.maxFutureSkew)
}

// GoString redacts the derived key so %#v formatting cannot leak secrets.
func (v Verifier) GoString() string {
	return v.String()
}

// LogValue redacts the derived key in structured slog output.
func (v Verifier) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("secret_key", "[REDACTED]"),
		slog.Duration("max_age", v.maxAge),
		slog.Duration("max_future_skew", v.maxFutureSkew),
	)
}

// Verify parses raw Telegram initData, checks its HMAC-SHA256 signature before
// evaluating expiration or user JSON, and derives a valid Big 2 display name.
func (v *Verifier) Verify(rawInitData string) (InitData, error) {
	if v == nil {
		return InitData{}, ErrInvalidConfig
	}
	if rawInitData == "" || len(rawInitData) > MaxInitDataBytes || !utf8.ValidString(rawInitData) {
		return InitData{}, ErrMalformedInitData
	}

	params, err := parseQueryStrict(rawInitData)
	if err != nil {
		return InitData{}, err
	}

	hashStr, ok := params["hash"]
	if !ok {
		return InitData{}, fmt.Errorf("%w: missing hash", ErrMalformedInitData)
	}
	providedHash, ok := decodeLowerHex32(hashStr)
	if !ok {
		return InitData{}, fmt.Errorf("%w: invalid hash", ErrMalformedInitData)
	}

	authDateStr, ok := params["auth_date"]
	if !ok {
		return InitData{}, fmt.Errorf("%w: missing auth_date", ErrMalformedInitData)
	}
	authUnix, ok := parsePositiveInt64(authDateStr)
	if !ok {
		return InitData{}, fmt.Errorf("%w: invalid auth_date", ErrMalformedInitData)
	}

	if !v.validSignature(params, providedHash) {
		return InitData{}, ErrInvalidSignature
	}

	authDate := time.Unix(authUnix, 0).UTC()
	now := v.now().UTC()
	if now.Sub(authDate) > v.maxAge {
		return InitData{}, fmt.Errorf("%w: auth_date exceeds maximum age", ErrExpiredInitData)
	}
	if authDate.Sub(now) > v.maxFutureSkew {
		return InitData{}, fmt.Errorf("%w: auth_date exceeds future clock skew", ErrExpiredInitData)
	}

	rawUser, ok := params["user"]
	if !ok || rawUser == "" {
		return InitData{}, fmt.Errorf("%w: missing user", ErrMalformedInitData)
	}
	user, err := parseUserJSON([]byte(rawUser))
	if err != nil {
		return InitData{}, err
	}

	displayName, err := DeriveDisplayName(user)
	if err != nil {
		return InitData{}, fmt.Errorf("%w: invalid derived display name", ErrMalformedInitData)
	}

	return InitData{
		User:         user,
		DisplayName:  displayName,
		AuthDate:     authDate,
		StartParam:   params["start_param"],
		ChatType:     params["chat_type"],
		ChatInstance: params["chat_instance"],
	}, nil
}

func (v *Verifier) validSignature(params map[string]string, providedHash []byte) bool {
	keys := make([]string, 0, len(params)-1)
	for k := range params {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(params[k])
	}

	mac := hmac.New(sha256.New, v.secretKey[:])
	mac.Write([]byte(b.String()))
	return hmac.Equal(mac.Sum(nil), providedHash)
}

func parseQueryStrict(raw string) (map[string]string, error) {
	parts := strings.Split(raw, "&")
	params := make(map[string]string, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("%w: empty query segment", ErrMalformedInitData)
		}
		rawKey, rawVal, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("%w: missing key-value separator", ErrMalformedInitData)
		}
		if strings.ContainsRune(rawKey, ';') || strings.ContainsRune(rawVal, ';') {
			return nil, fmt.Errorf("%w: invalid semicolon delimiter", ErrMalformedInitData)
		}
		key, err := url.QueryUnescape(rawKey)
		if err != nil || key == "" || !utf8.ValidString(key) {
			return nil, fmt.Errorf("%w: invalid query key", ErrMalformedInitData)
		}
		val, err := url.QueryUnescape(rawVal)
		if err != nil || !utf8.ValidString(val) {
			return nil, fmt.Errorf("%w: invalid query value", ErrMalformedInitData)
		}
		if _, exists := params[key]; exists {
			return nil, fmt.Errorf("%w: duplicate query key", ErrMalformedInitData)
		}
		params[key] = val
	}
	return params, nil
}

func decodeLowerHex32(s string) ([]byte, bool) {
	if len(s) != sha256.Size*2 {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return nil, false
		}
	}
	decoded, err := hex.DecodeString(s)
	if err != nil || len(decoded) != sha256.Size {
		return nil, false
	}
	return decoded, true
}

func parsePositiveInt64(s string) (int64, bool) {
	if s == "" || s[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func parseUserJSON(raw []byte) (User, error) {
	if !utf8.Valid(raw) {
		return User{}, fmt.Errorf("%w: invalid user UTF-8", ErrMalformedInitData)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := checkUniqueObject(d); err != nil {
		return User{}, fmt.Errorf("%w: invalid user JSON", ErrMalformedInitData)
	}
	if _, err := d.Token(); err != io.EOF {
		return User{}, fmt.Errorf("%w: trailing tokens in user JSON", ErrMalformedInitData)
	}

	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return User{}, fmt.Errorf("%w: invalid user object", ErrMalformedInitData)
	}

	rawID, ok := fields["id"]
	if !ok {
		return User{}, fmt.Errorf("%w: missing user id", ErrMalformedInitData)
	}
	id, ok := parsePositiveInt64(string(bytes.TrimSpace(rawID)))
	if !ok {
		return User{}, fmt.Errorf("%w: invalid user id", ErrMalformedInitData)
	}

	rawFirst, ok := fields["first_name"]
	if !ok {
		return User{}, fmt.Errorf("%w: missing user first_name", ErrMalformedInitData)
	}
	firstName, ok := decodeRequiredString(rawFirst)
	if !ok {
		return User{}, fmt.Errorf("%w: invalid user first_name", ErrMalformedInitData)
	}

	lastName, ok := decodeOptionalString(fields, "last_name")
	if !ok {
		return User{}, fmt.Errorf("%w: invalid user last_name", ErrMalformedInitData)
	}
	username, ok := decodeOptionalString(fields, "username")
	if !ok {
		return User{}, fmt.Errorf("%w: invalid user username", ErrMalformedInitData)
	}
	photoURL, ok := decodeOptionalString(fields, "photo_url")
	if !ok {
		return User{}, fmt.Errorf("%w: invalid user photo_url", ErrMalformedInitData)
	}

	return User{
		ID:        id,
		FirstName: firstName,
		LastName:  lastName,
		Username:  username,
		PhotoURL:  photoURL,
	}, nil
}

func decodeRequiredString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte(`"`)) {
		return "", false
	}
	var value string
	if json.Unmarshal(trimmed, &value) != nil {
		return "", false
	}
	return value, true
}

func decodeOptionalString(fields map[string]json.RawMessage, key string) (string, bool) {
	raw, exists := fields[key]
	if !exists {
		return "", true
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return "", true
	}
	return decodeRequiredString(trimmed)
}

func checkUniqueObject(d *json.Decoder) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return errors.New("expected JSON object")
	}
	return checkUniqueObjectBody(d)
}

func checkUniqueValue(d *json.Decoder) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	delim, nested := tok.(json.Delim)
	if !nested {
		return nil
	}
	switch delim {
	case '{':
		return checkUniqueObjectBody(d)
	case '[':
		for d.More() {
			if err := checkUniqueValue(d); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	default:
		return errors.New("invalid JSON delimiter")
	}
}

func checkUniqueObjectBody(d *json.Decoder) error {
	seen := make(map[string]bool)
	for d.More() {
		keyTok, err := d.Token()
		if err != nil {
			return err
		}
		name, ok := keyTok.(string)
		if !ok || seen[name] {
			return errors.New("duplicate JSON key")
		}
		seen[name] = true
		if err := checkUniqueValue(d); err != nil {
			return err
		}
	}
	_, err := d.Token()
	return err
}
