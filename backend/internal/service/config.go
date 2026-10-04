package service

import (
	"fmt"
	"strconv"

	"big2online/backend/internal/live"
)

// Config contains the service's process-environment configuration.
type Config struct {
	Port           string
	AllowedOrigins []string
}

// LoadConfig validates PORT and optional exact browser WebSocket origins.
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
	return Config{Port: strconv.FormatUint(number, 10), AllowedOrigins: origins}, nil
}
