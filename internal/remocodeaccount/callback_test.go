package remocodeaccount

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCallbackReturnsToAppAfterSavingSession(t *testing.T) {
	for _, success := range []bool{true, false} {
		t.Run(map[bool]string{true: "success", false: "exchange failure"}[success], func(t *testing.T) {
			store := &fakeStore{}
			client := New(config(), store)
			client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/account/api/desktop/v2/exchange" {
					t.Errorf("unexpected exchange path: %s", r.URL.Path)
				}
				var payload map[string]string
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode exchange body: %v", err)
				}
				if payload["code"] != "private-code" || payload["name"] != "reRoute" || payload["verifier"] == "" || len(payload) != 3 {
					t.Errorf("unexpected exchange payload: %+v", payload)
				}
				status := 200
				raw := `{"accessToken":"rcd2.access","refreshToken":"rcr2_refresh","expiresIn":3600,"accountId":"account","installationId":"installation"}`
				if !success {
					status = 503
					raw = `{}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}, nil
			})
			completed := 0
			client.pending = &flow{Verifier: strings.Repeat("v", 64), state: "fixture-state", expires: time.Now().Add(time.Minute), done: make(chan struct{}), complete: func() {
				completed++
				// Completion must run outside the mutex, after persisted credentials exist.
				if _, err := client.LocalSession(); err != nil {
					t.Fatal(err)
				}
				client.Cancel()
			}}
			response := httptest.NewRecorder()
			request := httptest.NewRequest("GET", client.config.Callback+"?code=private-code&state=fixture-state", nil)
			client.callback(response, request)
			if !success {
				if completed != 0 || response.Code != 502 {
					t.Fatalf("failed login activated app: %d %d", completed, response.Code)
				}
				return
			}
			if completed != 1 || response.Code != 200 {
				t.Fatalf("completion missing: %d %d", completed, response.Code)
			}
			body := response.Body.String()
			if !strings.Contains(body, "window.close()") || !strings.Contains(body, "history.replaceState") || strings.Contains(body, "private-code") {
				t.Fatalf("invalid completion page: %s", body)
			}
			if !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") || !strings.Contains(response.Header().Get("Content-Security-Policy"), "script-src 'nonce-") {
				t.Fatal("completion page missing restricted script policy")
			}
			var stored tokens
			if err := json.Unmarshal(store.b, &stored); err != nil || stored.AccountID != "account" {
				t.Fatal(err)
			}
		})
	}
}

func TestStartCompletionNotCalledOnUnconfiguredClient(t *testing.T) {
	client := New(Config{}, &fakeStore{})
	called := false
	if _, err := client.StartWithCompletion(context.Background(), func() { called = true }); err == nil || called {
		t.Fatal("unconfigured sign-in called completion")
	}
}

func TestBrowserSignInCanRetryAfterLaunchFailure(t *testing.T) {
	cfg := config()
	cfg.Callback = "http://127.0.0.1:0/reroute/callback"
	client := New(cfg, &fakeStore{})
	t.Cleanup(client.Cancel)
	ctx := context.Background()
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected network request during Desktop V2 start: %s", r.URL.Path)
		return nil, nil
	})
	opened := 0
	launch := func(link string) error {
		opened++
		u, err := url.Parse(link)
		q := u.Query()
		if err != nil || u.Scheme != "https" || u.Host != "remocode.cc" || u.Path != "/authorize/" ||
			q.Get("app") != "reroute" || q.Get("callback_path") != "/reroute/callback" ||
			q.Get("state") == "" || q.Get("challenge") == "" || q.Get("port") == "" {
			t.Fatalf("default browser did not receive Desktop V2 authorize URL: %s", link)
		}
		return nil
	}
	complete := func() { t.Fatal("browser launch or cancellation activated the app before sign-in") }
	if err := client.StartInBrowser(ctx, func(string) error { return errors.New("launch failed") }, complete); err == nil || !strings.Contains(err.Error(), "default browser") {
		t.Fatal("browser launch failure was hidden")
	}
	if s := client.Status(ctx); s.State != "signedOut" || client.listener != nil {
		t.Fatal("failed launch left the account waiting")
	}
	// Deliver the first attempt's launch error after a user canceled and retried.
	err := client.StartInBrowser(ctx, func(string) error {
		client.Cancel()
		if err := client.StartInBrowser(ctx, launch, complete); err != nil {
			t.Fatal(err)
		}
		return errors.New("late failure")
	}, complete)
	if err == nil || opened != 1 || client.Status(ctx).State != "authorizing" {
		t.Fatal("late launch failure canceled the new browser sign-in")
	}
	client.Cancel()
	if err := client.StartInBrowser(ctx, launch, complete); err != nil || opened != 2 {
		t.Fatal("cannot open the default browser again after cancel", err)
	}
}
