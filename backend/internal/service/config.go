package service

import (
	"fmt"
	"strconv"
)

// Config contains the service's process-environment configuration.
type Config struct {
	Port string
}

// LoadConfig reads PORT, defaulting to 8080, and validates its decimal range.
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
	return Config{Port: strconv.FormatUint(number, 10)}, nil
}
