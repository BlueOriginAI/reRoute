package entitlement

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/remocode/reroute/internal/remocodeaccount"
)

type webBillingAccount struct {
	accountSessionStub
	key    *ecdsa.PrivateKey
	t      *testing.T
	calls  int
	trials int
	err    error
	mutate func(*Status)
}

func (a *webBillingAccount) Entitlement(_ context.Context, device string, trial bool) ([]byte, string, error) {
	a.calls++
	if trial {
		a.trials++
	}
	if a.err != nil {
		return nil, "", a.err
	}
	v := active(device)
	v.Product = "reroute"
	v.AccountID = a.session.AccountID
	v.Mode = "live"
	if trial {
		v.State = "trialActive"
	}
	if a.mutate != nil {
		a.mutate(&v)
	}
	raw, sig := signed(a.t, a.key, v)
	return raw, sig, nil
}
func TestWebPurchaseRefreshesAccountSignedLease(t *testing.T) {
	s, key := fixture(t)
	account := &webBillingAccount{key: key, t: t}
	account.signIn("account-a", "installation-a")
	s.account = account
	s.client.Transport = roundTripFailure{}
	before, err := s.Cached()
	if !errors.Is(err, ErrNotCached) || before.State != "unavailable" || before.CanUseProxy || account.calls != 0 {
		t.Fatalf("new account must prompt for refresh without granting Pro or making requests: %+v %v", before, err)
	}
	if store := s.store.(*memoryStore); store.writes != 0 {
		t.Fatal("status poll created a device identity")
	}
	got, err := s.Refresh(context.Background())
	if err != nil || !got.ProActive(s.now()) || got.AccountID != "account-a" {
		t.Fatalf("web purchase not granted by signed account lease: %+v %v", got, err)
	}
	cached, err := s.Cached()
	if err != nil || cached.AccountID != got.AccountID || !cached.ProActive(s.now()) {
		t.Fatalf("refresh did not persist the signed account lease: %+v %v", cached, err)
	}
	if err := s.RequirePro(context.Background()); err != nil {
		t.Fatal(err)
	}
	if account.calls != 1 {
		t.Fatalf("valid cached account lease should avoid another request: %d", account.calls)
	}
	account.signIn("account-b", "installation-b")
	if got, err := s.Cached(); err == nil && got.ProActive(s.now()) {
		t.Fatal("another account used purchased account lease")
	}
}

func TestAccountStatusAutomaticallyCachesFirstLease(t *testing.T) {
	s, key := fixture(t)
	s.store = &accountKeys{}
	account := &webBillingAccount{key: key, t: t}
	account.signIn("account-a", "installation-a")
	s.account = account
	s.client.Transport = roundTripFailure{}
	type result struct {
		status Status
		err    error
	}
	results := make(chan result, 8)
	for range 8 {
		go func() {
			status, err := s.Status(context.Background())
			results <- result{status, err}
		}()
	}
	for range 8 {
		r := <-results
		if r.err != nil || r.status.AccountID != "account-a" || !r.status.ProActive(s.now()) {
			t.Errorf("first status did not automatically fetch a signed lease: %+v %v", r.status, r.err)
		}
	}
	if account.calls != 1 || account.trials != 0 {
		t.Fatalf("concurrent reads must fetch once without activating trial: calls=%d trials=%d", account.calls, account.trials)
	}
	account.signIn("account-b", "installation-b")
	status, err := s.Status(context.Background())
	if err != nil || status.AccountID != "account-b" || account.calls != 2 {
		t.Fatalf("new account did not fetch its own lease: %+v %v calls=%d", status, err, account.calls)
	}
	cached, err := s.Cached()
	if err != nil || !cached.ProActive(s.now()) || cached.DeviceID != status.DeviceID {
		t.Fatalf("automatically fetched lease was not cached: %+v %v", cached, err)
	}
	account.signIn("account-a", "installation-a")
	if _, err := s.Status(context.Background()); err != nil || account.calls != 2 {
		t.Fatalf("existing account cache was not reused: calls=%d err=%v", account.calls, err)
	}
}

