package acctswitch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LiveCredential represents a credential read from an official client's native storage.
type LiveCredential struct {
	Record  AccountRecord
	Payload []byte // opaque JSON stored in Vault and written back on switch
}

// Adapter encapsulates official-client specifics for one provider.
type Adapter interface {
	Provider() Provider
	// Probe checks whether the client is installed, running, its version, and proxy state.
	Probe(ctx context.Context) (installed bool, running bool, version string, proxyActive bool)
	// RunningProcesses returns human-readable process names that will be closed on switch.
	RunningProcesses(ctx context.Context) []string
	// ReadLive reads the official client's current active credential, or nil if signed out.
	ReadLive(ctx context.Context) (*LiveCredential, error)
	// VerifyAndRefresh validates a saved credential payload (refreshing if needed and inactive)
	// and returns updated metadata + payload (which may have rotated tokens).
	VerifyAndRefresh(ctx context.Context, payload []byte, isActive bool) (AccountRecord, []byte, error)
	// FetchQuota retrieves remaining quota and plan for a saved credential payload.
	FetchQuota(ctx context.Context, payload []byte, version string) (*QuotaView, string, error)
	// WriteLive writes payload to the official client's native storage and verifies readback.
	WriteLive(ctx context.Context, payload []byte, expectedID string) error
	// RestoreLive restores a previously captured native credential payload (or clears if nil).
	RestoreLive(ctx context.Context, prevPayload []byte) error
	// StopClient gracefully stops all processes holding the active credential.
	StopClient(ctx context.Context) error
	// LaunchClient opens or relaunches the official client.
	LaunchClient(ctx context.Context) error
	// StartLogin runs an interactive login flow (browser OAuth or isolated CLI login)
	// and returns the newly signed-in LiveCredential. onURL is optional (for Antigravity).
	StartLogin(ctx context.Context, onURL func(string)) (*LiveCredential, error)
}

func defaultHTTPClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second}
}

// decodeJWTPayload decodes the payload segment of a JWT without signature verification.
func decodeJWTPayload(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid jwt format")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

func stringClaim(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// userHomeDir returns the user's home directory, respecting $HOME for sandboxed tests.
func userHomeDir() (string, error) {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h, nil
	}
	return os.UserHomeDir()
}

// runtimeSearchPATH builds a deduplicated PATH including standard macOS/Linux
// user toolchains so GUI-launched subprocesses find codex, claude, and node.
func runtimeSearchPATH() string {
	seen := map[string]struct{}{}
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		if _, ok := seen[d]; ok {
			return
		}
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			seen[d] = struct{}{}
			dirs = append(dirs, d)
		}
	}
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		add(p)
	}
	if home, err := userHomeDir(); err == nil && home != "" {
		for _, rel := range []string{
			".local/bin",
			".volta/bin",
			".bun/bin",
			".npm-global/bin",
			".asdf/shims",
			".local/share/mise/shims",
			"Library/pnpm",
		} {
			add(filepath.Join(home, rel))
		}
	}
	for _, sys := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		add(sys)
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// findExecutable searches runtimeSearchPATH for bin.
func findExecutable(bin string) (string, bool) {
	for _, dir := range filepath.SplitList(runtimeSearchPATH()) {
		cand := filepath.Join(dir, bin)
		st, err := os.Stat(cand)
		if err == nil && !st.IsDir() && (st.Mode()&0o111 != 0) {
			return cand, true
		}
	}
	return "", false
}

// cleanEnvForIsolatedLogin returns os.Environ() with specified keys and prefixes removed.
func cleanEnvForIsolatedLogin(extra map[string]string, stripPrefixes []string, stripExact []string) []string {
	exactSet := map[string]struct{}{}
	for _, k := range stripExact {
		exactSet[k] = struct{}{}
	}
	for k := range extra {
		exactSet[k] = struct{}{}
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, drop := exactSet[k]; drop {
			continue
		}
		skip := false
		for _, pref := range stripPrefixes {
			if strings.HasPrefix(k, pref) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}
