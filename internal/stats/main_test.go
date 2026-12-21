package stats

import (
	"testing"

	"github.com/remocode/reroute/internal/testenv"
)

// The tests run in a home of their own, never the user's real files.
func TestMain(m *testing.M) {
	// Keep upstream payload tests on their fake endpoint; shipping builds stay off.
	telemetryEnabled = true
	testenv.Main(m)
}
