package service_test

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"big2online/backend/internal/rooms"
	"big2online/backend/internal/service"
)

// The sweep must report each expired room once with only the approved fields,
// leak no player or card data, stay quiet when nothing expires, and stop on cancel.
func TestExpireIdleRoomsLogsOneSanitizedRecordAndStopsOnCancel(t *testing.T) {
	var now atomic.Int64 // read by the sweep goroutine under the manager lock
	now.Store(time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC).UnixNano())
	// A fixed code cannot spell a card word checked below.
	manager := rooms.New(rooms.Options{
		GenerateCode: func() (string, error) { return "XYZ234", nil },
		Now:          func() time.Time { return time.Unix(0, now.Load()).UTC() },
	})

	names := []string{"Zelda Quartz", "Bramble Fox", "Orchid Vale", "Nimbus Reed"}
	host, err := manager.CreateSession(names[0])
	if err != nil {
		t.Fatal(err)
	}
	sessions := []rooms.Session{host}
	for _, name := range names[1:] {
		joined, err := manager.JoinSession(host.Identity.RoomCode, name)
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, joined)
	}
	for _, s := range sessions {
		if err := manager.SetReady(s.Identity.RoomCode, s.Identity.PlayerID, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Start(host.Identity.RoomCode, host.Identity.PlayerID); err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		claim, _, err := manager.ConnectSession(s.Token)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := manager.DisconnectSession(claim); err != nil {
			t.Fatal(err)
		}
	}

	logs := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.ExpireIdleRooms(ctx, manager, 5*time.Millisecond, slog.New(slog.NewJSONHandler(logs, nil)))
	}()

	// Several sweeps run one second before the playing timeout and log nothing.
	now.Add(int64(2*time.Hour - time.Second))
	time.Sleep(50 * time.Millisecond)
	if got := logs.String(); got != "" {
		t.Fatalf("sweep with nothing to expire logged %q", got)
	}

	now.Add(int64(time.Second))
	deadline := time.Now().Add(waitLimit)
	for logs.String() == "" {
		if time.Now().After(deadline) {
			t.Fatal("no expiry record was logged")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // later sweeps must not report the room again

	cancel()
	awaitWithin(t, done, "sweep stopping after cancellation", 2*time.Second)

	output := logs.String()
	records := readLogs(t, output)
	if len(records) != 1 {
		t.Fatalf("got %d records, want exactly one: %s", len(records), output)
	}
	record := records[0]
	want := map[string]any{
		"level": "INFO", "msg": "room expired", "room_code": host.Identity.RoomCode,
		"state": "playing", "members": float64(4), "idle_seconds": float64(7200),
	}
	for key, value := range want {
		if record[key] != value {
			t.Fatalf("record[%q] = %#v, want %#v", key, record[key], value)
		}
	}
	if len(record) != len(want)+1 || record["time"] == nil {
		t.Fatalf("record has fields beyond the approved set: %#v", record)
	}

	var secrets []string
	for _, s := range sessions {
		secrets = append(secrets, s.Token, s.Identity.PlayerID)
	}
	for _, secret := range append(secrets, names...) {
		if strings.Contains(output, secret) {
			t.Fatalf("log output contains %q: %s", secret, output)
		}
	}
	lowered := strings.ToLower(output)
	for _, cardData := range []string{"rank", "suit", "card", "hand", "diamond", "club", "heart", "spade"} {
		if strings.Contains(lowered, cardData) {
			t.Fatalf("log output contains card data %q: %s", cardData, output)
		}
	}
}
