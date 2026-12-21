package gui

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/tunnel"
)

type fakeTunnelOps struct {
	starts     atomic.Int32
	closes     atomic.Int32
	keepCloses atomic.Int32
	snapshots  atomic.Int32
	connects   atomic.Int32
}

func (f *fakeTunnelOps) SetGateway(func() http.Handler) {}
func (f *fakeTunnelOps) Start()                         { f.starts.Add(1) }
func (f *fakeTunnelOps) Close()                         { f.closes.Add(1) }
func (f *fakeTunnelOps) CloseKeepingProviders()         { f.keepCloses.Add(1) }
func (f *fakeTunnelOps) OnSignIn()                      {}
func (f *fakeTunnelOps) OnSignOut()                     {}
func (f *fakeTunnelOps) Snapshot(context.Context, bool) tunnel.Snapshot {
	f.snapshots.Add(1)
	return tunnel.Snapshot{SignedIn: true}
}
func (f *fakeTunnelOps) SetHost(context.Context, bool, string) (tunnel.Snapshot, error) {
	return tunnel.Snapshot{}, nil
}
func (f *fakeTunnelOps) ConnectPeer(context.Context, string) (tunnel.Snapshot, error) {
	f.connects.Add(1)
	return tunnel.Snapshot{}, nil
}
func (f *fakeTunnelOps) DisconnectPeer(context.Context, string) (tunnel.Snapshot, error) {
	return tunnel.Snapshot{}, nil
}
func (f *fakeTunnelOps) UpdatePeerAccess(string, bool) error { return nil }
func (f *fakeTunnelOps) RemoveDevice(context.Context, string) (tunnel.Snapshot, error) {
	return tunnel.Snapshot{}, nil
}

func TestSecondaryInstanceLeavesTunnelAndProvidersUntouchedUntilTakeover(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REROUTE_ADDR", ln.Addr().String())
	other := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"reroute","version":"3.0.40"}`))
	})}
	go other.Serve(ln)
	defer other.Close()

	// Seed a live managed tunnel provider owned by the primary reroute instance.
	wantChat := "http://127.0.0.1:59717/v1"
	if err := provider.Save(provider.Provider{
		ID:     "tunnel-d63119ed",
		Name:   "remocode-relay-tw (Tunnel)",
		Preset: provider.RemoteReroutePreset,
		Chat:   wantChat,
		Key:    tunnel.TunnelDummyKey,
	}); err != nil {
		t.Fatalf("seed tunnel provider: %v", err)
	}

	fake := &fakeTunnelOps{}
	prevGet := getTunnelOps
	getTunnelOps = func() tunnelOps { return fake }
	t.Cleanup(func() {
		closeTunnel(false)
		getTunnelOps = prevGet
		gatewayMu.Lock()
		if served.Load() != nil && servedRun.stop != nil {
			servedRun.stop()
			<-servedRun.done
		}
		served.Store(nil)
		gatewayMu.Unlock()
		endBackend()
		serving.Wait()
		backendCtx, endBackend = context.WithCancel(context.Background())
	})

	tunnelArmed.Store(true)
	if gw := serveGateway(); gw != nil {
		t.Fatal("expected serveGateway to defer to running reroute")
	}
	if fake.starts.Load() != 0 {
		t.Fatalf("secondary instance started tunnel manager %d times", fake.starts.Load())
	}

	mux := http.NewServeMux()
	rerouteRoutes(mux, webHost{})

	req := httptest.NewRequest("GET", "https://reroute.example.com/api/reroute/tunnel", nil)
	req.Host = "reroute.example.com"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "another reroute") {
		t.Fatalf("secondary GET /api/reroute/tunnel = %d %s", rec.Code, rec.Body.String())
	}

	creq := httptest.NewRequest("POST", "https://reroute.example.com/api/reroute/tunnel/connect", strings.NewReader(`{"deviceId":"d63119ed"}`))
	creq.Host = "reroute.example.com"
	creq.Header.Set("Content-Type", "application/json")
	crec := httptest.NewRecorder()
	mux.ServeHTTP(crec, creq)
	if crec.Code == http.StatusOK {
		t.Fatalf("secondary POST /api/reroute/tunnel/connect unexpectedly succeeded: %s", crec.Body.String())
	}
	if fake.snapshots.Load() != 0 || fake.connects.Load() != 0 {
		t.Fatalf("secondary instance called tunnel ops: snapshots=%d connects=%d", fake.snapshots.Load(), fake.connects.Load())
	}

	// Shutting down the secondary instance must not close or delete the primary's provider.
	closeTunnel(false)
	if fake.closes.Load() != 0 || fake.keepCloses.Load() != 0 {
		t.Fatalf("secondary closeTunnel called Close=%d CloseKeepingProviders=%d", fake.closes.Load(), fake.keepCloses.Load())
	}
	if p, err := provider.Find("tunnel-d63119ed"); err != nil || p.Chat != wantChat {
		t.Fatalf("primary tunnel provider altered while secondary ran/exited: p=%+v err=%v", p, err)
	}

	// Once the primary exits and this instance takes over the gateway, tunnel starts.
	tunnelArmed.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		watchGateway(ctx, 20*time.Millisecond)
	}()
	defer func() {
		cancel()
		<-watched
	}()

	other.Close()
	for deadline := time.Now().Add(5 * time.Second); fake.starts.Load() == 0 || !gateway.Running(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("tunnel did not start after gateway takeover (starts=%d, running=%v)", fake.starts.Load(), gateway.Running())
		}
	}
	if fake.starts.Load() != 1 {
		t.Fatalf("expected exactly 1 tunnel Start after takeover, got %d", fake.starts.Load())
	}

	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK || fake.snapshots.Load() != 1 {
		t.Fatalf("primary GET /api/reroute/tunnel after takeover = %d %s (snapshots=%d)", rec2.Code, rec2.Body.String(), fake.snapshots.Load())
	}

	// Handover close preserves providers.json entries.
	closeTunnel(true)
	if fake.keepCloses.Load() != 1 || fake.closes.Load() != 0 {
		t.Fatalf("handover closeTunnel(true): keepCloses=%d closes=%d", fake.keepCloses.Load(), fake.closes.Load())
	}
}
