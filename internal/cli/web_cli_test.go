package cli

import "testing"

// reroute web on loopback behind a reverse proxy (#1479) prints the proxy's
// link with the key when told the proxy's address, so nobody joins
// "/?k=…" onto it by hand: REROUTE_WEB_URL, else REROUTE_PUBLIC_URL with no
// port (one with a port isn't a proxy). None is printed without either.
func TestWebProxyLink(t *testing.T) {
	key := "/?k=0123456789abcdef"
	for _, c := range []struct{ env, want string }{
		{"https://reroute.example.com", "https://reroute.example.com/?k=0123456789abcdef"},
		{"https://reroute.example.com/", "https://reroute.example.com/?k=0123456789abcdef"},
		{"reroute.example.com", "http://reroute.example.com/?k=0123456789abcdef"},
		{"https://example.com/reroute/", "https://example.com/reroute/?k=0123456789abcdef"},
		{"http://192.168.1.20:3425", ""},
		{"", ""},
	} {
		t.Setenv("REROUTE_PUBLIC_URL", c.env)
		if got := proxyLink(key); got != c.want {
			t.Errorf("REROUTE_PUBLIC_URL=%q: %q, want %q", c.env, got, c.want)
		}
	}
	// the page's own proxy address, when the gateway's is elsewhere
	t.Setenv("REROUTE_PUBLIC_URL", "https://api.example.com")
	for _, c := range []struct{ env, want string }{
		{"https://reroute.example.com/", "https://reroute.example.com/?k=0123456789abcdef"},
		{"reroute.example.com:8443", "https://reroute.example.com:8443/?k=0123456789abcdef"},
		{"https://reroute.example.com/?x=1", ""},
		{"ftp://reroute.example.com", ""},
	} {
		t.Setenv("REROUTE_WEB_URL", c.env)
		if got := proxyLink(key); got != c.want {
			t.Errorf("REROUTE_WEB_URL=%q: %q, want %q", c.env, got, c.want)
		}
	}
}
