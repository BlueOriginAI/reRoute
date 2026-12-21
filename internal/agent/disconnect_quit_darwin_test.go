package agent

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/proc"
	"golang.org/x/sys/unix"
)

func TestDisconnectQuitSelectsAgent(t *testing.T) {
	home := t.TempDir()
	cases := []struct {
		id, bin, exe string
		args, env    []string
		want         bool
	}{
		{"codex", "codex", "/nvm/lib/node_modules/@openai/codex/node_modules/@openai/codex-darwin-arm64/vendor/aarch64-apple-darwin/bin/codex", []string{"--no-daemon"}, nil, true},
		{"codex", "codex", "/nvm/lib/node_modules/@openai/codex/bin/codex", nil, []string{"CODEX_HOME=/another/home"}, false},
		{"codex", "codex", "/bin/zsh", []string{"-c", "/tools/codex"}, nil, false},
		{"dsh", "dsh", "/usr/bin/node", []string{"/tools/dsh", "tui"}, nil, true},
		{"claude", "claude", "/tools/claude", nil, nil, true},
		{"dsh", "dsh", "/usr/bin/node", []string{"-e", "/tools/dsh"}, nil, false},
		{"claude", "claude", "/tools/codex", nil, nil, false},
	}
	for _, c := range cases {
		dir := filepath.Join(home, "."+c.id)
		a := &Agent{ID: c.id, Bin: c.bin, Dir: dir, Path: filepath.Join(dir, "config")}
		fields := append([]string{c.exe, "", c.exe}, c.args...)
		fields = append(fields, append([]string{"HOME=" + home}, c.env...)...)
		raw := binary.NativeEndian.AppendUint32(nil, uint32(1+len(c.args)))
		raw = append(raw, strings.Join(fields, "\x00")+"\x00"...)
		bin := "/tools/" + c.bin
		if got := a.matchesQuitCLI(raw, bin, bin, cliSpecs[c.id]); got != c.want {
			t.Errorf("%s %s %v = %v, want %v", c.id, c.exe, c.args, got, c.want)
		}
	}
	for _, id := range []string{"claude", "dsh", "codex"} {
		a := &Agent{ID: id, Bin: id}
		if !a.CanQuitOnDisconnect() || slices.Contains(a.quitApps(), "@com.openai.codex") != (id == "codex") {
			t.Errorf("quit targets for %s: %v", id, a.quitApps())
		}
	}
}

// Use two actual child processes with unique executable paths so the kernel
// enumeration, signal and exit check cannot target any developer session.
func TestDisconnectQuitStopsOnlySelectedProcess(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var bins []string
	var pids []int
	for _, name := range []string{"selected", "other"} {
		path := filepath.Join(dir, name)
		if err := os.Link(self, path); err != nil {
			t.Fatal(err)
		}
		cmd := proc.Command(path, "-test.run=^TestDisconnectQuitFixture$")
		hold, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = hold.Close() })
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		bins = append(bins, path)
		pids = append(pids, cmd.Process.Pid)
	}
	a := &Agent{ID: "fixture", Name: "fixture"}
	if err := a.quitCLI(context.Background(), time.Now(), bins[0], bins[0], cliSpec{}); err != nil {
		t.Fatal(err)
	}
	for i, pid := range pids {
		k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if alive := err == nil && k.Proc.P_pid == int32(pid) && k.Proc.P_stat != 5; alive != (i == 1) {
			t.Fatalf("child %d alive = %v", i, alive)
		}
	}
}

func TestDisconnectQuitFixture(t *testing.T) {
	if name := filepath.Base(os.Args[0]); name == "selected" || name == "other" {
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
	}
}
