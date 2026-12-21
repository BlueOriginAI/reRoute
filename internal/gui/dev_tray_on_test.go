//go:build dev

package gui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/settings"
	"github.com/remocode/reroute/internal/testenv"
	"github.com/remocode/reroute/internal/usage"
)

func TestDevTrayControlWakesNativeCallback(t *testing.T) {
	was := onTrayUsage
	t.Cleanup(func() { onTrayUsage = was })
	calls := 0
	onTrayUsage = func() { calls++ }
	control := devControl(nil)
	r := httptest.NewRecorder()
	control.ServeHTTP(r, httptest.NewRequest("POST", "/tray-usage", nil))
	if r.Code != http.StatusNoContent || calls != 1 {
		t.Fatalf("tray update: status %d, native callback called %d times", r.Code, calls)
	}
	r = httptest.NewRecorder()
	control.ServeHTTP(r, httptest.NewRequest("GET", "/tray-usage", nil))
	if r.Code != http.StatusMethodNotAllowed || calls != 1 {
		t.Fatalf("read invoked tray update: status %d, calls %d", r.Code, calls)
	}
	onTrayUsage = nil
	control.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/tray-usage", nil))
}

func TestDevTrayBackendForwardsSettingsAndAccountChanges(t *testing.T) {
	fixtureHome := t.TempDir()
	testenv.SetHome(t, fixtureHome)
	t.Setenv("XDG_CONFIG_HOME", fixtureHome)
	t.Setenv("REROUTE_DEV_ROLE", "backend")
	if err := settings.Save(settings.Settings{Theme: "dark", TrayUsages: []string{"codex|*"}}); err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 8)
	shell := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer shell.Close()
	t.Setenv("REROUTE_DEV_CONTROL", strings.TrimPrefix(shell.URL, "http://"))
	was := onTrayUsage
	stop := devTrayUsageBridge(context.Background())
	defer func() { stop(); onTrayUsage = was }()
	wait := func() {
		t.Helper()
		select {
		case got := <-requests:
			if got != "POST /tray-usage" {
				t.Fatalf("shell request %q", got)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("backend did not notify the shell's native tray")
		}
	}
	wait() // the shell is refreshed after a backend restart too
	h := Handler(nil, nil)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest("POST", "/api/settings", strings.NewReader(`{"trayUsages":["claude|*"],"quotaLeft":true,"theme":"dark"}`)))
	if r.Code != http.StatusOK {
		t.Fatalf("settings write: %d %s", r.Code, r.Body)
	}
	wait()
	provider.NoteServed(provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "dev-fixture@example.test"}}, time.Now())
	wait()
	// No accounts or keys exist in this fixture home. A completed refresh
	// still publishes the usage event without contacting any vendor.
	provider.RefreshUsage(context.Background(), "dev-fixture-unknown", "")
	wait()
}

func TestDevTrayBridgeCoalescesWithoutBlocking(t *testing.T) {
	t.Setenv("REROUTE_DEV_ROLE", "backend")
	entered, release := make(chan struct{}), make(chan struct{})
	shell := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer shell.Close()
	defer close(release)
	t.Setenv("REROUTE_DEV_CONTROL", strings.TrimPrefix(shell.URL, "http://"))
	was := onTrayUsage
	stop := devTrayUsageBridge(context.Background())
	defer func() { stop(); onTrayUsage = was }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("bridge did not begin its first notification")
	}
	// The first HTTP request is held; these calls must only queue one wake.
	for range 1000 {
		onTrayUsage()
	}
	if wake := devTrayWake.Load(); wake == nil || len(*wake) != 1 {
		t.Fatal("tray notifications did not coalesce")
	}
}

func TestDevTrayCardsComeFromBackend(t *testing.T) {
	t.Setenv("REROUTE_DEV_ROLE", "shell")
	ids := []string{"claude|*", "codex|User+tag@example.test", "usage:today"}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/dev/tray-usage" || !reflect.DeepEqual(r.URL.Query()["id"], ids) {
			t.Errorf("backend request: %s %s", r.Method, r.URL)
		}
		io.WriteString(w, `[{"provider":"claude","name":"Claude","user":"current@example.test","windows":[{"name":"5-hour","used":37}]}]`)
	}))
	defer backend.Close()
	t.Setenv("REROUTE_DEV_BACKEND", strings.TrimPrefix(backend.URL, "http://"))
	cards, handled, err := devTrayUsageCards(context.Background(), ids)
	if !handled || err != nil || len(cards) != 1 || cards[0].User != "current@example.test" || cards[0].Windows[0].Used != 37 {
		t.Fatalf("backend cards: %+v, handled %v, err %v", cards, handled, err)
	}
}

func TestDevTrayCardsKeepFailuresDistinctFromEmpty(t *testing.T) {
	t.Setenv("REROUTE_DEV_ROLE", "shell")
	for _, tc := range []struct {
		name, body string
		status     int
		wantError  bool
	}{{"empty", `[]`, 200, false}, {"no selections", `null`, 200, false}, {"restarting", `unavailable`, 503, true}, {"partial reply", `[{`, 200, true}} {
		t.Run(tc.name, func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer backend.Close()
			t.Setenv("REROUTE_DEV_BACKEND", strings.TrimPrefix(backend.URL, "http://"))
			cards, handled, err := devTrayUsageCards(context.Background(), []string{"codex|*"})
			if !handled || (err != nil) != tc.wantError || len(cards) != 0 {
				t.Fatalf("cards %+v, handled %v, err %v", cards, handled, err)
			}
		})
	}
	t.Setenv("REROUTE_DEV_BACKEND", "127.0.0.1:1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, handled, err := devTrayUsageCards(ctx, nil); !handled || err == nil {
		t.Fatal("canceled backend read fell back to local provider state")
	}
	for _, role := range []string{"backend", ""} {
		t.Setenv("REROUTE_DEV_ROLE", role)
		if _, handled, err := devTrayUsageCards(ctx, nil); handled || err != nil {
			t.Fatalf("ordinary %q process used shell quota bridge", role)
		}
	}
}

func TestDevTrayRouteReturnsOrderedTotalsWithoutProviderReads(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("REROUTE_DEV_ROLE", "backend")
	was := trayTotalSum
	trayTotalSum = func(p usage.Period) usage.Totals {
		if p == usage.Week {
			return usage.Totals{Input: 7000}
		}
		return usage.Totals{Input: 1000}
	}
	defer func() { trayTotalSum = was }()
	mux := http.NewServeMux()
	devRoutes(mux)
	backend := httptest.NewServer(mux)
	defer backend.Close()
	t.Setenv("REROUTE_DEV_ROLE", "shell")
	t.Setenv("REROUTE_DEV_BACKEND", strings.TrimPrefix(backend.URL, "http://"))
	cards, handled, err := devTrayUsageCards(context.Background(), []string{"usage:7d", "usage:today"})
	if err != nil || !handled || len(cards) != 2 || cards[0].Provider != "usage:7d" || cards[0].Balance != "Σ7.0K" || cards[1].Balance != "Σ1.0K" {
		t.Fatalf("backend totals: %+v, handled %v, err %v", cards, handled, err)
	}
}
