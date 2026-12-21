package provider

import "testing"

// WorkBuddy's Chat streams name a finish_reason on every whole reply, so a
// stream of its that ends without one was cut. A model reached through a
// remote reroute names the provider as its prefix, and is held to the same
// rule; another vendor's Chat stream keeps the old reading.
func TestChatFinishes(t *testing.T) {
	for _, tt := range []struct {
		id, model string
		want      bool
	}{
		{"workbuddy", "deepseek-v4.1-flash", true},
		{"workbuddy-ai", "deepseek-v4.1-flash", true},
		{"workbuddy-ai-plugin", "deepseek-v4.1-flash", true},
		{"tunnel-d63119ed", "workbuddy-ai/deepseek-v4.1-flash", true},
		{"tunnel-d63119ed", "workbuddy/deepseek-v4.1-flash", true},
		{"tunnel-d63119ed", "group/deepseek-v4.1-flash", false},
		{"other", "deepseek-v4.1-flash", false},
		{"other", "workbuddy-ai/deepseek-v4.1-flash", true},
	} {
		if got := (Provider{ID: tt.id}).ChatFinishes(tt.model); got != tt.want {
			t.Errorf("%s %s: %v, want %v", tt.id, tt.model, got, tt.want)
		}
	}
}
