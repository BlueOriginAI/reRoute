package gateway

import (
	"context"
	"net/http"
	"strings"

	"github.com/remocode/reroute/internal/provider"
)

// rerouteUA is the User-Agent reroute's requests go to a vendor with.
func rerouteUA() string { return "reroute/" + Version }

// userAgentFor is the User-Agent a request to p goes with, ua being the
// one the request came to reroute with: the agent's own, as it sent it,
// where p is set to pass it on (provider.PassesUserAgent, #1851), and
// reroute's where it isn't, where the agent sent none, and on reroute's own
// requests — its classifier's, vision's, search's, the image tool's
// (reroutesOwn) — which no agent sent. A User-Agent the user set among the
// provider's headers is put on after, when the request is signed, and
// stands over either.
func userAgentFor(p provider.Provider, ua string) string {
	if ua != "" && p.PassesUserAgent() && !reroutesOwn(ua) {
		return ua
	}
	return rerouteUA()
}

// reroutesOwn is a User-Agent reroute's own requests carry: another reroute's
// (reroute/…), the classifier's, vision's and search's (reroute-router/1,
// reroute-vision/1, reroute-search/1), and the image tool's, which names the
// agent it draws for before its own (claude-code/2.1.0 reroute-image/1)
// from what the agent told it, not from a User-Agent the agent sent.
func reroutesOwn(ua string) bool {
	return strings.HasPrefix(ua, "reroute/") || strings.HasPrefix(ua, "reroute-") || strings.HasSuffix(ua, " "+DrawAgent)
}

// callerUA is the User-Agent the request ctx is for came with (withCaller),
// "" when there is none.
func callerUA(ctx context.Context) string {
	c, _ := ctx.Value(callerCtx{}).(caller)
	return c.ua
}

// stampUA puts on req, a request to p that isn't reroute's own forwarded
// one (an embedding, a drawing, a video), the User-Agent forwardOnce's
// carry: reroute's, or the agent's where p passes it on. A signed-in
// account's is left to its signing, as before, and another reroute's is
// set where it is asked.
func stampUA(ctx context.Context, p provider.Provider, h http.Header) {
	if p.Account != nil || p.IsRemoteReroute() {
		return
	}
	h.Set("User-Agent", userAgentFor(p, callerUA(ctx)))
}
