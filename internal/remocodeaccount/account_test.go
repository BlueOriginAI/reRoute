package remocodeaccount

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/securestore"
)

type fakeStore struct {
	mu    sync.Mutex
	b     []byte
	reads int
}

func (s *fakeStore) Read(string, string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.b == nil {
		return nil, securestore.ErrNotFound
	}
	return append([]byte(nil), s.b...), nil
}
func (s *fakeStore) Write(_, _ string, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b = append([]byte(nil), b...)
	return nil
}
func (s *fakeStore) Delete(string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b = nil
	return nil
}
func config() Config {
	return Config{Base: "https://remocode.cc", Issuer: "https://clerk.remocode.cc", ClientID: "fixture-reroute", Audience: "https://remocode.cc/account/api/desktop", Callback: "http://127.0.0.1:48125/reroute/callback", Scopes: "email profile offline_access"}
}
func TestProductionNotImpersonatingRebrowser(t *testing.T) {
	if !Production().valid() || Production().ClientID != "2IRDVC2X8BOXqIYg" {
		t.Fatal("dedicated reRoute client is not configured")
	}
	s := &fakeStore{}
	c := New(Config{}, s)
	if status := c.Status(context.Background()); status.Ready || status.State != "notConfigured" {
		t.Fatalf("%+v", status)
	}
	if _, err := c.Start(context.Background()); err != ErrNotConfigured {
		t.Fatal(err)
	}
	if s.reads != 0 {
		t.Fatal("unconfigured account accessed credentials")
	}
	cfg := config()
	cfg.ClientID = "JKlymHmgY2g0XAsD"
	if cfg.valid() {
		t.Fatal("reBrowser client accepted as reRoute")
	}
}
func TestDesktopV2AuthorizeContract(t *testing.T) {
	c := New(config(), &fakeStore{})
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	state := "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"
	raw := c.authorizeURL(state, verifier, 48125, "/reroute/callback")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "remocode.cc" || u.Path != "/authorize/" {
		t.Fatalf("unexpected authorize URL: %s", raw)
	}
	want := map[string]string{
		"app":           "reroute",
		"challenge":     "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		"state":         state,
		"port":          "48125",
		"callback_path": "/reroute/callback",
	}
	q := u.Query()
	if len(q) != len(want) {
		t.Fatalf("unexpected query params: %v", q)
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Fatalf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	if strings.Contains(raw, verifier) {
		t.Fatal("authorize URL leaked PKCE verifier")
	}
}
func TestStatusCannotSerializeCredentials(t *testing.T) {
	b, err := json.Marshal(Status{Ready: true, State: "signedIn", Account: &Account{Email: "fixture@example.invalid"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"accessToken", "refreshToken", "verifier"} {
		if strings.Contains(string(b), field) {
			t.Fatal(field)
		}
	}
}

func TestAccessTokenValidation(t *testing.T) {
	store := &fakeStore{}
	c := New(config(), store)
	now := time.Unix(1700000000, 0)
	c.now = func() time.Time { return now }

	if _, _, err := c.AccessToken(context.Background()); err != ErrSignInRequired {
		t.Fatalf("signed out err = %v, want ErrSignInRequired", err)
	}

	raw, _ := json.Marshal(tokens{
		Access:         "access-tok-1",
		Refresh:        "refresh-tok-1",
		ExpiresIn:      3600,
		ExpiresAt:      now.Add(time.Hour).Unix(),
		AccountID:      "acct-1",
		InstallationID: "inst-1",
	})
	_ = store.Write(service, credential, raw)
	tok, sess, err := c.AccessToken(context.Background())
	if err != nil || tok != "access-tok-1" || sess.AccountID != "acct-1" || sess.InstallationID != "inst-1" {
		t.Fatalf("valid AccessToken = (%q, %+v, %v)", tok, sess, err)
	}

	unvalidated, _ := json.Marshal(tokens{
		Access:          "access-tok-2",
		Refresh:         "refresh-tok-2",
		ExpiresIn:       3600,
		ExpiresAt:       now.Add(time.Hour).Unix(),
		AccountID:       "acct-1",
		InstallationID:  "inst-1",
		NeedsValidation: true,
	})
	_ = store.Write(service, credential, unvalidated)
	if _, _, err := c.AccessToken(context.Background()); err == nil {
		t.Fatal("AccessToken succeeded with NeedsValidation=true")
	}
}

func TestWebSSOAuthorizeURLAndExchange(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	state := "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"
	cb := "https://reroute.example.com/_reroute/sso/callback"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/account/api/web-sso/exchange" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Origin") != "" {
			t.Fatalf("web-sso exchange must not send Origin header, got %q", r.Header.Get("Origin"))
		}
		var in map[string]string
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Fatal(err)
		}
		if in["app"] != "reroute-web" || in["code"] != "rcws_fixture_code" || in["verifier"] != verifier || in["callbackUrl"] != cb {
			t.Fatalf("unexpected exchange payload: %+v", in)
		}
		_ = json.NewEncoder(w).Encode(WebSSOIdentity{
			AccountID:    "acc_123",
			Email:        "owner@example.com",
			DisplayName:  "Owner",
			AuthorizedAt: 1700000000000,
		})
	}))
	defer srv.Close()

	cfg := config()
	c := New(cfg, &fakeStore{})
	u, err := url.Parse(c.WebSSOAuthorizeURL(state, verifier, cb))
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("app") != "reroute-web" || u.Query().Get("callback_url") != cb || u.Query().Get("state") != state {
		t.Fatalf("unexpected WebSSOAuthorizeURL: %s", u)
	}
	if strings.Contains(u.String(), verifier) {
		t.Fatal("WebSSOAuthorizeURL leaked verifier")
	}

	c.config.Base = srv.URL
	id, err := c.ExchangeWebSSO(context.Background(), "rcws_fixture_code", verifier, cb)
	if err != nil {
		t.Fatal(err)
	}
	if id.AccountID != "acc_123" || id.Email != "owner@example.com" {
		t.Fatalf("unexpected identity: %+v", id)
	}
}

