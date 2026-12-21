package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/usage"
)

// chatCutServer serves fixed SSE chunks and records request paths seen.
func chatCutServer(t *testing.T, chunks string) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, chunks)
	}))
	t.Cleanup(up.Close)
	return up, &paths
}

const (
	wbCutToolChunk = `data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"Bash","arguments":"{\"command\":\"ls\"}"}}]},"finish_reason":null}]}` + "\n\n"
	// Real WorkBuddy cuts included usage on early chunks before dropping the
	// stream without a finish_reason: chatTail must NOT mistake that usage
	// for a completed Gemini-compat reply.
	wbCutTextWithUsageChunk = `data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"好的"},"finish_reason":null}],"usage":{"prompt_tokens":36509,"completion_tokens":5}}` + "\n\n"
	wbWholeTextChunk        = `data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"好的"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":2}}` + "\n\n"
	wbWholeToolChunk        = `data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"Bash","arguments":"{\"command\":\"ls\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":8}}` + "\n\n"
)

// A Chat vendor whose whole replies always name a finish_reason —
// WorkBuddy's do — is cut short when its stream closes without one, even
// when earlier chunks carried usage or [DONE] followed, and the client is
// told so and the call is recorded as failed rather than handed a finished
// reply. A vendor not known to name one keeps the old reading: a Chat
// stream may end whole without a finish_reason or [DONE], so only a
// failed read is a cut.
//
// The provider a remote reroute names is the model's prefix
// (workbuddy-ai/deepseek-v4.1-flash), so a tunnel's stream is held to the
// same rule as the vendor's own (provider.TestChatFinishes covers the
// vendor's own id).
func TestChatVendorEndedShort(t *testing.T) {
	for _, tt := range []struct {
		name, pid, model, chunks string
		cut                      bool
	}{
		{"through a reroute mid-tool", "tunnel-test", "workbuddy-ai/deepseek-v4.1-flash", wbCutToolChunk, true},
		{"through a reroute mid-text with usage", "tunnel-test", "workbuddy-ai/deepseek-v4.1-flash", wbCutTextWithUsageChunk, true},
		{"through a reroute with DONE and no finish_reason", "tunnel-test", "workbuddy-ai/deepseek-v4.1-flash", wbCutTextWithUsageChunk + "data: [DONE]\n\n", true},
		{"another chat api with usage", "other", "deepseek-v4.1-flash", wbCutTextWithUsageChunk, false},
		{"another chat api mid-tool", "other", "deepseek-v4.1-flash", wbCutToolChunk, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fresh(t)
			up, paths := chatCutServer(t, tt.chunks)
			if err := provider.Save(provider.Provider{ID: tt.pid, Name: tt.pid, Key: "k", Models: []string{tt.model}, Chat: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			code, body := post(t, "/v1/messages", `{"model":"`+tt.pid+`/`+tt.model+`","stream":true,"max_tokens":64,`+
				`"tools":[{"name":"Bash","description":"run","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}}],`+
				`"messages":[{"role":"user","content":"list files"}]}`)
			if code != 200 {
				t.Fatalf("status %d: %s", code, body)
			}
			said := strings.Contains(body, "ended before it was complete")
			if said != tt.cut {
				t.Errorf("cut said %v, want %v: %s", said, tt.cut, body)
			}
			if len(*paths) != 1 || (*paths)[0] != "/v1/chat/completions" {
				t.Errorf("upstream paths = %v, want single /v1/chat/completions", *paths)
			}
			recs := usage.Load(time.Time{})
			if len(recs) != 1 {
				t.Fatalf("usage records = %d, want 1", len(recs))
			}
			if failed := recs[0].Failed(); failed != tt.cut {
				t.Errorf("usage Failed() = %v (err=%q), want %v", failed, recs[0].Error, tt.cut)
			}
		})
	}
}

func TestChatVendorRelayAndNonStreamEndedShort(t *testing.T) {
	const chatReq = `{"model":"tunnel-test/workbuddy-ai/deepseek-v4.1-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	const anthNonStream = `{"model":"tunnel-test/workbuddy-ai/deepseek-v4.1-flash","stream":false,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`

	// Relayed Chat stream ending without finish_reason (with or without [DONE])
	// must fail with streamFailure and not synthesize a finish_reason.
	for name, chunks := range map[string]string{
		"no DONE":   wbCutTextWithUsageChunk,
		"with DONE": wbCutTextWithUsageChunk + "data: [DONE]\n\n",
	} {
		t.Run("relay/"+name, func(t *testing.T) {
			fresh(t)
			up, _ := chatCutServer(t, chunks)
			if err := provider.Save(provider.Provider{ID: "tunnel-test", Name: "tunnel-test", Key: "k", Models: []string{"workbuddy-ai/deepseek-v4.1-flash"}, Chat: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			code, body := post(t, "/v1/chat/completions", chatReq)
			if code != 200 {
				t.Fatalf("status %d: %s", code, body)
			}
			if !strings.Contains(body, "ended before it was complete") {
				t.Errorf("relayed cut stream did not report error: %s", body)
			}
			if strings.Contains(body, `"finish_reason":"stop"`) || strings.Contains(body, `"finish_reason":"tool_calls"`) {
				t.Errorf("relayed cut stream fabricated finish_reason: %s", body)
			}
			recs := usage.Load(time.Time{})
			if len(recs) != 1 || !recs[0].Failed() {
				t.Errorf("usage records = %+v, want 1 failed record", recs)
			}
		})
	}

	// Non-streamed client translated from WorkBuddy stream without finish_reason
	// must return 502 instead of 200.
	t.Run("non-streamed cut", func(t *testing.T) {
		fresh(t)
		up, _ := chatCutServer(t, wbCutTextWithUsageChunk)
		if err := provider.Save(provider.Provider{ID: "tunnel-test", Name: "tunnel-test", Key: "k", Models: []string{"workbuddy-ai/deepseek-v4.1-flash"}, Chat: up.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
		code, body := post(t, "/v1/messages", anthNonStream)
		if code != 502 || !strings.Contains(body, "ended before it was complete") {
			t.Errorf("non-streamed cut = (%d, %s), want 502 ended before it was complete", code, body)
		}
		recs := usage.Load(time.Time{})
		if len(recs) != 1 || !recs[0].Failed() {
			t.Errorf("usage records = %+v, want 1 failed record", recs)
		}
	})

	// Normal WorkBuddy streams that carry a finish_reason must complete cleanly.
	for name, tc := range map[string]struct {
		path, req, chunks, wantBody, stop string
	}{
		"relay stop":             {"/v1/chat/completions", chatReq, wbWholeTextChunk + "data: [DONE]\n\n", `"finish_reason":"stop"`, "stop"},
		"relay tool_calls":       {"/v1/chat/completions", chatReq, wbWholeToolChunk, `"finish_reason":"tool_calls"`, "tool_calls"},
		"translated stream stop": {"/v1/messages", `{"model":"tunnel-test/workbuddy-ai/deepseek-v4.1-flash","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`, wbWholeTextChunk + "data: [DONE]\n\n", `"stop_reason":"end_turn"`, "stop"},
		"translated whole tool":  {"/v1/messages", anthNonStream, wbWholeToolChunk + "data: [DONE]\n\n", `"stop_reason":"tool_use"`, ""},
	} {
		t.Run("whole/"+name, func(t *testing.T) {
			fresh(t)
			up, _ := chatCutServer(t, tc.chunks)
			if err := provider.Save(provider.Provider{ID: "tunnel-test", Name: "tunnel-test", Key: "k", Models: []string{"workbuddy-ai/deepseek-v4.1-flash"}, Chat: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			code, body := post(t, tc.path, tc.req)
			if code != 200 || strings.Contains(body, "ended before it was complete") || !strings.Contains(body, tc.wantBody) {
				t.Fatalf("whole reply failed: %d %s", code, body)
			}
			recs := usage.Load(time.Time{})
			if len(recs) != 1 || recs[0].Failed() || (tc.stop != "" && recs[0].Stop != tc.stop) {
				t.Errorf("usage records = %+v, want 1 non-failed record with stop=%q", recs, tc.stop)
			}
		})
	}
}

func TestPrefillHowSkipsWorkBuddyAndRemotePrefix(t *testing.T) {
	wbTunnel := provider.Provider{ID: "tunnel-test", Chat: "http://127.0.0.1:55600/v1"}
	if got := prefillHow(wbTunnel, provider.Chat, "workbuddy-ai/deepseek-v4.1-flash"); got != "" {
		t.Errorf("prefillHow(wbTunnel, Chat) = %q, want empty", got)
	}
	remote := provider.Provider{ID: "tunnel-test", Preset: provider.RemoteReroutePreset, Chat: "http://127.0.0.1:55600/v1"}
	if got := prefillHow(remote, provider.Chat, "deepseek/deepseek-chat"); got != "" {
		t.Errorf("prefillHow(remote prefix, Chat) = %q, want empty", got)
	}
}
