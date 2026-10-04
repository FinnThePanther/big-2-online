package service_test

import (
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
				if key != "PORT" {
					t.Fatalf("unexpected environment control %q", key)
				}
				return tc.port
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
