package gui

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/remocode/reroute/internal/entitlement"
	"github.com/remocode/reroute/internal/gallery"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/rerouteapp"
	"github.com/remocode/reroute/internal/rerouteimages"
)

// Commercial identity and local gallery files are bound to trusted loopback
// hosts in the desktop app, and in `reRoute web` account/subscription/tunnel
// routes also serve authenticated web sessions without framing.
func rerouteRoutes(mux *http.ServeMux, window Windows) {
	webMode := isWeb(window)
	guard := func(desktopOnly bool, fn http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			host := hostOnly(r.Host)
			trustedHost := host == "localhost" || host == "wails.localhost"
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				trustedHost = true
			}
			allowWeb := webMode && !desktopOnly
			if (!trustedHost && !allowWeb) || apiFramed(r) {
				http.Error(w, "This feature is available only in the reRoute desktop app", 403)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !sameRequestHost(r, u.Host, allowWeb) || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
					http.Error(w, "Foreign origin", 403)
					return
				}
			}
			if r.Method != "GET" && r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "JSON request required", 415)
				return
			}
			fn(w, r)
		}
	}
	handle := func(pattern string, fn http.HandlerFunc) {
		mux.HandleFunc(pattern, guard(false, fn))
	}
	handleLocal := func(pattern string, fn http.HandlerFunc) {
		mux.HandleFunc(pattern, guard(true, fn))
	}
	if webMode {
		mux.HandleFunc("GET "+webAccountCallbackPath, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if apiFramed(r) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			var nonce string
			if c, err := r.Cookie(webAccountTxCookie); err == nil {
				nonce = c.Value
			}
			http.SetCookie(w, &http.Cookie{
				Name:     webAccountTxCookie,
				Value:    "",
				Path:     webAccountCallbackPath,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   webRequestIsHTTPS(r),
				MaxAge:   -1,
			})
			rerouteapp.Account().HandleWebCallback(w, r, nonce, "/?view=settings&tab=account")
		})
	}
	handle("POST /api/reroute/open", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL string `json:"url"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || (u.Host != "clerk.remocode.cc" && u.Host != "checkout.stripe.com" && u.Host != "billing.stripe.com" && u.Host != "remocode.cc") {
			fail(w, errors.New("untrusted account URL"))
			return
		}
		if webMode {
			writeJSON(w, map[string]any{"opened": true, "url": in.URL})
			return
		}
		if err := window.OpenURL(in.URL); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]bool{"opened": true})
	})
	handle("GET /api/reroute/subscription", func(w http.ResponseWriter, r *http.Request) {
		var s entitlement.Status
		var err error
		if r.URL.Query().Get("cached") == "1" {
			s, err = rerouteapp.Billing().Cached()
		} else {
			s, err = rerouteapp.Billing().Status(r.Context())
		}
		message := ""
		if err != nil && !errors.Is(err, remocodeaccount.ErrSignInRequired) && !errors.Is(err, entitlement.ErrNotCached) {
			message = err.Error()
		}
		writeJSON(w, map[string]any{"subscription": s, "message": message})
	})
	handle("POST /api/reroute/subscription/{action}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("action") {
		case "refresh", "trial", "checkout", "portal":
		default:
			http.NotFound(w, r)
			return
		}
		var in struct {
			Confirm bool `json:"confirm"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		if action := r.PathValue("action"); action == "checkout" || action == "portal" {
			writeJSON(w, map[string]string{"url": "https://remocode.cc/me?product=reroute&action=" + action + "#reroute-subscription"})
			return
		}
		billing := rerouteapp.Billing()
		var out any
		var err error
		switch r.PathValue("action") {
		case "refresh":
			out, err = billing.Refresh(r.Context())
		case "trial":
			if !in.Confirm {
				fail(w, errors.New("confirm trial activation first"))
				return
			}
			out, err = billing.ConfirmTrial(r.Context())
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, out)
	})
	handle("GET /api/reroute/account", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cached") == "1" {
			writeJSON(w, rerouteapp.Account().CachedStatus())
			return
		}
		writeJSON(w, rerouteapp.Account().Status(r.Context()))
	})
	handle("POST /api/reroute/account/{action}", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Method, Email string }
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		var err error
		switch r.PathValue("action") {
		case "start":
			if webMode {
				cb, cbErr := webRequestCallbackURL(r, webAccountCallbackPath)
				if cbErr != nil {
					fail(w, cbErr)
					return
				}
				authURL, nonce, startErr := rerouteapp.Account().StartWeb(r.Context(), cb, func() {
					if tm, err := activeTunnel(); err == nil {
						tm.OnSignIn()
					}
				})
				if startErr != nil {
					fail(w, startErr)
					return
				}
				http.SetCookie(w, &http.Cookie{
					Name:     webAccountTxCookie,
					Value:    nonce,
					Path:     webAccountCallbackPath,
					HttpOnly: true,
					SameSite: http.SameSiteLaxMode,
					Secure:   strings.HasPrefix(cb, "https://"),
					MaxAge:   600,
				})
				writeJSON(w, map[string]any{"opened": true, "url": authURL})
				return
			}
			err = rerouteapp.Account().StartInBrowser(r.Context(), func(verified string) error {
				if !validDesktopAuthorizeURL(verified) {
					return errors.New("untrusted account URL")
				}
				return window.OpenURL(verified)
			}, func() {
				if tm, err := activeTunnel(); err == nil {
					tm.OnSignIn()
				}
				window.ShowMain("settings&tab=account")
			})
			if err == nil {
				writeJSON(w, map[string]bool{"opened": true})
				return
			}
		case "cancel":
			rerouteapp.Account().Cancel()
		case "logout":
			err = rerouteapp.Account().Logout(r.Context())
			if tm, err := activeTunnel(); err == nil {
				tm.OnSignOut()
			}
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, rerouteapp.Account().Status(r.Context()))
	})
	handle("GET /api/reroute/tunnel", func(w http.ResponseWriter, r *http.Request) {
		tm, err := activeTunnel()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, tm.Snapshot(r.Context(), r.URL.Query().Get("refresh") == "1"))
	})
	handle("POST /api/reroute/tunnel/host", func(w http.ResponseWriter, r *http.Request) {
		tm, err := activeTunnel()
		if err != nil {
			fail(w, err)
			return
		}
		var in struct {
			Enabled    bool   `json:"enabled"`
			DeviceName string `json:"deviceName"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		snap, err := tm.SetHost(r.Context(), in.Enabled, in.DeviceName)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, snap)
	})
	handle("POST /api/reroute/tunnel/connect", func(w http.ResponseWriter, r *http.Request) {
		tm, err := activeTunnel()
		if err != nil {
			fail(w, err)
			return
		}
		var in struct {
			DeviceID string `json:"deviceId"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		snap, err := tm.ConnectPeer(r.Context(), in.DeviceID)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, snap)
	})
	handle("POST /api/reroute/tunnel/disconnect", func(w http.ResponseWriter, r *http.Request) {
		tm, err := activeTunnel()
		if err != nil {
			fail(w, err)
			return
		}
		var in struct {
			DeviceID string `json:"deviceId"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		snap, err := tm.DisconnectPeer(r.Context(), in.DeviceID)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, snap)
	})
	handle("POST /api/reroute/tunnel/peer-access", func(w http.ResponseWriter, r *http.Request) {
		tm, err := activeTunnel()
		if err != nil {
			fail(w, err)
			return
		}
		var in struct {
			DeviceID string `json:"deviceId"`
			Revoked  *bool  `json:"revoked"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		if in.Revoked == nil {
			fail(w, errors.New("revoked is required"))
			return
		}
		if err := tm.UpdatePeerAccess(in.DeviceID, *in.Revoked); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, tm.Snapshot(r.Context(), false))
	})
	handle("POST /api/reroute/tunnel/remove", func(w http.ResponseWriter, r *http.Request) {
		tm, err := activeTunnel()
		if err != nil {
			fail(w, err)
			return
		}
		var in struct {
			DeviceID string `json:"deviceId"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		snap, err := tm.RemoveDevice(r.Context(), in.DeviceID)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, snap)
	})
	handleLocal("GET /api/reroute/images/settings", func(w http.ResponseWriter, r *http.Request) {
		s, err := rerouteimages.ReadSettings(rerouteapp.Directory())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, s)
	})
	handleLocal("POST /api/reroute/images/settings", func(w http.ResponseWriter, r *http.Request) {
		var s rerouteimages.Settings
		if err := rerouteBody(w, r, &s); err != nil {
			fail(w, err)
			return
		}
		if err := rerouteimages.SaveSettings(rerouteapp.Directory(), s); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, s)
	})
	store := func() (gallery.Store, error) {
		dir, err := gallery.DefaultDirectory()
		return gallery.Store{Dir: dir}, err
	}
	handleLocal("GET /api/reroute/gallery", func(w http.ResponseWriter, r *http.Request) {
		s, err := store()
		if err != nil {
			fail(w, err)
			return
		}
		offset := 0
		if raw := r.URL.Query().Get("offset"); raw != "" {
			offset, err = strconv.Atoi(raw)
			if err != nil {
				fail(w, err)
				return
			}
		}
		page, err := s.List(offset, 60)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, page)
	})
	handleLocal("GET /api/reroute/gallery/image", func(w http.ResponseWriter, r *http.Request) {
		s, err := store()
		if err != nil {
			fail(w, err)
			return
		}
		f, mime, err := s.Open(r.URL.Query().Get("name"))
		if err != nil {
			http.Error(w, "Image unavailable", 404)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", mime)
		io.Copy(w, io.LimitReader(f, 64<<20))
	})
	handleLocal("GET /api/reroute/gallery/prompt", func(w http.ResponseWriter, r *http.Request) {
		s, err := store()
		if err != nil {
			fail(w, err)
			return
		}
		p, err := s.Prompt(r.URL.Query().Get("name"))
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"prompt": p})
	})
	handleLocal("POST /api/reroute/gallery/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name    string `json:"name"`
			Confirm bool   `json:"confirm"`
		}
		if err := rerouteBody(w, r, &in); err != nil {
			fail(w, err)
			return
		}
		if !in.Confirm {
			fail(w, errors.New("confirm deletion first"))
			return
		}
		s, err := store()
		if err == nil {
			err = s.Delete(in.Name)
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]bool{"deleted": true})
	})
}

// validDesktopAuthorizeURL verifies that sign-in opens the first-party Desktop V2
// authorization page on remocode.cc before handing it to the browser.
func validDesktopAuthorizeURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "remocode.cc" && u.Path == "/authorize/" && u.User == nil && u.Fragment == ""
}

func rerouteBody(w http.ResponseWriter, r *http.Request, out any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return errors.New("invalid request body")
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected data after request")
	}
	return nil
}
