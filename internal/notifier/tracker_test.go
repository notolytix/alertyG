package notifier

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestResolvedTracker_MarkSentDedup(t *testing.T) {
	tr := newResolvedTracker(time.Minute, discardLogger())

	if !tr.markSent("g", "fp") {
		t.Fatal("first markSent should report true (newly recorded)")
	}
	if tr.markSent("g", "fp") {
		t.Fatal("repeat markSent should report false (already recorded)")
	}
}

func TestResolvedTracker_Forget(t *testing.T) {
	tr := newResolvedTracker(time.Minute, discardLogger())

	tr.markSent("g", "fp")
	tr.forget("g", "fp")

	if !tr.markSent("g", "fp") {
		t.Fatal("after forget, markSent should report true again")
	}
}

func TestResolvedTracker_GCExpires(t *testing.T) {
	tr := newResolvedTracker(10*time.Minute, discardLogger())
	base := time.Now()
	tr.now = func() time.Time { return base }

	if !tr.markSent("g", "fp") {
		t.Fatal("first markSent should report true")
	}

	// Advance past the TTL and collect garbage.
	tr.now = func() time.Time { return base.Add(11 * time.Minute) }
	tr.gc()

	if !tr.markSent("g", "fp") {
		t.Fatal("after gc expired the fingerprint, markSent should report true again")
	}
}

func TestResolvedTracker_GCKeepsFresh(t *testing.T) {
	tr := newResolvedTracker(10*time.Minute, discardLogger())
	base := time.Now()
	tr.now = func() time.Time { return base }

	tr.markSent("g", "fp")

	// Still within the TTL window.
	tr.now = func() time.Time { return base.Add(5 * time.Minute) }
	tr.gc()

	if tr.markSent("g", "fp") {
		t.Fatal("fingerprint within TTL should still be remembered")
	}
}

func TestNewResolvedTracker_DefaultsTTLWhenNonPositive(t *testing.T) {
	tr := newResolvedTracker(0, discardLogger())
	if tr.ttl != defaultResolvedTTL {
		t.Fatalf("ttl = %v, want default %v", tr.ttl, defaultResolvedTTL)
	}

	tr = newResolvedTracker(-time.Second, discardLogger())
	if tr.ttl != defaultResolvedTTL {
		t.Fatalf("ttl = %v, want default %v", tr.ttl, defaultResolvedTTL)
	}
}

func TestNewResolvedTracker_NilLoggerDefaults(t *testing.T) {
	tr := newResolvedTracker(time.Minute, nil)
	if tr.logger == nil {
		t.Fatal("logger should default to a non-nil logger")
	}
}

func TestGC_NoTTLReturnsEarly(t *testing.T) {
	tr := newResolvedTracker(time.Minute, discardLogger())
	tr.markSent("g", "fp")
	tr.ttl = 0 // disable expiry
	tr.gc()
	if tr.markSent("g", "fp") {
		t.Fatal("gc with no TTL should not expire the fingerprint")
	}
}

func TestCleanupLoop_NoTTLReturns(t *testing.T) {
	tr := newResolvedTracker(time.Minute, discardLogger())
	tr.ttl = 0
	// Should return immediately rather than block on a ticker.
	done := make(chan struct{})
	go func() {
		tr.cleanupLoop(make(chan struct{}))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanupLoop should return immediately when TTL is disabled")
	}
}

func TestCleanupLoop_StopsOnSignal(t *testing.T) {
	tr := newResolvedTracker(time.Minute, discardLogger())
	tr.interval = 0 // exercise the default-interval fallback; ticker never fires

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		tr.cleanupLoop(stop)
		close(done)
	}()

	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanupLoop did not return after stop was closed")
	}
}

func TestCleanupLoop_RunsGC(t *testing.T) {
	tr := newResolvedTracker(10*time.Minute, discardLogger())
	base := time.Now()
	tr.now = func() time.Time { return base }
	tr.markSent("g", "fp")

	// Advance past the TTL and tick rapidly so the loop's gc removes it.
	tr.now = func() time.Time { return base.Add(11 * time.Minute) }
	tr.interval = time.Millisecond

	stop := make(chan struct{})
	go tr.cleanupLoop(stop)
	defer close(stop)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if tr.markSent("g", "fp") {
			return // gc expired it, then markSent re-recorded it
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("cleanupLoop never ran gc to expire the stale fingerprint")
}
