// Package routing is the Routing page: each request the gateway routes,
// played as it decides, and the accounts it weighed and what each answered.
package routing

import (
	"github.com/remocode/reroute/internal/pluginrt"
)

func init() {
	pluginrt.Register(pluginrt.Manifest{
		ID: "routing", API: "^1", Requires: []string{"window", "gateway"}, Essential: true,
		Name: "Routing", Sub: "Each request as the gateway routes it, and the accounts it weighed and what each answered",
		Parts:  []pluginrt.Part{{Slot: "nav.page", Key: "routing"}},
		Client: []string{"i18n.js", "routing.css", "client.js"},
	})
}
