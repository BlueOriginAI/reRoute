package iconproxy

import (
	"net/url"
	"testing"
)

func TestURLCarriesThePictureWhole(t *testing.T) {
	t.Setenv("REROUTE_ICON_PROXY", "")
	pic := "https://github.com/remocode.png?size=96&x=a b#c"
	got := URL(pic)
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme+"://"+u.Host+u.Path != Base {
		t.Fatalf("URL(%q) = %q, not on %s", pic, got, Base)
	}
	if q := u.Query(); len(q) != 1 || q.Get("url") != pic {
		t.Fatalf("URL(%q) = %q: query %v", pic, got, q)
	}
}

func TestURLLeavesUsererouteAlone(t *testing.T) {
	t.Setenv("REROUTE_ICON_PROXY", "")
	for u, want := range map[string]string{
		"https://remocode.cc/partners/x.png":     "https://remocode.cc/partners/x.png",
		"https://remocode.cc.evil.example/x.png": Base + "?url=" + url.QueryEscape("https://remocode.cc.evil.example/x.png"),
		"https://evil.example/?remocode.cc":      Base + "?url=" + url.QueryEscape("https://evil.example/?remocode.cc"),
	} {
		if got := URL(u); got != want {
			t.Errorf("URL(%q) = %q, want %q", u, got, want)
		}
	}
}
