package entitlement

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/securestore"
)

type memoryStore struct {
	data   []byte
	writes int
	err    error
}

func (m *memoryStore) Read(_, _ string) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.data == nil {
		return nil, securestore.ErrNotFound
	}
	return m.data, nil
}
func (m *memoryStore) Write(_, _ string, b []byte) error {
	m.writes++
	m.data = append([]byte(nil), b...)
	return nil
}
func (m *memoryStore) Delete(_, _ string) error { m.data = nil; return nil }

func fixture(t *testing.T) (*Service, *ecdsa.PrivateKey) {
	t.Helper()
	s := New(t.TempDir(), "test", &memoryStore{})
	s.now = func() time.Time { return time.Unix(2000000000, 0) }
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s.verifyKey = &key.PublicKey
	return s, key
}
func signed(t *testing.T, k *ecdsa.PrivateKey, v Status) ([]byte, string) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	r, s, err := ecdsa.Sign(rand.Reader, k, h[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return b, base64.StdEncoding.EncodeToString(sig)
}
func active(device string) Status {
	expires := int64(2000003600)
	return Status{DeviceID: device, State: "paidActive", ExpiresAt: &expires, CanUseProxy: true, LeaseExpiresAt: 2000000300}
}

func TestVerifyEntitlement(t *testing.T) {
	s, key := fixture(t)
	for _, tc := range []struct {
		name   string
		change func(*Status)
		valid  bool
	}{
		{"paid", func(*Status) {}, true},
		{"trial", func(v *Status) { v.State = "trialActive" }, true},
		{"available", func(v *Status) { v.State = "trialAvailable"; v.CanUseProxy = false; v.ExpiresAt = nil }, true},
		{"other device", func(v *Status) { v.DeviceID = "another" }, false},
		{"lease expired", func(v *Status) { v.LeaseExpiresAt = 2000000000 }, false},
		{"subscription expired", func(v *Status) { n := int64(2000000000); v.ExpiresAt = &n }, false},
		{"development", func(v *Status) { v.State = "developmentActive" }, false},
		{"inconsistent", func(v *Status) { v.State = "expired" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := active("device")
			tc.change(&v)
			b, sig := signed(t, key, v)
			_, err := s.verify(b, sig, "device")
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
		})
	}
	b, sig := signed(t, key, active("device"))
	b[0] = '['
	if _, err := s.verify(b, sig, "device"); err == nil {
		t.Fatal("modified response accepted")
	}
	b, sig = signed(t, key, active("device"))
	sig = base64.StdEncoding.EncodeToString(make([]byte, 64))
	if _, err := s.verify(b, sig, "device"); err == nil {
		t.Fatal("bad signature accepted")
	}
}

func TestStatusNeverCreatesIdentity(t *testing.T) {
	s, _ := fixture(t)
	store := s.store.(*memoryStore)
	if _, err := s.Cached(); err == nil {
		t.Fatal("missing cache accepted")
	}
	if err := s.RequirePro(context.Background()); !errors.Is(err, ErrProRequired) {
		t.Fatal(err)
	}
	if store.writes != 0 {
		t.Fatal("status registered a device")
	}
	store.err = errors.New("keychain locked")
	if _, err := s.loadIdentity(true); err == nil || store.writes != 0 {
		t.Fatal("locked identity replaced")
	}
	store.err = nil
	store.data = []byte("corrupt")
	if _, err := s.loadIdentity(true); err == nil || store.writes != 0 {
		t.Fatal("corrupt identity replaced")
	}
}

func TestBillingRoundTripAndOfflineLease(t *testing.T) {
	s, key := fixture(t)
	id, err := s.loadIdentity(true)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		stamp, _ := strconv.ParseInt(r.Header.Get("x-remocode-device-timestamp"), 10, 64)
		hash := sha256.Sum256(canonical(r.URL.Path, stamp, r.Header.Get("x-remocode-device-nonce"), body))
		sig, e := base64.StdEncoding.DecodeString(r.Header.Get("x-remocode-device-signature"))
		if e != nil || len(sig) != 64 || !ecdsa.Verify(&id.key.PublicKey, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			t.Error("invalid request signature")
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("x-remocode-billing-build") != "remocode-billing-environment:live" {
			t.Error("wrong billing environment")
		}
		switch r.URL.Path {
		case "/v1/devices/register":
			io.WriteString(w, "{}")
		case "/v1/entitlements/verify":
			b, signature := signed(t, key, active(id.id))
			w.Header().Set("x-remocode-entitlement-signature", signature)
			w.Write(b)
		default:
			t.Errorf("unexpected billing action %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	s.base = srv.URL
	status, err := s.Refresh(context.Background())
	if err != nil || !status.ProActive(s.now()) {
		t.Fatalf("refresh: %+v %v", status, err)
	}
	if calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
	if err := s.RequirePro(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal("valid lease was not reused")
	}
	info, err := os.Stat(filepath.Join(s.dir, cacheFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("cache permissions %o", info.Mode().Perm())
	}
	s.now = func() time.Time { return time.Unix(2000000300, 0) }
	if _, err := s.Cached(); err == nil {
		t.Fatal("expired offline lease accepted")
	}
}

func TestDeviceIdentityRemainsStable(t *testing.T) {
	s, _ := fixture(t)
	one, err := s.loadIdentity(true)
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.loadIdentity(false)
	if err != nil {
		t.Fatal(err)
	}
	if one.id != two.id || len(one.id) != 64 {
		t.Fatal("device identity changed")
	}
	var stored map[string]any
	json.Unmarshal(s.store.(*memoryStore).data, &stored)
	if stored["privateKeyPkcs8Base64"] == nil {
		t.Fatal("stored signing key is missing")
	}
}

func TestProLeaseDoesNotWaitForBillingRefresh(t *testing.T) {
	s, key := fixture(t)
	id, err := s.loadIdentity(true)
	if err != nil {
		t.Fatal(err)
	}
	payload, signature := signed(t, key, active(id.id))
	cache, err := json.Marshal(signedCache{1, id.id, base64.StdEncoding.EncodeToString(payload), signature, s.now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, cacheFile), cache, 0600); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	unblock := func() { released.Do(func() { close(release) }) }
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer offline.Close()
	s.base = offline.URL
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		s.Refresh(context.Background())
	}()
	<-started
	checked := make(chan error, 1)
	go func() { checked <- s.RequirePro(context.Background()) }()
	defer func() { unblock(); <-refreshed }()
	select {
	case err := <-checked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		// Release and join both goroutines even on the broken implementation.
		unblock()
		<-checked
		t.Fatal("valid Pro lease waited for an unrelated billing refresh")
	}
}

type accountSessions struct {
	mu      sync.Mutex
	current remocodeaccount.Session
}

func (a *accountSessions) LocalSession() (remocodeaccount.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current.AccountID == "" {
		return remocodeaccount.Session{}, remocodeaccount.ErrSignInRequired
	}
	return a.current, nil
}
func (a *accountSessions) RequireSession(context.Context) (remocodeaccount.Session, error) {
	return a.LocalSession()
}
func (a *accountSessions) set(account, installation string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.current = remocodeaccount.Session{AccountID: account, InstallationID: installation}
}

// accountSessionStub stands in for the desktop account client. It reproduces
// the states the entitlement layer must survive: a confirmed session, a
// session whose rotated credential still awaits its identity check, and a
// session the account service refused.
type accountSessionStub struct {
	mu         sync.Mutex
	session    remocodeaccount.Session
	localErr   error
	requireErr error
}

func (a *accountSessionStub) LocalSession() (remocodeaccount.Session, error) {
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

func (a *accountSessionStub) RequireSession(context.Context) (remocodeaccount.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.requireErr != nil {
		return remocodeaccount.Session{}, a.requireErr
	}
	if a.session.AccountID == "" {
		return remocodeaccount.Session{}, remocodeaccount.ErrSignInRequired
	}
	// The account service confirmed the identity, so the local session is
	// usable again.
	a.localErr = nil
	return a.session, nil
}

// signIn makes the stub report a confirmed session for an account.
func (a *accountSessionStub) signIn(account, install string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.session = remocodeaccount.Session{AccountID: account, InstallationID: install}
	a.localErr, a.requireErr = nil, nil
}

// setSessionErrors makes the stub report a failing local session and a
// failing session refresh.
func (a *accountSessionStub) setSessionErrors(local, require error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.localErr, a.requireErr = local, require
}

// setRequireError changes only what a session refresh reports.
func (a *accountSessionStub) setRequireError(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requireErr = err
}

// recover makes the account service confirm the session again, so the local
// session becomes usable.
func (a *accountSessionStub) recover() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.localErr, a.requireErr = nil, nil
}

type accountKeys struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *accountKeys) Read(service, account string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[service+"/"+account]
	if !ok {
		return nil, securestore.ErrNotFound
	}
	return append([]byte(nil), value...), nil
}
func (m *accountKeys) Write(service, account string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = make(map[string][]byte)
	}
	m.values[service+"/"+account] = append([]byte(nil), value...)
	return nil
}
func (m *accountKeys) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, service+"/"+account)
	return nil
}

