//go:build !windows

package cli

import (
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// deaths records what the signal handler would die of, and takes the
// handler down after the test.
func deaths(t *testing.T, sigs ...os.Signal) chan os.Signal {
	t.Helper()
	for _, s := range sigs {
		if signal.Ignored(s) {
			t.Skipf("%v is ignored here", s)
		}
	}
	died := make(chan os.Signal, 4)
	old := die
	die = func(s os.Signal) { died <- s }
	t.Cleanup(func() {
		if onSignal != nil {
			signal.Stop(onSignal)
			onSignal = nil
		}
		die = old
	})
	return died
}

func send(t *testing.T, s syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), s); err != nil {
		t.Fatal(err)
	}
}

func diesOf(t *testing.T, died chan os.Signal, want os.Signal) {
	t.Helper()
	select {
	case s := <-died:
		if s != want {
			t.Fatalf("died of %v, want %v", s, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("%v didn't end reroute", want)
	}
}

func livesOn(t *testing.T, died chan os.Signal, why string) {
	t.Helper()
	select {
	case s := <-died:
		t.Fatalf("reroute died of %v %s", s, why)
	case <-time.After(300 * time.Millisecond):
	}
}

// a command that doesn't quit on a signal itself ends its probes and dies
// of the signal
func TestSignalEndsReroute(t *testing.T) {
	died := deaths(t, syscall.SIGTERM)
	endProbesOnSignal()
	send(t, syscall.SIGTERM)
	diesOf(t, died, syscall.SIGTERM)
}

// the app takes SIGINT and SIGTERM back so the signal reaches Wails' own
// handling rather than terminating before OnShutdown runs.
func TestOwnSignalsHandsThemBack(t *testing.T) {
	died := deaths(t, syscall.SIGTERM)
	endProbesOnSignal()
	ownSignals()
	theirs := make(chan os.Signal, 1) // the app's own
	signal.Notify(theirs, syscall.SIGTERM)
	defer signal.Stop(theirs)
	send(t, syscall.SIGTERM)
	select {
	case <-theirs:
	case <-time.After(3 * time.Second):
		t.Fatal("the app's own handling didn't get SIGTERM")
	}
	livesOn(t, died, "before the app could quit its own way")
}

// SIGHUP is retained so closing a terminal under the app still ends probes
// before reroute exits.
func TestOwnSignalsKeepsHangUp(t *testing.T) {
	died := deaths(t, syscall.SIGHUP)
	endProbesOnSignal()
	ownSignals()
	send(t, syscall.SIGHUP)
	diesOf(t, died, syscall.SIGHUP)
}
