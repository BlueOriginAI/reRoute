package gui

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/remocode/reroute/internal/appdir"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/rerouteapp"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	webSSOLoginPath        = "/_reroute/sso/login"
	webSSOCallbackPath     = "/_reroute/sso/callback"
	webSignOutPath         = "/_reroute/sign-out"
	webAccountCallbackPath = "/_reroute/account/callback"
	webSSOCookiePrefix     = "rcwsess."
	webSSOCookieAge        = 7 * 24 * time.Hour
	webSSOFlowTTL          = 10 * time.Minute
	webSSOMaxPending       = 256
	webSecretService       = "com.remocode.reroute.web"
	webSecretName          = "sso-cookie-key"
	webAccountTxCookie     = "reroute_acct_tx"
)

type webSSOBinding struct {
	accountIDs map[string]bool
	emails     map[string]bool
	hostID     string
	hostEmail  string
	explicit   bool
	Bound      bool
}

func readWebSSOBinding(storedAccount func() (string, string, bool)) webSSOBinding {
	b := webSSOBinding{
		accountIDs: parseEnvTokens(os.Getenv("REROUTE_WEB_ACCOUNT_ID"), false),
		emails:     parseEnvTokens(os.Getenv("REROUTE_WEB_EMAIL"), true),
	}
	b.explicit = len(b.accountIDs) > 0 || len(b.emails) > 0
	if storedAccount != nil {
		if id, email, ok := storedAccount(); ok && id != "" {
			b.hostID = id
			b.hostEmail = strings.ToLower(strings.TrimSpace(email))
		}
	}
	b.Bound = b.explicit || b.hostID != ""
	return b
}

func (b webSSOBinding) Allows(accountID, email string) bool {
	if !b.Bound || accountID == "" {
		return false
	}
	if b.explicit {
		if b.accountIDs[accountID] {
			return true
		}
		norm := strings.ToLower(strings.TrimSpace(email))
		return norm != "" && b.emails[norm]
	}
	return b.hostID != "" && subtle.ConstantTimeCompare([]byte(accountID), []byte(b.hostID)) == 1
}

func parseEnvTokens(raw string, lower bool) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		if lower {
			part = strings.ToLower(part)
		}
		if part != "" {
			out[part] = true
		}
	}
	return out
}

type webSSOFlow struct {
	state       string
	verifier    string
	callbackURL string
	back        string
	expires     time.Time
}

type webGateDeps struct {
	storedAccount func() (accountID, email string, ok bool)
	authorizeURL  func(state, verifier, callbackURL string) string
	exchange      func(ctx context.Context, code, verifier, callbackURL string) (remocodeaccount.WebSSOIdentity, error)
	secretStore   func() securestore.Store
	now           func() time.Time
}

func defaultWebGateDeps() webGateDeps {
	return webGateDeps{
		storedAccount: func() (string, string, bool) { return rerouteapp.Account().StoredAccount() },
		authorizeURL: func(state, verifier, cb string) string {
			return rerouteapp.Account().WebSSOAuthorizeURL(state, verifier, cb)
		},
		exchange: func(ctx context.Context, code, verifier, cb string) (remocodeaccount.WebSSOIdentity, error) {
			return rerouteapp.Account().ExchangeWebSSO(ctx, code, verifier, cb)
		},
		secretStore: func() securestore.Store {
			return securestore.File{Dir: filepath.Join(appdir.Config(), "account-private")}
		},
		now: time.Now,
	}
}

type webSSOSession struct {
	AccountID string `json:"accountId"`
	Email     string `json:"email"`
	Exp       int64  `json:"exp"`
}

type webGate struct {
	cookie     string
	txCookie   string
	key        string
	keep       time.Duration
	deps       webGateDeps
	next       http.Handler
	secretOnce sync.Once
	secret     []byte
	mu         sync.Mutex
	flows      map[string]webSSOFlow
}

func newWebGate(cookie, key string, keep time.Duration, deps webGateDeps, next http.Handler) *webGate {
	if deps.now == nil {
		deps.now = time.Now
	}
	return &webGate{
		cookie:   cookie,
		txCookie: cookie + "_sso_tx",
		key:      key,
		keep:     keep,
		deps:     deps,
		next:     next,
		flows:    make(map[string]webSSOFlow),
	}
}