func keepAccountLease(t *testing.T, s *Service, key *ecdsa.PrivateKey) string {
	t.Helper()
	scoped, _, err := s.scope(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := scoped.loadIdentity(true)
	if err != nil {
		t.Fatal(err)
	}
	payload, signature := signed(t, key, active(id.id))
	cache, err := json.Marshal(signedCache{1, id.id, base64.StdEncoding.EncodeToString(payload), signature, s.now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(scoped.dir, cacheFile), cache); err != nil {
		t.Fatal(err)
	}
	return id.id
}

func TestAccountSessionMustBeVerifiedBeforeSubscriptionGrant(t *testing.T) {
	for _, sessionErr := range []error{remocodeaccount.ErrSessionExpired, remocodeaccount.ErrSignInRequired} {
		t.Run(sessionErr.Error(), func(t *testing.T) {
			s, key := fixture(t)
			s.store = &accountKeys{}
			sessions := &accountSessionStub{}
			sessions.signIn("account-A", "installation-A")
			s.account = sessions
			device := keepAccountLease(t, s, key)
			sessions.setSessionErrors(sessionErr, sessionErr)
			status, err := s.Cached()
			if err == nil || status.CanUseProxy || status.DeviceID != "" || status.ExpiresAt != nil {
				t.Fatalf("unverified session exposed subscription: %+v %v", status, err)
			}
			if err := s.RequirePro(context.Background()); !errors.Is(err, ErrProRequired) {
				t.Fatalf("unverified session received Pro: %v", err)
			}
			sessions.recover()
			status, err = s.Cached()
			if err != nil || !status.CanUseProxy || status.DeviceID != device {
				t.Fatalf("verified session lost its valid signed lease: %+v %v", status, err)
			}
		})
	}
}

func TestAccountSignOutStopsSubscriptionInEveryProcess(t *testing.T) {
	s, key := fixture(t)
	s.store = &accountKeys{}
	sessions := &accountSessions{}
	sessions.set("account-A", "installation-A")
	s.account = sessions
	var requests atomic.Int32
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(503)
	}))
	defer offline.Close()
	s.base = offline.URL
	device := keepAccountLease(t, s, key)
	if err := s.RequirePro(context.Background()); err != nil {
		t.Fatal(err)
	}
	status, err := s.Cached()
	if err != nil || status.AccountID != "account-A" || status.DeviceID != device {
		t.Fatalf("initial status: %+v %v", status, err)
	}

	// A second process reads the same credential store and account cache.
	other := New(s.dir, s.version, s.store)
	other.account, other.verifyKey, other.now, other.base = sessions, s.verifyKey, s.now, s.base
	if err := other.RequirePro(context.Background()); err != nil {
		t.Fatal(err)
	}
	sessions.set("", "")
	for _, process := range []*Service{s, other} {
		if err := process.RequirePro(context.Background()); !errors.Is(err, ErrProRequired) {
			t.Fatalf("signed-out process kept Pro: %v", err)
		}
		status, err := process.Cached()
		if err == nil || status.CanUseProxy || status.DeviceID != "" || status.ExpiresAt != nil || status.AccountID != "" || status.State != "signedOut" {
			t.Fatalf("signed-out status leaked subscription: %+v %v", status, err)
		}
	}
	for _, call := range []func() error{
		func() error { _, err := s.Refresh(context.Background()); return err },
		func() error { _, err := s.ConfirmTrial(context.Background()); return err },
		func() error { _, err := s.BillingURL(context.Background(), true); return err },
		func() error { _, err := s.BillingURL(context.Background(), false); return err },
	} {
		if err := call(); !errors.Is(err, remocodeaccount.ErrSignInRequired) {
			t.Fatalf("billing ran while signed out: %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("signed-out state reached billing")
	}
	// Signing back into A may reuse A's lease; it never activates a new trial.
	sessions.set("account-A", "installation-A-new")
	if err := other.RequirePro(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAccountSwitchDoesNotInheritPreviousSubscription(t *testing.T) {
	s, key := fixture(t)
	s.store = &accountKeys{}
	sessions := &accountSessions{}
	s.account = sessions
	sessions.set("account-A", "installation-A")
	deviceA := keepAccountLease(t, s, key)
	sessions.set("account-B", "installation-B")
	if status, err := s.Cached(); err == nil || status.CanUseProxy || status.ExpiresAt != nil || status.DeviceID != "" {
		t.Fatalf("B inherited A status: %+v %v", status, err)
	}
	if err := s.RequirePro(context.Background()); !errors.Is(err, ErrProRequired) {
		t.Fatalf("B inherited A permission: %v", err)
	}
	deviceB := keepAccountLease(t, s, key)
	if deviceA == deviceB {
		t.Fatal("accounts share the billing device key")
	}
	sessions.set("account-A", "installation-A")
	status, err := s.Cached()
	if err != nil || status.DeviceID != deviceA || status.AccountID != "account-A" {
		t.Fatalf("A lost its own subscription: %+v %v", status, err)
	}
}

func TestLateBillingResponseCannotReactivateSignedOutAccount(t *testing.T) {
	s, key := fixture(t)
	s.store = &accountKeys{}
	sessions := &accountSessions{}
	s.account = sessions
	sessions.set("account-A", "installation-A")
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/devices/register" {
			io.WriteString(w, "{}")
			return
		}
		close(entered)
		<-release
		payload, signature := signed(t, key, active(r.Header.Get("x-remocode-device-id")))
		w.Header().Set("x-remocode-entitlement-signature", signature)
		w.Write(payload)
	}))
	s.base = upstream.URL
	go func() { _, err := s.Refresh(context.Background()); finished <- err }()
	t.Cleanup(func() { unblock(); upstream.Close() })
	<-entered
	sessions.set("", "")
	unblock()
	if err := <-finished; !errors.Is(err, ErrAccountChanged) {
		t.Fatalf("late response reported success: %v", err)
	}
	if err := s.RequirePro(context.Background()); !errors.Is(err, ErrProRequired) {
		t.Fatal("late billing reactivated Pro")
	}
	sessions.set("account-B", "installation-B")
	if err := s.RequirePro(context.Background()); !errors.Is(err, ErrProRequired) {
		t.Fatal("late A response activated B")
	}
}

