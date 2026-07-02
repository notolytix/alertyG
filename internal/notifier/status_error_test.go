package notifier

import (
	"net/http"
	"testing"
	"time"
)

func TestStatusErrorRetryable(t *testing.T) {
	cases := []struct {
		status int
		want   bool
	}{
		{http.StatusBadRequest, false},
		{http.StatusNotFound, false},
		{http.StatusRequestTimeout, true},
		{http.StatusTooManyRequests, true},
		{http.StatusInternalServerError, true},
		{http.StatusBadGateway, true},
	}
	for _, tc := range cases {
		e := &statusError{status: tc.status}
		if got := e.retryable(); got != tc.want {
			t.Errorf("retryable(%d) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want time.Duration
	}{
		{"empty", "", 0},
		{"seconds", "3", 3 * time.Second},
		{"seconds capped", "3600", maxRetryAfter},
		{"zero seconds", "0", 0},
		{"negative seconds", "-1", 0},
		{"garbage", "soon", 0},
		{"past http date", "Mon, 02 Jan 2006 15:04:05 GMT", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRetryAfter(tc.in); got != tc.want {
				t.Fatalf("parseRetryAfter(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	t.Run("future http date", func(t *testing.T) {
		in := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
		got := parseRetryAfter(in)
		if got <= 0 || got > 30*time.Second {
			t.Fatalf("parseRetryAfter(%q) = %v, want a positive duration <= 30s", in, got)
		}
	})

	t.Run("far future http date capped", func(t *testing.T) {
		in := time.Now().Add(10 * time.Minute).UTC().Format(http.TimeFormat)
		if got := parseRetryAfter(in); got != maxRetryAfter {
			t.Fatalf("parseRetryAfter(%q) = %v, want %v", in, got, maxRetryAfter)
		}
	})
}
