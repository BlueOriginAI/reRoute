// Package remocodeaccount 实现桌面账户协议，并为 Go 授权链提供共享账户会话。
package remocodeaccount

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/remocode/reroute/internal/appdir"
	"github.com/remocode/reroute/internal/securestore"
)

const service = "com.remocode.reroute.saas"
const credential = "desktop-session-v1"
const (
	desktopV1Prefix = "/account/api/reroute/desktop"
	desktopV2Prefix = "/account/api/desktop/v2"
	v2RefreshPrefix = "rcr2_"
)

var ErrNotConfigured = errors.New("reRoute desktop OAuth registration is not configured")
var ErrSignInRequired = errors.New("reRoute account sign-in is required")
var ErrSessionExpired = errors.New("reRoute account session has expired")

var desktopOnce sync.Once
var desktop *Client

// Desktop is the account client shared by the GUI and subscription checks.
func Desktop() *Client {
	desktopOnce.Do(func() {
		desktop = New(Production(), securestore.File{Dir: filepath.Join(appdir.Config(), "account-private")})
	})
	return desktop
}

// Session identifies a local account authorization without exposing tokens.
type Session struct {
	AccountID      string
	InstallationID string
}

type Config struct {
	Base     string
	Issuer   string
	ClientID string
	Audience string
	Callback string
	Scopes   string
}

// Production is the dedicated public reRoute client, not another product's client.
func Production() Config {
	return Config{Base: "https://remocode.cc", Issuer: "https://clerk.remocode.cc", ClientID: "2IRDVC2X8BOXqIYg", Audience: "https://remocode.cc/account/api/desktop", Callback: "http://127.0.0.1:48125/reroute/callback", Scopes: "email profile offline_access"}
}

func (c Config) valid() bool {
	callback, err := url.Parse(c.Callback)
	return err == nil && c.Base == "https://remocode.cc" && c.Issuer == "https://clerk.remocode.cc" && c.ClientID != "" && c.ClientID != "JKlymHmgY2g0XAsD" && c.Audience == "https://remocode.cc/account/api/desktop" && c.Scopes == "email profile offline_access" && callback.Scheme == "http" && callback.Hostname() == "127.0.0.1" && callback.Port() != "" && callback.User == nil && callback.RawQuery == "" && callback.Fragment == "" && callback.Path == "/reroute/callback"
}

type Account struct {
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
}
type Status struct {
	Ready          bool     `json:"ready"`
	State          string   `json:"state"`
	AccountID      string   `json:"accountId,omitempty"`
	Account        *Account `json:"account,omitempty"`
	InstallationID string   `json:"installationId,omitempty"`
	Message        string   `json:"message,omitempty"`
	CanSignOut     bool     `json:"canSignOut,omitempty"`
}
type tokens struct {
	Access          string  `json:"accessToken"`
	Refresh         string  `json:"refreshToken"`
	ExpiresIn       int64   `json:"expiresIn"`
	ExpiresAt       int64   `json:"expiresAt"`
	AccountID       string  `json:"accountId"`
	Account         Account `json:"account"`
	InstallationID  string  `json:"installationId"`
	NeedsValidation bool    `json:"needsValidation,omitempty"`
}
type flow struct {
	Verifier         string
	AuthorizationURL string
	callbackHost     string
	callbackURL      string
	webNonce         string
	state            string
	expires          time.Time
	done             chan struct{}
	complete         func()
}
type Client struct {
	credentialMu sync.Mutex
	mu           sync.Mutex
	config       Config
	store        securestore.Store
	http         *http.Client
	now          func() time.Time
	pending      *flow
	listener     net.Listener
	server       *http.Server
	lastError    string
}

