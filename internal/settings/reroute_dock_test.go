package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRerouteDockDefaultAndSavedChoice(t *testing.T) {
	for _, tc := range []struct {
		name, raw    string
		dock, window bool
	}{
		{"new installation", "", false, true},
		{"saved hidden", "{}", false, false},
		{"explicit hidden", `{"dock":false}`, false, false},
		{"with window", `{"dockWindow":true}`, false, true},
		{"always shown", `{"dock":true}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if tc.raw != "" {
				if err := os.MkdirAll(filepath.Dir(Path()), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(Path(), []byte(tc.raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s, err := LoadChecked()
			if err != nil {
				t.Fatal(err)
			}
			if s.Dock != tc.dock || s.DockWindow != tc.window {
				t.Fatalf("dock=%v dockWindow=%v", s.Dock, s.DockWindow)
			}
			s.Dock = false
			s.DockWindow = false
			if err := Save(s); err != nil {
				t.Fatal(err)
			}
			if Load().Dock {
				t.Fatal("saved Hide choice was overridden by the default")
			}
		})
	}
}
