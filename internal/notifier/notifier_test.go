package notifier

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rinsuind/alertyG/internal/types"
)

func newTestNotifier(t *testing.T, client *http.Client, routes map[string]string) *Notifier {
	t.Helper()
	n, err := NewNotifier(
		client,
		discardLogger(),
		`{{ .Status }}`,
		`{"cardsV2":[]}`,
		"UTC",
		RouteByLabel("channel", routes),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	n.minInterval = 0
	n.retryDelay = time.Millisecond
	return n
}

func firingPayload(channel string) types.Alertmanager {
	return types.Alertmanager{
		Version:     "4",
		GroupKey:    "g1",
		Receiver:    "r",
		GroupLabels: map[string]string{"channel": channel},
		Alerts:      []types.Alert{{Status: "firing", Fingerprint: "a1"}},
	}
}

func TestRetry_SucceedsFirstTry(t *testing.T) {
	n := &Notifier{logger: discardLogger(), retryAttempts: 3, retryDelay: time.Millisecond}
	var calls int
	err := n.retry(context.Background(), "op", func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("retry returned error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestRetry_SucceedsAfterFailure(t *testing.T) {
	n := &Notifier{logger: discardLogger(), retryAttempts: 3, retryDelay: time.Millisecond}
	var calls int
	err := n.retry(context.Background(), "op", func() error {
		calls++
		if calls < 2 {
			return errors.New("boom")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("retry returned error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestRetry_ExhaustsAttempts(t *testing.T) {
	n := &Notifier{logger: discardLogger(), retryAttempts: 3, retryDelay: time.Millisecond}
	var calls int
	err := n.retry(context.Background(), "op", func() error {
		calls++
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("expected error after exhausting attempts")
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if !strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("error = %v, want it to mention attempt count", err)
	}
}

func TestRetry_ContextCancelledStopsEarly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A long delay would block forever if cancellation were not honored.
	n := &Notifier{logger: discardLogger(), retryAttempts: 5, retryDelay: time.Hour}
	var calls int
	err := n.retry(ctx, "op", func() error {
		calls++
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("error = %v, want cancellation", err)
	}
}

func TestRetry_PermanentStatusNotRetried(t *testing.T) {
	n := &Notifier{logger: discardLogger(), retryAttempts: 3, retryDelay: time.Millisecond}
	var calls int
	err := n.retry(context.Background(), "op", func() error {
		calls++
		return &statusError{status: http.StatusBadRequest, url: "u", body: "bad card"}
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 (4xx must not be retried)", calls)
	}
	if !strings.Contains(err.Error(), "permanently") {
		t.Fatalf("error = %v, want permanent failure", err)
	}
}

func TestRetry_TooManyRequestsHonorsRetryAfter(t *testing.T) {
	n := &Notifier{logger: discardLogger(), retryAttempts: 2, retryDelay: 0}
	const retryAfter = 60 * time.Millisecond
	var calls int
	start := time.Now()
	err := n.retry(context.Background(), "op", func() error {
		calls++
		if calls == 1 {
			return &statusError{status: http.StatusTooManyRequests, retryAfter: retryAfter}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("retry returned error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (429 must be retried)", calls)
	}
	if elapsed := time.Since(start); elapsed < retryAfter {
		t.Fatalf("elapsed = %v, want >= %v (Retry-After must be honored)", elapsed, retryAfter)
	}
}

func TestNotify_PermanentStatusNotRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, "invalid card", http.StatusBadRequest)
	}))
	defer srv.Close()

	n := newTestNotifier(t, srv.Client(), map[string]string{"devops": srv.URL})

	err := n.Notify(context.Background(), firingPayload("devops"))
	if err == nil {
		t.Fatal("expected error")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("server received %d requests, want 1 (400 must not be retried)", got)
	}
}

func TestThrottle_SpacesConsecutiveSends(t *testing.T) {
	n := &Notifier{minInterval: 50 * time.Millisecond, nextSend: make(map[string]time.Time)}
	ctx := context.Background()

	if err := n.throttle(ctx, "http://example.com/a"); err != nil {
		t.Fatalf("first throttle: %v", err)
	}
	start := time.Now()
	if err := n.throttle(ctx, "http://example.com/a"); err != nil {
		t.Fatalf("second throttle: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Fatalf("second throttle returned after %v, want >= ~50ms spacing", elapsed)
	}
}

func TestThrottle_IndependentPerWebhook(t *testing.T) {
	n := &Notifier{minInterval: time.Hour, nextSend: make(map[string]time.Time)}
	ctx := context.Background()

	if err := n.throttle(ctx, "http://example.com/a"); err != nil {
		t.Fatalf("first throttle: %v", err)
	}
	start := time.Now()
	if err := n.throttle(ctx, "http://example.com/b"); err != nil {
		t.Fatalf("other webhook throttle: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("other webhook waited %v, want no wait", elapsed)
	}
}

func TestThrottle_ContextCancelled(t *testing.T) {
	n := &Notifier{minInterval: time.Hour, nextSend: make(map[string]time.Time)}
	// First call reserves a far-future slot.
	if err := n.throttle(context.Background(), "http://example.com/a"); err != nil {
		t.Fatalf("first throttle: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := n.throttle(ctx, "http://example.com/a"); err == nil {
		t.Fatal("expected context error while waiting for slot")
	}
}

func TestNotify_SendsFiringMessage(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := newTestNotifier(t, srv.Client(), map[string]string{"devops": srv.URL})

	if err := n.Notify(context.Background(), firingPayload("devops")); err != nil {
		t.Fatalf("Notify: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("got %d requests, want 1", len(bodies))
	}
	if !strings.Contains(bodies[0], `"text":"firing"`) {
		t.Fatalf("body missing rendered header: %s", bodies[0])
	}
}

func TestNotify_NoRouteDropsSilently(t *testing.T) {
	var called int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&called, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Route map has no entry for the alert's channel.
	n := newTestNotifier(t, srv.Client(), map[string]string{})

	if err := n.Notify(context.Background(), firingPayload("devops")); err != nil {
		t.Fatalf("Notify should drop unrouted groups without error, got %v", err)
	}
	if atomic.LoadInt32(&called) != 0 {
		t.Fatal("no HTTP request should be made for an unrouted group")
	}
}

func TestNotify_RetriesOnServerError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := newTestNotifier(t, srv.Client(), map[string]string{"devops": srv.URL})

	if err := n.Notify(context.Background(), firingPayload("devops")); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("server received %d requests, want 2 (one failure + one retry)", got)
	}
}

func TestRedactWebhookURL(t *testing.T) {
	in := "https://chat.googleapis.com/v1/spaces/AAAA/messages?key=secret-key&token=secret-token"
	got := redactWebhookURL(in)

	if strings.Contains(got, "secret-key") || strings.Contains(got, "secret-token") {
		t.Fatalf("redacted URL still contains secrets: %s", got)
	}
	if !strings.Contains(got, "spaces/AAAA/messages") {
		t.Fatalf("redacted URL lost the non-secret path: %s", got)
	}
	if !strings.Contains(got, "key=REDACTED") || !strings.Contains(got, "token=REDACTED") {
		t.Fatalf("expected key/token to be REDACTED: %s", got)
	}
}

func TestRedactWebhookURL_InvalidURL(t *testing.T) {
	if got := redactWebhookURL("://bad"); got != "<redacted>" {
		t.Fatalf("invalid URL = %q, want <redacted>", got)
	}
}

func TestNotify_InvalidJSONTemplateReturnsError(t *testing.T) {
	n, err := NewNotifier(http.DefaultClient, discardLogger(),
		`{{ .Status }}`, `this is not json`, "UTC",
		RouteByLabel("channel", map[string]string{"devops": "https://hook.example"}),
		time.Minute)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	n.minInterval = 0

	err = n.Notify(context.Background(), firingPayload("devops"))
	if err == nil || !strings.Contains(err.Error(), "valid JSON") {
		t.Fatalf("err = %v, want invalid-JSON error", err)
	}
}

func TestNotify_MessageTemplateExecErrorReturnsError(t *testing.T) {
	n, err := NewNotifier(http.DefaultClient, discardLogger(),
		`{{ .Status }}`, `{{ .Missing.Field }}`, "UTC",
		RouteByLabel("channel", map[string]string{"devops": "https://hook.example"}),
		time.Minute)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	n.minInterval = 0

	err = n.Notify(context.Background(), firingPayload("devops"))
	if err == nil || !strings.Contains(err.Error(), "render message template") {
		t.Fatalf("err = %v, want render-message-template error", err)
	}
}

func TestNotify_HeaderTemplateExecErrorReturnsError(t *testing.T) {
	n, err := NewNotifier(http.DefaultClient, discardLogger(),
		`{{ .Missing.Field }}`, `{"cardsV2":[]}`, "UTC",
		RouteByLabel("channel", map[string]string{"devops": "https://hook.example"}),
		time.Minute)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	n.minInterval = 0

	err = n.Notify(context.Background(), firingPayload("devops"))
	if err == nil || !strings.Contains(err.Error(), "render header template") {
		t.Fatalf("err = %v, want render-header-template error", err)
	}
}

func TestNotify_ResolvedSentOncePerFingerprint(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := newTestNotifier(t, srv.Client(), map[string]string{"devops": srv.URL})

	resolved := types.Alertmanager{
		Version:     "4",
		GroupKey:    "g1",
		Receiver:    "r",
		GroupLabels: map[string]string{"channel": "devops"},
		Alerts:      []types.Alert{{Status: "resolved", Fingerprint: "a1"}},
	}

	if err := n.Notify(context.Background(), resolved); err != nil {
		t.Fatalf("first Notify: %v", err)
	}
	if err := n.Notify(context.Background(), resolved); err != nil {
		t.Fatalf("second Notify: %v", err)
	}

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("server received %d requests, want 1 (duplicate resolution suppressed)", got)
	}
}

func TestNewNotifier_NilRoutesError(t *testing.T) {
	_, err := NewNotifier(http.DefaultClient, discardLogger(), `H`, `{}`, "UTC", nil, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "routes resolver is required") {
		t.Fatalf("err = %v, want routes-required error", err)
	}
}

func TestNewNotifier_NilClientAndLoggerUseDefaults(t *testing.T) {
	n, err := NewNotifier(nil, nil, `H`, `{}`, "UTC",
		RouteByLabel("channel", map[string]string{}), time.Minute)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	if n.httpClient != http.DefaultClient {
		t.Errorf("httpClient = %v, want http.DefaultClient", n.httpClient)
	}
	if n.logger == nil {
		t.Error("logger should default to a non-nil logger")
	}
}

func TestNewNotifier_InvalidHeaderTemplate(t *testing.T) {
	_, err := NewNotifier(http.DefaultClient, discardLogger(), `{{ .`, `{}`, "UTC",
		RouteByLabel("channel", map[string]string{}), time.Minute)
	if err == nil || !strings.Contains(err.Error(), "parse header template") {
		t.Fatalf("err = %v, want parse-header-template error", err)
	}
}

func TestNewNotifier_InvalidMessageTemplate(t *testing.T) {
	_, err := NewNotifier(http.DefaultClient, discardLogger(), `H`, `{{ .`, "UTC",
		RouteByLabel("channel", map[string]string{}), time.Minute)
	if err == nil || !strings.Contains(err.Error(), "parse message template") {
		t.Fatalf("err = %v, want parse-message-template error", err)
	}
}

func TestStartCleanup_StopsOnClose(t *testing.T) {
	n, err := NewNotifier(http.DefaultClient, discardLogger(), `H`, `{}`, "UTC",
		RouteByLabel("channel", map[string]string{}), time.Minute)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	stop := make(chan struct{})
	n.StartCleanup(stop)
	close(stop) // must not panic or leak
}

func TestInjectText(t *testing.T) {
	tests := []struct {
		name    string
		card    string
		text    string
		want    string
		wantErr string
	}{
		{name: "appends text to object", card: `{"a":1}`, text: "hi", want: `{"a":1,"text":"hi"}`},
		{name: "empty object", card: `{}`, text: "hi", want: `{"text":"hi"}`},
		{name: "empty text returns card unchanged", card: `{"a":1}`, text: "", want: `{"a":1}`},
		{name: "text overrides existing", card: `{"text":"old"}`, text: "new", want: `{"text":"old","text":"new"}`},
		{name: "invalid json", card: `not json`, text: "hi", wantErr: "valid JSON"},
		{name: "valid non-object", card: `[1,2,3]`, text: "hi", wantErr: "must be a JSON object"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := injectText([]byte(tc.card), tc.text)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("injectText: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestRetry_NormalizesAttemptsAndDelay(t *testing.T) {
	// retryAttempts <= 0 is normalized to 1; retryDelay < 0 to 0.
	n := &Notifier{logger: discardLogger(), retryAttempts: 0, retryDelay: -time.Second}
	var calls int
	err := n.retry(context.Background(), "op", func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestSend_ThrottleError(t *testing.T) {
	n := &Notifier{logger: discardLogger(), minInterval: time.Hour, nextSend: make(map[string]time.Time)}
	// Reserve a far-future slot so the next send must wait.
	if err := n.throttle(context.Background(), "http://example.com"); err != nil {
		t.Fatalf("first throttle: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := n.send(ctx, "http://example.com", []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "throttle webhook send") {
		t.Fatalf("err = %v, want throttle error", err)
	}
}

func TestSend_BuildRequestError(t *testing.T) {
	n := &Notifier{logger: discardLogger(), httpClient: http.DefaultClient}
	err := n.send(context.Background(), "http://\x7f-bad-host", []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "build webhook request") {
		t.Fatalf("err = %v, want build-request error", err)
	}
}

type errRoundTripper struct{}

func (errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("boom")
}

func TestSend_DoError(t *testing.T) {
	n := &Notifier{
		logger:     discardLogger(),
		httpClient: &http.Client{Transport: errRoundTripper{}},
	}
	err := n.send(context.Background(), "http://example.com", []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "send webhook") {
		t.Fatalf("err = %v, want send-webhook error", err)
	}
}

func TestNotify_ResolvedOnlySendErrorReturned(t *testing.T) {
	n, err := NewNotifier(
		&http.Client{Transport: errRoundTripper{}},
		discardLogger(),
		`H`, `{"cardsV2":[]}`, "UTC",
		RouteByLabel("channel", map[string]string{"devops": "http://example.com"}),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("NewNotifier: %v", err)
	}
	n.minInterval = 0
	n.retryAttempts = 1

	resolved := types.Alertmanager{
		Version:     "4",
		GroupKey:    "g1",
		Receiver:    "r",
		GroupLabels: map[string]string{"channel": "devops"},
		Alerts:      []types.Alert{{Status: "resolved", Fingerprint: "a1"}},
	}

	if err := n.Notify(context.Background(), resolved); err == nil {
		t.Fatal("expected error when the resolved-only delivery fails")
	}
}
