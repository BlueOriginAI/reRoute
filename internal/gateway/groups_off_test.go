package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/remocode/reroute/internal/provider"
)

// A group of the user's own is listed at /v1/models as group/<id> and
// answers, as the gateway serves it beside the models; the group is the
// models the user put in it, over each one's own providers.
func TestUserGroupsListedAndAnswer(t *testing.T) {
	fresh(t)
	v := &keyed{}
	serveOn(t, "pa", "ka", []string{"m", "x"}, v)
	serveOn(t, "pb", "kb", []string{"m"}, v)
	if err := provider.SaveGroup(provider.Group{Name: "Mine", Members: []string{"pa/x", "pb/m"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/models", nil))
	if list := rec.Body.String(); !strings.Contains(list, `"group/mine"`) {
		t.Fatalf("models %s", list)
	}
	code, body := postAs(t, s, "", `{"model":"group/mine","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 {
		t.Fatalf("group/mine %d %s", code, body)
	}
}
