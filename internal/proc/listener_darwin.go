package proc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// listeningOn asks lsof, which lists this user's processes.
func listeningOn(ctx context.Context, port int) ([]int, error) {
	lsof := "/usr/sbin/lsof"
	if _, err := os.Stat(lsof); err != nil {
		lsof = "lsof"
	}
	out, err := CommandContext(ctx, lsof, "-nP", "-a", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t").Output()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && len(bytes.TrimSpace(out)) == 0) {
		return nil, err
	}
	// lsof says 1 for none found
	return pids(string(out)), nil
}

// pids reads one id a line.
func pids(out string) []int {
	var ps []int
	seen := map[int]bool{}
	for _, l := range strings.Fields(out) {
		if n, err := strconv.Atoi(l); err == nil && n > 0 && !seen[n] {
			seen[n] = true
			ps = append(ps, n)
		}
	}
	return ps
}

// executable reads kern.procargs2: the argument count, then the path the
// process was started from.
func executable(pid int) (string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", err
	}
	if len(b) < 5 {
		return "", errors.New("no program path")
	}
	b = b[4:]
	if i := bytes.IndexByte(b, 0); i > 0 {
		return string(b[:i]), nil
	}
	return "", errors.New("no program path")
}

// FirstArgument returns argv[1] from the kernel, preserving spaces in script paths.
// The argument count bounds the result so an environment entry cannot be mistaken for argv[1].
func FirstArgument(pid int) string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 5 || binary.NativeEndian.Uint32(b[:4]) < 2 {
		return ""
	}
	_, args, ok := bytes.Cut(b[4:], []byte{0}) // executable path, then padding before argv[0]
	if !ok {
		return ""
	}
	_, args, ok = bytes.Cut(bytes.TrimLeft(args, "\x00"), []byte{0})
	if !ok {
		return ""
	}
	arg, _, ok := bytes.Cut(args, []byte{0})
	if !ok {
		return ""
	}
	return string(arg)
}