func New(config Config, store securestore.Store) *Client {
	return &Client{config: config, store: store, now: time.Now, http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func randomString() string {
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

type accountHTTPError struct{ status int }

func (e *accountHTTPError) Error() string {
	return fmt.Sprintf("account service returned HTTP %d", e.status)
}
func identityRejected(err error) bool {
	var httpErr *accountHTTPError
	return errors.As(err, &httpErr) && (httpErr.status == http.StatusUnauthorized || httpErr.status == http.StatusForbidden)
}

func pkceChallenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// WebSSOIdentity is the verified RemoSaaS identity returned by web-sso exchange.
type WebSSOIdentity struct {
	AccountID    string `json:"accountId"`
	Email        string `json:"email"`
	DisplayName  string `json:"displayName"`
	AuthorizedAt int64  `json:"authorizedAt"`
}

func (c *Client) authorizeURL(state, verifier string, port int, callbackPath string) string {
	q := url.Values{
		"app":           {"reroute"},
		"challenge":     {pkceChallenge(verifier)},
		"state":         {state},
		"port":          {strconv.Itoa(port)},
		"callback_path": {callbackPath},
	}
	return c.config.Base + "/authorize/?" + q.Encode()
}

// WebAuthorizeURL builds the first-party RemoSaaS authorization URL that
// redirects back to a web-hosted reRoute account callback.
func (c *Client) WebAuthorizeURL(state, verifier, callbackURL string) string {
	return c.authorizeCallbackURL("reroute", state, verifier, callbackURL)
}

// WebSSOAuthorizeURL builds the first-party RemoSaaS Web SSO URL for signing
// into reRoute web's access gate.
func (c *Client) WebSSOAuthorizeURL(state, verifier, callbackURL string) string {
	return c.authorizeCallbackURL("reroute-web", state, verifier, callbackURL)
}

func (c *Client) authorizeCallbackURL(app, state, verifier, callbackURL string) string {
	base := strings.TrimRight(c.config.Base, "/")
	if base == "" {
		base = "https://remocode.cc"
	}
	q := url.Values{
		"app":          {app},
		"challenge":    {pkceChallenge(verifier)},
		"state":        {state},
		"callback_url": {callbackURL},
	}
	return base + "/authorize/?" + q.Encode()
}

// StoredAccount returns the account ID and email stored locally without
// making network calls.
func (c *Client) StoredAccount() (accountID, email string, ok bool) {
	if !c.config.valid() {
		return "", "", false
	}
	t, err := c.read()
	if err != nil || t.AccountID == "" {
		return "", "", false
	}
	return t.AccountID, t.Account.Email, true
}

// ExchangeWebSSO exchanges a single-use PKCE Web SSO code for a verified
// RemoSaaS account identity.
func (c *Client) ExchangeWebSSO(ctx context.Context, code, verifier, callbackURL string) (WebSSOIdentity, error) {
	base := strings.TrimRight(c.config.Base, "/")
	if base == "" {
		base = "https://remocode.cc"
	}
	var out WebSSOIdentity
	err := c.requestRaw(ctx, base+"/account/api/web-sso/exchange", map[string]string{
		"app":         "reroute-web",
		"code":        code,
		"verifier":    verifier,
		"callbackUrl": callbackURL,
	}, "", false, &out)
	if err != nil {
		return WebSSOIdentity{}, err
	}
	if out.AccountID == "" || out.Email == "" {
		return WebSSOIdentity{}, errors.New("invalid account response")
	}
	return out, nil
}

func (c *Client) request(ctx context.Context, path string, input any, access string, out any) error {
	return c.requestAt(ctx, desktopV1Prefix, path, input, access, out)
}

func (c *Client) requestV2(ctx context.Context, path string, input any, access string, out any) error {
	return c.requestAt(ctx, desktopV2Prefix, path, input, access, out)
}

func (c *Client) requestAt(ctx context.Context, prefix, path string, input any, access string, out any) error {
	return c.requestRaw(ctx, c.config.Base+prefix+path, input, access, true, out)
}

func (c *Client) requestRaw(ctx context.Context, endpoint string, input any, access string, sendOrigin bool, out any) error {
	method := http.MethodGet
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	if sendOrigin {
		req.Header.Set("Origin", "https://remocode.cc")
	}
	req.Header.Set("Content-Type", "application/json")
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("account service could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &accountHTTPError{status: resp.StatusCode}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (128<<10)+1))
	if err != nil || len(b) > 128<<10 {
		return errors.New("invalid account response")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("invalid account response")
	}
	return nil
}
func (c *Client) read() (tokens, error) {
	c.credentialMu.Lock()
	defer c.credentialMu.Unlock()
	return c.readStored()
}
func (c *Client) readStored() (tokens, error) {
	b, err := c.store.Read(service, credential)
	if err != nil {
		return tokens{}, err
	}
	var t tokens
	if json.Unmarshal(b, &t) != nil || !validTokens(t) || t.ExpiresAt <= 0 {
		return tokens{}, errors.New("invalid stored account credentials")
	}
	return t, nil
}
func validTokens(t tokens) bool {
	return t.Access != "" && t.Refresh != "" && len(t.Access) <= 16384 && len(t.Refresh) <= 16384 && t.AccountID != "" && t.InstallationID != "" && t.ExpiresIn > 0 && t.ExpiresIn <= 7*86400
}
func (c *Client) keep(t tokens) error {
	t.ExpiresAt = c.now().Unix() + t.ExpiresIn
	return c.replaceCredentials(tokens{}, &t)
}

// Entitlement retrieves a signed account subscription lease. Billing navigation
// uses the website and never calls this method.
func (c *Client) Entitlement(ctx context.Context, deviceID string, trial bool) ([]byte, string, error) {
	session, err := c.RequireSession(ctx)
	if err != nil {
		return nil, "", err
	}
	t, err := c.read()
	if err != nil {
		return nil, "", err
	}
	if t.AccountID != session.AccountID || t.InstallationID != session.InstallationID || t.NeedsValidation || t.ExpiresAt <= c.now().Unix() {
		return nil, "", ErrSessionExpired
	}
	path := "/entitlement"
	if trial {
		path = "/trial"
	}
	body, _ := json.Marshal(map[string]string{"deviceId": deviceID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.Base+"/account/api/reroute/desktop"+path, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Origin", "https://remocode.cc")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.Access)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", errors.New("account service could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", &accountHTTPError{status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return nil, "", errors.New("invalid signed account entitlement")
	}
	return raw, resp.Header.Get("x-remocode-entitlement-signature"), nil
}

// AccessToken returns a validated OAuth access token and bound session for
// authenticated account services such as the remote tunnel control plane.
func (c *Client) AccessToken(ctx context.Context) (string, Session, error) {
	session, err := c.RequireSession(ctx)
	if err != nil {
		return "", Session{}, err
	}
	t, err := c.read()
	if err != nil {
		return "", Session{}, err
	}
	if t.AccountID != session.AccountID || t.InstallationID != session.InstallationID || t.NeedsValidation || t.ExpiresAt <= c.now().Unix() {
		return "", Session{}, ErrSessionExpired
	}
	return t.Access, session, nil
}

// LocalSession reads local credentials without refreshing, creating a session,
// or waiting for an account network request.
func (c *Client) LocalSession() (Session, error) {
	if !c.config.valid() {
		return Session{}, ErrNotConfigured
	}
	t, err := c.read()
	if errors.Is(err, securestore.ErrNotFound) {
		return Session{}, ErrSignInRequired
	}
	if err != nil {
		return Session{}, err
	}
	if t.NeedsValidation || t.ExpiresAt <= c.now().Unix() {
		return Session{}, ErrSessionExpired
	}
	return Session{AccountID: t.AccountID, InstallationID: t.InstallationID}, nil
}

// RequireSession refreshes and verifies identity only when the local session
// has expired.
func (c *Client) RequireSession(ctx context.Context) (Session, error) {
	session, err := c.LocalSession()
	if !errors.Is(err, ErrSessionExpired) {
		return session, err
	}
	status := c.Status(ctx)
	if status.State != "signedIn" {
		return Session{}, fmt.Errorf("%w: %s", ErrSessionExpired, status.Message)
	}
	return c.LocalSession()
}

// CachedStatus is a local presentation snapshot. It performs no network work
// and grants nothing beyond the existing LocalSession rules. Full Status still
// revalidates identity; expired/unvalidated profiles are display-only.
func (c *Client) CachedStatus() Status {
	if !c.config.valid() {
		return Status{State: "notConfigured", Message: ErrNotConfigured.Error()}
	}
	if c.mu.TryLock() {
		pending := c.pending != nil
		c.mu.Unlock()
		if pending {
			return Status{Ready: true, State: "authorizing"}
		}
	}
	t, err := c.read()
	if errors.Is(err, securestore.ErrNotFound) {
		return Status{Ready: true, State: "signedOut"}
	}
	if err != nil {
		return Status{Ready: true, State: "unavailable", CanSignOut: true, Message: err.Error()}
	}
	state := "signedIn"
	if t.NeedsValidation || t.ExpiresAt <= c.now().Unix() {
		state = "cached"
	}
	return Status{Ready: true, State: state, CanSignOut: true, AccountID: t.AccountID, Account: &t.Account, InstallationID: t.InstallationID}
}

func (c *Client) Status(ctx context.Context) Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.config.valid() {
		return Status{State: "notConfigured", Message: ErrNotConfigured.Error()}
	}
	if c.pending != nil {
		return Status{Ready: true, State: "authorizing"}
	}
	t, err := c.read()
	if errors.Is(err, securestore.ErrNotFound) {
		return Status{Ready: true, State: "signedOut", Message: c.lastError}
	}
	if err != nil {
		return Status{Ready: true, State: "unavailable", CanSignOut: true, Message: err.Error()}
	}
	unavailable := func(err error) Status {
		return Status{Ready: true, State: "unavailable", CanSignOut: true, Message: err.Error()}
	}
	// reject ends a session the provider refused. Only the record this call
	// read is removed, never a session another process has established since.
	reject := func(reason error) Status {
		if err := c.replaceCredentials(t, nil); err != nil {
			return unavailable(err)
		}
		return unavailable(reason)
	}
	if t.ExpiresAt <= c.now().Unix()+60 {
		var next tokens
		var err error
		if strings.HasPrefix(t.Refresh, v2RefreshPrefix) {
			err = c.requestV2(ctx, "/refresh", map[string]string{"refreshToken": t.Refresh}, "", &next)
		} else {
			err = c.request(ctx, "/refresh", map[string]string{"refreshToken": t.Refresh}, "", &next)
		}
		if err != nil {
			if identityRejected(err) {
				return reject(err)
			}
			return unavailable(err)
		}
		if !validTokens(next) || next.AccountID != t.AccountID || next.InstallationID != t.InstallationID {
			result := reject(errors.New("account refresh binding changed"))
			if validTokens(next) {
				c.discardIssued(ctx, next)
			}
			return result
		}
		// A rotated refresh token must survive a transient /me failure, but it
		// grants no local permission until that identity check succeeds.
		next.ExpiresAt = c.now().Unix() + next.ExpiresIn
		next.NeedsValidation = true
		if err := c.replaceCredentials(t, &next); err != nil {
			c.discardIssued(ctx, next)
			return unavailable(err)
		}
		t = next
	}
	var me struct {
		AccountID      string  `json:"accountId"`
		Account        Account `json:"account"`
		InstallationID string  `json:"installationId"`
	}
	if err := c.request(ctx, "/me", nil, t.Access, &me); err != nil {
		if identityRejected(err) {
			return reject(err)
		}
		return unavailable(err)
	}
	if me.AccountID != t.AccountID || me.InstallationID != t.InstallationID {
		return reject(errors.New("account identity mismatch"))
	}
	verified := t
	verified.NeedsValidation = false
	verified.Account = me.Account
	if t.NeedsValidation || t.Account != me.Account {
		if err := c.replaceCredentials(t, &verified); err != nil {
			// Another process signed out or signed in meanwhile; the grant this
			// call holds is not the one on record, so it is given back.
			c.discardIssued(ctx, verified)
			return unavailable(err)
		}
	}
	return Status{Ready: true, State: "signedIn", CanSignOut: true, AccountID: me.AccountID, Account: &me.Account, InstallationID: me.InstallationID}
}
func (c *Client) Start(ctx context.Context) (string, error) {
	return c.StartWithCompletion(ctx, nil)
}

func (c *Client) readyToStartLocked() error {
	if !c.config.valid() {
		return ErrNotConfigured
	}
	if c.pending != nil {
		return errors.New("authorization is already in progress")
	}
	if _, err := c.read(); err == nil {
		return errors.New("sign out before changing accounts")
	} else if !errors.Is(err, securestore.ErrNotFound) {
		return err
	}
	return c.checkStorage()
}

// StartWithCompletion notifies the initiating window only after sign-in is saved.
func (c *Client) StartWithCompletion(ctx context.Context, complete func()) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.readyToStartLocked(); err != nil {
		return "", err
	}
	u, _ := url.Parse(c.config.Callback)
	listener, err := net.Listen("tcp4", u.Host)
	if err != nil {
		return "", errors.New("the registered login callback port is in use")
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.Port < 1024 || tcpAddr.Port > 65535 {
		listener.Close()
		return "", errors.New("the registered login callback port is invalid")
	}
	state, verifier := randomString(), randomString()
	authURL := c.authorizeURL(state, verifier, tcpAddr.Port, u.Path)
	f := flow{
		Verifier:         verifier,
		AuthorizationURL: authURL,
		callbackHost:     listener.Addr().String(),
		state:            state,
		expires:          c.now().Add(10 * time.Minute),
		done:             make(chan struct{}),
		complete:         complete,
	}
	c.pending = &f
	c.listener = listener
	c.lastError = ""
	server := &http.Server{Handler: http.HandlerFunc(c.callback), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second}
	c.server = server
	go func() { _ = server.Serve(listener) }()
	c.scheduleExpiry(&f)
	return f.AuthorizationURL, nil
}

// StartWeb begins an account authorization flow backed by an external
// reRoute web callback URL rather than binding the local 127.0.0.1 listener.
func (c *Client) StartWeb(ctx context.Context, callbackURL string, complete func()) (authURL, webNonce string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.readyToStartLocked(); err != nil {
		return "", "", err
	}
	state, verifier, nonce := randomString(), randomString(), randomString()
	authURL = c.WebAuthorizeURL(state, verifier, callbackURL)
	f := flow{
		Verifier:         verifier,
		AuthorizationURL: authURL,
		callbackURL:      callbackURL,
		webNonce:         nonce,
		state:            state,
		expires:          c.now().Add(10 * time.Minute),
		done:             make(chan struct{}),
		complete:         complete,
	}
	c.pending = &f
	c.lastError = ""
	c.scheduleExpiry(&f)
	return authURL, nonce, nil
}

func (c *Client) scheduleExpiry(f *flow) {
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		select {
		case <-f.done:
			return
		case <-timer.C:
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.pending == f {
			c.cancelLocked()
		}
	}()
}

// StartInBrowser hands the validated authorization URL to the desktop's default browser.
func (c *Client) StartInBrowser(ctx context.Context, open func(string) error, complete func()) error {
	link, err := c.StartWithCompletion(ctx, complete)
	if err != nil {
		return err
	}
	if err := open(link); err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		// An earlier browser launch can fail after the user has canceled and retried.
		if c.pending != nil && c.pending.AuthorizationURL == link {
			c.cancelLocked()
		}
		return errors.New("Could not open the default browser. Check your default browser and try again.")
	}
	return nil
}

func (c *Client) cancelLocked() {
	if c.pending != nil && c.pending.done != nil {
		close(c.pending.done)
	}
	c.pending = nil
	if c.listener != nil {
		c.listener.Close()
		c.listener = nil
	}
	if c.server != nil {
		c.server.Close()
		c.server = nil
	}
}
func (c *Client) Cancel() { c.mu.Lock(); defer c.mu.Unlock(); c.cancelLocked() }

func (c *Client) finishCallback(w http.ResponseWriter, r *http.Request, f flow, backURL string) bool {
	q := r.URL.Query()
	if len(q["code"]) != 1 || q.Get("code") == "" || len(q.Get("code")) > 4096 || q.Get("error") != "" {
		c.lastError = "Authorization was not completed"
		http.Error(w, c.lastError, 400)
		return false
	}
	var t tokens
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	err := c.requestV2(ctx, "/exchange", map[string]string{"code": q.Get("code"), "verifier": f.Verifier, "name": "reRoute"}, "", &t)
	if err == nil {
		err = c.keep(t)
		if err != nil {
			c.discardIssued(ctx, t)
		}
	}
	if err != nil {
		c.lastError = err.Error()
		http.Error(w, "reRoute could not finish sign-in. Return to the app.", 502)
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	nonce := randomString()
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; frame-ancestors 'none'; base-uri 'none'")
	if backURL != "" {
		fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>reRoute 登录成功</title><h1>登录成功</h1><p>登录已完成，正在返回 reRoute…</p><p><a href="%s">返回 reRoute</a></p><script nonce="%s">history.replaceState(null, '', location.pathname); if (window.opener && !window.opener.closed) { window.close(); } else { location.replace(%q); }</script></html>`, html.EscapeString(backURL), nonce, backURL)
	} else {
		fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>reRoute 登录成功</title><h1>登录成功</h1><p>登录已完成，可以关闭此页面并返回 reRoute。</p><script nonce="%s">history.replaceState(null, '', location.pathname); window.close();</script></html>`, nonce)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	return true
}

func (c *Client) callback(w http.ResponseWriter, r *http.Request) {
	var complete func()
	c.mu.Lock()
	defer func() {
		c.mu.Unlock()
		if complete != nil {
			complete()
		}
	}()
	u, _ := url.Parse(c.config.Callback)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	expectedHost := u.Host
	if c.pending != nil && c.pending.callbackHost != "" {
		expectedHost = c.pending.callbackHost
	}
	if r.Method != "GET" || r.URL.Path != u.Path || r.Host != expectedHost || c.pending == nil || !c.pending.expires.After(c.now()) {
		http.Error(w, "Invalid or expired authorization", 400)
		return
	}
	q := r.URL.Query()
	if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(c.pending.state)) != 1 {
		http.Error(w, "Invalid authorization state", 400)
		return
	}
	f := *c.pending
	if f.done != nil {
		// Stop the expiry timer when this callback finishes.
		defer close(f.done)
	}
	c.pending = nil
	if c.listener != nil {
		c.listener.Close()
		c.listener = nil
	}
	if c.finishCallback(w, r, f, "") {
		complete = f.complete
	}
}

// HandleWebCallback completes a web-hosted account sign-in callback initiated
// via StartWeb, verifying both state and the browser's transaction nonce.
func (c *Client) HandleWebCallback(w http.ResponseWriter, r *http.Request, webNonce, backURL string) {
	var complete func()
	c.mu.Lock()
	defer func() {
		c.mu.Unlock()
		if complete != nil {
			complete()
		}
	}()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.Method != "GET" || c.pending == nil || c.pending.callbackURL == "" || !c.pending.expires.After(c.now()) {
		http.Error(w, "Invalid or expired authorization", 400)
		return
	}
	if webNonce == "" || c.pending.webNonce == "" || subtle.ConstantTimeCompare([]byte(webNonce), []byte(c.pending.webNonce)) != 1 {
		http.Error(w, "Invalid authorization session", 400)
		return
	}
	q := r.URL.Query()
	if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(c.pending.state)) != 1 {
		http.Error(w, "Invalid authorization state", 400)
		return
	}
	f := *c.pending
	if f.done != nil {
		defer close(f.done)
	}
	c.pending = nil
	if c.finishCallback(w, r, f, backURL) {
		complete = f.complete
	}
}
func (c *Client) Logout(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancelLocked()
	if !c.config.valid() {
		return ErrNotConfigured
	}
	t, err := c.read()
	if errors.Is(err, securestore.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var result struct {
		Status          string `json:"status"`
		ProviderRevoked bool   `json:"providerRevoked"`
	}
	if err := c.request(ctx, "/logout", map[string]string{"refreshToken": t.Refresh}, t.Access, &result); err != nil {
		return err
	}
	if result.Status != "completed" && result.Status != "local_authorization_revoked" {
		return errors.New("account revocation was not confirmed")
	}
	// The record goes under the same lock a refresh writes it, so a sign-out
	// is never undone by a refresh that was already in flight.
	if err := c.changeCredentials(func() error { return c.store.Delete(service, credential) }); err != nil {
		return err
	}
	if !result.ProviderRevoked {
		return errors.New("installation revoked; provider revocation was not confirmed")
	}
	return nil
}
