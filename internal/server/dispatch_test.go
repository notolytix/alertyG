package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer() *Server {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewServer(":0", nil, logger)
}

const validAlertmanagerBody = `{
  "version": "4",
  "groupKey": "{}:{alertname=\"HighCPU\"}",
  "truncatedAlerts": 0,
  "status": "firing",
  "receiver": "galerts",
  "groupLabels": {"alertname": "HighCPU"},
  "commonLabels": {"alertname": "HighCPU", "severity": "warning"},
  "commonAnnotations": {"summary": "CPU is high"},
  "externalURL": "https://alertmanager.example.com",
  "alerts": [
    {
      "status": "firing",
      "labels": {"alertname": "HighCPU", "instance": "host-1", "channel": "devops"},
      "annotations": {"summary": "CPU 95%"},
      "startsAt": "2026-06-06T10:00:00Z",
      "endsAt": "0001-01-01T00:00:00Z",
      "generatorURL": "https://prom.example.com/graph",
      "fingerprint": "abc123"
    },
    {
      "status": "firing",
      "labels": {"alertname": "HighCPU", "instance": "host-2"},
      "annotations": {"summary": "CPU 97%"},
      "startsAt": "2026-06-06T10:01:00Z",
      "endsAt": "0001-01-01T00:00:00Z",
      "generatorURL": "https://prom.example.com/graph",
      "fingerprint": "def456"
    }
  ]
}`

func TestHandleDispatch_OK(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(validAlertmanagerBody))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	newTestServer().handleDispatch(w, r)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
	}
}

func TestHandleDispatch_BadRequest(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"missing version", `{"receiver":"r","alerts":[{"status":"firing"}]}`},
		{"missing receiver", `{"version":"4","alerts":[{"status":"firing"}]}`},
		{"empty alerts", `{"version":"4","receiver":"r","alerts":[]}`},
		{"invalid json", `{not json`},
		{"trailing data", `{"version":"4","receiver":"r","alerts":[{"status":"firing"}]}{"x":1}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()

			newTestServer().handleDispatch(w, r)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestHandleDispatch_RejectsWrongContentType(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(validAlertmanagerBody))
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()

	newTestServer().handleDispatch(w, r)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnsupportedMediaType)
	}
}

func TestHandleDispatch_BodyTooLargeReturns413(t *testing.T) {
	body := `{"version":"` + strings.Repeat("a", 2<<20) + `"}`
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	newTestServer().handleDispatch(w, r)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestHandleDispatch_AcceptsContentTypeWithCharset(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(validAlertmanagerBody))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	w := httptest.NewRecorder()

	newTestServer().handleDispatch(w, r)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
	}
}

func TestHandleDispatch_RejectsMalformedContentType(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/dispatch", strings.NewReader(validAlertmanagerBody))
	r.Header.Set("Content-Type", "application/json; charset")
	w := httptest.NewRecorder()

	newTestServer().handleDispatch(w, r)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnsupportedMediaType)
	}
}

func TestHandleHealth_OK(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	newTestServer().handleHealth(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestHandleHealth_DrainingReturns503(t *testing.T) {
	s := newTestServer()
	s.draining.Store(true)

	r := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()

	s.handleHealth(w, r)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}
