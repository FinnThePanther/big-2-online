package service

import (
	"context"
	"log/slog"
	"time"

	"big2online/backend/internal/rooms"
)

// ExpireIdleRooms removes idle rooms every interval until ctx is cancelled.
// Each removal logs room code, state, member count, and idle seconds only.
func ExpireIdleRooms(ctx context.Context, manager *rooms.Manager, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, expired := range manager.ExpireIdle() {
				logger.Info("room expired", "room_code", expired.Code, "state", expired.State, "members", expired.Members, "idle_seconds", int64(expired.Idle/time.Second))
			}
		}
	}
}
