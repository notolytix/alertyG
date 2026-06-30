package notifier

import (
	"log/slog"
	"sync"
	"time"
)

type resolvedTracker struct {
	mu       sync.Mutex
	seen     map[string]map[string]time.Time
	ttl      time.Duration
	interval time.Duration
	now      func() time.Time
	logger   *slog.Logger
}

const defaultResolvedTTL = 30 * time.Minute
const defaultCleanupInterval = time.Minute

func newResolvedTracker(ttl time.Duration, logger *slog.Logger) *resolvedTracker {
	if logger == nil {
		logger = slog.Default()
	}
	if ttl <= 0 {
		logger.Warn("resolved TTL not set; applying default to bound memory",
			"default", defaultResolvedTTL,
		)
		ttl = defaultResolvedTTL
	}
	return &resolvedTracker{
		seen:     make(map[string]map[string]time.Time),
		ttl:      ttl,
		interval: defaultCleanupInterval,
		now:      time.Now,
		logger:   logger,
	}
}

func (t *resolvedTracker) forget(groupKey, fingerprint string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if m := t.seen[groupKey]; m != nil {
		delete(m, fingerprint)
		if len(m) == 0 {
			delete(t.seen, groupKey)
		}
	}
}

func (t *resolvedTracker) markSent(groupKey, fingerprint string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	m := t.seen[groupKey]
	if m == nil {
		m = make(map[string]time.Time)
		t.seen[groupKey] = m
	}
	if _, ok := m[fingerprint]; ok {
		return false
	}
	m[fingerprint] = t.now()
	return true
}

func (t *resolvedTracker) gc() {
	if t.ttl <= 0 {
		return
	}
	cutoff := t.now().Add(-t.ttl)

	t.mu.Lock()
	defer t.mu.Unlock()
	for groupKey, m := range t.seen {
		for fp, ts := range m {
			if ts.Before(cutoff) {
				t.logger.Debug("expiring stale fingerprint",
					"group", groupKey,
					"fingerprint", fp,
				)
				delete(m, fp)
			}
		}
		if len(m) == 0 {
			delete(t.seen, groupKey)
		}
	}
}

func (t *resolvedTracker) cleanupLoop(stop <-chan struct{}) {
	if t.ttl <= 0 {
		return
	}
	interval := t.interval
	if interval <= 0 {
		interval = defaultCleanupInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			t.gc()
		}
	}
}
