package provider

import (
	"testing"
)

// The groups reroute finds merge a model however a vendor spells its id:
// Volcengine Ark's dated deepseek-v4-1-flash-260910 is ali's
// deepseek-v4.1-flash (kyzhouxu, #583). Models that differ stay apart.
func TestSameModelVendorSpellings(t *testing.T) {
	for in, want := range map[string]string{
		// Ark's YYMMDD snapshot
		"deepseek-v4-1-flash-260910":      "deepseek-v4-1-flash",
		"deepseek-v4.1-flash":             "deepseek-v4-1-flash",
		"DeepSeek-V4.1-Flash":             "deepseek-v4-1-flash",
		"deepseek-ai/DeepSeek-V4.1-Flash": "deepseek-v4-1-flash",
		"doubao-seed-1-6-250615":          "doubao-seed-1-6",
		"doubao-seed-1.6-thinking-250715": "doubao-seed-1-6-thinking",
		// Fireworks: its path, and "p" for the dot
		"accounts/fireworks/models/deepseek-v4p1-flash": "deepseek-v4-1-flash",
		"accounts/fireworks/models/qwen2p5-72b":         "qwen2-5-72b",
		// "_" for "-", and Vertex's "@" date
		"deepseek_v4_1_flash":      "deepseek-v4-1-flash",
		"claude-opus-5-5@20260801": "claude-opus-5-5",
		// not a date: kept
		"deepseek-v4-1-flash-128000": "deepseek-v4-1-flash-128000",
		"m-221301":                   "m-221301",
		"m-261301":                   "m-261301",
		"m-260100":                   "m-260100",
		"qwen3-235b-a22b-2507":       "qwen3-235b-a22b-2507",
		"kimi-k2-0905":               "kimi-k2-0905",
		"gpt-4o":                     "gpt-4o",
		"o3-pro":                     "o3-pro",
		"llama-3p":                   "llama-3p",
	} {
		if got := sameModel(in); got != want {
			t.Errorf("sameModel(%q) = %q, want %q", in, got, want)
		}
	}
	// genuinely different models: never one group
	for _, pair := range [][2]string{
		{"deepseek-v4-1-flash-260910", "deepseek-v4.1"},
		{"deepseek-v4-1-260910", "deepseek-v4.1-flash"},
		{"deepseek-v4.1-thinking", "deepseek-v4.1"},
		{"qwen3-235b-a22b-2507", "qwen3-235b-a22b"},
		{"claude-opus-5.5:batch", "claude-opus-5.5"},
		{"deepseek-v4.1-flash", "deepseek-v4.11-flash"},
	} {
		if sameModel(pair[0]) == sameModel(pair[1]) {
			t.Errorf("%s and %s merged as %s", pair[0], pair[1], sameModel(pair[0]))
		}
	}
	e := func(p, m string) Entry { return Entry{ID: p + "/" + m, Model: m, Name: m, Provider: Provider{ID: p}} }
	gs := autoGroups([]Entry{e("volcengine", "deepseek-v4-1-flash-260910"), e("ali-tp", "deepseek-v4.1-flash")})
	if len(gs) != 0 {
		t.Fatalf("groups: %+v", gs)
	}
}

// A provider added "Only through routing groups" whose relay lists a
// model by its display name ("GPT-6 Sol") joins the group reroute found
// for gpt-6-sol, as a tidy Claude id joins its own (Chill on Discord).
// Spaces, "_" and "-" are one gap; the words in them still count, so
// gpt-6 and its -mini or -sol stay apart, and so does OpenAI's dated
// snapshot from the alias.
func TestSameModelDisplayNameAsID(t *testing.T) {
	for in, want := range map[string]string{
		"GPT-6 Sol":          "gpt-6-sol",
		"GPT 6 Sol":          "gpt-6-sol",
		"gpt-6  sol":         "gpt-6-sol",
		"GPT_6 - Sol":        "gpt-6-sol",
		"\tGPT-6 Sol ":       "gpt-6-sol",
		"relay/GPT-6.1 Sol":  "gpt-6-1-sol",
		"GPT-6 Sol 20260901": "gpt-6-sol",
		"Claude Opus 5.5":    "claude-opus-5-5",
		"gpt-4o-2024-08-06":  "gpt-4o-2024-08-06",
	} {
		if got := sameModel(in); got != want {
			t.Errorf("sameModel(%q) = %q, want %q", in, got, want)
		}
	}
	for _, pair := range [][2]string{
		{"GPT-6 Sol", "gpt-6"},
		{"GPT-6", "gpt-6-sol"},
		{"GPT-6 Mini", "gpt-6"},
		{"GPT-6 Sol Mini", "gpt-6-sol"},
		{"GPT-6 Sol", "gpt-6-sol:batch"},
		{"gpt-4o-2024-08-06", "gpt-4o"},
	} {
		if sameModel(pair[0]) == sameModel(pair[1]) {
			t.Errorf("%s and %s merged as %s", pair[0], pair[1], sameModel(pair[0]))
		}
	}

	prefsHome(t)
	if err := Save(Provider{ID: "x", Name: "X", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"gpt-6-sol", "gpt-6-mini"}}); err != nil {
		t.Fatal(err)
	}
	if err := Save(Provider{ID: "y", Name: "Y", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"GPT-6 Sol", "GPT 6", "GPT-6 Sol Mini"}, Unlisted: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := FindGroup("auto/gpt-6-sol"); ok {
		t.Fatal("display spelling joined distinct upstream names")
	}
}
