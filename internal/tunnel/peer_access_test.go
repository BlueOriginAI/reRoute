package tunnel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/access"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/usage"
)

func TestHostPeerAccess(t *testing.T) {
	account := &fakeAccount{session: remocodeaccount.Session{AccountID: "host"}}
	m := &Manager{account: account, baseDir: t.TempDir(), hostSessions: map[string]hostSession{}}
	peer := PairRequest{ClientDeviceID: strings.Repeat("a", 64), ClientName: "Laptop"}
	other := PairRequest{ClientDeviceID: strings.Repeat("b", 64), ClientName: "Other"}
	path := m.policyPath("host")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"%s":{"concurrency":128,"revoked":false}}`, peer.ClientDeviceID)), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := m.peerAccess.load(path); err != nil {
		t.Fatal(err)
	}
	host := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := access.Caller(r.Context())
		if !who.LocalProvidersOnly || who.KeyID == "" {
			t.Error("missing trusted device identity")
		}
		// another computer through the tunnel sees what the Gateway page
		// exposes, not every model the host serves
		if !who.External {
			t.Error("a tunnel's device is served the gateway's exposed set")
		}
	})
	call := func(h http.Handler, method, path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}
	a := &m.peerAccess
	id := peer.ClientDeviceID
	for i := 0; i < 16; i++ {
		if code := a.admit(ctx, path, id, true); code != 200 {
			t.Fatalf("slot %d: %d", i+1, code)
		}
	}
	waitDepth := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			a.mu.Lock()
			got := len(a.waiting[id])
			a.mu.Unlock()
			if got == n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("queue depth = %d, want %d", got, n)
			}
			time.Sleep(time.Millisecond)
		}
	}
	enqueue := func(c context.Context) <-chan int {
		done := make(chan int, 1)
		go func() { done <- a.admit(c, path, id, true) }()
		return done
	}
	release := func() { a.mu.Lock(); a.releaseLocked(id); a.mu.Unlock() }
	first := enqueue(ctx)
	waitDepth(1)
	cancelCtx, cancel := context.WithCancel(ctx)
	abandoned := enqueue(cancelCtx)
	waitDepth(2)
	second := enqueue(ctx)
	waitDepth(3)
	cancel()
	if code := <-abandoned; code == 200 {
		t.Fatal("canceled call was admitted")
	}
	waitDepth(2)
	another := m.peerGateway("host", peer, host)
	if code := call(another, "GET", "/v1/models"); code != 200 {
		t.Fatal("model list", code)
	}
	if code := call(m.peerGateway("host", other, host), "POST", "/v1/responses"); code != 200 {
		t.Fatal("other device", code)
	}
	release()
	select {
	case code := <-first:
		if code != 200 {
			t.Fatal(code)
		}
	case <-second:
		t.Fatal("out of order")
	case <-time.After(3 * time.Second):
		t.Fatal("waiter never resumed")
	}
	release()
	if code := <-second; code != 200 {
		t.Fatal(code)
	}
	pending := make([]<-chan int, 16)
	for i := range pending {
		pending[i] = enqueue(ctx)
	}
	waitDepth(16)
	if code := call(another, "POST", "/v1/responses"); code != 429 {
		t.Fatalf("full queue: %d", code)
	}
	mine, end := context.WithCancel(ctx)
	otherCtx, otherEnd := context.WithCancel(ctx)
	defer otherEnd()
	m.hostSessions["mine"] = hostSession{peer.ClientDeviceID, end}
	m.hostSessions["other"] = hostSession{other.ClientDeviceID, otherEnd}
	revoked := true
	if err := m.UpdatePeerAccess(peer.ClientDeviceID, revoked); err != nil {
		t.Fatal(err)
	}
	if mine.Err() == nil || otherCtx.Err() != nil || call(another, "POST", "/v1/responses") != 403 {
		t.Fatal("revocation did not isolate peer")
	}
	for _, done := range pending {
		if code := <-done; code != 403 {
			t.Fatal("queued call survived revocation", code)
		}
	}
	for i := 0; i < 16; i++ {
		release()
	}
	var restarted peerAccess
	if err := restarted.load(m.policyPath("host")); err != nil || !restarted.policies[peer.ClientDeviceID].Revoked || restarted.policies[other.ClientDeviceID].Revoked {
		t.Fatal("lost policy on restart", err)
	}
	revoked = false
	if err := m.UpdatePeerAccess(peer.ClientDeviceID, revoked); err != nil || call(another, "POST", "/v1/responses") != 200 {
		t.Fatal("restore failed", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	usage.Append(usage.Record{Time: time.Now(), Agent: "agent", Model: "m", Provider: "p", CallerKeyID: peerUsageID(peer.ClientDeviceID), Input: 20, Output: 4, Status: 200})
	usage.Append(usage.Record{Time: time.Now(), Agent: "agent", Provider: ManagedProviderID(other.ClientDeviceID), Model: "remote-a", Input: 120, Output: 12, Status: 200})
	usage.Append(usage.Record{Time: time.Now(), Agent: "agent", Provider: ManagedProviderID(other.ClientDeviceID), Model: "remote-b", Input: 30, Output: 5, Status: 200})
	in, out := deviceUsageToday()
	var summary hostActivity
	summary.add(in[peer.ClientDeviceID], 2)
	summary.add(in[other.ClientDeviceID], 0)
	if summary.Devices != 1 || summary.Active != 2 || summary.Calls != 1 || summary.Tokens != 24 {
		t.Fatal("inbound summary", summary)
	}
	if v := out[ManagedProviderID(other.ClientDeviceID)]; v.Calls != 2 || v.Tokens != 167 {
		t.Fatal("outbound usage", v)
	}
	if v := in[peer.ClientDeviceID]; v.Calls != 1 || v.Tokens != 24 {
		t.Errorf("device usage: %+v", v)
	}
}
