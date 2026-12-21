package gui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/gzhttp"

	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/update"
)

// `reRoute web` serves the window's page to a browser, for a computer that
// can't show the app — no desktop, WSL, a server reached over SSH — with
// the gateway beside it as the app has. What is the desktop's (the panel,
// the tray, the Dock) does nothing there; a folder is named, not opened.

// webHost is the Windows a browser tab stands for.
type webHost struct{ quit func() }

func (webHost) HidePanel()                       {}
func (webHost) ShowMain(string)                  {}
func (h webHost) Quit()                          { h.quit() }
func (webHost) OpenURL(string) error             { return nil } // the page opens links itself
func (webHost) Copy(string) bool                 { return false }
func (webHost) FitPanel(int, Glide)              {}
func (webHost) TintPanel([4]uint8, int) bool     { return false }
func (webHost) TintTitleBar([4]uint8, bool) bool { return false }
func (webHost) SetTextSize(int)                  {} // the browser zooms its own tab
func (webHost) OpenFolder(path string) error {
	return errors.New("in the browser reRoute can't open folders: it is " + tilde(path))
}
func (webHost) ChooseFolder(string) (string, error) {
	return "", errors.New("in the browser reRoute can't show a folder picker: type the folder's path")
}

// Web is a started `reRoute web`: its address and the link that signs a
// browser in.
type Web struct {
	Addr, Link string
	key        string
	srv        *http.Server
	quit       chan struct{}
	closeOnce  sync.Once
}

// webReexec is set when the page's restart to update has put the new
// version in: Wait then runs it in this one's place.
var webReexec atomic.Bool

// webRunKey hands a run's own key to the version it restarts into, so the
// browser's cookie still opens the page (#111).
const webRunKey = "REROUTE_WEB_RUNKEY"

