package provider

import (
	"slices"
	"strings"
	"testing"
)

func groupHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
}

func saveGroupProvider(t *testing.T, id string, models ...string) {
	t.Helper()
	if err := Save(Provider{
		ID:     id,
		Name:   id,
		Key:    "k-" + id,
		Chat:   "http://127.0.0.1:1/v1",
		Models: models,
	}); err != nil {
		t.Fatal(err)
	}
}

// A group the user makes is saved, listed by Groups, and served by the
// catalog as group/<id>, which is what agents and the gateway's model list
// pick; each model it names says which groups it is in.
func TestManualGroupSavedAndServed(t *testing.T) {
	groupHome(t)
	saveGroupProvider(t, "a", "m1", "m2")
	saveGroupProvider(t, "b", "m1")

	if err := SaveGroup(Group{Name: "Mine", Members: []string{"a/m1", "b/m1", "a/m1"}}); err != nil {
		t.Fatal(err)
	}
	gs := Groups()
	if len(gs) != 1 {
		t.Fatalf("Groups() = %+v, want one", gs)
	}
	g := gs[0]
	if g.ID != "mine" || g.Name != "Mine" {
		t.Fatalf("group = %+v", g)
	}
	if want := []string{"a/m1", "b/m1"}; !slices.Equal(g.Members, want) {
		t.Fatalf("members = %v, want %v", g.Members, want)
	}
	if g.Ref() != "group/mine" {
		t.Fatalf("ref = %q", g.Ref())
	}
	found := false
	for _, e := range Catalog() {
		if e.ID == "group/mine" && e.Group == "mine" {
			found = true
		}
	}
	if !found {
		t.Fatalf("catalog %+v has no group/mine", Catalog())
	}
	if in := MemberGroups()["a/m1"]; !slices.Contains(in, "group/mine") {
		t.Fatalf("MemberGroups(a/m1) = %v", in)
	}

	// saving under the same id replaces it, the models in the order given
	if err := SaveGroup(Group{ID: "mine", Name: "Mine", Members: []string{"a/m2"}}); err != nil {
		t.Fatal(err)
	}
	gs = Groups()
	if len(gs) != 1 || !slices.Equal(gs[0].Members, []string{"a/m2"}) {
		t.Fatalf("after save: %+v", gs)
	}

	if err := DeleteGroup("mine"); err != nil {
		t.Fatal(err)
	}
	if gs := Groups(); len(gs) != 0 {
		t.Fatalf("after delete: %+v", gs)
	}
}

// A name no slug keeps (Chinese, say) gets an id of its own, served as
// group/g-<hash>; the same name saved again is the same group.
func TestGroupNamedInChineseGetsAnID(t *testing.T) {
	groupHome(t)
	saveGroupProvider(t, "a", "m1")
	if err := SaveGroup(Group{Name: "测试组", Members: []string{"a/m1"}}); err != nil {
		t.Fatal(err)
	}
	gs := Groups()
	if len(gs) != 1 || !strings.HasPrefix(gs[0].ID, "g-") {
		t.Fatalf("Groups() = %+v", gs)
	}
	id := gs[0].ID
	if err := SaveGroup(Group{Name: "测试组", Members: []string{"a/m1"}}); err != nil {
		t.Fatal(err)
	}
	if gs := Groups(); len(gs) != 1 || gs[0].ID != id {
		t.Fatalf("saved again: %+v, want the one %s", gs, id)
	}
}

// A group with nothing in it, a model of a provider reroute hasn't, or an
// id that isn't a slug is refused with a word the page can show.
func TestManualGroupRefusesWhatIsNotA(t *testing.T) {
	groupHome(t)
	saveGroupProvider(t, "a", "m1")
	for _, c := range []struct {
		name string
		g    Group
		want string
	}{
		{"empty", Group{Name: "Empty"}, "needs a model"},
		{"no provider", Group{Name: "X", Members: []string{"nope/m"}}, "no provider"},
		{"bad id", Group{ID: "Not A Slug", Members: []string{"a/m1"}}, "lowercase"},
		{"not a model", Group{Name: "X", Members: []string{"a"}}, "provider/model"},
		{"itself", Group{ID: "x", Name: "X", Members: []string{"group/x"}}, "itself"},
	} {
		err := SaveGroup(c.g)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if gs := Groups(); len(gs) != 0 {
		t.Fatalf("a refused save was kept: %+v", gs)
	}
}

// SetGroupRouting switches a group between smart routing ("") and trying
// its members in order ("order"), refusing anything else or an unknown id.
func TestSetGroupRouting(t *testing.T) {
	groupHome(t)
	saveGroupProvider(t, "a", "m1")
	saveGroupProvider(t, "b", "m2")
	if err := SaveGroup(Group{Name: "Mine", Members: []string{"a/m1", "b/m2"}}); err != nil {
		t.Fatal(err)
	}
	if err := SetGroupRouting("mine", Ordered); err != nil {
		t.Fatal(err)
	}
	if gs := Groups(); len(gs) != 1 || gs[0].Routing != Ordered {
		t.Fatalf("after Ordered: %+v", gs)
	}
	if err := SetGroupRouting("mine", ""); err != nil {
		t.Fatal(err)
	}
	if gs := Groups(); len(gs) != 1 || gs[0].Routing != "" {
		t.Fatalf("after Smart: %+v", gs)
	}
	if err := SetGroupRouting("mine", "round-robin"); err == nil {
		t.Fatal("accepted unsupported routing")
	}
	if err := SetGroupRouting("missing", Ordered); err == nil {
		t.Fatal("accepted unknown group")
	}
}
