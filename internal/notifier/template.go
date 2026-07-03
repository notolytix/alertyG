package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Rinsuind/alertyG/internal/types"
)

func filterFiring(alerts []types.Alert) []types.Alert {
	out := make([]types.Alert, 0, len(alerts))
	for _, a := range alerts {
		if a.Status == types.StatusFiring {
			out = append(out, a)
		}
	}
	return out
}

func filterResolved(alerts []types.Alert) []types.Alert {
	out := make([]types.Alert, 0, len(alerts))
	for _, a := range alerts {
		if a.Status != types.StatusFiring {
			out = append(out, a)
		}
	}
	return out
}

func trim(v any) string {
	return strings.TrimSpace(fmt.Sprint(v))
}

func jsonEscape(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(fmt.Sprint(v))
	s := b.String()
	return s[1 : len(s)-2]
}

func newNowFunc(tz string, logger *slog.Logger) func() string {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		logger.Warn("invalid timezone; falling back to UTC",
			"timezone", tz,
			"error", err,
		)
		loc = time.UTC
	}
	return func() string {
		return time.Now().In(loc).Format("02 Jan 06 15:04 MST")
	}
}