func (g *webGate) sameKey(v string) bool {
	return g.key != "" && subtle.ConstantTimeCompare([]byte(v), []byte(g.key)) == 1
}

func (g *webGate) hmacSecret(create bool) []byte {
	g.secretOnce.Do(func() {
		if g.deps.secretStore != nil {
			store := g.deps.secretStore()
			if raw, err := store.Read(webSecretService, webSecretName); err == nil && len(raw) == 32 {
				g.secret = raw
				return
			}
		}
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			panic(err)
		}
		if create && g.deps.secretStore != nil {
			_ = g.deps.secretStore().Write(webSecretService, webSecretName, buf)
		}
		g.secret = buf
	})
	return g.secret
}

func (g *webGate) signSession(accountID, email string, age time.Duration) (string, error) {
	payload, err := json.Marshal(webSSOSession{
		AccountID: accountID,
		Email:     email,
		Exp:       g.deps.now().Add(age).Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, g.hmacSecret(true))
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return webSSOCookiePrefix + enc + "." + sig, nil
}

func (g *webGate) validSSOCookie(raw string, binding webSSOBinding) bool {
	if !strings.HasPrefix(raw, webSSOCookiePrefix) || len(raw) > 2048 {
		return false
	}
	rest := strings.TrimPrefix(raw, webSSOCookiePrefix)
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 || dot >= len(rest)-1 {
		return false
	}
	enc, sigEnc := rest[:dot], rest[dot+1:]
	sig, err := base64.RawURLEncoding.DecodeString(sigEnc)
	if err != nil || len(sig) != sha256.Size {
		return false
	}
	// Do not touch secretStore on disk during simple read verification unless it exists.
	secret := g.hmacSecret(false)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(enc))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return false
	}
	var sess webSSOSession
	if err := json.Unmarshal(payload, &sess); err != nil {
		return false
	}
	if sess.Exp <= g.deps.now().Unix() {
		return false
	}
	return binding.Allows(sess.AccountID, sess.Email)
}

func (g *webGate) setSessionCookie(rw http.ResponseWriter, r *http.Request, value string, age time.Duration) {
	c := &http.Cookie{
		Name:     g.cookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   webRequestIsHTTPS(r),
		MaxAge:   int(age / time.Second),
	}
	// Priority=High (Chrome's): the page's host is often an address
	// other services share on other ports, and a browser keeps a
	// limited number of cookies for one host, all ports together;
	// past it Chrome drops the low and medium ones first (#2033).
	rw.Header().Add("Set-Cookie", c.String()+"; Priority=High")
}

