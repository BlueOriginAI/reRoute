//go:build !nogui

package gui

import (
	"os"
	"runtime"
)

// panelHides keeps focus-follows-mouse compositor behavior for the tray panel.
func (h *host) panelHides() bool {
	return !focusFollowsMouse()
}

// focusFollowsMouse: under a tiling compositor a pointer moved off the
// panel takes focus with it, so the panel would close as the user moved
// away to read what it says. Wails doesn't hide its HideOnFocusLost
// windows there either (detectFocusFollowsMouse in
// pkg/application/environment_linux.go); the panel's own rule keeps that.
func focusFollowsMouse() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	return os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" ||
		os.Getenv("SWAYSOCK") != "" ||
		os.Getenv("I3SOCK") != ""
}
