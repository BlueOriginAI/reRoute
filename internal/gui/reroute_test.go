package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type rerouteWindow struct {
	Windows
	opened string
}

func (w *rerouteWindow) OpenURL(value string) error { w.opened = value; return nil }

func TestRerouteNativeOnly(t *testing.T) {
	mux := http.NewServeMux()
	rerouteRoutes(mux, stubWindows{})
	for _, path := range []string{"/api/reroute/account", "/api/reroute/subscription", "/api/reroute/tunnel", "/api/reroute/gallery", "/api/reroute/gallery/image?name=fixture.png", "/api/reroute/images/settings"} {
		r := httptest.NewRequest("GET", "http://evil.example"+path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("untrusted host %s: %d", path, w.Code)
		}
		r = httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Sec-Fetch-Dest", "iframe")
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("framed %s: %d", path, w.Code)
		}
	}
}
func TestRerouteRejectsForeignRequests(t *testing.T) {
	mux := http.NewServeMux()
	host := &rerouteWindow{}
	rerouteRoutes(mux, host)
	for _, origin := range []string{"null", "https://evil.example", "http://localhost.evil.example"} {
		r := httptest.NewRequest("POST", "http://localhost/api/reroute/open", strings.NewReader(`{"url":"https://remocode.cc"}`))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 403 || host.opened != "" {
			t.Fatalf("foreign origin %s opened browser: %d", origin, w.Code)
		}
	}
}
func TestRerouteNoLegacyDeviceSubscriptionActions(t *testing.T) {
	mux := http.NewServeMux()
	rerouteRoutes(mux, &rerouteWindow{})
	for _, action := range []string{"recovery-request", "recovery-verify", "transfer"} {
		for _, body := range []string{`{}`, `{"email":"previous@example.invalid","recoveryId":"old","code":"123456","targetDeviceId":"old-device"}`} {
			r := httptest.NewRequest("POST", "http://localhost/api/reroute/subscription/"+action, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound {
				t.Fatalf("removed device action %s returned %d: %s", action, w.Code, w.Body.String())
			}
		}
	}
}

func TestRerouteSubscriptionLinksNeedNoLocalAccount(t *testing.T) {
	mux := http.NewServeMux()
	rerouteRoutes(mux, &rerouteWindow{})
	for _, action := range []string{"checkout", "portal"} {
		r := httptest.NewRequest("POST", "http://localhost/api/reroute/subscription/"+action, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		want := "https://remocode.cc/me?product=reroute&action=" + action + "#reroute-subscription"
		var result struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || result.URL != want {
			t.Fatalf("%s must return web entry without local credentials: %d %s", action, w.Code, w.Body.String())
		}
	}
}

func TestRerouteOpenRejectsUntrustedURL(t *testing.T) {
	mux := http.NewServeMux()
	host := &rerouteWindow{}
	rerouteRoutes(mux, host)
	for _, link := range []string{"https://evil.example", "file:///tmp/test", "https://remocode.cc.evil.example", "https://remocode.cc@evil.example"} {
		r := httptest.NewRequest("POST", "http://localhost/api/reroute/open", strings.NewReader(`{"url":"`+link+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 400 || host.opened != "" {
			t.Fatalf("untrusted URL accepted: %s (%d)", link, w.Code)
		}
	}
}

func TestRerouteTunnelRequiresProWhenSignedOut(t *testing.T) {
	sandboxHome(t)
	mux := http.NewServeMux()
	rerouteRoutes(mux, &rerouteWindow{})
	r := httptest.NewRequest("POST", "http://localhost/api/reroute/tunnel/host", strings.NewReader(`{"enabled":true,"deviceName":"Work Mac"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code == http.StatusOK {
		t.Fatalf("tunnel host unexpectedly enabled without Pro: %d %s", w.Code, w.Body.String())
	}
}

func TestValidDesktopAuthorizeURL(t *testing.T) {
	if !validDesktopAuthorizeURL("https://remocode.cc/authorize/?app=reroute&challenge=fixture&state=fixture&port=48125&callback_path=%2Freroute%2Fcallback") {
		t.Fatal("valid Desktop V2 authorize URL rejected")
	}
	for _, bad := range []string{
		"http://remocode.cc/authorize/?app=reroute",
		"https://clerk.remocode.cc/oauth/authorize?client_id=test",
		"https://remocode.cc/login/",
		"https://remocode.cc.evil.example/authorize/",
		"https://remocode.cc/authorize/#frag",
		"https://user@remocode.cc/authorize/",
	} {
		if validDesktopAuthorizeURL(bad) {
			t.Fatalf("untrusted authorize URL accepted: %s", bad)
		}
	}
}

func TestRerouteWebAccountAndTunnelRoutes(t *testing.T) {
	sandboxHome(t)
	mux := http.NewServeMux()
	rerouteRoutes(mux, webHost{})

	// Account, subscription, and tunnel APIs work on an authenticated reverse-proxied host
	for _, path := range []string{"/api/reroute/account?cached=1", "/api/reroute/subscription?cached=1", "/api/reroute/tunnel"} {
		r := httptest.NewRequest("GET", "https://reroute.example.com"+path, nil)
		r.Host = "reroute.example.com"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("web route %s: %d %s", path, w.Code, w.Body.String())
		}
	}

	// Local gallery & MCP config editing stay desktop-only on non-loopback hosts
	for _, path := range []string{"/api/reroute/gallery", "/api/reroute/images/settings"} {
		r := httptest.NewRequest("GET", "https://reroute.example.com"+path, nil)
		r.Host = "reroute.example.com"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("desktop-only route %s allowed on non-loopback host: %d", path, w.Code)
		}
	}

	// /api/reroute/open returns the validated URL in web mode, while rejecting foreign origins & frames
	r := httptest.NewRequest("POST", "https://reroute.example.com/api/reroute/open", strings.NewReader(`{"url":"https://remocode.cc/me"}`))
	r.Host = "reroute.example.com"
	r.Header.Set("Origin", "https://reroute.example.com")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"url":"https://remocode.cc/me"`) {
		t.Fatalf("web open: %d %s", w.Code, w.Body.String())
	}

	badOrigin := httptest.NewRequest("POST", "https://reroute.example.com/api/reroute/open", strings.NewReader(`{"url":"https://remocode.cc/me"}`))
	badOrigin.Host = "reroute.example.com"
	badOrigin.Header.Set("Origin", "https://evil.example")
	badOrigin.Header.Set("Content-Type", "application/json")
	bw := httptest.NewRecorder()
	mux.ServeHTTP(bw, badOrigin)
	if bw.Code != http.StatusForbidden {
		t.Fatalf("foreign origin in web mode: %d", bw.Code)
	}

	// POST /api/reroute/account/start in web mode returns remocode.cc authorize URL + sets tx cookie
	startReq := httptest.NewRequest("POST", "https://reroute.example.com/api/reroute/account/start", strings.NewReader(`{}`))
	startReq.RemoteAddr = "127.0.0.1:43210"
	startReq.Host = "reroute.example.com"
	startReq.Header.Set("X-Forwarded-Proto", "https")
	startReq.Header.Set("Origin", "https://reroute.example.com")
	startReq.Header.Set("Content-Type", "application/json")
	sw := httptest.NewRecorder()
	mux.ServeHTTP(sw, startReq)
	if sw.Code != http.StatusOK || !strings.Contains(sw.Body.String(), "callback_url=https%3A%2F%2Freroute.example.com%2F_reroute%2Faccount%2Fcallback") {
		t.Fatalf("web account start: %d %s", sw.Code, sw.Body.String())
	}
	var hasTxCookie bool
	for _, c := range sw.Result().Cookies() {
		if c.Name == webAccountTxCookie && c.HttpOnly && c.Secure {
			hasTxCookie = true
		}
	}
	if !hasTxCookie {
		t.Fatalf("missing secure %s cookie: %+v", webAccountTxCookie, sw.Result().Cookies())
	}
}
