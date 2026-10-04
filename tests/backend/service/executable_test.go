package service_test

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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
	}{
		{name: "SIGINT", signal: os.Interrupt},
		{name: "SIGTERM", signal: syscall.SIGTERM},
		{name: "invalid configuration", invalid: true},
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
			child := startChild(t, binary, port)
			if tc.signal != nil {
				transport := &http.Transport{}
				t.Cleanup(transport.CloseIdleConnections)
				client := &http.Client{Transport: transport, Timeout: time.Second}
				url := "http://127.0.0.1:" + port + "/health"
				waitForExecutable(t, child, client, url)
				assertHealth(t, client, url)
				// These signal cases have no active requests. Close the probe's
				// idle and spare connections before waiting for server shutdown.
				transport.CloseIdleConnections()
				if err := child.cmd.Process.Signal(tc.signal); err != nil {
					t.Fatal(err)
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

func startChild(t *testing.T, binary, port string) serverChild {
	t.Helper()
	child := serverChild{
		cmd: exec.Command(binary), done: make(chan error, 1), finished: make(chan struct{}),
		stdout: &lockedBuffer{}, stderr: &lockedBuffer{},
	}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "PORT=") {
			child.cmd.Env = append(child.cmd.Env, entry)
		}
	}
	child.cmd.Env = append(child.cmd.Env, "PORT="+port)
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
