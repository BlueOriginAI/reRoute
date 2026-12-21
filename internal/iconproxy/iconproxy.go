// Package iconproxy names where reroute downloads a remote picture from. A
// plugin's or an import link's icon sits on a host its author
// picked, and fetching it straight from there would hand that author the
// user's IP each time a page showed it. Every such fetch goes through
// remocode.cc's /api/icon instead (site/worker.js), which asks the host
// itself and passes on only an image; the host sees Cloudflare's address.
package iconproxy

import (
	"net/url"
	"os"
)

// Base is the proxy's endpoint. REROUTE_ICON_PROXY replaces it, for tests.
const Base = "https://remocode.cc/api/icon"

// URL is the address to fetch the picture at u through. One on remocode.cc
// already is asked for as it is: the worker needn't fetch its own site.
func URL(u string) string {
	if p, err := url.Parse(u); err == nil && p.Scheme == "https" && p.Host == "remocode.cc" {
		return u
	}
	base := Base
	if v := os.Getenv("REROUTE_ICON_PROXY"); v != "" {
		base = v
	}
	return base + "?url=" + url.QueryEscape(u)
}
