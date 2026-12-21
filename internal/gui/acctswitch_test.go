package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/remocode/reroute/internal/acctswitch"
)

func TestAcctSwitchHTTPAPI(t *testing.T) {
	// Isolate acctSwitchMgr in a temp dir so the test never touches real config or keychain.
	acctSwitchMu.Lock()
	prev := acctSwitchMgr
	acctSwitchMgr = acctswitch.NewManager(t.TempDir(), nil, nil)
	acctSwitchMu.Unlock()
	t.Cleanup(func() {
		acctSwitchMu.Lock()
		acctSwitchMgr = prev
		acctSwitchMu.Unlock()
	})

	h := Handler(nil, nil)

	// 1. GET /api/acctswitch/snapshot returns all three providers.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/acctswitch/snapshot", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET snapshot status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var snap acctswitch.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	for _, p := range acctswitch.AllProviders {
		if _, ok := snap.Providers[p]; !ok {
			t.Fatalf("snapshot missing provider %q", p)
		}
	}

	// 2. POST /api/acctswitch/switch/preview for non-existent account returns 404.
	body := bytes.NewBufferString(`{"provider":"codex","accountId":"missing"}`)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/acctswitch/switch/preview", body)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("preview missing account status = %d, want 404", rec.Code)
	}

	// 3. POST /api/acctswitch/login/cancel returns 200 with cancelled=false when idle.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/acctswitch/login/cancel", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login cancel status = %d, want 200", rec.Code)
	}
}