func TestStoredAccountAndWebAccountFlow(t *testing.T) {
	store := &fakeStore{}
	c := New(config(), store)
	if id, email, ok := c.StoredAccount(); ok || id != "" || email != "" {
		t.Fatalf("expected empty stored account, got %q %q %v", id, email, ok)
	}

	cb := "https://reroute.example.com/_reroute/account/callback"
	var completed bool
	authURL, nonce, err := c.StartWeb(context.Background(), cb, func() { completed = true })
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if parsed.Query().Get("app") != "reroute" || parsed.Query().Get("callback_url") != cb || state == "" || nonce == "" {
		t.Fatalf("unexpected StartWeb URL: %s", authURL)
	}

	// Wrong webNonce cookie is rejected without consuming pending flow
	rec := httptest.NewRecorder()
	c.HandleWebCallback(rec, httptest.NewRequest("GET", "/_reroute/account/callback?code=rcc2_abc&state="+state, nil), "wrong-nonce", "/?view=settings&tab=account")
	if rec.Code != 400 {
		t.Fatalf("expected 400 for wrong webNonce, got %d", rec.Code)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/account/api/desktop/v2/exchange" {
			t.Fatalf("unexpected exchange path: %s", r.URL.Path)
		}
		if r.Header.Get("Origin") != "https://remocode.cc" {
			t.Fatalf("missing desktop Origin: %q", r.Header.Get("Origin"))
		}
		_ = json.NewEncoder(w).Encode(tokens{
			Access:         "rcd2.fixture",
			Refresh:        "rcr2_fixture",
			ExpiresIn:      3600,
			AccountID:      "acc_web_1",
			InstallationID: "inst_web_1",
			Account:        Account{DisplayName: "Web User", Email: "web@example.com"},
		})
	}))
	defer srv.Close()

	c.config.Base = srv.URL
	rec = httptest.NewRecorder()
	c.HandleWebCallback(rec, httptest.NewRequest("GET", "/_reroute/account/callback?code=rcc2_abc&state="+state, nil), nonce, "/?view=settings&tab=account")
	if rec.Code != 200 || !completed {
		t.Fatalf("expected 200 and completed callback, got %d completed=%v body=%s", rec.Code, completed, rec.Body.String())
	}

	c.config.Base = "https://remocode.cc"
	id, email, ok := c.StoredAccount()
	if !ok || id != "acc_web_1" || email != "web@example.com" {
		t.Fatalf("StoredAccount = (%q, %q, %v)", id, email, ok)
	}
}
