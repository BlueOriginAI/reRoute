package remocodeaccount

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEntitlementUsesVerifiedDesktopBearerAndLiteralSignature(t *testing.T) {
	store := &fakeStore{}
	client := New(config(), store)
	value := tokens{Access: "fixture-access", Refresh: "fixture-refresh", ExpiresIn: 3600, ExpiresAt: time.Now().Unix() + 3600, AccountID: "account", InstallationID: "install"}
	store.b, _ = json.Marshal(value)
	calls := 0
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/account/api/reroute/desktop/entitlement" || r.Header.Get("Authorization") != "Bearer fixture-access" {
			t.Fatalf("unexpected authorization request: %s", r.URL.Path)
		}
		var input map[string]string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if len(input) != 1 || input["deviceId"] != strings.Repeat("a", 64) {
			t.Fatalf("unexpected body: %+v", input)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Remocode-Entitlement-Signature": []string{"signature"}}, Body: io.NopCloser(strings.NewReader(`{"state":"paidActive"}`))}, nil
	})
	raw, sig, err := client.Entitlement(context.Background(), strings.Repeat("a", 64), false)
	if err != nil || string(raw) != `{"state":"paidActive"}` || sig != "signature" || calls != 1 {
		t.Fatalf("%s %s %v calls=%d", raw, sig, err, calls)
	}
}
