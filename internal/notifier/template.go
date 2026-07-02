package notifier

import (
	"fmt"
	"strings"
	"time"

	"github.com/Rinsuind/alertyG/internal/types"
)

func filterFiring(alerts []types.Alert) []types.Alert {
	out := make([]types.Alert, 0, len(alerts))
	for _, a := range alerts {
		if a.Status == "firing" {
			out = append(out, a)
		}
	}
	return out
}

func filterResolved(alerts []types.Alert) []types.Alert {
	out := make([]types.Alert, 0, len(alerts))
	for _, a := range alerts {
		if a.Status != "firing" {
			out = append(out, a)
		}
	}
	return out
}

func trim(v any) string {
	return strings.TrimSpace(fmt.Sprint(v))
}

// newNowFunc returns a usable clock even on error, falling back to UTC.
func newNowFunc(tz string) (func() string, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	return func() string {
		return time.Now().In(loc).Format("02 Jan 06 15:04 MST")
	}, err
}
