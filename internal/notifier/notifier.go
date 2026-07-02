package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/Rinsuind/alertyG/internal/metrics"
	"github.com/Rinsuind/alertyG/internal/types"
)

const googleChatMinInterval = 500 * time.Millisecond

const (
	googleChatRetryAttempts = 3
	googleChatRetryDelay    = 2 * time.Second
)

type Notifier struct {
	httpClient    *http.Client
	logger        *slog.Logger
	headerTmpl    *template.Template
	msgTmpl       *template.Template
	routes        RouteResolver
	tracker       *resolvedTracker
	sendMu        sync.Mutex
	nextSend      map[string]time.Time
	minInterval   time.Duration
	retryAttempts int
	retryDelay    time.Duration
}

func NewNotifier(httpClient *http.Client, logger *slog.Logger, headerText, messageText, timezone string, routes RouteResolver, resolvedTTL time.Duration) (*Notifier, error) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("component", "notifier")
	if routes == nil {
		return nil, fmt.Errorf("notifier: routes resolver is required")
	}

	n := &Notifier{
		httpClient:    httpClient,
		logger:        logger,
		routes:        routes,
		tracker:       newResolvedTracker(resolvedTTL, logger),
		nextSend:      make(map[string]time.Time),
		minInterval:   googleChatMinInterval,
		retryAttempts: googleChatRetryAttempts,
		retryDelay:    googleChatRetryDelay,
	}

	funcs := template.FuncMap{
		"firing":   filterFiring,
		"resolved": filterResolved,
		"trim":     trim,
		"json":     jsonEscape,
		"time":     newNowFunc(timezone, logger),
	}

	headerTmpl, err := template.New("header").Funcs(funcs).Parse(headerText)
	if err != nil {
		return nil, fmt.Errorf("notifier: parse header template: %w", err)
	}
	msgTmpl, err := template.New("message").Funcs(funcs).Parse(messageText)
	if err != nil {
		return nil, fmt.Errorf("notifier: parse message template: %w", err)
	}
	n.headerTmpl = headerTmpl
	n.msgTmpl = msgTmpl
	return n, nil
}

func (n *Notifier) StartCleanup(stop <-chan struct{}) {
	go n.tracker.cleanupLoop(stop)
}

func (n *Notifier) Notify(ctx context.Context, payload types.Alertmanager) error {
	return n.sendGroup(ctx, payload)
}

