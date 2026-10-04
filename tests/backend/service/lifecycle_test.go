package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"big2online/backend/internal/httpapi"
	"big2online/backend/internal/service"
)

const waitLimit = 8 * time.Second

func TestRunDrainsRequestsBeforeLoggingCompletion(t *testing.T) {
	entered, released, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	handler := heldHandler(entered, released, cancelled)
	listener := listen(t)
	run := startRun(t, listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			handler.ServeHTTP(w, r)
			return
		}
		httpapi.Handler(nil).ServeHTTP(w, r)
	}))
	assertHealth(t, run.client, "http://"+listener.Addr().String()+"/health")
	response := request(t, run.client, "http://"+listener.Addr().String()+"/slow")
	await(t, entered, "request entering handler")
	run.cancel()
	await(t, listener.closed, "listener closing on cancellation")
	assertCannotConnect(t, listener.Addr().String())
	before := waitForInfoLogs(t, run.logs, 2)
	select {
	case err := <-run.done:
		t.Fatalf("Run returned before active request completed: %v", err)
	case <-cancelled:
		t.Fatal("graceful shutdown cancelled an active request")
	default:
	}
	close(released)
	got := await(t, response, "drained response")
	if got.err != nil || got.body != "finished" {
		t.Fatalf("active response = %q, %v; want finished and no error", got.body, got.err)
	}
	if err := await(t, run.done, "graceful shutdown"); err != nil {
		t.Fatalf("Run returned %v on successful shutdown", err)
	}
	logs := readLogs(t, run.logs.String())
	assertStartupAddress(t, logs, listener.Addr().String())
	if infoCount(logs) <= before {
		t.Fatal("no completion INFO record was emitted after the request drained")
	}
	for _, record := range logs {
		if record["level"] == "ERROR" {
			t.Fatalf("normal shutdown logged an error: %#v", record)
		}
	}
}

func TestRunForcesConnectionCleanupAfterShutdownDeadline(t *testing.T) {
	entered, released, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	listener := listen(t)
	run := startRun(t, listener, heldHandler(entered, released, cancelled))
	response := request(t, run.client, "http://"+listener.Addr().String())
	await(t, entered, "request entering handler")
	started := time.Now()
	run.cancel()
	if err := await(t, run.done, "shutdown deadline"); err == nil {
		t.Fatal("Run reported success when an active request exceeded the shutdown deadline")
	}
	assertFiveSeconds(t, time.Since(started))
	await(t, listener.closed, "listener cleanup")
	awaitWithin(t, cancelled, "forced connection closure cancelling request", time.Second)
	if got := awaitWithin(t, response, "forced response closure", time.Second); got.err == nil {
		t.Fatalf("request survived forced closure: body %q", got.body)
	}
	assertCannotConnect(t, listener.Addr().String())
	assertErrorLog(t, readLogs(t, run.logs.String()))
}

func TestRunClosesConnectionsOnUnexpectedAcceptFailure(t *testing.T) {
	entered, released, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	listener := &failingListener{observedListener: listen(t), fail: make(chan struct{})}
	manager, sockets, session := newSockets(t)
	handler := heldHandler(entered, released, cancelled)
	run := startRunWithConnections(t, listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			httpapi.Handler(sockets).ServeHTTP(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}), sockets)
	response := request(t, run.client, "http://"+listener.Addr().String())
	await(t, entered, "request entering handler")
	peer := dialSocket(t, listener.Addr().String())
	authenticateSocket(t, peer, session.Token)
	listener.failAccept()
	if err := await(t, run.done, "accept failure"); err == nil || !strings.Contains(err.Error(), acceptFailure.Error()) {
		t.Fatalf("Run error = %v; want unexpected Accept failure context", err)
	}
	await(t, listener.closed, "listener cleanup after serve failure")
	awaitWithin(t, cancelled, "active connection cleanup after serve failure", time.Second)
	if got := awaitWithin(t, response, "failed response", time.Second); got.err == nil {
		t.Fatalf("active request survived serve failure: body %q", got.body)
	}
	assertCannotConnect(t, listener.Addr().String())
	assertSocketTransportClosed(t, peer)
	assertMemberDisconnected(t, manager, session)
	assertErrorLog(t, readLogs(t, run.logs.String()))
}

func TestRunBoundsIncompleteHTTPHeaders(t *testing.T) {
	listener := listen(t)
	run := startRun(t, listener, httpapi.Handler(nil))
	conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(waitLimit)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err := io.WriteString(conn, "GET /health HTTP/1.1\r\nHost: localhost\r\n"); err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(conn)
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatal("server left incomplete headers open until the test's deadline")
	}
	assertFiveSeconds(t, time.Since(started))
	assertHealth(t, run.client, "http://"+listener.Addr().String()+"/health")
	run.cancel()
	if err := await(t, run.done, "shutdown after header timeout"); err != nil {
		t.Fatal(err)
	}
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

type observedListener struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (l *observedListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

func listen(t *testing.T) *observedListener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tracked := &observedListener{Listener: listener, closed: make(chan struct{})}
	t.Cleanup(func() { _ = tracked.Close() })
	return tracked
}

