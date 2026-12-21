package gui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/remocode/reroute/internal/agent"
	"github.com/remocode/reroute/internal/catalog"
	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/rerouteapp"
	"github.com/remocode/reroute/internal/tunnel"
	"github.com/remocode/reroute/internal/update"
	"github.com/remocode/reroute/internal/usage"
)

// served is the gateway this process serves, nil while another reroute
// has it.
var served atomic.Pointer[gateway.Server]

// backendCtx ends the gateway this process serves (stopServing).
var backendCtx, endBackend = context.WithCancel(context.Background())

// serving is the gateway this process serves, until it has finished.
var serving sync.WaitGroup

type tunnelOps interface {
	SetGateway(func() http.Handler)
	Start()
	Close()
	CloseKeepingProviders()
	OnSignIn()
	OnSignOut()
	Snapshot(context.Context, bool) tunnel.Snapshot
	SetHost(context.Context, bool, string) (tunnel.Snapshot, error)
	ConnectPeer(context.Context, string) (tunnel.Snapshot, error)
	DisconnectPeer(context.Context, string) (tunnel.Snapshot, error)
	UpdatePeerAccess(string, bool) error
	RemoveDevice(context.Context, string) (tunnel.Snapshot, error)
}

var getTunnelOps = func() tunnelOps {
	tm := rerouteapp.Tunnel()
	if tm == nil {
		return nil
	}
	return tm
}

var (
	tunnelMu      sync.Mutex
	tunnelArmed   atomic.Bool
	tunnelRunning bool
)

func init() {
	gateway.WhileServing = append(gateway.WhileServing, func(context.Context) {
		startTunnelWhileServing()
	})
}

func startTunnelWhileServing() {
	if !tunnelArmed.Load() {
		return
	}
	tm := getTunnelOps()
	if tm == nil {
		return
	}
	tunnelMu.Lock()
	defer tunnelMu.Unlock()
	if !tunnelArmed.Load() || tunnelRunning {
		return
	}
	tm.SetGateway(func() http.Handler {
		if cur := served.Load(); cur != nil {
			return cur.Handler()
		}
		return nil
	})
	tm.Start()
	tunnelRunning = true
}

func isTunnelRunning() bool {
	tunnelMu.Lock()
	defer tunnelMu.Unlock()
	return tunnelRunning
}

func closeTunnel(keepProviders bool) {
	tunnelArmed.Store(false)
	tunnelMu.Lock()
	running := tunnelRunning
	tunnelRunning = false
	tunnelMu.Unlock()
	if !running {
		return
	}
	if tm := getTunnelOps(); tm != nil {
		if keepProviders {
			tm.CloseKeepingProviders()
		} else {
			tm.Close()
		}
	}
}

func activeTunnel() (tunnelOps, error) {
	if tunnelArmed.Load() && !isTunnelRunning() {
		if served.Load() != nil {
			for deadline := time.Now().Add(500 * time.Millisecond); served.Load() != nil && !isTunnelRunning() && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !isTunnelRunning() {
			if gateway.ServedBy().Running {
				return nil, errors.New("another reroute serves the gateway; manage remote tunnels there")
			}
			return nil, errors.New("remote tunnel is unavailable")
		}
	}
	tm := getTunnelOps()
	if tm == nil {
		return nil, errors.New("remote tunnel is unavailable")
	}
	return tm, nil
}

// stopServing stops this process's gateway taking requests and returns
// once those in flight have finished.
func stopServing() {
	closeTunnel(false)
	endBackend()
	serving.Wait()
}

// startBackend starts what serves the page and the agents: the gateway,
// unless another reroute has it (then that one serves and this one only
// shows its status, and gw is nil — until that one is gone: a reroute left
// running from before an update, a reroute serve in a terminal), and the
// model lists kept warm.
func startBackend() (gw *gateway.Server) {
	gateway.Window = true // the routing this process serves is shown on its page
	// Only the process actually serving the gateway starts and manages
	// remote tunnels (and their tunnel-* entries in providers.json); a
	// secondary instance beside it waits until it takes over the gateway.
	tunnelArmed.Store(true)
	gw = serveGateway()
	go watchGateway(backendCtx, gatewayWatch)
	// the usage log parsed now, not when the tray panel first asks for
	// today's calls (CyberCaius)
	go usage.ReadAhead()
	// Codex's background app-server, restarted when it has the list from
	// before a change and no codex session is on it (luci)
	go agent.KeepCodexDaemonCurrent(backendCtx)
	// the Codex app, reopened once its account is used up and reroute is
	// its provider, which it reads only as it opens (MasterYi)
	go keepCodexAppSending(backendCtx)
	// the compactions reroute made in Codex's threads written as Codex's
	// own, so a thread goes on when Codex talks to OpenAI itself
	go agent.KeepCodexRolloutsPortable(backendCtx)
	// Model lists are fetched, never compiled in: whatever the agents can see
	// comes from the models.dev catalog plus each vendor's own /models answer.
	// Keep both halves warm without making the user click anything.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if catalog.Stale() {
			if err := catalog.Sync(ctx); err != nil {
				log.Println("catalog:", err)
			}
		}
		cancel()
		// A signed-in agent's list exists only at the vendor; fill it in the
		// first time so the picker never shows a stale snapshot.
		provider.FetchNew(20 * time.Second)
		// lists an older reroute wrote into agents' files, without what
		// it has learnt since (context windows, providers added)
		agent.SyncCatalog()
		// and fetched again each day it stays open, for new models' prices
		catalog.KeepFresh()
	}()
	return gw
}

