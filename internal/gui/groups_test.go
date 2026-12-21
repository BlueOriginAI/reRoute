package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/remocode/reroute/internal/provider"
)

// The groups the user makes: the page reads them from /api/groups beside
// the models it can put in one, saves a group, switches it off and on, and
// removes it.
func TestGroupsStateAndAPI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{
		ID:     "a",
		Name:   "A",
		Key:    "k1",
		Keys:   []provider.KeyAccount{{Key: "k2"}},
		Chat:   "http://127.0.0.1:1/v1",
		Models: []string{"m"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{
		ID:     "b",
		Name:   "B",
		Key:    "kb",
		Chat:   "http://127.0.0.1:1/v1",
		Models: []string{"m"},
	}); err != nil {
		t.Fatal(err)
	}

	st := groupsState()
	if st.Found || len(st.Groups) != 0 {
		t.Fatalf("groupsState = found:%v groups:%+v, want false / empty", st.Found, st.Groups)
	}
	if len(st.Pools) != 1 || st.Pools[0].Provider != "a" || len(st.Pools[0].Who) != 2 {
		t.Fatalf("expected single-provider pool for a, got %+v", st.Pools)
	}
	if len(st.Models) != 2 {
		t.Fatalf("models offered for a group = %+v, want a/m and b/m", st.Models)
	}

	mux := http.NewServeMux()
	groupRoutes(mux)
	post := func(action, body string) groupsJSON {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/groups/"+action, strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("POST /api/groups/%s = %d %s", action, w.Code, w.Body)
		}
		var got groupsJSON
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	got := post("save", `{"name":"Mine","members":["a/m","b/m"]}`)
	if len(got.Groups) != 1 || got.Groups[0].Ref != "group/mine" || !got.Groups[0].Ready || got.Groups[0].Routing != provider.Ordered {
		t.Fatalf("after save (defaults to In order): %+v", got.Groups)
	}
	got = post("route", `{"id":"mine","routing":""}`)
	if len(got.Groups) != 1 || got.Groups[0].Routing != "" {
		t.Fatalf("after route smart: %+v", got.Groups)
	}
	// saving members again leaves the chosen routing in place
	got = post("save", `{"id":"mine","name":"Mine","members":["b/m","a/m"]}`)
	if len(got.Groups) != 1 || got.Groups[0].Routing != "" {
		t.Fatalf("save wiped routing: %+v", got.Groups)
	}
	got = post("route", `{"id":"mine","routing":"order"}`)
	if len(got.Groups) != 1 || got.Groups[0].Routing != provider.Ordered {
		t.Fatalf("after route order: %+v", got.Groups)
	}
	// GET /api/groups sees the saved routing and carries Cache-Control: no-store
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, httptest.NewRequest("GET", "/api/groups", nil))
	if getRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /api/groups Cache-Control = %q, want no-store", getRec.Header().Get("Cache-Control"))
	}
	var reloaded groupsJSON
	if err := json.Unmarshal(getRec.Body.Bytes(), &reloaded); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Groups) != 1 || reloaded.Groups[0].Routing != provider.Ordered {
		t.Fatalf("reloaded GET /api/groups = %+v", reloaded.Groups)
	}
	bad := httptest.NewRecorder()
	mux.ServeHTTP(bad, httptest.NewRequest("POST", "/api/groups/route", strings.NewReader(`{"id":"mine","routing":"round-robin"}`)))
	if bad.Code == http.StatusOK {
		t.Fatalf("invalid routing was accepted: %d %s", bad.Code, bad.Body)
	}
	got = post("switch", `{"id":"mine","on":false}`)
	if len(got.Groups) != 1 || !got.Groups[0].Disabled {
		t.Fatalf("a switched-off group is kept and listed as off: %+v", got.Groups)
	}
	post("switch", `{"id":"mine","on":true}`)
	got = post("delete", `{"id":"mine"}`)
	if len(got.Groups) != 0 {
		t.Fatalf("after delete: %+v", got.Groups)
	}
}

// The Gateway page's editor sends a group's name and members alone: a
// rename or a model added there leaves what it doesn't show — how the
// group routes, its rules, its patterns and weights — as it was.
func TestGroupEditKeepsWhatThePageDoesNotShow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := provider.Save(provider.Provider{
			ID: id, Name: id, Key: "k-" + id, Chat: "http://127.0.0.1:1/v1", Models: []string{"m"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{
		ID: "mine", Name: "Mine", Members: []string{"a/m"},
		Match: []string{"b/*"}, Routing: "weight", Affinity: "session",
		Weights: map[string]int{"a/m": 3}, Patience: 30,
		Rules: []provider.Rule{{Use: "a/m", Intent: "docs"}},
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	groupRoutes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/groups/save", strings.NewReader(`{"id":"mine","name":"Renamed","members":["a/m","b/m"]}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	gs := provider.Groups()
	if len(gs) != 1 {
		t.Fatalf("groups = %+v", gs)
	}
	g := gs[0]
	if g.Name != "Renamed" || len(g.Members) != 2 {
		t.Fatalf("the page's own words were not saved: %+v", g)
	}
	if g.Routing != "weight" || g.Affinity != "session" || g.Patience != 30 {
		t.Fatalf("routing was wiped by a rename: %+v", g)
	}
	if len(g.Match) != 1 || g.Match[0] != "b/*" {
		t.Fatalf("patterns were wiped: %+v", g.Match)
	}
	if g.Weights["a/m"] != 3 {
		t.Fatalf("weights were wiped: %+v", g.Weights)
	}
	if len(g.Rules) != 1 || g.Rules[0].Intent != "docs" {
		t.Fatalf("rules were wiped: %+v", g.Rules)
	}
}
