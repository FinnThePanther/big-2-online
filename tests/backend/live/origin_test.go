package live_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"big2online/backend/internal/live"
	"github.com/gorilla/websocket"
)

func binaryClosed(t *testing.T, c *websocket.Conn) {
	t.Helper()
	must(t, c.SetReadDeadline(time.Now().Add(readBudget)))
	_, raw, err := c.ReadMessage()
	if err == nil {
		var result struct {
			Type, Status string
			Error        struct{ Code string }
		}
		must(t, json.Unmarshal(raw, &result))
		if result.Type != "command_result" || result.Status != "rejected" || result.Error.Code != "invalid_message" {
			t.Fatalf("unexpected output before binary closure: %s", raw)
		}
		closed(t, c, 1003)
		return
	}
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != 1003 {
		t.Fatalf("want binary close1003, got %v", err)
	}
}

func TestOriginPolicyRejectsSpoofingBeforeUpgrade(t *testing.T) {
	m, sessions := room(t, 1)
	wsURL := serve(t, m, live.Options{AllowedOrigins: []string{"https://public.example:8443"}})
	u, err := url.Parse(wsURL)
	must(t, err)
	for _, tc := range []struct {
		name, origin       string
		allowed, forwarded bool
	}{
		{"originless", "", true, false},
		{"same host and port", "http://" + u.Host, true, false},
		{"matching https host and port", "https://" + u.Host, true, false},
		{"explicit allowed public origin", "https://public.example:8443", true, false},
		{"foreign origin", "https://attacker.example", false, false},
		{"different port", "http://" + u.Hostname() + ":1", false, false},
		{"allowlist different scheme", "http://public.example:8443", false, false},
		{"null", "null", false, false},
		{"path", "http://" + u.Host + "/ws", false, false},
		{"userinfo", "http://user@" + u.Host, false, false},
		{"malformed", "http://[", false, false},
		{"forged forwarding headers", "https://attacker.example", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.origin != "" {
				headers.Set("Origin", tc.origin)
			}
			if tc.forwarded {
				headers.Set("X-Forwarded-Host", "attacker.example")
				headers.Set("X-Forwarded-Proto", "https")
				headers.Set("Forwarded", `host=attacker.example;proto=https`)
			}
			c, response, err := websocket.DefaultDialer.Dial(wsURL, headers)
			if response != nil {
				response.Body.Close()
			}
			if tc.allowed {
				must(t, err)
				defer c.Close()
				authenticate(t, c, sessions[0].Token)
			} else {
				if c != nil {
					c.Close()
					t.Fatal("untrusted origin upgraded")
				}
				if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
					t.Fatalf("want HTTP403 before upgrade, got %v / %v", response, err)
				}
			}
		})
	}
}

func TestInvalidTransportConfigurationIsRejected(t *testing.T) {
	m, _ := room(t, 1)
	for _, origin := range []string{"*", "null", "https://example.com/path", "https://example.com?query=1", "https://example.com#fragment", "https://user@example.com", "ftp://example.com", "https://[", "https://example.com:bad"} {
		t.Run(origin, func(t *testing.T) {
			s, err := live.New(m, live.Options{AllowedOrigins: []string{origin}})
			if s != nil {
				s.Close()
			}
			if err == nil {
				t.Fatal("invalid allowlist accepted")
			}
		})
	}
	for _, options := range []live.Options{
		{AuthenticationTimeout: -time.Second}, {HeartbeatInterval: -time.Second}, {HeartbeatTimeout: -time.Second},
		{WriteTimeout: -time.Second}, {CloseGrace: -time.Second},
	} {
		s, err := live.New(m, options)
		if s != nil {
			s.Close()
		}
		if err == nil {
			t.Fatal("negative transport timing accepted")
		}
	}
	s, err := live.New(nil, live.Options{})
	if s != nil {
		s.Close()
	}
	if err == nil {
		t.Fatal("missing authoritative manager accepted")
	}
}
