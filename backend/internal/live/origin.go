package live

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ParseOrigins validates an exact, comma-separated HTTP(S) origin allowlist.
func ParseOrigins(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	origins := strings.Split(raw, ",")
	for i, value := range origins {
		value = strings.TrimSpace(value)
		if _, err := parseOrigin(value); err != nil {
			return nil, err
		}
		origins[i] = value
	}
	return origins, nil
}

func parseOrigin(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(value, "*\\\t\r\n ") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid WebSocket origin")
	}
	// URL parsing validates numeric port syntax. Reparse the exact serialization
	// to reject additional delimiters such as an empty fragment.
	if u.String() != value || strings.Contains(value, "#") {
		return nil, errors.New("invalid WebSocket origin")
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return nil, errors.New("invalid WebSocket origin")
		}
	}
	if strings.Contains(u.Hostname(), ":") && net.ParseIP(u.Hostname()) == nil {
		return nil, errors.New("invalid WebSocket origin")
	}
	if strings.ContainsAny(u.Hostname(), "[]") {
		return nil, errors.New("invalid WebSocket origin")
	}
	return u, nil
}

func (s *Server) checkOrigin(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	u, err := parseOrigin(values[0])
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, origin := range s.options.AllowedOrigins {
		if values[0] == origin {
			return true
		}
	}
	return false
}
