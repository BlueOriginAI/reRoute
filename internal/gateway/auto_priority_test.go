package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/remocode/reroute/internal/provider"
)

func TestAutomaticGroupProviderPriority(t *testing.T) {
	fresh(t)
	up := &keyed{fail: map[string]int{"preferred": http.StatusServiceUnavailable}}
	serveOn(t, "a", "backup", []string{"flash"}, up)
	serveOn(t, "b", "preferred", []string{"flash"}, up)
	s := New()
	call := func() {
		t.Helper()
		code, body := postAs(t, s, "same-session", `{"model":"auto/flash","messages":[{"role":"user","content":"hi"}]}`)
		if code != http.StatusOK || !strings.Contains(body, "from backup") {
			t.Fatalf("response %d: %s", code, body)
		}
	}
	call() // the conversation was on the backup before setting a priority.
	if err := provider.SetAutoPriority("auto-flash", []string{"b", "a"}); err != nil {
		t.Fatal(err)
	}
	call() // the preferred provider fails and the other one answers.
	call() // a resting provider follows the ready backup.
	if got := strings.Join(up.tried, ","); got != "backup,preferred,backup,backup" {
		t.Fatalf("upstream attempts: %s", got)
	}
}

func TestAutomaticGroupAddedModelRouting(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var tried []string
	failKeys := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(b, &req)
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		tried = append(tried, key+":"+req.Model)
		failCode := failKeys[key]
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if failCode != 0 {
			w.WriteHeader(failCode)
			_, _ = io.WriteString(w, `{"error":{"message":"unavailable"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"from `+key+`:`+req.Model+`"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)

	save := func(id, key string, models ...string) {
		if err := provider.Save(provider.Provider{
			ID: id, Name: id, Key: key, Chat: srv.URL + "/v1", Models: models,
		}); err != nil {
			t.Fatal(err)
		}
	}
	save("a", "ka", "flash", "flash-v2")
	save("b", "kb", "flash")
	save("c", "kc", "flash-extra")

	if err := provider.AddAutoMember("auto-flash", "c/flash-extra"); err != nil {
		t.Fatal(err)
	}
	if err := provider.AddAutoMember("auto-flash", "a/flash-v2"); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAutoPriority("auto-flash", []string{"c/flash-extra", "a/flash-v2", "b/flash", "a/flash"}); err != nil {
		t.Fatal(err)
	}

	s := New()
	code, body := postAs(t, s, "added-1", `{"model":"auto/flash","messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusOK || !strings.Contains(body, "from kc:flash-extra") {
		t.Fatalf("first response %d: %s", code, body)
	}

	mu.Lock()
	failKeys["kc"] = http.StatusServiceUnavailable
	mu.Unlock()

	code, body = postAs(t, s, "added-2", `{"model":"auto/flash","messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusOK || !strings.Contains(body, "from ka:flash-v2") {
		t.Fatalf("fallback response %d: %s", code, body)
	}

	mu.Lock()
	got := strings.Join(tried, ",")
	mu.Unlock()
	if got != "kc:flash-extra,kc:flash-extra,ka:flash-v2" {
		t.Fatalf("upstream attempts = %s", got)
	}
}