var acceptFailure = errors.New("injected transport accept failure")

type failingListener struct {
	*observedListener
	fail chan struct{}
}

func (l *failingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	select {
	case <-l.fail:
		if conn != nil {
			_ = conn.Close()
		}
		return nil, acceptFailure
	default:
		return conn, err
	}
}

func (l *failingListener) failAccept() {
	close(l.fail)
	_ = l.Listener.Close()
}

type runningService struct {
	cancel context.CancelFunc
	done   chan error
	logs   *lockedBuffer
	client *http.Client
}

func startRun(t *testing.T, listener net.Listener, handler http.Handler) runningService {
	t.Helper()
	return startRunWithConnections(t, listener, handler, nil)
}

func startRunWithConnections(t *testing.T, listener net.Listener, handler http.Handler, connections service.ConnectionLifecycle) runningService {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	logs := &lockedBuffer{}
	done := make(chan error, 1)
	finished := make(chan struct{})
	transport := &http.Transport{}
	client := &http.Client{Transport: transport, Timeout: waitLimit}
	go func() {
		done <- service.Run(ctx, listener, handler, slog.New(slog.NewJSONHandler(logs, nil)), connections)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		_ = listener.Close()
		transport.CloseIdleConnections()
		select {
		case <-finished:
		case <-time.After(waitLimit):
			t.Error("task-created Run goroutine did not finish during cleanup")
		}
	})
	return runningService{cancel: cancel, done: done, logs: logs, client: client}
}

func heldHandler(entered, released, cancelled chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-released:
			_, _ = io.WriteString(w, "finished")
		case <-r.Context().Done():
			close(cancelled)
		}
	})
}

type responseResult struct {
	body string
	err  error
}

func request(t *testing.T, client *http.Client, url string) <-chan responseResult {
	t.Helper()
	result := make(chan responseResult, 1)
	go func() {
		response, err := client.Get(url)
		if err != nil {
			result <- responseResult{err: err}
			return
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		result <- responseResult{body: string(body), err: err}
	}()
	return result
}

func await[T any](t *testing.T, channel <-chan T, description string) T {
	t.Helper()
	return awaitWithin(t, channel, description, waitLimit)
}

func awaitWithin[T any](t *testing.T, channel <-chan T, description string, limit time.Duration) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(limit):
		t.Fatalf("timed out waiting for %s", description)
		var zero T
		return zero
	}
}

func assertCannotConnect(t *testing.T, address string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		_ = conn.Close()
		t.Fatal("listener still accepts connections after shutdown")
	}
}

func assertFiveSeconds(t *testing.T, elapsed time.Duration) {
	t.Helper()
	if elapsed < 4500*time.Millisecond || elapsed > 7500*time.Millisecond {
		t.Fatalf("deadline elapsed after %s; want five seconds with scheduling tolerance", elapsed)
	}
}

func assertHealth(t *testing.T, client *http.Client, url string) {
	t.Helper()
	response, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || (string(body) != `{"status":"ok"}` && string(body) != "{\"status\":\"ok\"}\n") {
		t.Fatalf("GET /health = %d %q; want 200 and exact status JSON", response.StatusCode, body)
	}
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("health Content-Type = %q", response.Header.Get("Content-Type"))
	}
}

func readLogs(t *testing.T, output string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(output, "\n"), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line is not a JSON object: %q (%v)", line, err)
		}
		stamp, ok := record["time"].(string)
		if _, err := time.Parse(time.RFC3339Nano, stamp); !ok || err != nil {
			t.Fatalf("log time is missing or invalid: %#v", record)
		}
		if msg, ok := record["msg"].(string); !ok || msg == "" {
			t.Fatalf("log message missing: %#v", record)
		}
		if level := record["level"]; level != "INFO" && level != "WARN" && level != "ERROR" {
			t.Fatalf("log level must be INFO or above: %#v", record)
		}
		records = append(records, record)
	}
	return records
}

func infoCount(records []map[string]any) int {
	count := 0
	for _, record := range records {
		if record["level"] == "INFO" {
			count++
		}
	}
	return count
}

func waitForInfoLogs(t *testing.T, logs *lockedBuffer, count int) int {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if output := logs.String(); output != "" {
			if got := infoCount(readLogs(t, output)); got >= count {
				return got
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("missing shutdown initiation log: %s", logs.String())
	return 0
}

func assertStartupAddress(t *testing.T, records []map[string]any, address string) {
	t.Helper()
	if len(records) == 0 || records[0]["level"] != "INFO" {
		t.Fatal("missing startup INFO log")
	}
	for _, value := range records[0] {
		if value == address {
			return
		}
	}
	t.Fatalf("startup log omitted actual bound address %q: %#v", address, records[0])
}

func assertErrorLog(t *testing.T, records []map[string]any) {
	t.Helper()
	for _, record := range records {
		if record["level"] == "ERROR" {
			if err, ok := record["error"].(string); ok && err != "" {
				return
			}
		}
	}
	t.Fatalf("missing ERROR log with error context: %#v", records)
}
