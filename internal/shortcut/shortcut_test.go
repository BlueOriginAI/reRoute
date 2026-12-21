package shortcut

import "testing"

func TestTarget(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Tools\reroute-windows-amd64.exe`:          `C:\Tools\reroute-windows-amd64.exe`,
		`C:\Tools\reroute.exe.old`:                    `C:\Tools\reroute.exe`,
		`C:\Tools\reroute.exe.old-3`:                  `C:\Tools\reroute.exe`,
		`C:\Tools\reroute.exe.new`:                    `C:\Tools\reroute.exe`,
		`C:\Tools\REROUTE.EXE.OLD`:                    `C:\Tools\REROUTE.EXE`,
		`C:\old\reroute.exe`:                          `C:\old\reroute.exe`,
		`C:\Tools\reroute.exe.older`:                  `C:\Tools\reroute.exe.older`,
		`/usr/local/bin/reroute`:                      `/usr/local/bin/reroute`,
		`C:\Users\me\Downloads\reroute (1).exe.old-2`: `C:\Users\me\Downloads\reroute (1).exe`,
	} {
		if got := Target(in); got != want {
			t.Errorf("Target(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStale(t *testing.T) {
	exe := "/tools/reroute.exe"
	for _, c := range []struct {
		target, dir string
		stale       bool
	}{
		{"", "", true},                             // no shortcut yet
		{"/tools/reroute.exe", "/tools", false},    // already this one
		{"/TOOLS/Reroute.EXE", "/Tools/", false},   // the same, in another case
		{"/downloads/reroute.exe", "/tools", true}, // the exe was moved
		{"/tools/reroute.exe", "/downloads", true}, // starts in another folder
		{"/tools/reroute.exe", "", true},           // in no folder
	} {
		if got := Stale(c.target, c.dir, exe); got != c.stale {
			t.Errorf("Stale(%q, %q) = %v, want %v", c.target, c.dir, got, c.stale)
		}
	}
}
