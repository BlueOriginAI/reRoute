package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/remocode/reroute/internal/proc"
	"golang.org/x/sys/unix"
)

// Only the explicit disconnect button calls this. Disconnect also runs in
// previews and profile changes, where processes must never be touched.
func (a *Agent) CanQuitOnDisconnect() bool {
	return a.Plugin == "" && a.WSL == "" && (a.Bin != "" || cliSpecs[a.ID].at != "" || strings.HasPrefix(a.ID, "omp#") || len(a.quitApps()) > 0)
}

// quitApps identifies running applications through NSWorkspace, including
// apps whose main executable is simply Electron. An id starts with '@', a
// bundle filename is taken from the corresponding agent's install detector.
func (a *Agent) quitApps() []string {
	if a.ID == "codex" {
		return []string{"@" + desktopApps["codex"].id, "@com.openai.chat"}
	}
	if d, ok := desktopApps[a.ID]; ok {
		return []string{"@" + d.id}
	}
	if d, ok := restartApps[a.ID]; ok {
		return []string{"@" + d.mac.id}
	}
	return disconnectAppKeys[a.ID]
}

var disconnectAppKeys = map[string][]string{
	"kirocrew":        {"@" + kiroCrewApp.id},
	"raycast":         {"@" + raycastApp.id},
	"openpencil":      {"@" + openPencilApp.id},
	"minimax-code":    {"@com.minimax.agent.cn", "MiniMax Code.app"},
	"aside":           {"Aside.app"},
	"grok-app":        {"@com.grokapp.grok-app"},
	"zed":             {"@dev.zed.Zed", "@dev.zed.Zed-Preview"},
	"vscode":          {"@com.microsoft.VSCode"},
	"vscode-insiders": {"@com.microsoft.VSCodeInsiders"},
	"vscodium":        {"@com.vscodium"},
	"t3code":          {"T3 Code.app", "T3 Code (Alpha).app"},
	"openchamber":     {"OpenChamber.app"},
	"zcode":           {"ZCode.app"},
	"pencil":          {"Pencil.app", "pen.dev.app"},
	ScienceID:         {scienceName + ".app"},
	"hanako":          {"OpenHanako.app"},
	"lody":            {"Lody.app", "Lody OSS.app", "Lody Nightly.app"},
	"aionui":          {"AionUi.app"},
	"alma":            {"Alma.app"},
	"cindy":           {"Cindy.app"},
	"opencode":        {"OpenCode.app"},
	"goose":           {"Goose.app"},
	"air":             {"JetBrains Air.app"},
	CursorLocalID:     {cursorLocalName + ".app"},
}

const quitRunningApplications = `ObjC.import('AppKit')
function run(argv) {
  const keys = JSON.parse(argv[0]), cutoff = Number(argv[1])
  const all = $.NSWorkspace.sharedWorkspace.runningApplications
  const pending = []
  for (let i = 0; i < all.count; i++) {
    const app = all.objectAtIndex(i)
    const id = ObjC.unwrap(app.bundleIdentifier)
    const url = app.bundleURL
    if (!url || !keys.includes('@' + id) && !keys.includes(ObjC.unwrap(url.lastPathComponent))) continue
    if (app.launchDate.timeIntervalSince1970 * 1000 > cutoff) continue
    if (!app.terminate) throw Error('Quit was declined by ' + id)
    pending.push(app)
  }
  const deadline = Date.now() + 8000
  while (pending.some(app => !app.isTerminated) && Date.now() < deadline) $.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(0.1))
  const open = pending.filter(app => !app.isTerminated)
  if (open.length) throw Error('Still running: ' + open.map(app => ObjC.unwrap(app.localizedName)).join(', '))
}`

func (a *Agent) QuitAfterDisconnect(ctx context.Context, before time.Time) error {
	if !a.CanQuitOnDisconnect() || proc.Isolated() {
		return nil
	}
	cli := a
	if strings.HasPrefix(a.ID, "omp#") {
		cli = &Agent{ID: "omp", Bin: "omp"}
	}
	bin, spec := cli.cliBin()
	if bin == "" && cli.Bin != "" {
		bin = proc.FindTool(cli.Bin)
	}
	real, _ := filepath.EvalSymlinks(bin)
	// Goose and pressly/goose share a command. Only the known Block
	// formula is identifiable from that command's path.
	if cli.ID == "goose" && !strings.Contains(real, "/block-goose-cli/") {
		bin, real = "", ""
	}
	var problems []error
	if bin != "" || len(spec.npm) > 0 {
		problems = append(problems, a.quitCLI(ctx, before, bin, real, spec))
	}
	if apps := a.quitApps(); len(apps) > 0 {
		names, _ := json.Marshal(apps)
		out, err := proc.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", quitRunningApplications, string(names), fmt.Sprint(before.UnixMilli())).CombinedOutput()
		problems = append(problems, cmdErr(out, err))
	}
	return errors.Join(problems...)
}

type quitPID struct {
	pid   int
	start unix.Timeval
}

