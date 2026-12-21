package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/remocode/reroute/internal/brand"
)

func TestReleasePageUsesGoRepository(t *testing.T) {
	if got := ReleasePage("v3.0.0"); got != "https://github.com/BlueOriginAI/reRoute/releases/tag/v3.0.0" {
		t.Fatalf("release page points at another distribution: %s", got)
	}
}

func TestMacDesktopAssetIsDiskImage(t *testing.T) {
	if got, want := AppAsset(), "reroute-darwin-"+runtime.GOARCH+".dmg"; got != want {
		t.Fatalf("desktop asset = %q, want %q", got, want)
	}
}

func TestRerouteUpdatesConfigured(t *testing.T) {
	if !brand.UpdatesEnabled {
		t.Fatal("release channel must be enabled")
	}
	if got, want := Feed(), "https://reroute.remocode.cc/api/latest"; got != want {
		t.Fatalf("Feed() = %q, want %q", got, want)
	}
	if got, want := NotesFeed(), "https://reroute.remocode.cc/api/notes"; got != want {
		t.Fatalf("NotesFeed() = %q, want %q", got, want)
	}
}

func TestRerouteUpdatesDisabledBlocksNetwork(t *testing.T) {
	old := updatesEnabled
	updatesEnabled = false
	t.Cleanup(func() { updatesEnabled = old })
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("disabled updater reached network") }))
	defer s.Close()
	t.Setenv("REROUTE_UPDATE_FEED", s.URL)
	t.Setenv("REROUTE_NOTES_FEED", s.URL)
	if _, err := Latest(context.Background()); err == nil {
		t.Fatal("disabled updater advertised a release")
	}
	if _, err := NotesBack(context.Background(), "0.1.0", 10, "en"); err == nil {
		t.Fatal("disabled updater advertised upstream notes")
	}
}