// StartWeb serves the page on addr (host:port), as the given version of
// reroute, which keeps itself up to date as the app does. Every request needs the
// key the link carries, taken once into a cookie other sites' pages can't
// send with a POST (every change is one), so neither a page elsewhere nor
// anyone else on the network reaches the settings and keys behind it.
func StartWeb(addr, version string) (*Web, error) {
	Version = version
	key, fixed, err := webKey()
	if err != nil {
		return nil, err
	}
	var keep time.Duration
	if fixed {
		keep = webCookieAge
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	// with --tls-cert, the page is HTTPS to other computers, as the
	// gateway is: it carries the settings and keys
	if ln, err = gateway.ServeTLS(ln); err != nil {
		return nil, err
	}
	w := &Web{Addr: ln.Addr().String(), key: key, quit: make(chan struct{})}
	host, port, _ := net.SplitHostPort(w.Addr)
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	quit := func() { w.closeOnce.Do(func() { close(w.quit) }) }
	// on loopback the page takes plain HTTP with TLS on too, which a
	// browser here opens without a certificate for 127.0.0.1
	scheme := "http"
	if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() {
		scheme = gateway.Scheme()
	}
	w.Link = scheme + "://" + net.JoinHostPort(host, port) + "/?k=" + url.QueryEscape(key)
	w.srv = &http.Server{
		Handler:           webServed(port, key, keep, Handler(webHost{quit}, startBackend())),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go w.srv.Serve(ln)
	// Settings' AutoRestart: reRoute web runs on as the new version (#2096)
	updates.autoRestart = func() bool {
		if restartInto(true, false, "", true) {
			quit()
			return true
		}
		return false
	}
	updates.start()
	news.start()
	return w, nil
}

// ServesGateway says whether this process serves the gateway, which it
// doesn't while another reroute (the service, the app, reroute serve) has
// it: the page then shows that one's settings and accounts, read from the
// same files, and this one takes the gateway up once that one is gone.
func (w *Web) ServesGateway() bool { return served.Load() != nil }

// Close stops the web page and releases Wait.
func (w *Web) Close() {
	w.closeOnce.Do(func() { close(w.quit) })
	if w.srv != nil {
		_ = w.srv.Close()
	}
}

// StopServing drains and stops this process's gateway backend.
func StopServing() { stopServing() }

// ServedGateway returns the gateway server currently served by this process, if any.
func ServedGateway() *gateway.Server { return served.Load() }

// Wait returns once the page's Quit is used. After a restart to update it
// runs the new version in this one's place, with the same arguments and
// key, so the page open in the browser finds it where it was.
func (w *Web) Wait() error {
	<-w.quit
	time.Sleep(200 * time.Millisecond) // the answer to the Quit gets out
	w.srv.Close()
	if !webReexec.Load() {
		return nil
	}
	exe, err := update.Executable()
	if err != nil {
		return err
	}
	return update.Reexec(exe, os.Args[1:], append(os.Environ(), webRunKey+"="+w.key))
}

// webKeyMin is the shortest REROUTE_WEB_KEY taken: it is all that stands
// between the network and the keys behind the page.
const webKeyMin = 16

// webCookieAge is how long a browser keeps a fixed key's cookie (the most
// Chrome allows); a run's own key lives in a cookie that goes with the
// browser session, as the key goes with the run.
const webCookieAge = 400 * 24 * time.Hour

// webKey is the key the link carries: a new one each run, unless
// REROUTE_WEB_KEY names one — for a page kept running as a service, which
// browsers then stay signed in to across restarts. fixed says which.
func webKey() (key string, fixed bool, err error) {
	if k := os.Getenv(webRunKey); k != "" {
		os.Unsetenv(webRunKey) // the run's alone, not its children's
		if len(k) == 32 && strings.Trim(k, "0123456789abcdef") == "" && os.Getenv("REROUTE_WEB_KEY") == "" {
			return k, false, nil
		}
	}
	if k := os.Getenv("REROUTE_WEB_KEY"); k != "" {
		if err := CheckWebKey(k); err != nil {
			return "", false, err
		}
		return k, true, nil
	}
	return NewWebKey(), false, nil
}

// NewWebKey is a new random key for the page.
func NewWebKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// CheckWebKey says what is wrong with k as a REROUTE_WEB_KEY, nil when
// nothing is.
func CheckWebKey(k string) error {
	if len(k) < webKeyMin {
		return fmt.Errorf("REROUTE_WEB_KEY is %d characters; it needs at least %d", len(k), webKeyMin)
	}
	// a cookie can't hold a space, ; " \ or a comma: the browser would
	// be sent one that isn't the key, and turned away
	if strings.Trim(k, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~") != "" {
		return errors.New("REROUTE_WEB_KEY takes letters, digits and - . _ ~ only (openssl rand -hex 16 makes one)")
	}
	return nil
}

// webGuard lets through requests with the key (in the link's k or its cookie)
// or a valid RemoSaaS Web SSO session cookie for an account bound to this
// instance. A page opened without either sees the RemoSaaS sign-in prompt and
// the fallback key form (webTurnedAway).
func webGuard(cookie, key string, keep time.Duration, next http.Handler) http.Handler {
	return newWebGate(cookie, key, keep, defaultWebGateDeps(), next)
}

// webSignInPath takes the key pasted into the form a page turned away shows.
const webSignInPath = "/_reroute/sign-in"

// localPath is back when it is a path on this server, else "/": the form's
// return address never leads to another site, nor to auth routes.
func localPath(back string) string {
	u, err := url.Parse(back)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") || strings.HasPrefix(back, "/\\") || u.Path == webSignInPath || strings.HasPrefix(u.Path, "/_reroute/") {
		return "/"
	}
	return back
}

// NetworkLinks are the links to the page, served on port, that other
// machines open; key is the link's "/?k=…". REROUTE_PUBLIC_URL with a port
// of its own names the host the container's ports are published on, so
// the page is at that host on its own port; one without (a reverse proxy's
// https://reroute.example.com, #372) is where the page is, path and all.
func NetworkLinks(port, key string) []string {
	if u, err := url.Parse(gateway.PublicURL()); err == nil && u.Host != "" && u.Port() == "" {
		return []string{strings.TrimRight(u.String(), "/") + key}
	}
	var out []string
	for _, a := range LANAddrs() {
		out = append(out, gateway.Scheme()+"://"+net.JoinHostPort(a, port)+key)
	}
	return out
}

// LANAddrs are this computer's addresses on the local network, for the
// links to print when the page is served there: REROUTE_PUBLIC_URL's host
// when set (in a container, whose own addresses the network can't reach).
func LANAddrs() []string {
	if h := gateway.PublicHost(); h != "" {
		return []string{h}
	}
	var out []string
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.To4() == nil || !n.IP.IsPrivate() {
			continue
		}
		out = append(out, n.IP.String())
	}
	return out
}

// webServed is all `reRoute web` on port serves: the gateway's client
// routes, judged by the gateway (onePort), and the page and its API behind
// the allow list and the key.
func webServed(port, key string, keep time.Duration, page http.Handler) http.Handler {
	return onePort(gateway.AllowGuard(webHandler(port, key, keep, page)))
}

