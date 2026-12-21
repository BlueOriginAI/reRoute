package gui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/remocodeaccount"
)

func TestWebGuard(t *testing.T) {
	h := webGuard("c", "key", 0, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(http.StatusTeapot) }))
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if c := do(httptest.NewRequest("GET", "/api/state", nil)).Code; c != http.StatusUnauthorized {
		t.Fatalf("no key: %d", c)
	}
	if c := do(httptest.NewRequest("GET", "/?k=nope", nil)).Code; c != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", c)
	}
	rec := do(httptest.NewRequest("GET", "/?k=key&view=settings", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?view=settings" {
		t.Fatalf("link: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	ck := rec.Result().Cookies()
	if len(ck) != 1 || ck[0].Value != "key" || !ck[0].HttpOnly || ck[0].SameSite != http.SameSiteLaxMode || ck[0].MaxAge != 0 {
		t.Fatalf("cookie: %+v", ck)
	}
	r := httptest.NewRequest("POST", "/api/settings", nil)
	r.AddCookie(ck[0])
	if c := do(r).Code; c != http.StatusTeapot {
		t.Fatalf("with cookie: %d", c)
	}
	r = httptest.NewRequest("POST", "/api/settings", nil)
	r.AddCookie(&http.Cookie{Name: "c", Value: "other"})
	if c := do(r).Code; c != http.StatusUnauthorized {
		t.Fatalf("wrong cookie: %d", c)
	}
}

func TestWebKey(t *testing.T) {
	t.Setenv("REROUTE_WEB_KEY", "")
	a, fixed, err := webKey()
	if err != nil || fixed || len(a) != 32 {
		t.Fatalf("a run's own key: %q %v %v", a, fixed, err)
	}
	if b, _, _ := webKey(); b == a {
		t.Fatal("two runs got one key")
	}
	t.Setenv("REROUTE_WEB_KEY", "short")
	if _, _, err := webKey(); err == nil {
		t.Fatal("a short REROUTE_WEB_KEY was taken")
	}
	t.Setenv("REROUTE_WEB_KEY", "0123456789abcdef x;y")
	if _, _, err := webKey(); err == nil {
		t.Fatal("a REROUTE_WEB_KEY a cookie can't hold was taken")
	}
	t.Setenv("REROUTE_WEB_KEY", "0123456789abcdef-kept")
	if k, fixed, err := webKey(); err != nil || !fixed || k != "0123456789abcdef-kept" {
		t.Fatalf("REROUTE_WEB_KEY: %q %v %v", k, fixed, err)
	}

	// a fixed key's cookie outlives the browser
	h := webGuard("c", "0123456789abcdef-kept", webCookieAge, http.NotFoundHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/?k=0123456789abcdef-kept", nil))
	if ck := rec.Result().Cookies(); len(ck) != 1 || time.Duration(ck[0].MaxAge)*time.Second != webCookieAge {
		t.Fatalf("fixed key's cookie: %+v", ck)
	}
}

// #2033 (321sssrt-bit): the sign-in cookie is the last Chrome drops when
// other services on the same host fill its cookie limit; a browser that
// holds two cookies of the page's name, a stale one sent first, still gets
// in; one turned away is told why and can paste the key, not sent back to
// the start-up log.
func TestWebGuardBookmark(t *testing.T) {
	const key = "0123456789abcdef-2033"
	h := webHandler("3430", key, webCookieAge, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(http.StatusTeapot) }))
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	page := func(cookie string) *http.Request {
		r := httptest.NewRequest("GET", "/?view=usage", nil)
		r.Header.Set("Accept", "text/html,application/xhtml+xml")
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		return r
	}

	// the link's cookie, and the form's below, are Chrome's high priority
	link := do(httptest.NewRequest("GET", "/?view=usage&k="+key, nil))
	if sc := link.Header().Get("Set-Cookie"); link.Code != http.StatusSeeOther || !strings.HasSuffix(sc, "; Priority=High") || !strings.HasPrefix(sc, "reroute_web_3430="+key+";") {
		t.Fatalf("link: %d %q", link.Code, sc)
	}

	// the reporter's case: the stale value first, the right one after
	if c := do(page("reroute_web_3430=0123456789abcdef-old; reroute_web_3430=" + key)).Code; c != http.StatusTeapot {
		t.Fatalf("stale cookie first: %d", c)
	}

	// no cookie: a form, saying none was sent, and never the key
	rec := do(page(""))
	body := rec.Body.String()
	if rec.Code != http.StatusUnauthorized || !strings.Contains(body, "sent no sign-in cookie") || !strings.Contains(body, `action="`+webSignInPath+`"`) || !strings.Contains(body, `value="/?view=usage"`) || strings.Contains(body, key) {
		t.Fatalf("no cookie: %d %s", rec.Code, body)
	}
	// a cookie with another key: says so
	if body := do(page("reroute_web_3430=0123456789abcdef-old")).Body.String(); !strings.Contains(body, "holds a key that isn") {
		t.Fatalf("other key: %s", body)
	}
	// the page's own fetches get a plain 401 with the reason
	r := httptest.NewRequest("GET", "/api/state", nil)
	if rec := do(r); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "sent no sign-in cookie") {
		t.Fatalf("api: %d %s", rec.Code, rec.Body.String())
	}

	post := func(k, back string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", webSignInPath, strings.NewReader(url.Values{"key": {k}, "back": {back}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return do(r)
	}
	// a wrong key pasted: turned away again, no cookie
	if rec := post("nope-nope-nope-nope", "/?view=usage"); rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong pasted key: %d %v", rec.Code, rec.Result().Cookies())
	}
	// the right one: the cookie, back where the bookmark was
	rec = post(key, "/?view=usage")
	ck := rec.Result().Cookies()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?view=usage" || len(ck) != 1 || ck[0].Value != key || time.Duration(ck[0].MaxAge)*time.Second != webCookieAge || !strings.HasSuffix(rec.Header().Get("Set-Cookie"), "; Priority=High") {
		t.Fatalf("pasted key: %d %q %+v", rec.Code, rec.Header().Get("Location"), ck)
	}
	// the return address never leaves this server
	for _, back := range []string{"https://evil.example/", "//evil.example/", `/\evil.example`, "javascript:alert(1)", "", webSignInPath, "/a\r\nSet-Cookie: x=1"} {
		if l := post(key, back).Header().Get("Location"); l != "/" {
			t.Fatalf("back %q went to %q", back, l)
		}
	}
}

