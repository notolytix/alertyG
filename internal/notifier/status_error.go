package notifier

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type statusError struct {
	status     int
	retryAfter time.Duration
	url        string
	body       string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("webhook %s returned %d: %s", e.url, e.status, e.body)
}

func (e *statusError) retryable() bool {
	return e.status == http.StatusRequestTimeout ||
		e.status == http.StatusTooManyRequests ||
		e.status >= 500
}

const maxRetryAfter = 30 * time.Second

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs > 0 {
			return min(time.Duration(secs)*time.Second, maxRetryAfter)
		}
		return 0
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return min(d, maxRetryAfter)
		}
	}
	return 0
}
