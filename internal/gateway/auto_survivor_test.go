package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/remocode/reroute/internal/access"
	"github.com/remocode/reroute/internal/provider"
)

// A Claude Code session keeps its auto id when only one provider remains.
// Discovery and generation must agree without changing the model's variant
// or allowing a caller key to reach a model outside its limits.
func TestAutoModelSurvivesWithOneProvider(t *testing.T) {
	fresh(t)
	serveOn(t, "relay", "k", []string{"deepseek-v4.1-flash"}, &keyed{})
	s := New()
	for _, id := range []string{"auto/deepseek-v4.1-flash[1m]", "group/auto-deepseek-v4.1-flash", "relay/deepseek-v4.1-flash[1m]"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/v1/models/"+id, nil))
		if w.Code != 200 {
			t.Errorf("lookup %s: %d %s", id, w.Code, w.Body.String())
		}
	}
	for _, id := range []string{"auto/deepseek-v4.1-flash[1m]", "group/auto-deepseek-v4.1-flash"} {
		code, body := postAs(t, s, "", `{"model":"`+id+`","messages":[{"role":"user","content":"hi"}]}`)
		if code != 200 {
			t.Errorf("generate %s: %d %s", id, code, body)
		}
	}
	keys, secrets := newCaller(t, "Held", "Free")
	if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"elsewhere/*"}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"auto/deepseek-v4.1-flash[1m]", "auto/deepseek-v4.1-pro"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/models/"+id, nil)
		r.Header.Set("Authorization", "Bearer "+secrets[0])
		s.Handler().ServeHTTP(w, r)
		if w.Code != 404 {
			t.Fatalf("restricted or missing model %s disclosed: %d %s", id, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"auto/deepseek-v4.1-flash[1m]","messages":[{"role":"user","content":"hi"}]}`))
	r.Header.Set("Authorization", "Bearer "+secrets[0])
	s.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("restricted key generated: %d %s", w.Code, w.Body.String())
	}
	if _, ok := provider.AutoStandIn("auto/deepseek-v4.1-pro"); ok {
		t.Fatal("different variant matched")
	}
	if err := provider.RestoreGroups([]provider.Group{{ID: "auto-deepseek-v4.1-flash", Name: "Mine", Members: []string{"relay/deepseek-v4.1-flash"}, Disabled: true}}); err != nil {
		t.Fatal(err)
	}
	if got, ok := provider.AutoStandIn("auto/deepseek-v4.1-flash"); ok {
		t.Fatalf("user group bypassed: %s", got)
	}
}

// A transport failure can switch providers, but never model names.
func TestAutoOnlyFailsOverWithinOneModel(t *testing.T) {
	fresh(t)
	up := &keyed{fail: map[string]int{"first": 503}}
	serveOn(t, "a", "first", []string{"Qwen/Text-3.8"}, up)
	serveOn(t, "b", "second", []string{"text-3.8"}, up)
	serveOn(t, "c", "different", []string{"text-3.8-pro"}, up)
	if err := provider.RestoreGroups([]provider.Group{{ID: "mixed", Name: "Mixed", Members: []string{"a/Qwen/Text-3.8", "c/text-3.8-pro"}}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	call := func(model string) (int, string) {
		return postAs(t, s, "", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
	}
	if code, reply := call("group/mixed"); code != 404 || len(up.tried) != 0 {
		t.Fatalf("legacy group: status %d, sent %v, reply %s", code, up.tried, reply)
	}
	if code, reply := call("auto/text-3.8"); code != 200 || !strings.Contains(reply, "from second") || strings.Join(up.tried, ",") != "first,second" {
		t.Fatalf("same-model failover: status %d, sent %v, reply %s", code, up.tried, reply)
	}
}
