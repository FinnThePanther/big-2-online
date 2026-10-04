package service_test

import (
	"reflect"
	"strconv"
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
				case "WS_ALLOWED_ORIGINS":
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
