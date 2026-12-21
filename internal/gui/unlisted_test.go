package gui

import (
	"net/url"
	"os"
	"testing"

	"github.com/remocode/reroute/internal/provider"
)

// A provider set to "Only through routing groups" keeps its models out of
// the pickers; one in no group was gone from every picker without a word
// (悠悠哥 on Discord: hy4 vanished). The page is told which models are kept
// so and the groups each is used through, none for hy4, for the picker and
// the provider's editor to say so; the tray panel can open the window on a
// new group of it.
func TestUnlistedModelsSaid(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "hunyuan", Name: "Hunyuan", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"hy3", "hy4"}, Unlisted: true}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	for _, e := range provider.Catalog() {
		if e.Provider.ID == "hunyuan" {
			t.Fatalf("%s is offered to agents", e.ID)
		}
	}
	got := map[string]bool{}
	for _, m := range state().Unlisted {
		got[m.ID] = true
		if m.Provider != "Hunyuan" {
			t.Errorf("%s: provider %q", m.ID, m.Provider)
		}
	}
	if len(got) != 2 || !got["hunyuan/hy3"] || !got["hunyuan/hy4"] {
		t.Fatalf("unlisted %v, want hy3 and hy4", got)
	}
	p, err := provider.Find("hunyuan")
	if err != nil {
		t.Fatal(err)
	}
	j := providerInfo(*p, nil)
	if len(j.Models) != 2 {
		t.Fatalf("provider's models %v", j.Models)
	}
	if v := mainView(url.Values{"view": {"routing"}, "newgroup": {"hunyuan/hy4"}}); v != "routing&newgroup=hunyuan%2Fhy4" {
		t.Fatalf("window view %q", v)
	}
	if v := mainView(url.Values{"view": {"settings"}, "newgroup": {"x/y"}}); v != "settings" {
		t.Fatalf("window view %q", v)
	}
}
