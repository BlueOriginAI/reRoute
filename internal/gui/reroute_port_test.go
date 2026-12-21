package gui

import (
	"testing"

	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/settings"
)

func TestRerouteDefaultPort(t *testing.T) {
	sandboxHome(t)
	t.Setenv("REROUTE_ADDR", "")
	if settings.DefaultPort != 8787 || gateway.DefaultAddr != "127.0.0.1:8787" {
		t.Fatalf("defaults: port %d, address %s; want 8787", settings.DefaultPort, gateway.DefaultAddr)
	}
	if got := gateway.URL(); got != "http://127.0.0.1:8787" {
		t.Fatalf("fresh settings: %s", got)
	}
	for _, port := range []int{3435, 9000, 0} {
		s := settings.Load()
		s.Port = port
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
		want := map[int]string{3435: "http://127.0.0.1:3435", 9000: "http://127.0.0.1:9000", 0: "http://127.0.0.1:8787"}[port]
		if got := gateway.URL(); got != want {
			t.Errorf("saved port %d: %s, want %s", port, got, want)
		}
	}
	t.Setenv("REROUTE_ADDR", "127.0.0.1:9898")
	if got := gateway.URL(); got != "http://127.0.0.1:9898" {
		t.Fatalf("environment override: %s", got)
	}
	if got := settings.SavedAddr(); got != "127.0.0.1:8787" {
		t.Fatalf("saved default under override: %s", got)
	}
}
