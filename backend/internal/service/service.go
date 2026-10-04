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

// ConnectionLifecycle owns upgraded connections outside the HTTP server.
type ConnectionLifecycle interface {
	Shutdown(context.Context) error
	Close() error
}

// Run owns listener and serves HTTP until cancellation or a serving failure.
// Cancellation drains HTTP and upgraded connections concurrently within five seconds.
func Run(ctx context.Context, listener net.Listener, handler http.Handler, logger *slog.Logger, connections ConnectionLifecycle) error {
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
		return closeAfterFailure(server, connections, logger, fmt.Errorf("server serving failed: %w", err))
	case <-ctx.Done():
		logger.Info("server shutdown initiated")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		connectionErrors := make(chan error, 1)
		go func() {
			var err error
			if connections != nil {
				err = connections.Shutdown(shutdownCtx)
			}
			connectionErrors <- err
		}()
		shutdownErr := server.Shutdown(shutdownCtx)
		serveErr := <-serveErrors
		connectionErr := <-connectionErrors
		var failure error
		if shutdownErr != nil {
			failure = fmt.Errorf("server shutdown failed: %w", shutdownErr)
		}
		if connectionErr != nil {
			failure = errors.Join(failure, fmt.Errorf("socket shutdown failed: %w", connectionErr))
		}
		if !errors.Is(serveErr, http.ErrServerClosed) {
			failure = errors.Join(failure, fmt.Errorf("server serving failed: %w", serveErr))
		}
		if failure != nil {
			return closeAfterFailure(server, connections, logger, failure)
		}
		logger.Info("server shutdown completed")
		return nil
	}
}

func closeAfterFailure(server *http.Server, connections ConnectionLifecycle, logger *slog.Logger, failure error) error {
	if err := server.Close(); err != nil {
		failure = errors.Join(failure, fmt.Errorf("server connection cleanup failed: %w", err))
	}
	if connections != nil {
		if err := connections.Close(); err != nil {
			failure = errors.Join(failure, fmt.Errorf("socket connection cleanup failed: %w", err))
		}
	}
	logger.Error("server failed", "error", failure)
	return failure
}
