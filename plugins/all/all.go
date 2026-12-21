// Package all registers every built-in plugin. Only reroute's main imports
// it: core never imports a plugin, and a plugin never imports another.
package all

import (
	_ "github.com/remocode/reroute/plugins/budget"
	_ "github.com/remocode/reroute/plugins/gateway"
	_ "github.com/remocode/reroute/plugins/middleware"
	_ "github.com/remocode/reroute/plugins/otel"
	_ "github.com/remocode/reroute/plugins/redact"
	_ "github.com/remocode/reroute/plugins/rotation"
	_ "github.com/remocode/reroute/plugins/routing"
	_ "github.com/remocode/reroute/plugins/search"
	_ "github.com/remocode/reroute/plugins/sessions"
	_ "github.com/remocode/reroute/plugins/tools"
	_ "github.com/remocode/reroute/plugins/usage"
	_ "github.com/remocode/reroute/plugins/warmups"
)
