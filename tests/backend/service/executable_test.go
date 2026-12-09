package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestServerExecutableHealthSignalsAndStartupFailures(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "server")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/server")
	build.Dir = filepath.Join(root, "backend")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v\n%s", err, output)
	}
	for _, tc := range []struct {
		name     string
		signal   os.Signal
		invalid  bool
		occupied bool
		origins  string
		extraEnv map[string]string
		redact   string
	}{
		{name: "SIGINT", signal: os.Interrupt, origins: "https://game.example"},
		{name: "SIGTERM", signal: syscall.SIGTERM},
		{
			name:   "SIGTERM with Telegram config",
			signal: syscall.SIGTERM,
			extraEnv: map[string]string{
				"TELEGRAM_BOT_TOKEN":      "123456:EXEC_TEST_SECRET_TOKEN_VALUE",
				"TELEGRAM_BOT_USERNAME":   "Big2Exec_Bot",
				"TELEGRAM_APP_SHORT_NAME": "big2_app",
			},
			redact: "123456:EXEC_TEST_SECRET_TOKEN_VALUE",
		},
		{name: "invalid configuration", invalid: true},
		{name: "invalid origin configuration", origins: "https://game.example/path"},
		{
			name: "partial Telegram configuration",
			extraEnv: map[string]string{
				"TELEGRAM_BOT_TOKEN": "123456:EXEC_PARTIAL_SECRET_TOKEN",
			},
			redact: "123456:EXEC_PARTIAL_SECRET_TOKEN",
		},
		{name: "occupied port", occupied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Reserve the executable's wildcard address; never accept connections.
			// nosemgrep: go.lang.security.audit.net.bind_all.avoid-bind-to-all-interfaces
			reservation, err := net.Listen("tcp", ":0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reservation.Close() })
			_, port, err := net.SplitHostPort(reservation.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			if !tc.occupied {
				if err := reservation.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.invalid {
				port = "0"
			}
			child := startChild(t, binary, port, tc.origins, tc.extraEnv)
			if tc.signal != nil {
				transport := &http.Transport{}
				t.Cleanup(transport.CloseIdleConnections)
				client := &http.Client{Transport: transport, Timeout: time.Second}
				url := "http://127.0.0.1:" + port + "/health"
				waitForExecutable(t, child, client, url)
				assertHealth(t, client, url)
				if tc.extraEnv["TELEGRAM_BOT_USERNAME"] != "" {
					assertExecutableTelegramConfig(t, client, "http://127.0.0.1:"+port+"/config", tc.extraEnv["TELEGRAM_BOT_USERNAME"], tc.extraEnv["TELEGRAM_APP_SHORT_NAME"], tc.redact)
				}
				var socketClosed <-chan socketClosure
				headers := http.Header{}
				if tc.origins != "" {
					headers.Set("Origin", "https://game.example")
				}
				peer := dialSocketWithHeaders(t, "127.0.0.1:"+port, headers)
				if tc.signal == os.Interrupt {
					assertExecutableRejectsMissingSession(t, peer)
				} else {
					socketClosed = watchSocketShutdown(t, peer, true)
				}
				// These signal cases have no active requests. Close the probe's
				// idle and spare connections before waiting for server shutdown.
				transport.CloseIdleConnections()
				if err := child.cmd.Process.Signal(tc.signal); err != nil {
					t.Fatal(err)
				}
				if socketClosed != nil {
					got := awaitWithin(t, socketClosed, "executable closing anonymous socket", 2*time.Second)
					if got.err != nil || got.code != websocket.CloseGoingAway {
						t.Fatalf("executable socket shutdown = close %d, %v; want 1001 and TCP closure", got.code, got.err)
					}
				}
			}
			exitErr := await(t, child.done, "executable exit")
			logs := readLogs(t, child.stderr.String())
			if tc.signal != nil {
				if exitErr != nil {
					t.Fatalf("normal signal shutdown failed: %v\n%s", exitErr, child.stderr.String())
				}
				if infoCount(logs) < 3 {
					t.Fatalf("missing startup/shutdown initiation/completion logs: %#v", logs)
				}
				foundAddress := false
				for _, value := range logs[0] {
					if address, ok := value.(string); ok {
						if _, gotPort, err := net.SplitHostPort(address); err == nil && gotPort == port {
							foundAddress = true
						}
					}
				}
				if !foundAddress {
					t.Fatalf("startup log omitted bound address on PORT %s: %#v", port, logs[0])
				}
				for _, record := range logs {
					if record["level"] == "ERROR" {
						t.Fatalf("normal executable shutdown logged ERROR: %#v", record)
					}
				}
				assertCannotConnect(t, "127.0.0.1:"+port)
			} else {
				exit, ok := exitErr.(*exec.ExitError)
				if !ok || exit.ExitCode() != 1 {
					t.Fatalf("startup failure exit = %v; want code 1", exitErr)
				}
				assertErrorLog(t, logs)
				if infoCount(logs) != 0 {
					t.Fatalf("startup success logged without successful binding: %#v", logs)
				}
			}
			if output := child.stdout.String(); output != "" {
				t.Fatalf("service wrote to stdout; logs must use stderr: %q", output)
			}
			if tc.redact != "" && strings.Contains(child.stderr.String(), tc.redact) {
				t.Fatalf("stderr leaked Telegram bot token: %s", child.stderr.String())
			}
		})
	}
}

type serverChild struct {
	cmd      *exec.Cmd
	done     chan error
	finished chan struct{}
	stdout   *lockedBuffer
	stderr   *lockedBuffer
}

func startChild(t *testing.T, binary, port, origins string, extraEnv map[string]string) serverChild {
	t.Helper()
	child := serverChild{
		cmd: exec.Command(binary), done: make(chan error, 1), finished: make(chan struct{}),
		stdout: &lockedBuffer{}, stderr: &lockedBuffer{},
	}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "PORT=") &&
			!strings.HasPrefix(entry, "WS_ALLOWED_ORIGINS=") &&
			!strings.HasPrefix(entry, "TELEGRAM_BOT_TOKEN=") &&
			!strings.HasPrefix(entry, "TELEGRAM_BOT_USERNAME=") &&
			!strings.HasPrefix(entry, "TELEGRAM_APP_SHORT_NAME=") {
			child.cmd.Env = append(child.cmd.Env, entry)
		}
	}
	child.cmd.Env = append(child.cmd.Env, "PORT="+port, "WS_ALLOWED_ORIGINS="+origins)
	for key, value := range extraEnv {
		child.cmd.Env = append(child.cmd.Env, key+"="+value)
	}
	child.cmd.Stdout, child.cmd.Stderr = child.stdout, child.stderr
	if err := child.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		child.done <- child.cmd.Wait()
		close(child.finished)
	}()
	t.Cleanup(func() {
		select {
		case <-child.finished:
			return
		default:
			_ = child.cmd.Process.Kill()
		}
		select {
		case <-child.finished:
		case <-time.After(waitLimit):
			t.Error("task-created server child did not exit during cleanup")
		}
	})
	return child
}

