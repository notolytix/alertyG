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

func TestHandleDispatch_DeliversAsynchronously(t *testing.T) {
	fake := &fakeNotifier{}
	s := NewServer("127.0.0.1:0", fake, testLogger())

	w := httptest.NewRecorder()
	s.handleDispatch(w, dispatchRequest())

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
	}

	// The handler returns before delivery completes; wait for the goroutine.
	s.wg.Wait()
	if fake.count() != 1 {
		t.Fatalf("Notify called %d times, want 1", fake.count())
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

func TestNewServer_NilLoggerDoesNotPanic(t *testing.T) {
	s := NewServer("127.0.0.1:0", nil, nil)
	if s == nil || s.logger == nil {
		t.Fatal("NewServer with nil logger should still build a usable server")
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
