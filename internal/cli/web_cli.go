package cli

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/remocode/reroute/internal/agent"
	"github.com/remocode/reroute/internal/catalog"
	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/gui"
	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/settings"
	"github.com/remocode/reroute/internal/stats"
)

// webAddr is where `reroute web` listens unless told: beside the gateway.
const webAddr = "127.0.0.1:3430"

const containerNote = "in a container these are container addresses: set REROUTE_PUBLIC_URL to the host address other machines reach"

// webCmd: reroute web [--addr host:port] [--lan] [--no-open] [--gateway]
// [--tls-cert <file> --tls-key <file>] —
// serves the management UI in a browser and starts the gateway backend in
// the same process, for headless servers, containers, or SSH sessions.
func webCmd(args []string) error {
	args, err := tlsFlags(args)
	if err != nil {
		return err
	}
	addr, lan := webAddr, false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--addr" && i+1 < len(args):
			i++
			addr = args[i]
		case strings.HasPrefix(a, "--addr="):
			addr = strings.TrimPrefix(a, "--addr=")
		case a == "--lan":
			lan = true
		case a == "--no-open":
			// accepted for CLI compatibility with headless environments
		case a == "--gateway":
			gui.WebGateway.Store(true)
		default:
			return fmt.Errorf("reroute web: unknown %q · reroute web [--addr host:port] [--lan] [--no-open] [--gateway] [--tls-cert <file> --tls-key <file>], REROUTE_WEB_KEY to keep one key", a)
		}
	}
	if lan && addr == webAddr {
		_, port, _ := net.SplitHostPort(webAddr)
		addr = "0.0.0.0:" + port
	}
	proc.UserPath()
	w, err := gui.StartWeb(addr, version)
	if err != nil {
		return err
	}
	stopSig := stopOnSignal(func() {
		w.Close()
		gui.StopServing()
	})
	defer stopSig()
	if !w.ServesGateway() {
		o := gateway.ServedBy()
		who := "another reroute"
		if o.Version != "" {
			who += " (" + o.Version + ")"
		}
		fmt.Println("  the gateway on " + gateway.URL() + " is served by " + who + "; this page shows the same settings and accounts, and serves the gateway once that one stops")
	}
	printWeb(w)
	err = w.Wait()
	gui.StopServing()
	return err
}

// serveCmd: reroute serve [--web[=host:port]] [--lan] [--gateway]
// [--tls-cert <file> --tls-key <file>] —
// runs the headless gateway in the foreground, optionally serving the
// authenticated management UI from the same process with --web.
func serveCmd(args []string) error {
	args, err := tlsFlags(args)
	if err != nil {
		return err
	}
	web, lan := "", false
	for _, a := range args {
		switch {
		case a == "--web":
			web = webAddr
		case strings.HasPrefix(a, "--web="):
			web = strings.TrimPrefix(a, "--web=")
			if _, _, err := net.SplitHostPort(web); err != nil {
				return fmt.Errorf("reroute serve: --web=%s isn't host:port", web)
			}
		case a == "--lan":
			lan = true
		case a == "--gateway":
			gui.WebGateway.Store(true)
		default:
			return fmt.Errorf("reroute serve: unknown %q · reroute serve [--web[=host:port]] [--lan] [--gateway] [--tls-cert <file> --tls-key <file>]", a)
		}
	}
	if lan && web == webAddr {
		_, port, _ := net.SplitHostPort(webAddr)
		web = "0.0.0.0:" + port
	}
	proc.UserPath()
	if web == "" {
		return serve()
	}
	go stats.Run(version, "serve")
	w, err := gui.StartWeb(web, version)
	if err != nil {
		return err
	}
	stopSig := stopOnSignal(func() {
		w.Close()
		gui.StopServing()
	})
	defer stopSig()
	public := advertisedURL()
	fmt.Println("● reroute gateway on", gateway.URL())
	fmt.Println("  OpenAI   ", public+"/v1/chat/completions", "·", public+"/v1/responses")
	fmt.Println("  Anthropic", public+"/v1/messages")
	fmt.Println("  Gemini   ", public+"/v1beta/models")
	if l := tlsLine(); l != "" {
		fmt.Println(l)
	}
	if !w.ServesGateway() {
		fmt.Println("! another reroute serves the gateway there: this one serves it once that one stops")
	}
	printWeb(w)
	err = w.Wait()
	gui.StopServing()
	return err
}