func TestAccountStatusRevalidatesExpiredSession(t *testing.T) {
	s, key := fixture(t)
	account := &webBillingAccount{key: key, t: t}
	account.signIn("account-a", "installation-a")
	account.setSessionErrors(remocodeaccount.ErrSessionExpired, nil)
	s.account = account
	status, err := s.Status(context.Background())
	if err != nil || !status.ProActive(s.now()) || account.calls != 1 {
		t.Fatalf("revalidated account did not fetch its first lease: %+v %v calls=%d", status, err, account.calls)
	}
}

func TestAccountStatusFetchFailureAndSessionChanges(t *testing.T) {
	for _, name := range []string{"signed out", "offline", "account changed", "canceled", "expired session"} {
		t.Run(name, func(t *testing.T) {
			s, key := fixture(t)
			account := &webBillingAccount{key: key, t: t}
			account.signIn("account-a", "installation-a")
			s.account = account
			ctx := context.Background()
			switch name {
			case "signed out":
				account.setSessionErrors(remocodeaccount.ErrSignInRequired, remocodeaccount.ErrSignInRequired)
			case "offline":
				account.err = errors.New("service offline")
			case "account changed":
				account.mutate = func(*Status) { account.signIn("account-b", "installation-b") }
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "expired session":
				account.setSessionErrors(remocodeaccount.ErrSessionExpired, remocodeaccount.ErrSessionExpired)
			}
			status, err := s.Status(ctx)
			if err == nil || status.ProActive(s.now()) {
				t.Fatalf("failed or changed session returned valid status: %+v %v", status, err)
			}
			if account.trials != 0 || ((name == "signed out" || name == "canceled" || name == "expired session") && account.calls != 0) {
				t.Fatalf("unexpected billing action: calls=%d trials=%d", account.calls, account.trials)
			}
			if name == "offline" {
				if _, err := s.Cached(); !errors.Is(err, ErrNotCached) {
					t.Fatalf("failed fetch wrote a cache: %v", err)
				}
				account.err = nil
				if status, err := s.Status(ctx); err != nil || !status.ProActive(s.now()) {
					t.Fatalf("failed fetch could not be retried: %+v %v", status, err)
				}
			}
		})
	}
}

