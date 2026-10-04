package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// Run owns listener and serves HTTP until cancellation or a serving failure.
// Cancellation allows active requests five seconds to drain before forced closure.
func Run(ctx context.Context, listener net.Listener, handler http.Handler, logger *slog.Logger) error {
	defer listener.Close()
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	logger.Info("server listening", "address", listener.Addr().String())
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- server.Serve(listener)
	}()

	select {
	case err := <-serveErrors:
		return closeAfterFailure(server, logger, fmt.Errorf("server serving failed: %w", err))
	case <-ctx.Done():
		logger.Info("server shutdown initiated")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		serveErr := <-serveErrors
		if shutdownErr != nil {
			return closeAfterFailure(server, logger, fmt.Errorf("server shutdown failed: %w", shutdownErr))
		}
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return closeAfterFailure(server, logger, fmt.Errorf("server serving failed: %w", serveErr))
		}
		logger.Info("server shutdown completed")
		return nil
	}
}

func closeAfterFailure(server *http.Server, logger *slog.Logger, failure error) error {
	if err := server.Close(); err != nil {
		failure = errors.Join(failure, fmt.Errorf("server connection cleanup failed: %w", err))
	}
	logger.Error("server failed", "error", failure)
	return failure
}
