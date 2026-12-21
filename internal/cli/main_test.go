package cli

import (
	"strings"
	"testing"

	"github.com/remocode/reroute/internal/agent"
)

func TestVersionAndHelpSkipStartUp(t *testing.T) {
	oldStartUp := startUp
	started := false
	startUp = func() { started = true }
	t.Cleanup(func() { startUp = oldStartUp })

	for _, args := range [][]string{
		{"-v"},
		{"--version"},
		{"version"},
		{"-h"},
		{"--help"},
		{"help"},
	} {
		if err := run(args); err != nil {
			t.Fatalf("run(%v): %v", args, err)
		}
		if started {
			t.Fatalf("run(%v) unexpectedly invoked startUp", args)
		}
	}
}

func TestRemovedCLICommandsRejectedWithoutStartUp(t *testing.T) {
	oldStartUp := startUp
	started := false
	startUp = func() { started = true }
	t.Cleanup(func() { startUp = oldStartUp })

	for _, cmd := range []string{
		"ls", "tui", "daemon",
		"quota", "providers", "accounts", "usage",
		"sessions", "update", "statusline", "healthcheck",
	} {
		err := run([]string{cmd})
		if err == nil {
			t.Fatalf("run([%q]) = nil, want error", cmd)
		}
		if !strings.Contains(err.Error(), "unknown command") || !strings.Contains(err.Error(), "desktop app") {
			t.Fatalf("run([%q]) error = %q, want unknown command + desktop app message", cmd, err)
		}
		if started {
			t.Fatalf("run([%q]) unexpectedly invoked startUp", cmd)
		}
	}
}

func TestDryRunFastPathSkipsStartUp(t *testing.T) {
	oldStartUp := startUp
	started := false
	startUp = func() { started = true }
	t.Cleanup(func() { startUp = oldStartUp })

	err := run([]string{agent.DryRunArg, "nonexistent-agent-id"})
	if err == nil {
		t.Fatal("run(DryRunArg, nonexistent) = nil, want error from agent.Find")
	}
	if started {
		t.Fatal("DryRunArg unexpectedly invoked startUp")
	}
}