func TestMissingCacheIsDistinctFromUnreadableOrCorruptCache(t *testing.T) {
	s, _ := fixture(t)
	if status, err := s.Cached(); !errors.Is(err, ErrNotCached) || status.CanUseProxy {
		t.Fatalf("missing cache must remain unavailable: %+v %v", status, err)
	}
	path := filepath.Join(s.dir, cacheFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cached(); err == nil || errors.Is(err, ErrNotCached) {
		t.Fatalf("unreadable cache was treated as missing: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.loadIdentity(true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if status, err := s.Cached(); err == nil || errors.Is(err, ErrNotCached) || status.CanUseProxy {
		t.Fatalf("corrupt cache was treated as missing or granted Pro: %+v %v", status, err)
	}
}

func TestSandboxPurchaseRequiresServerSignedAccountException(t *testing.T) {
	s, key := fixture(t)
	account := &webBillingAccount{key: key, t: t}
	account.signIn("sandbox-account", "installation")
	account.mutate = func(v *Status) { v.Mode, v.SandboxAccount = "test", true }
	s.account = account
	s.client.Transport = roundTripFailure{}
	got, err := s.Refresh(context.Background())
	if err != nil || !got.ProActive(s.now()) || got.Mode != "test" || !got.SandboxAccount {
		t.Fatalf("server-authorized sandbox purchase rejected: %+v %v", got, err)
	}
	if err := s.RequirePro(context.Background()); err != nil {
		t.Fatal(err)
	}
	account.signIn("other-account", "other-installation")
	if cached, err := s.Cached(); err == nil && cached.ProActive(s.now()) {
		t.Fatal("another account reused sandbox purchase")
	}

	scope, _, err := s.scope(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	v := active("device")
	v.Product, v.AccountID, v.Mode = "reroute", "other-account", "test"
	raw, sig := signed(t, key, v)
	v.SandboxAccount = true
	modified, _ := json.Marshal(v)
	if _, err := scope.verify(modified, sig, "device"); err == nil {
		t.Fatal("unsigned sandbox exception accepted")
	}
	if _, err := scope.verify(raw, sig, "device"); err == nil {
		t.Fatal("test lease without signed exception accepted")
	}
}

type roundTripFailure struct{}

func (roundTripFailure) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("legacy device billing must not run for account-owned web subscriptions")
}
func TestAccountLeaseRejectsForeignProductAccountAndMode(t *testing.T) {
	for _, name := range []string{"product", "old reroute", "account", "mode", "legacy", "sandbox product", "sandbox account", "sandbox mode"} {
		t.Run(name, func(t *testing.T) {
			s, key := fixture(t)
			account := &webBillingAccount{key: key, t: t}
			account.signIn("account-a", "installation")
			account.mutate = func(v *Status) {
				switch name {
				case "product":
					v.Product = "remocode-remote"
				case "old reroute":
					v.Product = "remocode-bar"
				case "account":
					v.AccountID = "other"
				case "mode":
					v.Mode = "test"
				case "legacy":
					v.Product = ""
					v.AccountID = ""
					v.Mode = ""
				case "sandbox product":
					v.Mode, v.SandboxAccount, v.Product = "test", true, "remocode-remote"
				case "sandbox account":
					v.Mode, v.SandboxAccount, v.AccountID = "test", true, "other"
				case "sandbox mode":
					v.Mode, v.SandboxAccount = "unknown", true
				}
			}
			s.account = account
			if _, err := s.Refresh(context.Background()); err == nil {
				t.Fatal("foreign or legacy signed payload accepted as account entitlement")
			}
		})
	}
}

func TestAccountRemoteTunnelRequiresCurrentPro(t *testing.T) {
	for _, state := range []string{"paidActive", "trialActive", "trialAvailable", "expired", "offline", "signedOut"} {
		t.Run(state, func(t *testing.T) {
			s, key := fixture(t)
			account := &webBillingAccount{key: key, t: t}
			account.signIn("account-a", "installation-a")
			s.account = account
			account.mutate = func(v *Status) {
				v.State = state
				if state == "trialAvailable" || state == "expired" {
					v.CanUseProxy = false
				}
			}
			if state == "offline" {
				account.err = errors.New("offline")
			}
			if state == "signedOut" {
				account.setSessionErrors(remocodeaccount.ErrSignInRequired, remocodeaccount.ErrSignInRequired)
			}
			err := s.RequireRemoteTunnel(context.Background())
			allowed := state == "paidActive" || state == "trialActive"
			if allowed && err != nil || !allowed && !errors.Is(err, ErrProRequired) {
				t.Fatalf("%s: %v", state, err)
			}
			wantVerifyErr := state == "offline"
			if errors.Is(err, ErrVerificationFailed) != wantVerifyErr {
				t.Fatalf("%s: ErrVerificationFailed = %v, want %v (err=%v)", state, errors.Is(err, ErrVerificationFailed), wantVerifyErr, err)
			}
			if account.trials != 0 {
				t.Fatal("remote tunnel check activated trial")
			}
		})
	}
}

func TestRequireRemoteTunnelMarksVerificationFailure(t *testing.T) {
	s, key := fixture(t)
	account := &webBillingAccount{key: key, t: t}
	account.signIn("account-a", "installation-a")
	s.account = account

	// Expired local session failing to refresh offline must report ErrVerificationFailed
	// while still satisfying ErrProRequired.
	account.setSessionErrors(remocodeaccount.ErrSessionExpired, remocodeaccount.ErrSessionExpired)
	err := s.RequireRemoteTunnel(context.Background())
	if !errors.Is(err, ErrProRequired) || !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("offline expired session = %v, want ErrProRequired + ErrVerificationFailed", err)
	}

	// Signed-out session must NOT be treated as a transient verification failure.
	account.setSessionErrors(remocodeaccount.ErrSignInRequired, remocodeaccount.ErrSignInRequired)
	err = s.RequireRemoteTunnel(context.Background())
	if !errors.Is(err, ErrProRequired) || errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("signed-out session = %v, want ErrProRequired without ErrVerificationFailed", err)
	}
}