// webHandler is what `reRoute web` on port serves: the page and its API
// behind the key, compressed for the browser.
func webHandler(port, key string, keep time.Duration, page http.Handler) http.Handler {
	return webCompressed(webGuard("reroute_web_"+port, key, keep, page))
}

// webCompressed gzips what `reRoute web` sends a browser that takes it: the
// page's scripts, styles and SVG icons, and the API's JSON. They went out
// as they are, about 4 MB for a first load before any data, and the
// routing trace's JSON grows with every account a request could go to; a
// browser over a 3 Mbps link to a server waited for all of it (akic404 on
// Discord). They shrink to about a quarter, the JSON to a twentieth.
// Pictures already compressed go as they are.
//
// The app's own window gets the page from inside the process, with no
// network between, so only `reRoute web` compresses.
//
// A gzipped file's ETag says so ("…-gzip"), as a validator of other bytes;
// asked for again with it, the file is still a 304. A few bytes of padding
// keyed to the content keep a response's compressed size from telling
// exactly what it holds (BREACH): the page carries keys.
func webCompressed(next http.Handler) http.Handler {
	wrap, err := gzhttp.NewWrapper(
		gzhttp.ContentTypeFilter(compressible),
		gzhttp.SuffixETag(gzipETag),
		gzhttp.RandomJitter(32, 0, false),
	)
	if err != nil {
		return next
	}
	gz := wrap(next)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if tag := r.Header.Get("If-None-Match"); strings.Contains(tag, gzipETag+`"`) {
			r.Header.Set("If-None-Match", strings.ReplaceAll(tag, gzipETag+`"`, `"`))
		}
		gz.ServeHTTP(rw, r)
	})
}

// gzipETag ends the ETag of a gzipped response.
const gzipETag = "-gzip"

// compressible: text, scripts, JSON and SVG; not PNG, WebP, ICO or JPEG.
func compressible(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return strings.HasPrefix(ct, "text/") || strings.HasSuffix(ct, "javascript") ||
		strings.HasSuffix(ct, "json") || ct == "image/svg+xml"
}

// isWeb: the page is served to a browser by `reRoute web`.
func isWeb(w Windows) bool { _, ok := w.(webHost); return ok }

// onePort hands the gateway's client routes (gateway.ClientPath: /v1/…,
// /v1beta/…, /mcp/…) on the page's port to the gateway, so the page and the
// agents share one address and a reverse proxy needs one location for both
// (zgcwkj on Discord). Each such request is judged by the gateway's own
// guards (Server.Front), not the page's key: an agent has no cookie, and a
// request from another machine or through a proxy needs a gateway key
// while reroute is shared, as on the gateway's port. Everything else (the
// page, its /api/*) stays behind the page's allow list and key.
func onePort(page http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !gateway.ClientPath(r.URL.Path) {
			page.ServeHTTP(rw, r)
			return
		}
		if gw := served.Load(); gw != nil {
			gw.Front().ServeHTTP(rw, r)
			return
		}
		toGateway.ServeHTTP(rw, r)
	})
}

// toGateway passes a client route on to the gateway another reroute serves
// here (the service, the app), as it came: its Host, so a rebound page's
// name is still refused, and its forwarding headers, so a request a proxy
// passed on is still one from another machine. One from another machine
// straight to this port gets the peer's address added as X-Forwarded-For,
// as the gateway would otherwise see this process's loopback call and ask
// it no key.
var toGateway = &httputil.ReverseProxy{
	Rewrite: func(pr *httputil.ProxyRequest) {
		u, _ := url.Parse(gateway.URL())
		pr.SetURL(u)
		pr.Out.Host = pr.In.Host
		// Rewrite starts from a request with these taken off
		for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
			if v := pr.In.Header.Values(h); len(v) > 0 {
				pr.Out.Header[h] = append([]string(nil), v...)
			}
		}
		if !loopbackPeer(pr.In.RemoteAddr) {
			pr.SetXForwarded()
		}
	},
	FlushInterval: -1, // streams as they come
	ErrorHandler: func(rw http.ResponseWriter, r *http.Request, err error) {
		log.Printf("reRoute web: %s %s: the gateway at %s: %v", r.Method, r.URL.Path, gateway.URL(), err)
		http.Error(rw, "reRoute's gateway at "+gateway.URL()+" doesn't answer: "+err.Error(), http.StatusBadGateway)
	},
}

// loopbackPeer: addr (a RemoteAddr) is on this computer's loopback.
func loopbackPeer(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	ip := net.ParseIP(h)
	return err == nil && ip != nil && ip.IsLoopback()
}
