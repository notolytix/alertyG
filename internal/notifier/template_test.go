package notifier

import (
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

func TestNewNowFunc_InvalidTZFallsBackToUTC(t *testing.T) {
	f, err := newNowFunc("Not/AZone")
	if err == nil {
		t.Fatal("expected an error for an invalid timezone")
	}
	out := f()
	if !strings.HasSuffix(out, "UTC") {
		t.Fatalf("expected UTC fallback, got %q", out)
	}
}

func TestNewNowFunc_ValidTZRenders(t *testing.T) {
	f, err := newNowFunc("UTC")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out := f(); out == "" {
		t.Fatal("expected a rendered time, got empty string")
	}
}
