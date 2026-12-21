package tunnel

import (
	"net/http"
	"strings"

	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/provider"
)

// TunnelDummyKey is the placeholder key set on managed remote-reroute providers
// so gateway/caller logic has a non-empty key while traffic stays mTLS-pinned.
const TunnelDummyKey = "reroute-tunnel"

var allowedReroutePaths = map[string]bool{
	"/v1/reroute/quotas":         true,
	"/v1/reroute/quotas/history": true,
	provider.RemoteCardsPath:     true,
	provider.RemoteRefreshPath:   true,
	"/v1/reroute/limit":          true,
}

// AllowedPath reports whether p is allowed over an end-to-end encrypted tunnel.
// It reuses gateway.ClientPath (blocking /api/*, /_reroute/*, /, and non-clean
// paths) and further restricts /v1/reroute/* to quota and limit inspection
// routes, blocking local diagnostics like heap/cpu/goroutines, trace, usage
// ingestion, and omarchy theme routes.
func AllowedPath(p string) bool {
	if !gateway.ClientPath(p) {
		return false
	}
	if p == "/v1/reroute" || strings.HasPrefix(p, "/v1/reroute/") {
		trimmed := strings.TrimSuffix(p, "/")
		return allowedReroutePaths[trimmed]
	}
	return true
}

// GatewayGuard enforces AllowedPath on inbound Host tunnel streams and
// normalizes request identity headers so the Host gateway handles the request as
// an authenticated same-account loopback peer without exposing GUI/admin routes.
func GatewayGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !AllowedPath(r.URL.Path) {
			http.Error(w, "route is not available over remote tunnel", http.StatusForbidden)
			return
		}
		if next == nil {
			http.Error(w, "host gateway is not ready", http.StatusServiceUnavailable)
			return
		}
		r2 := r.Clone(r.Context())
		r2.RemoteAddr = "127.0.0.1:0"
		r2.Host = "127.0.0.1"
		for _, h := range []string{
			"X-Forwarded-For",
			"X-Forwarded-Host",
			"X-Forwarded-Proto",
			"Forwarded",
			"Cf-Connecting-IP",
			"X-Real-IP",
			"Authorization",
			"X-Api-Key",
			"X-Goog-Api-Key",
		} {
			r2.Header.Del(h)
		}
		if q := r2.URL.Query(); q.Get("key") == TunnelDummyKey {
			q.Del("key")
			u := *r2.URL
			u.RawQuery = q.Encode()
			r2.URL = &u
		}
		next.ServeHTTP(w, r2)
	})
}