// serve runs the headless gateway alone in the foreground until interrupted.
func serve() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopSig := stopOnSignal(cancel)
	defer stopSig()

	s := gateway.New()
	go stats.Run(version, "serve")
	go catalog.KeepFresh()
	go func() {
		for provider.FetchNew(20 * time.Second) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}()
	go agent.KeepCodexDaemonCurrent(ctx)
	go agent.KeepCodexRolloutsPortable(ctx)

	public := advertisedURL()
	fmt.Println("● reroute gateway on", gateway.URL())
	fmt.Println("  OpenAI   ", public+"/v1/chat/completions", "·", public+"/v1/responses")
	fmt.Println("  Anthropic", public+"/v1/messages")
	fmt.Println("  Gemini   ", public+"/v1beta/models")
	if settings.Load().LAN || gateway.OnNetwork() {
		fmt.Println("  auth      gateway key required for remote callers (reroute gateway-key list)")
	} else {
		fmt.Println("  key      ", gateway.Token, "(loopback only)")
	}
	if l := tlsLine(); l != "" {
		fmt.Println(l)
	}
	n := len(provider.Catalog())
	if err := provider.FileError(); err != nil {
		fmt.Println("!", err)
	}
	fmt.Printf("  %d models served\n", n)
	return s.ListenAndServe(ctx)
}

// stopOnSignal hands SIGINT and SIGTERM to fn so a foreground server drains
// and flushes state before exiting.
func stopOnSignal(fn func()) func() {
	ownSignals()
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-ch:
			proc.EndProbes()
			provider.FlushServed()
			gateway.FlushSticks()
			fn()
		case <-done:
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}

// advertisedURL is the URL printed for callers: REROUTE_PUBLIC_URL when set,
// else the gateway's own address.
func advertisedURL() string {
	if u := gateway.PublicURL(); u != "" {
		return strings.TrimRight(u, "/")
	}
	return gateway.URL()
}

// printWeb prints where a started page is, and what its link carries.
func printWeb(w *gui.Web) {
	fmt.Println("● reroute web on", w.Link)
	if l := tlsLine(); l != "" {
		fmt.Println(l)
	}
	host, port, _ := net.SplitHostPort(w.Addr)
	key := w.Link[strings.Index(w.Link, "/?k="):]
	if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() {
		for _, l := range gui.NetworkLinks(port, key) {
			fmt.Println("  on the network", l)
		}
		if gateway.ContainerAddrs() {
			fmt.Println("  " + containerNote)
		}
		fmt.Println("!", lanWarning())
	} else if l := proxyLink(key); l != "" {
		fmt.Println("  through your proxy", l)
	}
	carries := "this run's key (REROUTE_WEB_KEY keeps one across runs)"
	if os.Getenv("REROUTE_WEB_KEY") != "" {
		carries = "REROUTE_WEB_KEY"
	}
	fmt.Println("  the link carries " + carries + " · gateway " + advertisedURL() + " · Ctrl-C to stop")
}

// lanWarning is said wherever the page is served on the network.
func lanWarning() string {
	if gateway.TLSOn() {
		return "anyone with the link can change reroute and see its keys"
	}
	return "anyone with the link can change reroute and see its keys, and the network carries it unencrypted (--tls-cert and --tls-key serve it over https)"
}

// webLink is the link to a page served on addr with key, from this computer.
func webLink(addr, key string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr + "/?k=" + url.QueryEscape(key)
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	scheme := "http"
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		scheme = gateway.Scheme()
	}
	return scheme + "://" + net.JoinHostPort(host, port) + "/?k=" + url.QueryEscape(key)
}

// proxyLink is the page's link through a reverse proxy in front of a page
// served on loopback, with the key: REROUTE_WEB_URL, or else REROUTE_PUBLIC_URL
// with no port of its own.
func proxyLink(key string) string {
	if v := strings.TrimSpace(os.Getenv("REROUTE_WEB_URL")); v != "" {
		if !strings.Contains(v, "://") {
			v = "https://" + v
		}
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return ""
		}
		return strings.TrimRight(u.String(), "/") + key
	}
	u, err := url.Parse(gateway.PublicURL())
	if err != nil || u.Host == "" || u.Port() != "" {
		return ""
	}
	return strings.TrimRight(u.String(), "/") + key
}
