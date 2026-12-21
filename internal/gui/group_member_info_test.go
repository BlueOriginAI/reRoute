package gui

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/remocode/reroute/internal/catalog"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/settings"
)

// A routing group's editor reads each member off the served catalog entry:
// whether agents are told it takes images, whether anything said so either
// way, the levels it reasons at and the window it holds. The first is the
// same expression the gateway decides by when it describes an image for a
// model that can't see one (blindTo reads Entry.Images), so the editor cannot
// say a member sees images that the gateway would describe them for.
func TestGroupModelsCarryWhatTheyTake(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	yes, no := true, false
	if err := provider.Save(provider.Provider{ID: "p", Name: "P", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"eye", "text", "mystery", "mine"}}); err != nil {
		t.Fatal(err)
	}
	// what each model's own list says: one sees, one takes none, one says
	// nothing at all
	if err := catalog.SaveLive("p", "http://127.0.0.1:1/v1", []catalog.Model{
		{ID: "eye", Context: 1048576, Efforts: []string{"low", "medium", "high"}, Images: true, ImageInput: &yes},
		{ID: "text", Context: 200000, ImageInput: &no},
		{ID: "mystery", Context: 128000},
		{ID: "mine", Context: 64000, ImageInput: &no},
	}); err != nil {
		t.Fatal(err)
	}
	// the user's own answer for one its list said took none
	st := settings.Load()
	st.ModelImages = map[string]bool{"p/mine": true}
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "q", Name: "Q", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"eye", "text", "mystery", "mine"}}); err != nil {
		t.Fatal(err)
	}

	byID := map[string]modelRef{}
	for _, m := range groupsState().Models {
		byID[m.ID] = m
	}
	for _, tc := range []struct {
		id      string
		images  bool
		unknown bool
		context int
		efforts int
	}{
		{"p/eye", true, false, 1048576, 3},    // its list says it sees
		{"p/text", false, false, 200000, 0},   // its list says it takes none
		{"p/mystery", false, true, 128000, 0}, // nothing was read of it either way
		{"p/mine", true, false, 64000, 0},     // the user's answer, over its list
	} {
		m, ok := byID[tc.id]
		if !ok {
			t.Fatalf("%s is not in the group's models", tc.id)
		}
		if m.Images != tc.images || m.ImagesUnknown != tc.unknown {
			t.Errorf("%s: images %v unknown %v, want %v %v", tc.id, m.Images, m.ImagesUnknown, tc.images, tc.unknown)
		}
		if m.Context != tc.context {
			t.Errorf("%s: context %d, want %d", tc.id, m.Context, tc.context)
		}
		if len(m.Efforts) != tc.efforts {
			t.Errorf("%s: efforts %v, want %d of them", tc.id, m.Efforts, tc.efforts)
		}
	}

	for _, g := range groupsState().Groups {
		for _, m := range g.Info {
			want := byID[m.ID]
			if m.Images != want.Images || m.ImagesUnknown != want.ImagesUnknown {
				t.Errorf("%s: group member differs from model", m.ID)
			}
		}
	}
}

func TestGroupModelImagesOnTheWire(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	yes, no := true, false
	if err := provider.Save(provider.Provider{ID: "p", Name: "P", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"eye", "text", "mystery"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("p", "http://127.0.0.1:1/v1", []catalog.Model{
		{ID: "eye", Images: true, ImageInput: &yes},
		{ID: "text", ImageInput: &no},
		{ID: "mystery"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "q", Name: "Q", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"eye", "text", "mystery"}}); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(groupsState())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Models []map[string]any `json:"models"`
		Groups []struct {
			Info []map[string]any `json:"memberInfo"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	keys := func(m map[string]any) (images, unknown any) { return m["images"], m["imagesUnknown"] }
	byID := map[string]map[string]any{}
	for _, m := range doc.Models {
		byID[m["id"].(string)] = m
	}
	for _, tc := range []struct {
		id      string
		images  bool
		unknown bool
	}{
		{"p/eye", true, false},
		{"p/text", false, false},
		{"p/mystery", false, true},
	} {
		m, ok := byID[tc.id]
		if !ok {
			t.Fatalf("%s is not in the models", tc.id)
		}
		img, unk := keys(m)
		if img != nil && img != tc.images || (img == nil) == tc.images {
			t.Errorf("%s: images on the wire is %v, want %v (a false is left out)", tc.id, img, tc.images)
		}
		if unk != nil && unk != tc.unknown || (unk == nil) == tc.unknown {
			t.Errorf("%s: imagesUnknown on the wire is %v, want %v (only true is sent)", tc.id, unk, tc.unknown)
		}
	}
	// No group is saved, so groupsState returns none.
	if len(doc.Groups) != 0 {
		t.Fatalf("groups %d, want 0", len(doc.Groups))
	}
}
