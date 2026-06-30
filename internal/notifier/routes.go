package notifier

import "github.com/Rinsuind/alertyG/internal/types"

type RouteResolver func(group types.Alertmanager) (webhookURL string, ok bool)

func RouteByLabel(label string, routes map[string]string) RouteResolver {
	return func(group types.Alertmanager) (string, bool) {
		key := group.GroupLabels[label]
		if key == "" {
			return "", false
		}
		url, ok := routes[key]
		return url, ok && url != ""
	}
}
