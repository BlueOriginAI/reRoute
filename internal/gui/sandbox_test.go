package gui

import (
	"path/filepath"
	"testing"

	"github.com/remocode/reroute/internal/agentenv"
)

type folderOnly struct{ Windows }

func (folderOnly) OpenFolder(string) error { return nil }

type stubWindows struct{}

func (stubWindows) HidePanel()                          {}
func (stubWindows) ShowMain(string)                     {}
func (stubWindows) Quit()                               {}
func (stubWindows) OpenURL(string) error                { return nil }
func (stubWindows) OpenFolder(string) error             { return nil }
func (stubWindows) ChooseFolder(string) (string, error) { return "", nil }
func (stubWindows) Copy(string) bool                    { return false }
func (stubWindows) FitPanel(int, Glide)                 {}
func (stubWindows) TintPanel([4]uint8, int) bool        { return false }
func (stubWindows) TintTitleBar([4]uint8, bool) bool    { return false }
func (stubWindows) SetTextSize(int)                     {}

func sandboxHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", "")
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	t.Setenv("APPDATA", "")
	t.Setenv("LOCALAPPDATA", "")
	return h
}