// Exercise the actual signed-cache permission, including offline refresh and a
// tampered status.
func TestRequireProSubscriptionStates(t *testing.T) {
	for _, name := range []string{"trial", "paid", "unsubscribed", "subscription expired", "lease expired", "permission missing", "expiry missing", "tampered"} {
		t.Run(name, func(t *testing.T) {
			s, key := fixture(t)
			id, err := s.loadIdentity(true)
			if err != nil {
				t.Fatal(err)
			}
			status := active(id.id)
			allowed := name == "trial" || name == "paid"
			switch name {
			case "trial":
				status.State = "trialActive"
			case "unsubscribed":
				status.State, status.CanUseProxy, status.ExpiresAt = "trialAvailable", false, nil
			case "subscription expired":
				expires := s.now().Unix()
				status.ExpiresAt = &expires
			case "lease expired":
				status.LeaseExpiresAt = s.now().Unix()
			case "permission missing":
				status.CanUseProxy = false
			case "expiry missing":
				status.ExpiresAt = nil
			}
			payload, signature := signed(t, key, status)
			if name == "tampered" {
				payload = []byte(strings.Replace(string(payload), "paidActive", "trialActive", 1))
			}
			cache, err := json.Marshal(signedCache{1, id.id, base64.StdEncoding.EncodeToString(payload), signature, s.now().Unix()})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(s.dir, cacheFile), cache, 0600); err != nil {
				t.Fatal(err)
			}
			var refreshes atomic.Int32
			offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				refreshes.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			t.Cleanup(offline.Close)
			s.base = offline.URL
			err = s.RequirePro(context.Background())
			if allowed && err != nil || !allowed && !errors.Is(err, ErrProRequired) {
				t.Fatalf("%s: allowed=%v, error=%v", name, allowed, err)
			}
			if allowed && refreshes.Load() != 0 {
				t.Fatal("valid signed lease was not used offline")
			}
		})
	}
}
