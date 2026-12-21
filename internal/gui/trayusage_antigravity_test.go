package gui

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/acctswitch"
	"github.com/remocode/reroute/internal/settings"
	"github.com/remocode/reroute/internal/testenv"
)

func TestTrayAntigravityGemini5h(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := settings.Save(settings.Settings{TrayUsageEvery: 1, QuotaLeft: true}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Minute)
	reset := now.Add(2*time.Hour + 33*time.Minute)
	var gotMaxAge time.Duration
	var mockView acctswitch.AccountView
	var mockErr error

	wasQuota := trayAntigravityQuota
	trayAntigravityQuota = func(_ context.Context, maxAge time.Duration) (acctswitch.AccountView, error) {
		gotMaxAge = maxAge
		return mockView, mockErr
	}
	t.Cleanup(func() { trayAntigravityQuota = wasQuota })

	// 1. Extracts only Gemini 5h window (ignoring Gemini weekly and Claude/Argon)
	mockView = acctswitch.AccountView{
		ID:       "ag-1",
		Provider: acctswitch.ProviderAntigravity,
		Email:    "meiguoids@gmail.com",
		Active:   true,
		Quota: &acctswitch.QuotaView{
			FetchedAt: now,
			Groups: []acctswitch.QuotaGroup{
				{ID: "claude", Label: "Claude", Windows: []acctswitch.QuotaWindow{{Kind: "5h", Remaining: 1.0}}},
				{ID: "gemini", Label: "Gemini", Windows: []acctswitch.QuotaWindow{
					{Kind: "weekly", Remaining: 0.83, ResetAt: &reset},
					{Kind: "5h", Remaining: 0.34, ResetAt: &reset},
				}},
			},
		},
	}

	cards := trayUsageCards(context.Background(), []string{trayAntigravityGemini5h})
	if gotMaxAge != 55*time.Second {
		t.Fatalf("expected maxAge=55s for TrayUsageEvery=1m, got %v", gotMaxAge)
	}
	if len(cards) != 1 || cards[0].Provider != trayAntigravityGemini5h || cards[0].User != "" {
		t.Fatalf("unexpected card: %+v", cards)
	}
	if label, tip := trayUsageText(cards[0], now, true, false); label != "34%" ||
		!strings.Contains(tip, "Antigravity · meiguoids@gmail.com") ||
		!strings.Contains(tip, "Gemini 5h 34% left") ||
		!strings.Contains(tip, "resets in 2h 33m") {
		t.Fatalf("left view: label=%q tip=%q", label, tip)
	}
	if label, tip := trayUsageText(cards[0], now, false, false); label != "66%" ||
		!strings.Contains(tip, "Gemini 5h 66% used") {
		t.Fatalf("used view: label=%q tip=%q", label, tip)
	}

	cells, _, _ := trayUsageView(cards, now, true, false)
	if len(cells) != 1 || cells[0].ID != trayAntigravityGemini5h || !cells[0].Mono ||
		len(cells[0].Icon) == 0 || !bytes.Contains(cells[0].Icon, []byte("<svg")) ||
		!slices.Equal(cells[0].Rows, []string{"34%"}) {
		t.Fatalf("unexpected tray cell: %+v", cells)
	}

	// 2. Stale fallback preserves last reading with AsOf note when refresh fails.
	mockErr = errors.New("offline")
	cards = trayUsageCards(context.Background(), []string{trayAntigravityGemini5h})
	if len(cards) != 1 || cards[0].AsOf == nil || !cards[0].AsOf.Equal(now) {
		t.Fatalf("expected AsOf fallback, got %+v", cards)
	}
	if label, tip := trayUsageText(cards[0], now, true, false); label != "34%" || !strings.Contains(tip, "couldn't be read just now") {
		t.Fatalf("stale view: label=%q tip=%q", label, tip)
	}

	// 3. QuotaReads == "asked" passes maxAge == 0 and reports uncached error as dash.
	if err := settings.Save(settings.Settings{TrayUsageEvery: 1, QuotaReads: "asked", QuotaLeft: true}); err != nil {
		t.Fatal(err)
	}
	mockErr = nil
	mockView = acctswitch.AccountView{ID: "ag-1", Email: "meiguoids@gmail.com"}
	cards = trayUsageCards(context.Background(), []string{trayAntigravityGemini5h})
	if gotMaxAge != 0 {
		t.Fatalf("expected maxAge=0 under QuotaReads=asked, got %v", gotMaxAge)
	}
	if label, tip := trayUsageText(cards[0], now, true, false); label != "—" || !strings.Contains(tip, "No quota reading yet") {
		t.Fatalf("asked/empty view: label=%q tip=%q", label, tip)
	}

	// 4. Error without cache or NaN remaining renders dash.
	mockErr = acctswitch.ErrNotFound
	cards = trayUsageCards(context.Background(), []string{trayAntigravityGemini5h})
	if label, tip := trayUsageText(cards[0], now, true, false); label != "—" || !strings.Contains(tip, "No active account") {
		t.Fatalf("not found view: label=%q tip=%q", label, tip)
	}
	mockErr = nil
	mockView.Quota = &acctswitch.QuotaView{
		FetchedAt: now,
		Groups:    []acctswitch.QuotaGroup{{ID: "gemini", Windows: []acctswitch.QuotaWindow{{Kind: "5h", Remaining: math.NaN()}}}},
	}
	cards = trayUsageCards(context.Background(), []string{trayAntigravityGemini5h})
	if label, _ := trayUsageText(cards[0], now, true, false); label != "—" {
		t.Fatalf("NaN remaining should render dash, got %q", label)
	}
}

func TestSettingsAndAcctSwitchNotifyAntigravityTray(t *testing.T) {
	acctSwitchMu.Lock()
	prevMgr := acctSwitchMgr
	acctSwitchMgr = acctswitch.NewManager(t.TempDir(), nil, nil)
	acctSwitchMu.Unlock()
	t.Cleanup(func() {
		acctSwitchMu.Lock()
		acctSwitchMgr = prevMgr
		acctSwitchMu.Unlock()
	})

	wasHas := hasAntigravityAgent
	hasAntigravityAgent = func() bool { return true }
	t.Cleanup(func() { hasAntigravityAgent = wasHas })

	wasOnTray := onTrayUsage
	woke := 0
	onTrayUsage = func() { woke++ }
	t.Cleanup(func() { onTrayUsage = wasOnTray })

	h := Handler(nil, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"antigravityAgent":true`) {
		t.Fatalf("GET /api/settings = %d %s", rec.Code, rec.Body.String())
	}

	// Refreshing Antigravity triggers onTrayUsage; refreshing Codex does not.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/acctswitch/refresh", strings.NewReader(`{"provider":"codex"}`)))
	if rec.Code != http.StatusOK || woke != 0 {
		t.Fatalf("codex refresh: status=%d woke=%d", rec.Code, woke)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/acctswitch/refresh", strings.NewReader(`{"provider":"antigravity"}`)))
	if rec.Code != http.StatusOK || woke != 1 {
		t.Fatalf("antigravity refresh: status=%d woke=%d", rec.Code, woke)
	}
}
