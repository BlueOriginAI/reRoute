package provider

import (
	"slices"
	"strings"

	"github.com/remocode/reroute/internal/settings"
)

// ModelExposed says other computers may name ref ("provider/model") at the
// gateway: the user switched it on at the Gateway page. Off, and not in a
// group they may use, it is this computer's own. "*" is every model, which
// the tests use for a tree whose tests predate the switches.
func ModelExposed(ref string) bool {
	for _, m := range settings.Shared().ExposedModels {
		if m == "*" || strings.EqualFold(m, ref) {
			return true
		}
	}
	return false
}

// GroupExposed says other computers may use the routing group id: every
// group is, unless the user switched it off at the Gateway page.
func GroupExposed(id string) bool {
	return !slices.Contains(settings.Shared().HiddenGroups, id)
}
