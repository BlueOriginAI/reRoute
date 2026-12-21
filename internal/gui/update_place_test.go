package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/remocode/reroute/internal/update"
)

// Desktop updates replace the .app bundle on macOS (ignoring any bare binary
// copied out of it) and the desktop executable on Linux and Windows.
func TestUpdateTakesDesktopPlacement(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "reroute")
	if err := os.WriteFile(exe, []byte("reroute"), 0o755); err != nil {
		t.Fatal(err)
	}
	wasB, wasE := bundleOf, executable
	t.Cleanup(func() { bundleOf, executable = wasB, wasE })
	bundleOf = func() string { return "" }
	executable = func() (string, error) { return exe, nil }

	// A bare binary outside a macOS .app is never replaced on darwin.
	u := &updater{}
	u.place("darwin")
	if u.exe != "" || u.bundle != "" {
		t.Fatalf("bare darwin binary: exe %q, bundle %q", u.exe, u.bundle)
	}

	// Inside its .app on macOS, the .app bundle is what is replaced.
	bundleOf = func() string { return filepath.Join(dir, "reRoute.app") }
	u = &updater{}
	u.place("darwin")
	if u.bundle == "" || u.exe != "" {
		t.Fatalf("darwin .app: exe %q, bundle %q", u.exe, u.bundle)
	}

	// Off macOS, desktop builds replace their own binary executable.
	bundleOf = func() string { return "" }
	for _, goos := range []string{"linux", "windows"} {
		u = &updater{}
		u.place(goos)
		if u.exe != exe || u.bundle != "" {
			t.Fatalf("%s desktop binary: exe %q, bundle %q", goos, u.exe, u.bundle)
		}
	}

	// An off-macOS desktop build downloads its BinaryAsset rather than falling back to the release page.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/asset" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(update.Release{
			Version: "0.1.11",
			URL:     "https://github.com/BlueOriginAI/reRoute/releases/tag/v0.1.11",
			Assets: map[string]update.Asset{
				update.BinaryAsset(): {URL: "http://" + r.Host + "/asset"},
			},
		})
	}))
	defer srv.Close()
	t.Setenv("REROUTE_UPDATE_FEED", srv.URL)
	old := Version
	Version = "0.1.10"
	defer func() { Version = old }()

	u = &updater{}
	u.place("linux")
	u.check()
	if j := u.json(); j.State == "available" {
		t.Fatalf("desktop binary fell back to release page: %+v", j)
	}
}