func TestWebGateRemoSaaSSSO(t *testing.T) {
	t.Setenv("REROUTE_WEB_EMAIL", "")
	t.Setenv("REROUTE_WEB_ACCOUNT_ID", "")
	t.Setenv("REROUTE_WEB_URL", "")

	boundAccount := "acc_owner"
	boundEmail := "owner@example.com"
	bound := true
	returned := remocodeaccount.WebSSOIdentity{
		AccountID:   "acc_owner",
		Email:       "owner@example.com",
		DisplayName: "Owner",
	}
	var exchangeErr error

	gate := newWebGate("reroute_web_3430", "0123456789abcdef-kept", webCookieAge, webGateDeps{
		storedAccount: func() (string, string, bool) {
			return boundAccount, boundEmail, bound
		},
		authorizeURL: func(state, verifier, cb string) string {
			return "https://remocode.cc/authorize/?app=reroute-web&state=" + url.QueryEscape(state) + "&callback_url=" + url.QueryEscape(cb)
		},
		exchange: func(_ context.Context, code, verifier, cb string) (remocodeaccount.WebSSOIdentity, error) {
			if exchangeErr != nil {
				return remocodeaccount.WebSSOIdentity{}, exchangeErr
			}
			return returned, nil
		},
		now: func() time.Time { return time.Unix(1700000000, 0) },
	}, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.WriteHeader(http.StatusTeapot)
	}))

	do := func(r *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, r)
		return rec
	}

	// 1. Unbound host rejects SSO login with guidance and shows fallback key form
	bound = false
	unbound := do(httptest.NewRequest("GET", webSSOLoginPath+"?back=%2F%3Fview%3Dusage", nil))
	if unbound.Code != http.StatusUnauthorized || !strings.Contains(unbound.Body.String(), "No RemoSaaS account is bound") {
		t.Fatalf("unbound sso: %d %s", unbound.Code, unbound.Body.String())
	}

	// 2. Host-bound host starts SSO login using forwarded HTTPS origin
	bound = true
	loginReq := httptest.NewRequest("GET", webSSOLoginPath+"?back=%2F%3Fview%3Dusage", nil)
	loginReq.RemoteAddr = "127.0.0.1:54321"
	loginReq.Host = "reroute.example.com"
	loginReq.Header.Set("X-Forwarded-Proto", "https")
	loginRec := do(loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("sso login: %d %s", loginRec.Code, loginRec.Body.String())
	}
	loc, err := url.Parse(loginRec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Query().Get("callback_url") != "https://reroute.example.com/_reroute/sso/callback" {
		t.Fatalf("callback_url = %q", loc.Query().Get("callback_url"))
	}
	state := loc.Query().Get("state")
	txCookies := loginRec.Result().Cookies()
	if len(txCookies) != 1 || txCookies[0].Name != "reroute_web_3430_sso_tx" || !txCookies[0].Secure {
		t.Fatalf("tx cookie: %+v", txCookies)
	}

	// 3. Wrong state is rejected without issuing a session cookie
	badStateReq := httptest.NewRequest("GET", webSSOCallbackPath+"?code=rcws_ok&state=wrong", nil)
	badStateReq.AddCookie(txCookies[0])
	if badRec := do(badStateReq); badRec.Code != http.StatusUnauthorized || len(badRec.Result().Cookies()) != 1 || badRec.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("bad state: %d %+v", badRec.Code, badRec.Result().Cookies())
	}

	// 4. Unauthorized RemoSaaS account is denied with 403
	loginRec = do(loginReq)
	loc, _ = url.Parse(loginRec.Header().Get("Location"))
	state = loc.Query().Get("state")
	txCookies = loginRec.Result().Cookies()
	returned = remocodeaccount.WebSSOIdentity{AccountID: "acc_stranger", Email: "stranger@example.com"}
	deniedReq := httptest.NewRequest("GET", webSSOCallbackPath+"?code=rcws_ok&state="+url.QueryEscape(state), nil)
	deniedReq.AddCookie(txCookies[0])
	deniedRec := do(deniedReq)
	if deniedRec.Code != http.StatusForbidden {
		t.Fatalf("unauthorized account: %d %s", deniedRec.Code, deniedRec.Body.String())
	}

	// 5. Authorized host account gets signed rcwsess cookie and enters reRoute web
	loginRec = do(loginReq)
	loc, _ = url.Parse(loginRec.Header().Get("Location"))
	state = loc.Query().Get("state")
	txCookies = loginRec.Result().Cookies()
	returned = remocodeaccount.WebSSOIdentity{AccountID: "acc_owner", Email: "owner@example.com"}
	okReq := httptest.NewRequest("GET", webSSOCallbackPath+"?code=rcws_ok&state="+url.QueryEscape(state), nil)
	okReq.RemoteAddr = "127.0.0.1:54321"
	okReq.Host = "reroute.example.com"
	okReq.Header.Set("X-Forwarded-Proto", "https")
	okReq.AddCookie(txCookies[0])
	okRec := do(okReq)
	if okRec.Code != http.StatusSeeOther || okRec.Header().Get("Location") != "/?view=usage" {
		t.Fatalf("sso callback: %d %q %s", okRec.Code, okRec.Header().Get("Location"), okRec.Body.String())
	}
	var sessCookie *http.Cookie
	for _, c := range okRec.Result().Cookies() {
		if c.Name == "reroute_web_3430" {
			sessCookie = c
		}
	}
	if sessCookie == nil || !strings.HasPrefix(sessCookie.Value, webSSOCookiePrefix) || !sessCookie.HttpOnly || !sessCookie.Secure {
		t.Fatalf("missing or insecure session cookie: %+v", okRec.Result().Cookies())
	}

	// Authenticated request passes webGuard
	authed := httptest.NewRequest("GET", "/api/state", nil)
	authed.AddCookie(sessCookie)
	if rec := do(authed); rec.Code != http.StatusTeapot {
		t.Fatalf("authed request: %d", rec.Code)
	}

	// If host signs out of RemoSaaS, the existing SSO cookie is immediately revoked
	bound = false
	if rec := do(authed); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked after host signout: %d", rec.Code)
	}

	// Explicit REROUTE_WEB_EMAIL allowlist allows sign-in even without host account
	t.Setenv("REROUTE_WEB_EMAIL", "Owner@Example.com")
	if rec := do(authed); rec.Code != http.StatusTeapot {
		t.Fatalf("env email allowlist: %d", rec.Code)
	}

	// Sign-out clears the web session cookie
	signOutReq := httptest.NewRequest("POST", webSignOutPath, nil)
	signOutRec := do(signOutReq)
	if signOutRec.Code != http.StatusSeeOther || len(signOutRec.Result().Cookies()) != 1 || signOutRec.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("sign out: %d %+v", signOutRec.Code, signOutRec.Result().Cookies())
	}

	// Exchange error surfaces 502 cleanly
	exchangeErr = errors.New("upstream down")
	loginRec = do(loginReq)
	loc, _ = url.Parse(loginRec.Header().Get("Location"))
	state = loc.Query().Get("state")
	txCookies = loginRec.Result().Cookies()
	errReq := httptest.NewRequest("GET", webSSOCallbackPath+"?code=rcws_ok&state="+url.QueryEscape(state), nil)
	errReq.AddCookie(txCookies[0])
	if rec := do(errReq); rec.Code != http.StatusBadGateway {
		t.Fatalf("exchange error: %d", rec.Code)
	}
}
