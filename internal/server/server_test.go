package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rinsuind/alertyG/internal/types"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type fakeNotifier struct {
	mu    sync.Mutex
	calls int
	block chan struct{}
}

func (f *fakeNotifier) Notify(_ context.Context, _ types.Alertmanager) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return nil
}

func (f *fakeNotifier) Route(types.Alertmanager) (string, bool) {
	return "https://chat.example/space", true
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func dispatchRequest() *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(validAlertmanagerBody))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func dispatchRequestFor(receiver string) *http.Request {
	body := strings.Replace(validAlertmanagerBody, `"receiver": "galerts"`, `"receiver": "`+receiver+`"`, 1)
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

type noRouteNotifier struct{ fakeNotifier }

func (n *noRouteNotifier) Route(types.Alertmanager) (string, bool) { return "", false }

type routedNotifier struct {
	mu    sync.Mutex
	calls map[string]int
	slow  string
	block chan struct{}
}

func (r *routedNotifier) Route(p types.Alertmanager) (string, bool) {
	return "https://chat.example/" + p.Receiver, true
}

func (r *routedNotifier) Notify(_ context.Context, p types.Alertmanager) error {
	if p.Receiver == r.slow {
		<-r.block
	}
	r.mu.Lock()
	r.calls[p.Receiver]++
	r.mu.Unlock()
	return nil
}

func (r *routedNotifier) count(receiver string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[receiver]
}

func TestHandleDispatch_DeliversAsynchronously(t *testing.T) {
	fake := &fakeNotifier{}
	s := NewServer("127.0.0.1:0", fake, testLogger())

	w := httptest.NewRecorder()
	s.handleDispatch(w, dispatchRequest())

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
	}

	// The handler returns before delivery completes; Shutdown drains the queue.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if fake.count() != 1 {
		t.Fatalf("Notify called %d times, want 1", fake.count())
	}
}

func TestHandleDispatch_QueueFullReturns429(t *testing.T) {
	block := make(chan struct{})
	fake := &fakeNotifier{block: block}
	s := NewServer("127.0.0.1:0", fake, testLogger())

	got429 := false
	for i := 0; i < routeQueueSize+2 && !got429; i++ {
		w := httptest.NewRecorder()
		s.handleDispatch(w, dispatchRequest())
		switch w.Code {
		case http.StatusAccepted:
		case http.StatusTooManyRequests:
			got429 = true
		default:
			t.Fatalf("dispatch %d status = %d, want 202 or 429", i, w.Code)
		}
	}
	if !got429 {
		t.Fatal("expected 429 once the delivery queue filled")
	}

	close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestHandleDispatch_NoRouteDropsPayload(t *testing.T) {
	fake := &noRouteNotifier{}
	s := NewServer("127.0.0.1:0", fake, testLogger())

	w := httptest.NewRecorder()
	s.handleDispatch(w, dispatchRequest())
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if fake.count() != 0 {
		t.Fatalf("Notify called %d times, want 0", fake.count())
	}
}

func TestHandleDispatch_SlowRouteDoesNotBlockOthers(t *testing.T) {
	block := make(chan struct{})
	rn := &routedNotifier{calls: map[string]int{}, slow: "slow", block: block}
	s := NewServer("127.0.0.1:0", rn, testLogger())

	s.handleDispatch(httptest.NewRecorder(), dispatchRequestFor("slow"))
	s.handleDispatch(httptest.NewRecorder(), dispatchRequestFor("fast"))

	deadline := time.Now().Add(2 * time.Second)
	for rn.count("fast") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if rn.count("fast") == 0 {
		t.Fatal("fast route delivery blocked behind slow route")
	}
	if rn.count("slow") != 0 {
		t.Fatal("slow delivery finished while still blocked")
	}

	close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if rn.count("slow") != 1 {
		t.Fatalf("slow deliveries = %d, want 1", rn.count("slow"))
	}
}

func TestShutdown_DrainsQueuedDeliveries(t *testing.T) {
	block := make(chan struct{})
	fake := &fakeNotifier{block: block}
	s := NewServer("127.0.0.1:0", fake, testLogger())

	const groups = 3
	for i := 0; i < groups; i++ {
		w := httptest.NewRecorder()
		s.handleDispatch(w, dispatchRequest())
		if w.Code != http.StatusAccepted {
			t.Fatalf("dispatch %d status = %d, want %d", i, w.Code, http.StatusAccepted)
		}
	}

	close(block)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if fake.count() != groups {
		t.Fatalf("Notify called %d times, want %d (queued deliveries must drain on shutdown)", fake.count(), groups)
	}
}

func TestShutdown_WaitsForInFlightDelivery(t *testing.T) {
	block := make(chan struct{})
	fake := &fakeNotifier{block: block}
	s := NewServer("127.0.0.1:0", fake, testLogger())

	s.handleDispatch(httptest.NewRecorder(), dispatchRequest())

	shutdownDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		shutdownDone <- s.Shutdown(ctx)
	}()

	select {
	case <-shutdownDone:
		t.Fatal("Shutdown returned before in-flight delivery finished")
	case <-time.After(100 * time.Millisecond):
	}

	close(block)

	if err := <-shutdownDone; err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if fake.count() != 1 {
		t.Fatalf("Notify called %d times, want 1", fake.count())
	}
	if !s.draining.Load() {
		t.Fatal("expected draining to be set after shutdown")
	}
}

func TestShutdown_CancelsDeliveryOnDeadline(t *testing.T) {
	released := make(chan struct{})
	s := NewServer("127.0.0.1:0", notifierFunc(func(ctx context.Context, _ types.Alertmanager) error {
		<-ctx.Done()
		close(released)
		return ctx.Err()
	}), testLogger())

	s.handleDispatch(httptest.NewRecorder(), dispatchRequest())

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("delivery was not cancelled on shutdown deadline")
	}
}

func TestStartAndShutdown_Lifecycle(t *testing.T) {
	s := NewServer("127.0.0.1:0", nil, testLogger())

	startErr := make(chan error, 1)
	go func() { startErr <- s.Start() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case err := <-startErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Start returned %v, want nil or ErrServerClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return after Shutdown")
	}
}

type notifierFunc func(context.Context, types.Alertmanager) error

func (f notifierFunc) Notify(ctx context.Context, p types.Alertmanager) error { return f(ctx, p) }

func (f notifierFunc) Route(types.Alertmanager) (string, bool) {
	return "https://chat.example/space", true
}

func TestNewServer_NilLoggerDoesNotPanic(t *testing.T) {
	s := NewServer("127.0.0.1:0", nil, nil)
	if s == nil || s.logger == nil {
		t.Fatal("NewServer with nil logger should still build a usable server")
	}
}

func TestStart_ReturnsErrorWhenPortTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	s := NewServer(ln.Addr().String(), nil, testLogger())
	if err := s.Start(); err == nil {
		t.Fatal("expected error when the port is already in use")
	}
}

func serverFreeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return addr
}

func TestShutdown_ReturnsErrorOnDeadline(t *testing.T) {
	addr := serverFreeAddr(t)
	s := NewServer(addr, nil, testLogger())

	go func() { _ = s.Start() }()

	var conn net.Conn
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			conn = c
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal("server never started listening")
	}
	defer conn.Close()

	if _, err := io.WriteString(conn, "POST /dispatch HTTP/1.1\r\nHost: x\r\n"); err != nil {
		t.Fatalf("write partial request: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.Shutdown(ctx); err == nil {
		t.Fatal("expected Shutdown to return an error when the deadline is hit")
	}
}