func (g *webGate) handleSignOut(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(rw, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	http.SetCookie(rw, &http.Cookie{
		Name:     g.cookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   webRequestIsHTTPS(r),
		MaxAge:   -1,
	})
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

func (g *webGate) handleSSOLogin(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(rw, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	back := localPath(r.URL.Query().Get("back"))
	binding := readWebSSOBinding(g.deps.storedAccount)
	if !binding.Bound {
		g.turnedAway(rw, r, back, "No RemoSaaS account is bound to this reRoute instance yet. Sign in with REROUTE_WEB_KEY (or the startup link) first, then link your account in Settings → Account, or set REROUTE_WEB_EMAIL / REROUTE_WEB_ACCOUNT_ID.", http.StatusUnauthorized, binding, true)
		return
	}
	cb, err := webRequestCallbackURL(r, webSSOCallbackPath)
	if err != nil {
		g.turnedAway(rw, r, back, err.Error(), http.StatusBadRequest, binding, true)
		return
	}
	txID := randomWebToken(24)
	state := randomWebToken(32)
	verifier := randomWebToken(32)
	now := g.deps.now()

	g.mu.Lock()
	for k, v := range g.flows {
		if !v.expires.After(now) {
			delete(g.flows, k)
		}
	}
	if len(g.flows) >= webSSOMaxPending {
		g.mu.Unlock()
		http.Error(rw, "Too many pending sign-in attempts", http.StatusTooManyRequests)
		return
	}
	g.flows[txID] = webSSOFlow{
		state:       state,
		verifier:    verifier,
		callbackURL: cb,
		back:        back,
		expires:     now.Add(webSSOFlowTTL),
	}
	g.mu.Unlock()

	http.SetCookie(rw, &http.Cookie{
		Name:     g.txCookie,
		Value:    txID,
		Path:     "/_reroute/sso",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   strings.HasPrefix(cb, "https://"),
		MaxAge:   int(webSSOFlowTTL / time.Second),
	})
	rw.Header().Set("Cache-Control", "no-store")
	http.Redirect(rw, r, g.deps.authorizeURL(state, verifier, cb), http.StatusFound)
}

func (g *webGate) handleSSOCallback(rw http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(rw, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	binding := readWebSSOBinding(g.deps.storedAccount)
	clearTx := func() {
		http.SetCookie(rw, &http.Cookie{
			Name:     g.txCookie,
			Value:    "",
			Path:     "/_reroute/sso",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   webRequestIsHTTPS(r),
			MaxAge:   -1,
		})
	}
	txCookie, err := r.Cookie(g.txCookie)
	clearTx()
	if err != nil || txCookie.Value == "" {
		g.turnedAway(rw, r, "/", "Sign-in session is missing or expired. Please start RemoSaaS sign-in again.", http.StatusUnauthorized, binding, false)
		return
	}
	g.mu.Lock()
	flow, ok := g.flows[txCookie.Value]
	delete(g.flows, txCookie.Value)
	g.mu.Unlock()
	if !ok || !flow.expires.After(g.deps.now()) {
		g.turnedAway(rw, r, "/", "Sign-in session has expired. Please start RemoSaaS sign-in again.", http.StatusUnauthorized, binding, false)
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	code := q.Get("code")
	if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(state), []byte(flow.state)) != 1 || len(q["code"]) != 1 || code == "" || q.Get("error") != "" {
		g.turnedAway(rw, r, flow.back, "RemoSaaS authorization was not completed or state did not match.", http.StatusUnauthorized, binding, false)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	identity, err := g.deps.exchange(ctx, code, flow.verifier, flow.callbackURL)
	if err != nil {
		log.Printf("reRoute web: RemoSaaS SSO exchange failed: %v", err)
		g.turnedAway(rw, r, flow.back, "Could not verify RemoSaaS sign-in with remocode.cc. Please try again.", http.StatusBadGateway, binding, false)
		return
	}
	if !binding.Allows(identity.AccountID, identity.Email) {
		log.Printf("reRoute web: refused RemoSaaS account %s (%s): not bound to this instance", identity.AccountID, identity.Email)
		g.turnedAway(rw, r, flow.back, fmt.Sprintf("RemoSaaS account %s is not authorized for this reRoute web instance.", identity.Email), http.StatusForbidden, binding, false)
		return
	}
	age := g.keep
	if age <= 0 {
		age = webSSOCookieAge
	}
	sessionVal, err := g.signSession(identity.AccountID, identity.Email, age)
	if err != nil {
		http.Error(rw, "Could not create web session", http.StatusInternalServerError)
		return
	}
	g.setSessionCookie(rw, r, sessionVal, age)
	http.Redirect(rw, r, flow.back, http.StatusSeeOther)
}

func (g *webGate) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	// a plugin's page's files: a sandboxed frame's requests carry no
	// cookie, and its token, which only a signed-in /api hands out,
	// is the key (servePluginPage serves nothing without a good one)
	if strings.HasPrefix(r.URL.Path, pluginPagePrefix) {
		g.next.ServeHTTP(rw, r)
		return
	}
	switch r.URL.Path {
	case webSSOLoginPath:
		g.handleSSOLogin(rw, r)
		return
	case webSSOCallbackPath:
		g.handleSSOCallback(rw, r)
		return
	case webSignOutPath:
		g.handleSignOut(rw, r)
		return
	}
	if q := r.URL.Query(); q.Has("k") {
		if !g.sameKey(q.Get("k")) {
			http.Error(rw, "this link's key is not this reRoute web's: use the link it printed when it started", http.StatusUnauthorized)
			return
		}
		q.Del("k")
		u := *r.URL
		u.RawQuery = q.Encode()
		g.setSessionCookie(rw, r, g.key, g.keep)
		http.Redirect(rw, r, u.RequestURI(), http.StatusSeeOther)
		return
	}
	if r.URL.Path == webSignInPath && r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(rw, r.Body, 4096)
		back := localPath(r.PostFormValue("back"))
		if !g.sameKey(r.PostFormValue("key")) {
			binding := readWebSSOBinding(g.deps.storedAccount)
			g.turnedAway(rw, r, back, "That key is not this reRoute web's.", http.StatusUnauthorized, binding, true)
			return
		}
		g.setSessionCookie(rw, r, g.key, g.keep)
		http.Redirect(rw, r, back, http.StatusSeeOther)
		return
	}
	// A browser can hold more than one cookie of this name (one set
	// for another path or domain, an old run's): any that carries
	// the key or a valid bound RemoSaaS session cookie will do.
	sent := r.CookiesNamed(g.cookie)
	var bindingOnce sync.Once
	var cachedBinding webSSOBinding
	getBinding := func() webSSOBinding {
		bindingOnce.Do(func() { cachedBinding = readWebSSOBinding(g.deps.storedAccount) })
		return cachedBinding
	}
	for _, c := range sent {
		if g.sameKey(c.Value) {
			g.next.ServeHTTP(rw, r)
			return
		}
		if strings.HasPrefix(c.Value, webSSOCookiePrefix) && g.validSSOCookie(c.Value, getBinding()) {
			g.next.ServeHTTP(rw, r)
			return
		}
	}
	why, short := "This browser sent no sign-in cookie for this address. A browser keeps cookies per host, not per port, so another service on this host's other ports can take it away: by clearing its site data (a sign-out often does), or by filling the host's cookie limit. A page opened at another address than the one signed in at (an IP instead of a name) has none either.", "no cookie sent"
	if len(sent) > 0 {
		why, short = "This browser's sign-in cookie holds a key that isn't this reRoute web's: the key changed after it signed in (REROUTE_WEB_KEY changed, or a start without it made a new one).", "its cookie holds another key"
	}
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(rw, "open the link reRoute web printed when it started: it carries the key. "+why, http.StatusUnauthorized)
		return
	}
	log.Printf("reRoute web: turned away %s from %s: %s", r.URL.Path, r.RemoteAddr, short)
	g.turnedAway(rw, r, r.URL.RequestURI(), why, http.StatusUnauthorized, getBinding(), false)
}

func (g *webGate) turnedAway(rw http.ResponseWriter, r *http.Request, back, why string, status int, binding webSSOBinding, openKey bool) {
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.WriteHeader(status)
	ssoURL := webSSOLoginPath + "?back=" + url.QueryEscape(back)
	detailsAttr := ""
	hint := ""
	if !binding.Bound {
		detailsAttr = " open"
		hint = `<p class="note">No RemoSaaS account is bound to this instance yet. Sign in with the key below first, then bind your account under <strong>Settings → Account</strong> (or set <code>REROUTE_WEB_EMAIL</code> / <code>REROUTE_WEB_ACCOUNT_ID</code>).</p>`
	} else if openKey {
		detailsAttr = " open"
	}
	fmt.Fprintf(rw, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>reRoute web</title>
<style>body{font:15px/1.5 system-ui,sans-serif;max-width:34em;margin:10vh auto;padding:0 16px;color:#222;background:#fafafa}@media(prefers-color-scheme:dark){body{color:#ddd;background:#1c1c1e}.note{color:#aaa}details{border-color:#3a3a3c}input{background:#2c2c2e;color:#fff;border:1px solid #48484a}}a.sso{display:inline-block;margin:.75em 0 1em;padding:.6em 1.15em;border-radius:8px;background:#b85c40;color:#fff;text-decoration:none;font-weight:600}a.sso:hover{background:#a34e35}.note{font-size:13px;color:#666;margin:.25em 0 1em}details{margin-top:.75em;padding:.75em 1em;border:1px solid #ddd;border-radius:8px}summary{cursor:pointer;font-weight:500}input,button{font:inherit;padding:.45em .65em}input{width:100%%;box-sizing:border-box;margin:.6em 0;border:1px solid #ccc;border-radius:6px}button{border-radius:6px;cursor:pointer}</style></head>
<body><h1>reRoute web</h1><p>%s</p>
<p><a class="sso" href="%s">Sign in with RemoSaaS</a></p>%s
<details%s><summary>Sign in with key (REROUTE_WEB_KEY)</summary>
<p>Paste the key (REROUTE_WEB_KEY, or the k= in the link reRoute web printed when it started):</p>
<form method="post" action="%s"><input type="hidden" name="back" value="%s"><input type="password" name="key" autocomplete="current-password" required><button type="submit">Sign in</button></form>
</details></body></html>`,
		html.EscapeString(why), html.EscapeString(ssoURL), hint, detailsAttr, webSignInPath, html.EscapeString(back))
}

func randomWebToken(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func webConfiguredBaseURL() *url.URL {
	raw := strings.TrimSpace(os.Getenv("REROUTE_WEB_URL"))
	if raw == "" {
		return nil
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil
	}
	return u
}

func firstForwardedValue(raw string) string {
	if raw == "" {
		return ""
	}
	if i := strings.IndexByte(raw, ','); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(raw)
}

func validForwardedHost(raw string) string {
	h := firstForwardedValue(raw)
	if h == "" || strings.ContainsAny(h, "/\\?#@ \t\r\n") {
		return ""
	}
	u, err := url.Parse("http://" + h)
	if err != nil || u.Host != h || u.Hostname() == "" {
		return ""
	}
	return h
}

func webForwardedProto(r *http.Request) string {
	if p := strings.ToLower(firstForwardedValue(r.Header.Get("X-Forwarded-Proto"))); p == "https" || p == "http" {
		return p
	}
	if cf := r.Header.Get("CF-Visitor"); strings.Contains(cf, `"https"`) {
		return "https"
	}
	return ""
}

func webEffectiveHost(r *http.Request) string {
	host := r.Host
	if loopbackPeer(r.RemoteAddr) {
		if xfh := validForwardedHost(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			host = xfh
		}
	}
	if host == "" {
		if u := webConfiguredBaseURL(); u != nil {
			host = u.Host
		}
	}
	return host
}

func webRequestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if loopbackPeer(r.RemoteAddr) && webForwardedProto(r) == "https" {
		return true
	}
	if u := webConfiguredBaseURL(); u != nil && u.Scheme == "https" {
		h := webEffectiveHost(r)
		if h == u.Host {
			return true
		}
	}
	return false
}

func sameRequestHost(r *http.Request, originHost string, web bool) bool {
	if originHost == "" {
		return false
	}
	if originHost == r.Host {
		return true
	}
	if !web {
		return false
	}
	if loopbackPeer(r.RemoteAddr) {
		if xfh := validForwardedHost(r.Header.Get("X-Forwarded-Host")); xfh != "" && originHost == xfh {
			return true
		}
	}
	if u := webConfiguredBaseURL(); u != nil && originHost == u.Host {
		return true
	}
	return false
}

func isLoopbackHostname(hostname string) bool {
	h := strings.Trim(hostname, "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func webRequestCallbackURL(r *http.Request, callbackPath string) (string, error) {
	host := webEffectiveHost(r)
	scheme := "http"
	if webRequestIsHTTPS(r) {
		scheme = "https"
	} else if u := webConfiguredBaseURL(); u != nil && !isLoopbackHostname(hostOnly(host)) {
		if xfh := validForwardedHost(r.Header.Get("X-Forwarded-Host")); xfh == u.Host || host == u.Host || host == "" {
			scheme, host = u.Scheme, u.Host
		}
	}
	if host == "" {
		return "", errors.New("RemoSaaS web login requires a public HTTPS address (or localhost)")
	}
	raw := scheme + "://" + host + callbackPath
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != callbackPath {
		return "", errors.New("invalid reRoute web callback address")
	}
	if u.Scheme == "https" && u.Hostname() != "" {
		return u.String(), nil
	}
	if u.Scheme == "http" && isLoopbackHostname(u.Hostname()) {
		return u.String(), nil
	}
	return "", errors.New("RemoSaaS web login requires HTTPS (via reverse proxy or --tls-cert) or localhost")
}

func hostOnly(hostPort string) string {
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		return h
	}
	return hostPort
}