// gatewayWatch is how often a reroute without the gateway looks for it gone.
const gatewayWatch = 15 * time.Second

// watchGateway takes the gateway up once the reroute that had it is gone,
// looking every so often until ctx ends: a watch that outlived it would
// start a gateway after this one has stopped serving.
func watchGateway(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		gatewayMu.Lock()
		if ctx.Err() == nil && served.Load() == nil && !gateway.Running() {
			serveGatewayLocked()
		}
		gatewayMu.Unlock()
	}
}

// takenSaid: the log has said the gateway's port is taken by one that
// doesn't answer, said once until it is free again.
var takenSaid atomic.Bool

// gatewayMu keeps one start of the gateway here at a time: the watch's,
// a restart's, a take-over's (takeover.go).
var gatewayMu sync.Mutex

// servedRun ends the gateway this process serves, and is closed once it
// has, for a restart; under gatewayMu.
var servedRun struct {
	stop context.CancelFunc
	done chan struct{}
}

// serveGateway starts the gateway here when no reroute has it: the one
// started, or nil.
func serveGateway() *gateway.Server {
	gatewayMu.Lock()
	defer gatewayMu.Unlock()
	return serveGatewayLocked()
}

func serveGatewayLocked() *gateway.Server {
	// handing over, the one there is this one's predecessor, which lets go
	// once this one listens beside it
	// so is the one that handed this one its socket, still finishing its
	// requests on it (gui/handover.go)
	if !gateway.Handover && !gateway.Inherited() {
		if o := gateway.ServedBy(); o.Running {
			if update.Newer(gateway.Version, o.Version) {
				log.Printf("gateway: reroute %s serves %s, older than this one (%s); agents' requests go through it until it quits", o.Version, gateway.URL(), gateway.Version)
			}
			return nil
		}
		// a reroute too busy to answer the question in time (a small
		// server, one starting), or another program, has the port: a
		// second listen only fails (K.Liu on Discord: reroute web beside
		// the service logged "bind: address already in use")
		if gateway.Taken() {
			if !takenSaid.Swap(true) {
				log.Printf("gateway: %s is taken but doesn't answer as reroute yet; this reroute serves the gateway once it is free", gateway.URL())
			}
			return nil
		}
	}
	takenSaid.Store(false)
	gw := gateway.New()
	served.Store(gw)
	serving.Add(1)
	ctx, stop := context.WithCancel(backendCtx)
	done := make(chan struct{})
	servedRun.stop, servedRun.done = stop, done
	go func() {
		defer serving.Done()
		defer close(done)
		defer stop()
		if err := gw.ListenAndServe(ctx); err != nil {
			log.Println("gateway:", err)
			served.CompareAndSwap(gw, nil) // another took the port first
		}
	}()
	return gw
}
