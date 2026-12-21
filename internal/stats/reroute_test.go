package stats

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/brand"
)

func TestRerouteTelemetryDisabled(t *testing.T) {
	if brand.TelemetryEnabled {
		t.Fatal("reRoute must not send upstream telemetry")
	}
	if Key != "" {
		t.Fatal("reRoute must not embed a PostHog telemetry key")
	}
	old := telemetryEnabled
	telemetryEnabled = brand.TelemetryEnabled
	t.Cleanup(func() { telemetryEnabled = old })
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("disabled telemetry reached network") }))
	defer s.Close()
	t.Setenv("REROUTE_STATS_HOST", s.URL)
	if err := Send(context.Background(), "1.0.0", "app", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !Off() {
		t.Fatal("telemetry not disabled")
	}
}