func (n *Notifier) sendGroup(ctx context.Context, group types.Alertmanager) error {
	webhookURL, ok := n.routes(group)
	if !ok || webhookURL == "" {
		metrics.GroupsDroppedNoRoute.Inc()
		n.logger.Warn("no route for alert group; dropping",
			"group", group.GroupKey,
			"receiver", group.Receiver,
			"group_labels", group.GroupLabels,
		)
		return nil
	}

	firing := filterFiring(group.Alerts)
	resolved := filterResolved(group.Alerts)

	for _, a := range firing {
		n.tracker.forget(group.GroupKey, a.Fingerprint)
	}

	var firstErr error

	if len(firing) > 0 {
		msg := group
		msg.Status = types.StatusFiring
		msg.Alerts = firing
		if err := n.renderAndSend(ctx, webhookURL, msg); err != nil {
			firstErr = err
		}
	}

	newResolved := make([]types.Alert, 0, len(resolved))
	for _, a := range resolved {
		if n.tracker.markSent(group.GroupKey, a.Fingerprint) {
			newResolved = append(newResolved, a)
		}
	}
	if len(newResolved) > 0 {
		msg := group
		msg.Status = types.StatusResolved
		msg.Alerts = newResolved
		if err := n.renderAndSend(ctx, webhookURL, msg); err != nil {
			for _, a := range newResolved {
				n.tracker.forget(group.GroupKey, a.Fingerprint)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	return firstErr
}

func (n *Notifier) renderAndSend(ctx context.Context, webhookURL string, group types.Alertmanager) error {
	var msgBuf bytes.Buffer
	if err := n.msgTmpl.Execute(&msgBuf, group); err != nil {
		return fmt.Errorf("render message template: %w", err)
	}

	var headerBuf bytes.Buffer
	if err := n.headerTmpl.Execute(&headerBuf, group); err != nil {
		return fmt.Errorf("render header template: %w", err)
	}

	body, err := injectText(msgBuf.Bytes(), strings.TrimSpace(headerBuf.String()))
	if err != nil {
		return err
	}

	n.logger.Debug("card template rendered",
		"group", group.GroupKey,
		"status", group.Status,
	)

	return n.retry(ctx, "send webhook to Google Chat", func() error {
		return n.send(ctx, webhookURL, body)
	})
}

func injectText(card []byte, text string) ([]byte, error) {
	trimmed := bytes.TrimSpace(card)
	if !json.Valid(trimmed) {
		return nil, fmt.Errorf("rendered message is not valid JSON")
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("rendered message must be a JSON object")
	}
	if text == "" {
		return trimmed, nil
	}

	textJSON, _ := json.Marshal(text)

	inner := bytes.TrimSpace(trimmed[1 : len(trimmed)-1])
	out := make([]byte, 0, len(trimmed))
	out = append(out, '{')
	if len(inner) > 0 {
		out = append(out, inner...)
		out = append(out, ',')
	}
	out = append(out, `"text":`...)
	out = append(out, textJSON...)
	out = append(out, '}')
	return out, nil
}

func (n *Notifier) retry(ctx context.Context, operation string, fn func() error) error {
	attempts := n.retryAttempts
	if attempts <= 0 {
		attempts = 1
	}
	delay := n.retryDelay
	if delay < 0 {
		delay = 0
	}

	for attempt := 1; ; attempt++ {
		err := fn()
		if err == nil {
			if attempt > 1 {
				n.logger.Info("operation succeeded after retry",
					"operation", operation,
					"attempt", attempt,
					"max_attempts", attempts,
				)
			}
			return nil
		}
		var se *statusError
		if errors.As(err, &se) && !se.retryable() {
			n.logger.Warn("operation failed with permanent error, not retrying",
				"operation", operation,
				"attempt", attempt,
				"status", se.status,
				"error", err,
			)
			return fmt.Errorf("%s failed permanently: %w", operation, err)
		}
		if attempt >= attempts {
			n.logger.Warn("operation failed, giving up",
				"operation", operation,
				"attempt", attempt,
				"max_attempts", attempts,
				"error", err,
			)
			return fmt.Errorf("%s failed after %d attempts: %w", operation, attempt, err)
		}
		wait := delay
		if se != nil && se.retryAfter > 0 {
			wait = se.retryAfter
		}
		metrics.Retries.Inc()
		n.logger.Warn("operation failed, retrying",
			"operation", operation,
			"attempt", attempt,
			"max_attempts", attempts,
			"retry_in", wait,
			"error", err,
		)
		select {
		case <-ctx.Done():
			n.logger.Warn("operation cancelled before retry",
				"operation", operation,
				"attempt", attempt,
				"error", ctx.Err(),
			)
			return fmt.Errorf("%s cancelled after %d attempts: %w", operation, attempt, ctx.Err())
		case <-time.After(wait):
		}
	}
}

func (n *Notifier) send(ctx context.Context, webhookURL string, body []byte) error {
	if err := n.throttle(ctx, webhookURL); err != nil {
		return fmt.Errorf("throttle webhook send: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send webhook: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<14))
	_, _ = io.Copy(io.Discard, resp.Body)

	redactedURL := redactWebhookURL(webhookURL)

	n.logger.Debug("webhook response body",
		"url", redactedURL,
		"status", resp.StatusCode,
		"body", string(bytes.TrimSpace(respBody)),
	)

	if resp.StatusCode >= 300 {
		return &statusError{
			status:     resp.StatusCode,
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			url:        redactedURL,
			body:       string(bytes.TrimSpace(respBody)),
		}
	}

	n.logger.Info("webhook delivered",
		"url", redactedURL,
		"status", resp.StatusCode,
	)
	return nil
}

func redactWebhookURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<redacted>"
	}
	q := u.Query()
	for _, k := range []string{"key", "token"} {
		if q.Has(k) {
			q.Set(k, "REDACTED")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (n *Notifier) throttle(ctx context.Context, webhookURL string) error {
	if n.minInterval <= 0 {
		return nil
	}

	n.sendMu.Lock()
	now := time.Now()
	start := now
	prev := n.nextSend[webhookURL]
	if prev.After(now) {
		start = prev
	}
	reserved := start.Add(n.minInterval)
	n.nextSend[webhookURL] = reserved
	n.sendMu.Unlock()

	wait := time.Until(start)
	if wait <= 0 {
		return nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		n.sendMu.Lock()
		if n.nextSend[webhookURL].Equal(reserved) {
			n.nextSend[webhookURL] = prev
		}
		n.sendMu.Unlock()
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
