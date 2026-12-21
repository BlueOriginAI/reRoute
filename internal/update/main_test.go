package update

import (
	"testing"

	"github.com/remocode/reroute/internal/testenv"
)

// The tests run in a home of their own, never the user's real files.
func TestMain(m *testing.M) {
	// Exercise the dormant updater against fixtures, never a production feed.
	updatesEnabled = true
	testenv.Main(m)
}
