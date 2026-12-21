package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/remocode/reroute/internal/access"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/settings"
)

// Another computer's caller — one with a gateway key, or a tunnel's device
// — is served the user's model groups alone: the model lists show
// group/<id> and no concrete model, and a request naming one is refused
// before any provider is asked. This computer's own agents, which send no
// key, keep every model.
func TestOtherComputersAreServedTheGroups(t *testing.T) {
	fresh(t)
	// fresh exposes every model for the tree's older tests; this one is
	// about the switches, so nothing is exposed until it is switched
	if err := settings.SetExposedModel("*", false); err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	defer up.Close()
	if err := provider.Save(provider.Provider{ID: "plan", Name: "Plan", Key: "up", Chat: up.URL + "/v1", Models: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "mine", Name: "Mine", Members: []string{"plan/m1"}}); err != nil {
		t.Fatal(err)
	}
	s := settings.Load()
	s.LAN = true
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	const secret = "outside-secret"
	if _, err := access.Update("add-key", access.Change{Name: "Outside", Secret: secret}); err != nil {
		t.Fatal(err)
	}
	h := lanGuard(New().Handler())
	do := func(from, key string, r *http.Request) *httptest.ResponseRecorder {
		t.Helper()
		r.RemoteAddr = from
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	ids := func(rec *httptest.ResponseRecorder) []string {
		t.Helper()
		var l struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		var out []string
		for _, m := range l.Data {
			out = append(out, m.ID)
		}
		return out
	}
	chat := func(model string) *http.Request {
		return httptest.NewRequest("POST", "/v1/chat/completions",
			strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	}

	// another computer: the group alone is listed, and a model it names is
	// not served
	outside := ids(do("192.0.2.7:4000", secret, httptest.NewRequest("GET", "/v1/models", nil)))
	if !slices.Equal(outside, []string{"group/mine"}) {
		t.Fatalf("another computer's models = %v, want the group alone", outside)
	}
	rec := do("192.0.2.7:4000", secret, chat("plan/m1"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a model from another computer = %d %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, "Gateway page exposes") || !strings.Contains(body, "group/<id>") {
		t.Fatalf("the refusal does not say what to name: %s", body)
	}
	if rec := do("192.0.2.7:4000", secret, chat("group/mine")); rec.Code != http.StatusOK {
		t.Fatalf("the group from another computer = %d %s", rec.Code, rec.Body)
	}

	// a model switched on at the Gateway page is served too, and switched
	// off again it is not
	if err := settings.SetExposedModel("plan/m2", true); err != nil {
		t.Fatal(err)
	}
	outside = ids(do("192.0.2.7:4000", secret, httptest.NewRequest("GET", "/v1/models", nil)))
	if !slices.Contains(outside, "plan/m2") || !slices.Contains(outside, "group/mine") {
		t.Fatalf("another computer's models after a switch = %v", outside)
	}
	if rec := do("192.0.2.7:4000", secret, chat("plan/m2")); rec.Code != http.StatusOK {
		t.Fatalf("a switched-on model from another computer = %d %s", rec.Code, rec.Body)
	}
	if err := settings.SetExposedModel("plan/m2", false); err != nil {
		t.Fatal(err)
	}
	if rec := do("192.0.2.7:4000", secret, chat("plan/m2")); rec.Code != http.StatusForbidden {
		t.Fatalf("a switched-off model from another computer = %d %s", rec.Code, rec.Body)
	}
	// a group switched off is not served, though its members may be on
	if err := settings.SetExposedGroup("mine", false); err != nil {
		t.Fatal(err)
	}
	outside = ids(do("192.0.2.7:4000", secret, httptest.NewRequest("GET", "/v1/models", nil)))
	if slices.Contains(outside, "group/mine") {
		t.Fatalf("a switched-off group is still listed: %v", outside)
	}
	if rec := do("192.0.2.7:4000", secret, chat("group/mine")); rec.Code != http.StatusForbidden {
		t.Fatalf("a switched-off group from another computer = %d %s", rec.Code, rec.Body)
	}
	if err := settings.SetExposedGroup("mine", true); err != nil {
		t.Fatal(err)
	}

	// this computer: every model, and one is served
	here := ids(do("127.0.0.1:4000", "", httptest.NewRequest("GET", "/v1/models", nil)))
	for _, want := range []string{"plan/m1", "plan/m2", "group/mine"} {
		if !slices.Contains(here, want) {
			t.Fatalf("this computer's models = %v, want %s", here, want)
		}
	}
	if rec := do("127.0.0.1:4000", "", chat("plan/m1")); rec.Code != http.StatusOK {
		t.Fatalf("a model from this computer = %d %s", rec.Code, rec.Body)
	}
	// and a key sent from this computer keeps them too
	if rec := do("127.0.0.1:4000", secret, chat("plan/m1")); rec.Code != http.StatusOK {
		t.Fatalf("a key from this computer = %d %s", rec.Code, rec.Body)
	}
}