func waitForExecutable(t *testing.T, child serverChild, client *http.Client, url string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-child.finished:
			t.Fatalf("server exited before becoming healthy: %s", child.stderr.String())
		default:
		}
		response, err := client.Get(url)
		if err == nil {
			_ = response.Body.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server did not start within five seconds: %s", child.stderr.String())
}

func assertExecutableTelegramConfig(t *testing.T, client *http.Client, url, wantUsername, wantShortName, redact string) {
	t.Helper()
	response, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET /config: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	rawBytes, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read /config body: %v", err)
	}
	raw := string(rawBytes)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /config status = %d; want 200 (%s)", response.StatusCode, raw)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("GET /config Cache-Control = %q; want no-store", got)
	}
	if redact != "" && strings.Contains(raw, redact) {
		t.Fatalf("GET /config leaked bot token: %s", raw)
	}
	var payload struct {
		Telegram struct {
			BotUsername  string `json:"bot_username"`
			AppShortName string `json:"app_short_name"`
		} `json:"telegram"`
	}
	if err := json.Unmarshal(rawBytes, &payload); err != nil {
		t.Fatalf("decode /config JSON: %v (%s)", err, raw)
	}
	if payload.Telegram.BotUsername != wantUsername || payload.Telegram.AppShortName != wantShortName {
		t.Fatalf("GET /config = %+v; want %q / %q", payload.Telegram, wantUsername, wantShortName)
	}
}

func assertExecutableRejectsMissingSession(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"version":3,"type":"authenticate","command_id":"a7b046be-0726-4c76-a4d1-6f8658901870"}`)); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Type   string `json:"type"`
		Status string `json:"status"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := conn.ReadJSON(&result); err != nil {
		t.Fatal(err)
	}
	if result.Type != "command_result" || result.Status != "rejected" || result.Error.Code != "invalid_session" {
		t.Fatalf("executable anonymous authentication = %#v", result)
	}
	_, _, err := conn.ReadMessage()
	var closeError *websocket.CloseError
	if !errors.As(err, &closeError) || closeError.Code != 4003 {
		t.Fatalf("executable invalid-session close = %v; want 4003", err)
	}
}
