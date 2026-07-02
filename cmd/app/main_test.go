package main

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func freeAddr(t *testing.T) string {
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

func waitListening(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("server never started listening on %s", addr)
}

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestRun_FlagParseError(t *testing.T) {
	err := run(context.Background(), []string{"-nonexistent-flag"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "parse flags") {
		t.Fatalf("err = %v, want parse-flags error", err)
	}
}

func TestRun_ConfigError(t *testing.T) {
	// An invalid addr override fails config validation.
	err := run(context.Background(), []string{"-addr", "not-an-addr"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "load config") {
		t.Fatalf("err = %v, want load-config error", err)
	}
}

func TestRun_NotifierInitError(t *testing.T) {
	cfg := writeConfig(t, "[templates]\nmessage = \"{{ .Foo\"\n")
	err := run(context.Background(), []string{"-config", cfg}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "init notifier") {
		t.Fatalf("err = %v, want init-notifier error", err)
	}
}

func TestRun_ServerStartError(t *testing.T) {
	// Hold the port so the server cannot bind it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	err = run(context.Background(), []string{"-addr", ln.Addr().String()}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "server stopped") {
		t.Fatalf("err = %v, want server-stopped error", err)
	}
}

func TestRun_GracefulShutdownOnContextCancel(t *testing.T) {
	addr := freeAddr(t)
	cfg := writeConfig(t, "[application]\naddr = \""+addr+"\"\n\n[routes]\n[routes.devops]\nwebhook_url = \"https://example.com/devops\"\n\n[templates]\nmessage = \"{}\"\n")
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-config", cfg}, io.Discard, io.Discard)
	}()

	waitListening(t, addr)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v, want nil after graceful shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after context cancellation")
	}
}
