package rerouteimages

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 6))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func testEngine(t *testing.T, handler http.HandlerFunc) *Engine {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	e := New(t.TempDir())
	e.Settings = func() (Settings, error) { return Settings{true, DefaultModel}, nil }
	e.Authorize = func(context.Context) error { return nil }
	e.Endpoint = func() (string, string, error) { return server.URL, "fixture-key", nil }
	t.Cleanup(e.Close)
	return e
}
func TestCompletedSavedAndDeduplicated(t *testing.T) {
	var calls atomic.Int32
	data := pngBytes(t)
	e := testEngine(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("key not used")
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(data)}}})
	})
	in := Input{Prompt: "fixture prompt", RequestID: "user-request-1"}
	j, err := e.Start(context.Background(), in, false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.Get(context.Background(), j.JobID, time.Second)
	if err != nil || result.Status != "completed" {
		t.Fatalf("%+v %v", result, err)
	}
	b, err := os.ReadFile(result.Path)
	if err != nil || !bytes.Equal(b, data) {
		t.Fatal("saved result differs")
	}
	info, _ := os.Stat(result.Path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("image not private")
	}
	e.Settings = func() (Settings, error) { return Settings{false, "changed-model"}, nil }
	duplicate, err := e.Start(context.Background(), in, false)
	if err != nil || duplicate.JobID != j.JobID || calls.Load() != 1 {
		t.Fatalf("duplicate generated again: %+v %v", duplicate, err)
	}
	in.Prompt = "changed prompt"
	if _, err = e.Start(context.Background(), in, false); err == nil {
		t.Fatal("different input reused id")
	}
}
func TestUnknownNeverAutomaticallyRegenerates(t *testing.T) {
	var calls atomic.Int32
	e := testEngine(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.Write([]byte(`{"data":[]}`)) })
	in := Input{Prompt: "fixture prompt"}
	j, err := e.Start(context.Background(), in, false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.Get(context.Background(), j.JobID, time.Second)
	if err != nil || result.Status != "unknown" || result.RetryAction != "ask_user_before_new_request" {
		t.Fatalf("%+v %v", result, err)
	}
	if _, err = e.Start(context.Background(), in, false); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("unknown request regenerated")
	}
}
func TestSubscriptionCheckedBeforeNetwork(t *testing.T) {
	e := testEngine(t, func(http.ResponseWriter, *http.Request) { t.Error("unsubscribed request reached gateway") })
	e.Authorize = func(context.Context) error { return errors.New("subscription required") }
	if _, err := e.Start(context.Background(), Input{Prompt: "fixture"}, false); err == nil {
		t.Fatal("paid workflow accepted without entitlement")
	}
}
func TestCancelAndConcurrency(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	e := testEngine(t, func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	one, err := e.Start(context.Background(), Input{Prompt: "one"}, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Start(context.Background(), Input{Prompt: "two"}, false)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	<-started
	if _, err = e.Start(context.Background(), Input{Prompt: "three"}, false); err == nil {
		t.Fatal("third concurrent request allowed")
	}
	result, err := e.Cancel(one.JobID)
	if err != nil || result.Status != "cancelled" {
		t.Fatalf("%+v %v", result, err)
	}
	result, err = e.Get(context.Background(), one.JobID, time.Second)
	if err != nil || result.Status != "cancelled" {
		t.Fatalf("cancel overwritten: %+v %v", result, err)
	}
	duplicate, err := e.Start(context.Background(), Input{Prompt: "one"}, false)
	if err != nil || duplicate.JobID != one.JobID {
		t.Fatal("cancelled request recreated")
	}
}
func TestRemoteEndpointRejected(t *testing.T) {
	e := testEngine(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected call") })
	e.Endpoint = func() (string, string, error) { return "https://example.invalid", "secret", nil }
	if _, err := e.Start(context.Background(), Input{Prompt: "fixture"}, false); err == nil {
		t.Fatal("credentials could leave loopback")
	}
}
