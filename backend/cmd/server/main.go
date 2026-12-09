package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/live"
	"big2online/backend/internal/rooms"
	"big2online/backend/internal/service"
	"big2online/backend/internal/telegram"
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

	var telegramVerifier *telegram.Verifier
	if config.Telegram != nil {
		telegramVerifier, err = telegram.NewVerifier(config.Telegram.BotToken, telegram.Options{})
		if err != nil {
			logger.Error("telegram verifier configuration failed", "error", err)
			return 1
		}
	}

	manager := rooms.New(rooms.Options{})
	sockets, err := live.New(manager, live.Options{
		AllowedOrigins:   config.AllowedOrigins,
		Logger:           logger,
		TelegramVerifier: telegramVerifier,
	})
	if err != nil {
		logger.Error("server socket configuration failed")
		return 1
	}
	defer sockets.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go service.ExpireIdleRooms(ctx, manager, time.Minute, logger)

	listener, err := net.Listen("tcp", ":"+config.Port)
	if err != nil {
		logger.Error("server binding failed", "error", err)
		return 1
	}
	var apiOptions httpapi.Options
	if config.Telegram != nil {
		apiOptions.Telegram = &httpapi.TelegramPublicConfig{
			BotUsername:  config.Telegram.BotUsername,
			AppShortName: config.Telegram.AppShortName,
		}
	}
	if err := service.Run(ctx, listener, httpapi.Handler(sockets, apiOptions), logger, sockets); err != nil {
		return 1
	}
	return 0
}
