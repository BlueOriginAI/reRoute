package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/settings"
)

func TestSharedGatewaySkipsRemoteProviders(t *testing.T) {
	fresh(t)
	local := &fake{t: t, ctype: "application/json", reply: `{"id":"local","choices":[]}`}
	remote := &fake{t: t, ctype: "application/json", reply: `{"id":"remote","choices":[]}`}
	twoProviders(t, local, remote)
	p, err := provider.Find("spare")
	if err != nil {
		t.Fatal(err)
	}
	p.Preset = provider.RemoteReroutePreset
	p.Models = []string{"m1", "m2"}
	if err = provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	remoteOnly := *p
	remoteOnly.ID, remoteOnly.Name, remoteOnly.Models = "peer", "Peer", []string{"m2"}
	if err := provider.Save(remoteOnly); err != nil {
		t.Fatal(err)
	}
	// another computer is served what the Gateway page exposes: the local
	// model is, the remote one is not
	if err := settings.SetExposedModel("plan/m1", true); err != nil {
		t.Fatal(err)
	}
	_, keys := newCaller(t, "Laptop")
	h := New().Front()
	call := func(addr, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = addr
		r.Host = "127.0.0.1"
		r.Header.Set("Authorization", "Bearer "+keys[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const lan = "192.168.0.3:3888"
	list := call(lan, "GET", "/v1/models", "")
	if list.Code != 200 || strings.Contains(list.Body.String(), `"id":"spare/m2"`) || !strings.Contains(list.Body.String(), `"id":"plan/m1"`) {
		t.Fatal(list.Body.String())
	}
	if w := call("127.0.0.1:3888", "GET", "/v1/models", ""); !strings.Contains(w.Body.String(), `"id":"spare/m2"`) {
		t.Fatal("local caller lost remote model", w.Body.String())
	}
	chat := func(model string) *httptest.ResponseRecorder {
		return call(lan, "POST", "/v1/chat/completions", strings.Replace(chatReq, "plan/m1", model, 1))
	}
	if w := chat("spare/m2"); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := chat("plan/m1"); w.Code != 200 || local.calls != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	local.code, local.reply = 429, `{"error":{"message":"rate limited"}}`
	if w := chat("plan/m1"); w.Code == 200 || remote.calls != 0 {
		t.Fatal("shared request reached remote fallback", w.Code, remote.calls)
	}
}
