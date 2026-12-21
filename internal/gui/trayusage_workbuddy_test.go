package gui

import (
	"github.com/remocode/reroute/internal/provider"
	"math"
	"testing"
	"time"
)

func TestTrayWorkBuddyCombined(t *testing.T) {
	card := func(pid, user string, amount, limit float64) provider.SubscriptionQuota {
		return provider.SubscriptionQuota{Provider: pid, User: user, Windows: []provider.QuotaWindow{{Name: "Credits", Unit: "credits", Amount: amount, Limit: limit}}}
	}
	a := card("workbuddy", "same", 90, 100)
	b := card("workbuddy-ai", "same", 90, 900)
	tests := []struct {
		name  string
		cards []provider.SubscriptionQuota
		want  string
	}{
		{"weighted across regions", []provider.SubscriptionQuota{a, b}, "82%"},
		{"duplicate card", []provider.SubscriptionQuota{a, a, b}, "82%"},
		{"plugin", []provider.SubscriptionQuota{card("workbuddy-plugin", "a", 90, 100), card("workbuddy-ai-plugin", "b", 90, 900)}, "82%"},
		{"missing", nil, "—"},
		{"unknown limit", []provider.SubscriptionQuota{a, card("workbuddy-ai", "b", 0, 0)}, "—"},
		{"invalid amount", []provider.SubscriptionQuota{a, card("workbuddy-ai", "b", math.NaN(), 100)}, "—"},
		{"spent", []provider.SubscriptionQuota{card("workbuddy", "a", 110, 100)}, "0%"},
		{"unused", []provider.SubscriptionQuota{card("workbuddy", "a", 0, 100)}, "100%"},
	}
	extra := a
	extra.Windows = append(append([]provider.QuotaWindow{}, a.Windows...), provider.QuotaWindow{Name: "Extra credits", Unit: "credits", Amount: 90, Limit: 900, Aside: true})
	tests = append(tests, struct {
		name  string
		cards []provider.SubscriptionQuota
		want  string
	}{"extra credits included", []provider.SubscriptionQuota{extra}, "82%"})
	failed := b
	failed.Error = "offline"
	tests = append(tests, struct {
		name  string
		cards []provider.SubscriptionQuota
		want  string
	}{"failed account", []provider.SubscriptionQuota{a, failed}, "—"})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			picked := trayPick(tt.cards, []string{"aggregate:workbuddy"}, time.Now())
			if len(picked) != 1 {
				t.Fatalf("expected one aggregate, got %d", len(picked))
			}
			got, _ := trayUsageText(picked[0], time.Now(), true, false)
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
	picked := trayPick([]provider.SubscriptionQuota{a, b}, []string{"aggregate:workbuddy", "workbuddy|same"}, time.Now())
	if len(picked) != 2 || picked[1].User != "same" {
		t.Fatal("individual selection lost")
	}
	used, _ := trayUsageText(picked[0], time.Now(), false, false)
	if used != "18%" {
		t.Fatalf("used preference: %s", used)
	}
}
