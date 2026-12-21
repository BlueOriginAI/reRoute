package provider

import (
	"path/filepath"
	"testing"
)

// A routing a plugin serves ("<plugin>/<name>") is kept as saved on a
// provider, whether a plugin serves it now or not; what is neither
// reroute's nor a plugin's is Smart again.
func TestPluginRoutingKept(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, c := range []struct{ in, want string }{
		{"spread/fewest-tokens", "spread/fewest-tokens"},
		{"reroute-fastest/byTTFT", "reroute-fastest/byTTFT"},
		{"rotate", "rotate"},
		{"bogus", ""},
		{"a b/c", ""},
		{"a/b/c", ""},
		{"/c", ""},
	} {
		if err := Save(Provider{ID: "a", Name: "A", Chat: "http://127.0.0.1:1/v1", Key: "k", Routing: c.in}); err != nil {
			t.Fatal(err)
		}
		if p, err := Find("a"); err != nil || p.Routing != c.want {
			t.Errorf("provider routed %q: kept %q, want %q (%v)", c.in, p.Routing, c.want, err)
		}
	}
}
