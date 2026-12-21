package cli

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/provider"
)

// endProbesOnSignal ensures probe subprocesses are terminated before reroute
// exits on a signal so they are not reparented to init. The desktop app
// takes SIGINT and SIGTERM back via ownSignals once Wails handles shutdown.
func endProbesOnSignal() {
	caught = nil
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(s) {
			caught = append(caught, s)
		}
	}
	if len(caught) == 0 {
		return
	}
	onSignal = make(chan os.Signal, 1)
	signal.Notify(onSignal, caught...)
	go func(sigs chan os.Signal) {
		for s := range sigs {
			proc.EndProbes()
			provider.FlushServed() // a gateway's last answers, noted and not yet written
			gateway.FlushSticks()  // and who answered which conversation
			die(s)
		}
	}(onSignal)
}

// caught are the signals endProbesOnSignal asked for; onSignal is where
// they come.
var (
	caught   []os.Signal
	onSignal chan os.Signal
)

// die ends reroute of s, as s would have had there been no handler.
var die = func(s os.Signal) {
	raise(s)
	code := 1
	if n, ok := s.(syscall.Signal); ok {
		code = 128 + int(n)
	}
	os.Exit(code)
}

// ownSignals hands SIGINT and SIGTERM back so the desktop app quits cleanly
// through Wails OnShutdown. SIGHUP remains caught so a terminal closing under
// the app still ends its probes first.
func ownSignals() {
	if onSignal == nil {
		return
	}
	signal.Stop(onSignal)
	for _, s := range caught {
		if s == syscall.SIGHUP {
			signal.Notify(onSignal, s)
		}
	}
}
