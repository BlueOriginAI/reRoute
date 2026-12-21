package plugin

import (
	"encoding/json"
	"testing"
)

func TestLegacyPluginManifestNames(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{"rebar", `{"rebar":{"kind":"rebar"}}`, "rebar"},
		{"magpie", `{"magpie":{"kind":"magpie"}}`, "magpie"},
		{"rebar before magpie", `{"rebar":{"kind":"rebar"},"magpie":{"kind":"magpie"}}`, "rebar"},
		{"current wins", `{"reroute":{"kind":"current"},"rebar":{"kind":"rebar"}}`, "current"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v struct {
				Manifest struct {
					Kind string `json:"kind"`
				} `json:"reroute"`
			}
			if err := json.Unmarshal(withLegacyKey([]byte(tc.input)), &v); err != nil {
				t.Fatal(err)
			}
			if v.Manifest.Kind != tc.want {
				t.Fatalf("got %q, want %q", v.Manifest.Kind, tc.want)
			}
		})
	}
}
