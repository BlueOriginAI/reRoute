package acctswitch

import (
	"context"
	"time"
)

// ProcessControl abstracts OS process discovery, graceful shutdown, and app launching.
// Tests inject a fake ProcessControl so no real processes are touched.
type ProcessControl interface {
	FindMatching(ctx context.Context, patterns []string) ([]ProcInfo, error)
	Stop(ctx context.Context, patterns []string, timeout time.Duration, forceKill bool) error
	LaunchApp(ctx context.Context, appNameOrPath string) error
}

// confirmExecutable checks the kernel-reported program path before a candidate
// can be reported as running or signaled.
type osProcessControl struct {
	confirmExecutable func(string) bool
	nodeEntrypoint    string
}

// ProcInfo identifies a running process matching a client pattern.
type ProcInfo struct {
	PID  int
	Name string
	Cmd  string
}
