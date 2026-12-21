// Package cli is reroute's binary entrypoint: it launches the desktop app
// (tray, quick panel, or main window) and the internal stdio helper
// subprocesses spawned by agents.
package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/remocode/reroute/internal/agent"
	"github.com/remocode/reroute/internal/appdir"
	"github.com/remocode/reroute/internal/catalog"
	"github.com/remocode/reroute/internal/claudebridge"
	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/imagemcp"
	"github.com/remocode/reroute/internal/netproxy"
	"github.com/remocode/reroute/internal/pluginrt"
	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/sessions"
	"github.com/remocode/reroute/internal/settings"
	"github.com/remocode/reroute/internal/update"
)

// version is the root main package's, set at build time
// (-ldflags "-X main.version=…") and handed over by Main.
var version = "dev"

const usage = `reRoute — desktop and server AI model router and gateway

  reroute                open the desktop app (window + menu bar icon)
  reroute tray           start in the menu bar only
  reroute panel          toggle the menu bar quick panel
  reroute serve          run the headless gateway (--web[=host:port] [--lan] [--gateway])
  reroute web            serve the management web UI + gateway (--addr host:port [--lan] [--gateway])
  reroute gateway-key    manage gateway API keys (list | add | rotate | remove | limit | models | accounts)
  reroute --version      print version
  reroute --help         show this help
`

// Main runs reroute with os.Args, at the version the build was stamped with.
func Main(v string) {
	version = v
	ignored, err := appdir.CheckEnv()
	if err != nil {
		if len(os.Args) > 1 {
			switch os.Args[1] {
			case "-v", "--version", "version":
				fmt.Println("reroute", version)
				return
			case "-h", "--help", "help":
				fmt.Print(usage)
				return
			}
		}
		fmt.Fprintln(os.Stderr, "reroute:", err)
		os.Exit(1)
	}
	slices.Sort(ignored)
	for _, v := range ignored {
		fmt.Fprintf(os.Stderr, "reroute: ignoring %s: not an absolute path (the programs reroute starts still get it)\n", v)
	}
	if provider.TookOpenedURL(os.Args[1:]) {
		// Claude Code, signing in for reroute, handed over the page to open
		return
	}
	endProbesOnSignal()
	gateway.Version = version
	netproxy.Install()
	err = run(os.Args[1:])
	proc.EndProbes()
	sessions.Saved()
	if err != nil {
		if msg := err.Error(); msg != "" {
			fmt.Fprintln(os.Stderr, "reroute:", msg)
		}
		os.Exit(1)
	}
}

// syncAgentsOnChange schedules agent config updates behind catalog writes.
func syncAgentsOnChange() { catalog.Changed = agent.SyncCatalogSoon }

// makeDirs creates $HOME and the XDG folders when they do not exist yet.
func makeDirs() {
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		d := os.Getenv(k)
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		if _, err := os.Stat(d); errors.Is(err, os.ErrNotExist) {
			_ = os.MkdirAll(d, 0o700)
		}
	}
}

// startUp brings reroute's and its agents' on-disk state up to date before the
// desktop app reads them; a var so tests can verify whether startup ran.
var startUp = func() {
	update.AwaitPredecessor()
	makeDirs()
	settings.Migrate()
	if _, err := pluginrt.Settle(); err != nil {
		fmt.Fprintf(os.Stderr, "reroute: plugins.yml: %v\n", err)
	}
	if _, err := pluginrt.Refresh(); err != nil {
		fmt.Fprintf(os.Stderr, "reroute: plugins.yml: %v\n", err)
	}
	release := provider.Hold()
	agent.RenameLegacy()
	agent.MoveCursorEfforts()
	agent.MoveAntigravityEfforts()
	agent.MoveOffAccountIDs()
	release()
}

// prepareDesktop runs startup migrations and wires the gateway's agent hooks
// before entering the desktop shell.
func prepareDesktop() {
	startUp()
	syncAgentsOnChange()
	gateway.StandIn = agent.StandIn
	gateway.ClassifierStandIn = agent.ClassifierStandIn
	gateway.CodexOwnOnly = agent.CodexOwnOnly
	gateway.CodexSideModel = agent.CodexSideModel
	gateway.CodexSideSet = agent.CodexSideSet
	gateway.WhileServing = append(gateway.WhileServing,
		agent.KeepDshWired,
		agent.KeepCursorLocalEnv,
		agent.KeepClaudeScience,
	)
}

func run(args []string) error {
	was := catalog.Changed
	defer func() {
		agent.SyncCatalogSettled()
		catalog.Changed = was
	}()

	// Fast paths that avoid running startup migrations or starting plugin hosts:
	if len(args) == 2 && args[0] == agent.DryRunArg {
		return agent.DryRun(args[1])
	}
	if len(args) > 0 {
		switch args[0] {
		case "-v", "--version", "version":
			fmt.Println("reroute", version)
			return nil
		case "-h", "--help", "help":
			fmt.Print(usage)
			return nil
		case "mcp":
			if len(args) == 2 && args[1] == "images" {
				return rerouteImageMCP()
			}
			return imagemcp.Run(args[1:])
		case "claude-mcp-helper": // internal: stdio MCP subprocess spawned by Claude Code
			return claudebridge.RunMCP(args[1:])
		}
	}

	if len(args) == 0 {
		prepareDesktop()
		gateway.Serves = "app"
		return runGUI(true, "")
	}

	if scheme, _, ok := strings.Cut(args[0], ":"); ok && provider.IsImportScheme(scheme) {
		prepareDesktop()
		gateway.Serves = "app"
		return runGUI(false, args[0])
	}

	switch args[0] {
	case "serve":
		prepareDesktop()
		gateway.Serves = "serve"
		return serveCmd(args[1:])
	case "web":
		prepareDesktop()
		gateway.Serves = "web"
		return webCmd(args[1:])
	case "gateway-key":
		makeDirs()
		return gatewayKeys(args)
	case "app", "gui":
		prepareDesktop()
		gateway.Serves = "app"
		if len(args) > 1 {
			return runWindow(args[1])
		}
		return runGUI(true, "")
	case "tray":
		prepareDesktop()
		gateway.Serves = "tray"
		return runGUI(false, "")
	case "panel":
		prepareDesktop()
		gateway.Serves = "app"
		return runPanel()
	case "-Embedding":
		// Windows starting reroute for an Action Center notification click.
		prepareDesktop()
		gateway.Serves = "app"
		return runWindow("usage")
	}

	return fmt.Errorf("unknown command %q · reRoute is a desktop app (run `reroute` to open it, or `reroute --help`)", args[0])
}
