package notifier

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/Rinsuind/alertyG/internal/types"
)

func TestFilterFiring(t *testing.T) {
	alerts := []types.Alert{
		{Status: "firing", Fingerprint: "a"},
		{Status: "resolved", Fingerprint: "b"},
		{Status: "firing", Fingerprint: "c"},
	}
	got := filterFiring(alerts)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	for _, a := range got {
		if a.Status != "firing" {
			t.Fatalf("unexpected status %q", a.Status)
		}
	}
}

func TestFilterResolved(t *testing.T) {
	alerts := []types.Alert{
		{Status: "firing", Fingerprint: "a"},
		{Status: "resolved", Fingerprint: "b"},
		{Status: "", Fingerprint: "c"},
	}
	got := filterResolved(alerts)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (resolved treats non-firing as resolved)", len(got))
	}
}

func TestTrim(t *testing.T) {
	if got := trim("  hello \n"); got != "hello" {
		t.Fatalf("trim string = %q, want %q", got, "hello")
	}
	if got := trim(42); got != "42" {
		t.Fatalf("trim int = %q, want %q", got, "42")
	}
}

func TestJSONEscape(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"plain", "plain text", "plain text"},
		{"quotes", `has "quotes"`, `has \"quotes\"`},
		{"backslash", `back\slash`, `back\\slash`},
		{"newline", "line1\nline2", `line1\nline2`},
		{"tab", "a\tb", `a\tb`},
		{"html kept", "<b>bold</b>", "<b>bold</b>"},
		{"non-string", 42, "42"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsonEscape(tc.in); got != tc.want {
				t.Fatalf("jsonEscape(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNewNowFunc_InvalidTZFallsBackToUTC(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	f := newNowFunc("Not/AZone", logger)
	out := f()
	if !strings.HasSuffix(out, "UTC") {
		t.Fatalf("expected UTC fallback, got %q", out)
	}
	if !strings.Contains(buf.String(), "invalid timezone") {
		t.Fatalf("expected warning about invalid timezone, got %q", buf.String())
	}
}

func TestNewNowFunc_ValidTZRenders(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	f := newNowFunc("UTC", logger)
	if out := f(); out == "" {
		t.Fatal("expected a rendered time, got empty string")
	}
	if buf.Len() != 0 {
		t.Fatalf("expected no log output for valid timezone, got %q", buf.String())
	}
}
