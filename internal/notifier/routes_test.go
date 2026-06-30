package notifier

import (
	"testing"

	"github.com/Rinsuind/alertyG/internal/types"
)

func TestRouteByLabel(t *testing.T) {
	routes := map[string]string{
		"devops": "https://hook.example/devops",
		"empty":  "",
	}
	resolve := RouteByLabel("channel", routes)

	tests := []struct {
		name    string
		labels  map[string]string
		wantURL string
		wantOK  bool
	}{
		{"matching channel", map[string]string{"channel": "devops"}, "https://hook.example/devops", true},
		{"missing label", map[string]string{}, "", false},
		{"nil labels", nil, "", false},
		{"unknown channel", map[string]string{"channel": "unknown"}, "", false},
		{"empty url for known channel", map[string]string{"channel": "empty"}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			group := types.Alertmanager{GroupLabels: tc.labels}
			url, ok := resolve(group)
			if ok != tc.wantOK || url != tc.wantURL {
				t.Fatalf("resolve() = (%q, %v), want (%q, %v)", url, ok, tc.wantURL, tc.wantOK)
			}
		})
	}
}
