package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/service"
)

func main() {
	os.Exit(run())
}

func run() int {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	config, err := service.LoadConfig(os.Getenv)
	if err != nil {
		logger.Error("server configuration failed", "error", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listener, err := net.Listen("tcp", ":"+config.Port)
	if err != nil {
		logger.Error("server binding failed", "error", err)
		return 1
	}
	if err := service.Run(ctx, listener, httpapi.Handler(), logger); err != nil {
		return 1
	}
	return 0
}
