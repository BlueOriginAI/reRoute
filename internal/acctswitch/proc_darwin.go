//go:build darwin

package acctswitch

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/remocode/reroute/internal/netproxy"
	"github.com/remocode/reroute/internal/proc"
)

// matchesProgram confirms the executable, or the script passed to Node by an npm launcher.
func (p osProcessControl) matchesProgram(pid int, exe string) bool {
	if p.confirmExecutable(exe) {
		return true
	}
	if p.nodeEntrypoint == "" || filepath.Base(exe) != "node" {
		return false
	}
	script := proc.FirstArgument(pid)
	if !filepath.IsAbs(script) {
		return false
	}
	real, err := filepath.EvalSymlinks(script)
	return err == nil && strings.HasSuffix(real, p.nodeEntrypoint)
}

func (p osProcessControl) FindMatching(ctx context.Context, patterns []string) ([]ProcInfo, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	cmd := proc.CommandContext(ctx, "/bin/ps", "-axo", "pid=,command=")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	selfPID := os.Getpid()
	var matched []ProcInfo
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		s := strings.TrimSpace(string(line))
		if s == "" {
			continue
		}
		fields := strings.Fields(s)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 1 || pid == selfPID {
			continue
		}
		cmdline := strings.TrimSpace(s[len(fields[0]):])
		lower := strings.ToLower(cmdline)
		for _, pat := range patterns {
			if pat != "" && strings.Contains(lower, strings.ToLower(pat)) {
				exe, err := proc.Executable(pid)
				if err != nil || !p.matchesProgram(pid, exe) {
					break
				}
				matched = append(matched, ProcInfo{
					PID:  pid,
					Name: filepath.Base(exe),
					Cmd:  cmdline,
				})
				break
			}
		}
	}
	return matched, nil
}

func (p osProcessControl) Stop(ctx context.Context, patterns []string, timeout time.Duration, forceKill bool) error {
	procs, err := p.FindMatching(ctx, patterns)
	if err != nil {
		return err
	}
	if len(procs) == 0 {
		return nil
	}
	for _, pr := range procs {
		_ = syscall.Kill(pr.PID, syscall.SIGTERM)
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		rem, err := p.FindMatching(ctx, patterns)
		if err == nil && len(rem) == 0 {
			return nil
		}
	}
	rem, err := p.FindMatching(ctx, patterns)
	if err != nil {
		return err
	}
	if len(rem) == 0 {
		return nil
	}
	if !forceKill {
		return fmt.Errorf("%w: %d process(es) still running", ErrClientRunning, len(rem))
	}
	for _, pr := range rem {
		_ = syscall.Kill(pr.PID, syscall.SIGKILL)
	}
	time.Sleep(300 * time.Millisecond)
	rem, _ = p.FindMatching(ctx, patterns)
	if len(rem) > 0 {
		return fmt.Errorf("%w: %d process(es) survived SIGKILL", ErrClientRunning, len(rem))
	}
	return nil
}

func detectedProxyURL() string {
	req, err := http.NewRequest(http.MethodGet, "https://daily-cloudcode-pa.googleapis.com", nil)
	if err != nil {
		return ""
	}
	u, err := netproxy.Func(req)
	if err != nil || u == nil {
		return ""
	}
	return u.String()
}

func (osProcessControl) LaunchApp(ctx context.Context, appNameOrPath string) error {
	if appNameOrPath == "" {
		return ErrNotInstalled
	}
	var args []string
	if proxy := detectedProxyURL(); proxy != "" {
		args = append(args,
			"--env", "HTTPS_PROXY="+proxy,
			"--env", "HTTP_PROXY="+proxy,
			"--env", "ALL_PROXY="+proxy,
			"--env", "https_proxy="+proxy,
			"--env", "http_proxy="+proxy,
			"--env", "all_proxy="+proxy,
		)
	}
	args = append(args, "-a", appNameOrPath)
	cmd := proc.CommandContext(ctx, "/usr/bin/open", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("launch %s: %w (%s)", appNameOrPath, err, strings.TrimSpace(string(out)))
	}
	return nil
}
