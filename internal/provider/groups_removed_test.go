package provider

import (
	"errors"
	"strings"
	"testing"
)

// reroute finds no groups on its own: the user's are the only ones, made
// by hand (SaveGroup). What a found group's writers would do is refused.
func TestAutomaticGroupsRemoved(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	for _, id := range []string{"a", "b"} {
		if err := Save(Provider{
			ID:     id,
			Name:   id,
			Key:    "k-" + id,
			Chat:   "http://127.0.0.1:1/v1",
			Models: []string{"m"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	if AutoGroupsOn() {
		t.Fatal("AutoGroupsOn() = true, want false")
	}

	for _, entries := range [][]Entry{Catalog(), Served()} {
		for _, e := range entries {
			if e.Group != "" || strings.HasPrefix(e.ID, AutoPrefix) || strings.HasPrefix(e.ID, GroupPrefix) {
				t.Fatalf("unexpected group catalog entry: %+v", e)
			}
		}
	}

	for _, call := range []struct {
		name string
		err  error
	}{
		{"SetAutoGroups(true)", SetAutoGroups(true)},
		{"SetAutoGroups(false)", SetAutoGroups(false)},
		{"SetAutoPriority", SetAutoPriority("auto-m", []string{"b", "a"})},
		{"AddAutoMember", AddAutoMember("auto-m", "a/m")},
		{"RemoveAutoMember", RemoveAutoMember("auto-m", "a/m")},
	} {
		if !errors.Is(call.err, errGroupsRemoved) {
			t.Errorf("%s = %v, want %v", call.name, call.err, errGroupsRemoved)
		}
	}

	for _, ref := range []string{"auto/m", "group/auto-m"} {
		got, ok := AutoStandIn(ref)
		if !ok || got != "a/m" {
			t.Errorf("AutoStandIn(%q) = (%q, %v), want (\"a/m\", true)", ref, got, ok)
		}
	}
}
