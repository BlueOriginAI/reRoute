package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/entitlement"
	"github.com/remocode/reroute/internal/remocodeaccount"
)

type retryFakeAccount struct {
	mu           sync.Mutex
	session      remocodeaccount.Session
	token        string
	localErr     error
	accessErr    error
	accessCalls  atomic.Int32
	onAccessCall func(attempt int32, a *retryFakeAccount)
}

func (a *retryFakeAccount) LocalSession() (remocodeaccount.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.localErr != nil {
		return remocodeaccount.Session{}, a.localErr
	}
	if a.session.AccountID == "" {
		return remocodeaccount.Session{}, remocodeaccount.ErrSignInRequired
	}
	return a.session, nil
}

func (a *retryFakeAccount) AccessToken(context.Context) (string, remocodeaccount.Session, error) {
	attempt := a.accessCalls.Add(1)
	if a.onAccessCall != nil {
		a.onAccessCall(attempt, a)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.accessErr != nil {
		return "", remocodeaccount.Session{}, a.accessErr
	}
	if a.session.AccountID == "" {
		return "", remocodeaccount.Session{}, remocodeaccount.ErrSignInRequired
	}
	return a.token, a.session, nil
}

type retryFakeEntitlement struct {
	calls   atomic.Int32
	onCheck func(attempt int32) error
}

func (e *retryFakeEntitlement) RequireRemoteTunnel(context.Context) error {
	attempt := e.calls.Add(1)
	if e.onCheck != nil {
		return e.onCheck(attempt)
	}
	return nil
}

func speedUpStartupRetry(t *testing.T) {
	t.Helper()
	origTimeout, origInit, origMax := startupAttemptTimeout, startupRetryInitial, startupRetryMax
	startupAttemptTimeout = 2 * time.Second
	startupRetryInitial = 10 * time.Millisecond
	startupRetryMax = 25 * time.Millisecond
	t.Cleanup(func() {
		startupAttemptTimeout = origTimeout
		startupRetryInitial = origInit
		startupRetryMax = origMax
	})
}

func waitBootstrapDone(t *testing.T, mgr *Manager, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		done := mgr.startDone
		mgr.mu.Unlock()
		if done == nil {
			return
		}
		select {
		case <-done:
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatal("bootstrap retry loop did not exit in time")
}

func waitDeviceOnlineFromPeer(t *testing.T, peerMgr *Manager, targetDeviceID string, wantHostEnabled bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		snap := peerMgr.Snapshot(ctx, true)
		for _, p := range snap.Peers {
			if p.DeviceID == targetDeviceID && p.DeviceOnline && p.Online == wantHostEnabled {
				return
			}
		}
		if ctx.Err() != nil {
			t.Fatalf("peer %s did not report DeviceOnline=true Online=%v; last peers=%+v", targetDeviceID, wantHostEnabled, snap.Peers)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestManagerStartRetriesTransientFailuresUntilOnline(t *testing.T) {
	speedUpStartupRetry(t)
	sharedHostFixture(t)

	for _, tc := range []struct {
		name               string
		restoreDesiredPeer bool
		setup              func(t *testing.T, hub *fakeControlHub) (AccountProvider, EntitlementChecker, http.Handler)
	}{
		{
			name:               "auth_refresh_offline",
			restoreDesiredPeer: true,
			setup: func(_ *testing.T, hub *fakeControlHub) (AccountProvider, EntitlementChecker, http.Handler) {
				acct := &retryFakeAccount{
					session:   remocodeaccount.Session{AccountID: "acct-retry", InstallationID: "inst-retry"},
					token:     "tok-retry",
					localErr:  remocodeaccount.ErrSessionExpired,
					accessErr: fmt.Errorf("%w: account service could not be reached", remocodeaccount.ErrSessionExpired),
				}
				acct.onAccessCall = func(attempt int32, a *retryFakeAccount) {
					if attempt >= 3 {
						a.mu.Lock()
						a.localErr = nil
						a.accessErr = nil
						a.mu.Unlock()
					}
				}
				return acct, &fakeEntitlement{}, hub
			},
		},
		{
			name: "entitlement_verification_offline",
			setup: func(_ *testing.T, hub *fakeControlHub) (AccountProvider, EntitlementChecker, http.Handler) {
				acct := &retryFakeAccount{
					session: remocodeaccount.Session{AccountID: "acct-retry", InstallationID: "inst-retry"},
					token:   "tok-retry",
				}
				ent := &retryFakeEntitlement{
					onCheck: func(attempt int32) error {
						if attempt <= 2 {
							return fmt.Errorf("%w: %w", entitlement.ErrProRequired, entitlement.ErrVerificationFailed)
						}
						return nil
					},
				}
				return acct, ent, hub
			},
		},
		{
			name: "control_plane_503",
			setup: func(_ *testing.T, hub *fakeControlHub) (AccountProvider, EntitlementChecker, http.Handler) {
				acct := &retryFakeAccount{
					session: remocodeaccount.Session{AccountID: "acct-retry", InstallationID: "inst-retry"},
					token:   "tok-retry",
				}
				var hits atomic.Int32
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/v1/tunnel/devices" && r.Header.Get("Authorization") == "Bearer tok-retry" && hits.Add(1) <= 4 {
						http.Error(w, `{"error":{"code":"UNAVAILABLE","message":"try again"}}`, http.StatusServiceUnavailable)
						return
					}
					hub.ServeHTTP(w, r)
				})
				return acct, &fakeEntitlement{}, handler
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			relay, err := NewRelayServer(RelayConfig{Secret: testSecret})
			if err != nil {
				t.Fatal(err)
			}
			relaySrv := httptest.NewServer(relay)
			defer relaySrv.Close()

			hub := newFakeControlHub(relaySrv.URL)
			acct, ent, handler := tc.setup(t, hub)
			hubSrv := httptest.NewServer(handler)
			defer hubSrv.Close()

			// Peer runs in the same account to observe whether the Mac/client device
			// actually came online ("Online · hosting off") without opening Account settings.
			peerMgr, err := NewManager(Config{
				BaseDir:     t.TempDir(),
				Store:       newMemStore(),
				Account:     &fakeAccount{session: remocodeaccount.Session{AccountID: "acct-retry", InstallationID: "inst-peer"}, token: "tok-peer"},
				Entitlement: &fakeEntitlement{},
				Providers:   newFakeProviderStore(),
				ControlURL:  hubSrv.URL,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer peerMgr.Close()
			peerMgr.SetGateway(func() http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/v1/models" {
						_, _ = w.Write([]byte(`{"data":[]}`))
						return
					}
					http.NotFound(w, r)
				})
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			peerSnap, err := peerMgr.SetHost(ctx, true, "Windows Host")
			if err != nil {
				t.Fatalf("peer SetHost: %v", err)
			}

			baseDir := t.TempDir()
			store := newMemStore()
			id, err := LoadOrCreateIdentity(store, "acct-retry")
			if err != nil {
				t.Fatal(err)
			}
			if tc.restoreDesiredPeer {
				// Persist hostEnabled=false and a desired peer on disk before Start().
				raw, err := json.Marshal(persistedState{
					HostEnabled:  false,
					DeviceName:   "MacBook Air",
					DesiredPeers: map[string]string{peerSnap.DeviceID: "Windows Host"},
				})
				if err != nil {
					t.Fatal(err)
				}
				tmpMgr := &Manager{baseDir: baseDir}
				statePath := tmpMgr.statePath("acct-retry")
				if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(statePath, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			clientProviders := newFakeProviderStore()
			mgr, err := NewManager(Config{
				BaseDir:     baseDir,
				Store:       store,
				Account:     acct,
				Entitlement: ent,
				Providers:   clientProviders,
				ControlURL:  hubSrv.URL,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer mgr.Close()

			// Only call Start(); never call mgr.Snapshot() before the peer sees it online.
			mgr.Start()
			waitDeviceOnlineFromPeer(t, peerMgr, id.DeviceID, false)

			if tc.restoreDesiredPeer {
				deadline := time.Now().Add(5 * time.Second)
				for {
					snap := mgr.Snapshot(ctx, false)
					if len(snap.Peers) == 1 && snap.Peers[0].Connected && len(clientProviders.All()) == 1 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("desiredPeers not auto-restored after startup recovery: peers=%+v providers=%+v", snap.Peers, clientProviders.All())
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
		})
	}
}

func TestManagerStartStopsOnDefinitiveFailures(t *testing.T) {
	speedUpStartupRetry(t)

	t.Run("signed_out", func(t *testing.T) {
		acct := &retryFakeAccount{
			localErr:  remocodeaccount.ErrSignInRequired,
			accessErr: remocodeaccount.ErrSignInRequired,
		}
		mgr, err := NewManager(Config{
			BaseDir:     t.TempDir(),
			Store:       newMemStore(),
			Account:     acct,
			Entitlement: &fakeEntitlement{},
			Providers:   newFakeProviderStore(),
			ControlURL:  "https://127.0.0.1:1",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()
		mgr.Start()
		waitBootstrapDone(t, mgr, 2*time.Second)
		time.Sleep(40 * time.Millisecond)
		if got := acct.accessCalls.Load(); got != 1 {
			t.Fatalf("AccessToken calls = %d, want 1 when signed out", got)
		}
	})

	t.Run("revoked_refresh_token", func(t *testing.T) {
		acct := &retryFakeAccount{
			session: remocodeaccount.Session{AccountID: "acct-revoked", InstallationID: "inst-revoked"},
			token:   "tok-revoked",
		}
		acct.onAccessCall = func(_ int32, a *retryFakeAccount) {
			// Simulate remocodeaccount.Client.Status rejecting and deleting stored creds.
			a.mu.Lock()
			a.localErr = remocodeaccount.ErrSignInRequired
			a.accessErr = fmt.Errorf("%w: account service returned HTTP 401", remocodeaccount.ErrSessionExpired)
			a.mu.Unlock()
		}
		mgr, err := NewManager(Config{
			BaseDir:     t.TempDir(),
			Store:       newMemStore(),
			Account:     acct,
			Entitlement: &fakeEntitlement{},
			Providers:   newFakeProviderStore(),
			ControlURL:  "https://127.0.0.1:1",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()
		mgr.Start()
		waitBootstrapDone(t, mgr, 2*time.Second)
		time.Sleep(40 * time.Millisecond)
		if got := acct.accessCalls.Load(); got != 1 {
			t.Fatalf("AccessToken calls = %d, want 1 when refresh token was wiped", got)
		}
	})

	t.Run("not_pro", func(t *testing.T) {
		acct := &retryFakeAccount{
			session: remocodeaccount.Session{AccountID: "acct-free", InstallationID: "inst-free"},
			token:   "tok-free",
		}
		ent := &retryFakeEntitlement{
			onCheck: func(int32) error { return entitlement.ErrProRequired },
		}
		mgr, err := NewManager(Config{
			BaseDir:     t.TempDir(),
			Store:       newMemStore(),
			Account:     acct,
			Entitlement: ent,
			Providers:   newFakeProviderStore(),
			ControlURL:  "https://127.0.0.1:1",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()
		mgr.Start()
		waitBootstrapDone(t, mgr, 2*time.Second)
		time.Sleep(40 * time.Millisecond)
		if got := ent.calls.Load(); got != 1 {
			t.Fatalf("RequireRemoteTunnel calls = %d, want 1 for confirmed non-Pro", got)
		}
	})

	t.Run("device_limit_reached", func(t *testing.T) {
		var postCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/v1/tunnel/devices" && r.Method == http.MethodPost {
				postCalls.Add(1)
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":{"code":"DEVICE_LIMIT_REACHED","message":"device limit reached"}}`))
				return
			}
			if r.URL.Path == "/v1/tunnel/devices" && r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"devices":[],"maxDevices":2}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		acct := &retryFakeAccount{
			session: remocodeaccount.Session{AccountID: "acct-limit", InstallationID: "inst-limit"},
			token:   "tok-limit",
		}
		mgr, err := NewManager(Config{
			BaseDir:     t.TempDir(),
			Store:       newMemStore(),
			Account:     acct,
			Entitlement: &fakeEntitlement{},
			Providers:   newFakeProviderStore(),
			ControlURL:  srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()
		mgr.Start()
		waitBootstrapDone(t, mgr, 2*time.Second)
		time.Sleep(40 * time.Millisecond)
		if got := postCalls.Load(); got != 1 {
			t.Fatalf("POST /v1/tunnel/devices calls = %d, want 1 on DEVICE_LIMIT_REACHED", got)
		}
	})

	t.Run("close_cancels_retry", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.Error(w, `{"error":{"code":"UNAVAILABLE","message":"down"}}`, http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		acct := &retryFakeAccount{
			session: remocodeaccount.Session{AccountID: "acct-close", InstallationID: "inst-close"},
			token:   "tok-close",
		}
		mgr, err := NewManager(Config{
			BaseDir:     t.TempDir(),
			Store:       newMemStore(),
			Account:     acct,
			Entitlement: &fakeEntitlement{},
			Providers:   newFakeProviderStore(),
			ControlURL:  srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		mgr.Start()
		deadline := time.Now().Add(2 * time.Second)
		for hits.Load() < 2 {
			if time.Now().After(deadline) {
				mgr.Close()
				t.Fatalf("expected >= 2 retries before Close, got %d", hits.Load())
			}
			time.Sleep(5 * time.Millisecond)
		}
		mgr.Close()
		mgr.mu.Lock()
		done := mgr.startDone
		mgr.mu.Unlock()
		if done != nil {
			t.Fatal("startDone still set after Close()")
		}
		after := hits.Load()
		time.Sleep(40 * time.Millisecond)
		if hits.Load() != after {
			t.Fatalf("retries continued after Close(): before=%d after=%d", after, hits.Load())
		}
	})
}

func TestManagerOnSignInBootstrapsPresence(t *testing.T) {
	speedUpStartupRetry(t)
	hub := newFakeControlHub("")
	var hits atomic.Int32
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tunnel/devices" && hits.Add(1) == 1 {
			http.Error(w, `{"error":{"code":"UNAVAILABLE","message":"warmup"}}`, http.StatusServiceUnavailable)
			return
		}
		hub.ServeHTTP(w, r)
	}))
	defer hubSrv.Close()

	acct := &retryFakeAccount{
		localErr:  remocodeaccount.ErrSignInRequired,
		accessErr: remocodeaccount.ErrSignInRequired,
	}
	store := newMemStore()
	mgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       store,
		Account:     acct,
		Entitlement: &fakeEntitlement{},
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	mgr.Start()
	waitBootstrapDone(t, mgr, 2*time.Second)

	peerMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: remocodeaccount.Session{AccountID: "acct-signin", InstallationID: "inst-peer"}, token: "tok-peer"},
		Entitlement: &fakeEntitlement{},
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer peerMgr.Close()

	id, err := LoadOrCreateIdentity(store, "acct-signin")
	if err != nil {
		t.Fatal(err)
	}

	acct.mu.Lock()
	acct.session = remocodeaccount.Session{AccountID: "acct-signin", InstallationID: "inst-signin"}
	acct.token = "tok-signin"
	acct.localErr = nil
	acct.accessErr = nil
	acct.mu.Unlock()

	mgr.OnSignIn()
	waitDeviceOnlineFromPeer(t, peerMgr, id.DeviceID, false)
}

func TestManagerConnectPeerStartsPresence(t *testing.T) {
	sharedHostFixture(t)
	relay, err := NewRelayServer(RelayConfig{Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(relay)
	defer relaySrv.Close()

	hub := newFakeControlHub(relaySrv.URL)
	hubSrv := httptest.NewServer(hub)
	defer hubSrv.Close()

	sess := remocodeaccount.Session{AccountID: "acct-connect", InstallationID: "inst-host"}
	hostMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: sess, token: "tok-host"},
		Entitlement: &fakeEntitlement{},
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hostMgr.Close()
	hostMgr.SetGateway(func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hostSnap, err := hostMgr.SetHost(ctx, true, "Host Machine")
	if err != nil {
		t.Fatal(err)
	}

	clientStore := newMemStore()
	clientID, err := LoadOrCreateIdentity(clientStore, "acct-connect")
	if err != nil {
		t.Fatal(err)
	}
	clientMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       clientStore,
		Account:     &fakeAccount{session: remocodeaccount.Session{AccountID: "acct-connect", InstallationID: "inst-client"}, token: "tok-client"},
		Entitlement: &fakeEntitlement{},
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientMgr.Close()

	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); err != nil {
		t.Fatalf("ConnectPeer: %v", err)
	}
	waitDeviceOnlineFromPeer(t, hostMgr, clientID.DeviceID, false)
}