func (p quitPID) running() bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", p.pid)
	return err == nil && k.Proc.P_pid == int32(p.pid) && k.Proc.P_starttime == p.start && k.Proc.P_stat != 5 // Darwin SZOMB
}

func (a *Agent) quitCLI(ctx context.Context, before time.Time, bin, real string, spec cliSpec) error {
	ps, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return err
	}
	var pending []quitPID
	var problems []error
	for _, k := range ps {
		p := quitPID{int(k.Proc.P_pid), k.Proc.P_starttime}
		if p.pid <= 1 || p.pid == os.Getpid() || time.Unix(p.start.Unix()).After(before) {
			continue
		}
		raw, err := unix.SysctlRaw("kern.procargs2", p.pid)
		if err != nil || !a.matchesQuitCLI(raw, bin, real, spec) || !p.running() {
			continue
		}
		if err := unix.Kill(p.pid, unix.SIGTERM); err != nil && err != unix.ESRCH {
			problems = append(problems, fmt.Errorf("%s (pid %d): %w", a.Name, p.pid, err))
		} else {
			pending = append(pending, p)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(pending) > 0 {
		pending = slices.DeleteFunc(pending, func(p quitPID) bool { return !p.running() })
		if len(pending) == 0 {
			break
		}
		if time.Now().After(deadline) {
			problems = append(problems, fmt.Errorf("%s still running (pid %d)", a.Name, pending[0].pid))
			break
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), errors.Join(problems...))
		case <-time.After(100 * time.Millisecond):
		}
	}
	return errors.Join(problems...)
}

// KERN_PROCARGS2 has the kernel executable path, padding, argc nul-terminated
// argv strings and the environment. Match the executable or interpreter's
// script, never an arbitrary argument mentioning an agent.
func (a *Agent) matchesQuitCLI(raw []byte, bin, real string, spec cliSpec) bool {
	if len(raw) < 5 {
		return false
	}
	argc := int(binary.NativeEndian.Uint32(raw))
	exe, tail, ok := bytes.Cut(raw[4:], []byte{0})
	if !ok || argc < 1 || argc > len(tail) {
		return false
	}
	path := string(exe)
	if !filepath.IsAbs(path) || strings.Contains(path, ".app/Contents/") {
		return false
	}
	tail = bytes.TrimLeft(tail, "\x00")
	var script string
	for i := 0; i < argc; i++ {
		var arg []byte
		arg, tail, ok = bytes.Cut(tail, []byte{0})
		if !ok {
			return false
		}
		if i == 1 {
			script = string(arg)
		}
	}
	switch filepath.Base(path) {
	case "node", "bun", "deno", "python", "python3", "bash", "sh":
		if !filepath.IsAbs(script) {
			return false
		}
		path = script
	}
	match := path == bin || path == real
	// An already-open native Claude can still be running yesterday's version.
	if a.ID == "claude" && strings.Contains(real, "/.local/share/claude/versions/") {
		match = match || filepath.Dir(path) == filepath.Dir(real)
	}
	if !match {
		for _, pkg := range spec.npm {
			_, entry, found := strings.Cut(path, "/node_modules/"+pkg+"/")
			// Some npm launchers exec their platform-native companion.
			if found && (filepath.Base(path) == a.Bin || filepath.Base(entry) == filepath.Base(real) && !strings.Contains(entry, "/node_modules/")) {
				match = true
				break
			}
		}
	}
	if !match {
		return false
	}
	var homeKey, defaultDir string
	switch a.ID {
	case "codex":
		homeKey, defaultDir = "CODEX_HOME", ".codex"
	case "claude":
		homeKey, defaultDir = "CLAUDE_CONFIG_DIR", ".claude"
	case "dsh":
		homeKey, defaultDir = "DSH_HOME", ".dsh"
	case "minimax-code":
		homeKey, defaultDir = "MINIMAX_DATA_DIR", ".minimax"
	}
	if homeKey != "" {
		dir := quitEnv(tail, homeKey)
		if dir == "" {
			home := quitEnv(tail, "HOME")
			if home == "" {
				home, _ = os.UserHomeDir()
			}
			dir = filepath.Join(home, defaultDir)
		}
		return filepath.Clean(dir) == filepath.Clean(a.Dir)
	}
	if a.ID == "omp" || strings.HasPrefix(a.ID, "omp#") {
		profile := quitEnv(tail, "OMP_PROFILE")
		if profile == "" {
			profile = quitEnv(tail, "PI_PROFILE")
		}
		if ompProfileOK(profile) {
			return filepath.Base(filepath.Dir(a.Dir)) == profile && filepath.Base(filepath.Dir(filepath.Dir(a.Dir))) == "profiles"
		}
		return !strings.HasPrefix(a.ID, "omp#") && filepath.Base(filepath.Dir(filepath.Dir(a.Dir))) != "profiles"
	}
	return true
}

func quitEnv(env []byte, key string) string {
	for field := range bytes.SplitSeq(env, []byte{0}) {
		if value, ok := bytes.CutPrefix(field, []byte(key+"=")); ok {
			return string(value)
		}
	}
	return ""
}
