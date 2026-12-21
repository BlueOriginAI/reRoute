package acctswitch

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/remocode/reroute/internal/proc"
)

// Use a harmless CLI in each install layout, with both spellings of argv[0].
func TestCLIProcessIdentity(t *testing.T) {
	ag := NewAntigravityAdapter(nil, nil)
	cx := NewCodexAdapter(nil, nil)
	cl := NewClaudeAdapter(nil, nil)
	for _, tc := range []struct {
		name, binary string
		control      ProcessControl
		patterns     []string
	}{
		{"agy", "agy", ag.procs, ag.processPatterns()},
		{"codex", "codex", cx.procs, cx.processPatterns()},
		{"claude", "claude", cl.procs, cl.processPatterns()},
		{"claude", ".local/share/claude/versions/2.1.326", cl.procs, cl.processPatterns()},
	} {
		t.Run(tc.binary, func(t *testing.T) {
			checkCLIProcessIdentity(t, tc.name, tc.binary, tc.control, tc.patterns)
		})
	}
}

func checkCLIProcessIdentity(t *testing.T, name, binary string, control ProcessControl, patterns []string) {
	path := filepath.Join(t.TempDir(), binary)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(self, path); err != nil {
		t.Fatal(err)
	}
	start := func(executable, argv0 string) int {
		t.Helper()
		cmd := proc.Command(executable)
		cmd.Args[0] = argv0
		if executable == path {
			cmd.Args = append(cmd.Args, "-test.run=^TestCLIProcessHelper$")
			cmd.Env = append(os.Environ(), "REROUTE_CLI_TEST_CHILD=1")
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			stdin.Close()
			cmd.Wait()
		})
		return cmd.Process.Pid
	}
	short := start(path, name)
	absolute := start(path, path)
	impostor := start("/bin/cat", path)
	running, err := control.FindMatching(t.Context(), patterns)
	if err != nil {
		t.Fatal(err)
	}
	found := map[int]bool{}
	for _, pr := range running {
		found[pr.PID] = true
	}
	if !found[short] || !found[absolute] || found[impostor] {
		t.Fatalf("short=%t, absolute=%t, unrelated=%t", found[short], found[absolute], found[impostor])
	}
}

func TestCLIProcessHelper(t *testing.T) {
	if os.Getenv("REROUTE_CLI_TEST_CHILD") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}

func TestNodeCLIProcessIdentity(t *testing.T) {
	node, ok := findExecutable("node")
	if !ok {
		t.Skip("Node not installed")
	}
	cx := NewCodexAdapter(nil, nil)
	cl := NewClaudeAdapter(nil, nil)
	for _, tc := range []struct {
		name, entry string
		control     ProcessControl
		patterns    []string
	}{
		{"codex", "@openai/codex/bin/codex.js", cx.procs, cx.processPatterns()},
		{"claude", "@anthropic-ai/claude-code/cli.js", cl.procs, cl.processPatterns()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			entry := filepath.Join(dir, "with spaces", "node_modules", tc.entry)
			if err := os.MkdirAll(filepath.Dir(entry), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry, []byte("process.stdin.resume()"), 0600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, tc.name)
			if err := os.Symlink(entry, link); err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) int {
				cmd := proc.Command(node, args...)
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { in.Close(); cmd.Wait() })
				return cmd.Process.Pid
			}
			client := run(link)
			other := run("-e", "process.stdin.resume()", link)
			list, err := tc.control.FindMatching(t.Context(), tc.patterns)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[int]bool{}
			for _, pr := range list {
				seen[pr.PID] = true
			}
			if !seen[client] || seen[other] {
				t.Fatalf("launcher=%t unrelated Node=%t", seen[client], seen[other])
			}
		})
	}
}
