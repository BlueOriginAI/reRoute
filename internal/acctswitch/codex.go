package acctswitch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	codexKeyringService = "Codex Auth"
	codexOAuthClientID  = "app_EMoamEEZ73f0CkXaXp7hrann"
	codexTokenEndpoint  = "https://auth.openai.com/oauth/token"
	codexUsageEndpoint  = "https://chatgpt.com/backend-api/wham/usage"
)

// CodexAdapter manages official Codex CLI & desktop app account credentials.
type CodexAdapter struct {
	store      securestore.Store
	procs      ProcessControl
	httpClient *http.Client
	tokenURL   string
	usageURL   string
}

// NewCodexAdapter constructs a CodexAdapter with production defaults.
func NewCodexAdapter(store securestore.Store, procs ProcessControl) *CodexAdapter {
	if store == nil {
		store = securestore.System{}
	}
	if procs == nil {
		procs = osProcessControl{confirmExecutable: isCodexExecutable, nodeEntrypoint: "/node_modules/@openai/codex/bin/codex.js"}
	}
	return &CodexAdapter{
		store:      store,
		procs:      procs,
		httpClient: defaultHTTPClient(),
		tokenURL:   codexTokenEndpoint,
		usageURL:   codexUsageEndpoint,
	}
}

func (a *CodexAdapter) Provider() Provider { return ProviderCodex }

func (a *CodexAdapter) codexHome() (string, error) {
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return env, nil
	}
	home, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex"), nil
}

func (a *CodexAdapter) storeMode(dir string) (string, error) {
	cfgPath := filepath.Join(dir, "config.toml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "file", nil
		}
		return "", err
	}
	mode := "file"
	for _, line := range strings.Split(string(raw), "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "#") || l == "" {
			continue
		}
		if strings.Contains(l, "secret_auth_storage") && strings.Contains(l, "true") {
			return "", fmt.Errorf("%w: features.secret_auth_storage is enabled", ErrUnsupported)
		}
		if strings.HasPrefix(l, "cli_auth_credentials_store") {
			if _, rhs, ok := strings.Cut(l, "="); ok {
				val := strings.Trim(strings.TrimSpace(rhs), `"'`)
				switch val {
				case "file", "keyring", "auto":
					mode = val
				default:
					return "", fmt.Errorf("%w: unknown cli_auth_credentials_store=%q", ErrUnsupported, val)
				}
			}
		}
	}
	return mode, nil
}

func (a *CodexAdapter) detectProxy(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(raw))
	return strings.Contains(lower, "reroute") ||
		(strings.Contains(lower, "base_url") && (strings.Contains(lower, "127.0.0.1") || strings.Contains(lower, "localhost")))
}

func (a *CodexAdapter) keyringAccount(dir string) string {
	canon, err := filepath.EvalSymlinks(dir)
	if err != nil || canon == "" {
		canon = dir
	}
	sum := sha256.Sum256([]byte(canon))
	return "cli|" + hex.EncodeToString(sum[:])[:16]
}

func (a *CodexAdapter) processPatterns() []string {
	return []string{"codex", "ChatGPT.app/Contents/MacOS/ChatGPT"}
}

func isCodexExecutable(path string) bool {
	return filepath.Base(path) == "codex" ||
		strings.HasSuffix(path, "/Codex.app/Contents/MacOS/Codex") ||
		strings.HasSuffix(path, "/ChatGPT.app/Contents/MacOS/ChatGPT")
}

func (a *CodexAdapter) desktopAppPath() string {
	candidates := []string{"/Applications/Codex.app"}
	if home, err := userHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Applications", "Codex.app"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	// Check /Applications and ~/Applications for bundle ID com.openai.codex
	// (e.g. ChatGPT.app / Codex desktop builds that share the bundle identifier).
	roots := []string{"/Applications"}
	if home, err := userHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Applications"))
	}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".app") {
				continue
			}
			plist := filepath.Join(root, e.Name(), "Contents", "Info.plist")
			if raw, err := os.ReadFile(plist); err == nil && strings.Contains(string(raw), "com.openai.codex") {
				return filepath.Join(root, e.Name())
			}
		}
	}
	return ""
}

// DesktopInstalled reports whether the Codex desktop app is installed.
func (a *CodexAdapter) DesktopInstalled() bool {
	return a.desktopAppPath() != ""
}

func (a *CodexAdapter) Probe(ctx context.Context) (bool, bool, string, bool) {
	_, cliOK := findExecutable("codex")
	appPath := a.desktopAppPath()
	installed := cliOK || appPath != ""
	procs, _ := a.procs.FindMatching(ctx, a.processPatterns())
	running := len(procs) > 0
	proxyActive := false
	if dir, err := a.codexHome(); err == nil {
		proxyActive = a.detectProxy(dir)
	}
	return installed || running, running, "", proxyActive
}

func (a *CodexAdapter) RunningProcesses(ctx context.Context) []string {
	procs, _ := a.procs.FindMatching(ctx, a.processPatterns())
	seen := map[string]struct{}{}
	var names []string
	for _, p := range procs {
		if _, ok := seen[p.Name]; !ok {
			seen[p.Name] = struct{}{}
			names = append(names, p.Name)
		}
	}
	return names
}

type codexAuthFile struct {
	Tokens *codexTokens `json:"tokens,omitempty"`
}

type codexTokens struct {
	IDToken      string `json:"id_token,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
}

func parseCodexPayload(raw []byte) (AccountRecord, *codexTokens, error) {
	var parsed codexAuthFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return AccountRecord{}, nil, fmt.Errorf("parse codex auth: %w", err)
	}
	if parsed.Tokens == nil || parsed.Tokens.AccessToken == "" {
		return AccountRecord{}, nil, fmt.Errorf("codex auth missing tokens")
	}
	var userID, email, name, plan string
	if parsed.Tokens.IDToken != "" {
		if claims, err := decodeJWTPayload(parsed.Tokens.IDToken); err == nil {
			email = stringClaim(claims, "email")
			name = stringClaim(claims, "name")
			userID = stringClaim(claims, "chatgpt_user_id", "sub")
			if auth, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
				if uid := stringClaim(auth, "chatgpt_user_id", "user_id"); uid != "" {
					userID = uid
				}
				if p := stringClaim(auth, "chatgpt_plan_type"); p != "" {
					plan = strings.ToUpper(p)
				}
			}
		}
	}
	if userID == "" {
		userID = Fingerprint(raw)[:16]
	}
	id := userID
	if parsed.Tokens.AccountID != "" {
		id = userID + ":" + parsed.Tokens.AccountID
	}
	if name == "" {
		name = email
	}
	rec := AccountRecord{
		ID:          id,
		Provider:    ProviderCodex,
		Email:       email,
		Name:        name,
		Workspace:   parsed.Tokens.AccountID,
		Plan:        plan,
		Fingerprint: Fingerprint(raw),
	}
	return rec, parsed.Tokens, nil
}

func (a *CodexAdapter) ReadLive(ctx context.Context) (*LiveCredential, error) {
	dir, err := a.codexHome()
	if err != nil {
		return nil, err
	}
	mode, err := a.storeMode(dir)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if mode == "keyring" || mode == "auto" {
		b, kerr := a.store.Read(codexKeyringService, a.keyringAccount(dir))
		if kerr == nil && len(bytes.TrimSpace(b)) > 0 {
			raw = b
		} else if mode == "keyring" {
			if errors.Is(kerr, securestore.ErrNotFound) {
				return nil, nil
			}
			return nil, kerr
		}
	}
	if len(raw) == 0 {
		b, ferr := os.ReadFile(filepath.Join(dir, "auth.json"))
		if ferr != nil {
			if errors.Is(ferr, os.ErrNotExist) {
				return nil, nil
			}
			return nil, ferr
		}
		raw = b
	}
	rec, _, err := parseCodexPayload(raw)
	if err != nil {
		return nil, err
	}
	return &LiveCredential{Record: rec, Payload: raw}, nil
}

func (a *CodexAdapter) VerifyAndRefresh(ctx context.Context, payload []byte, isActive bool) (AccountRecord, []byte, error) {
	rec, tok, err := parseCodexPayload(payload)
	if err != nil {
		return AccountRecord{}, nil, err
	}
	if isActive || tok.RefreshToken == "" {
		return rec, payload, nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {codexOAuthClientID},
		"refresh_token": {tok.RefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return rec, payload, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return rec, payload, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		if strings.Contains(string(body), "invalid_grant") {
			return rec, payload, ErrReauthRequired
		}
		return rec, payload, fmt.Errorf("codex token refresh HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rec, payload, fmt.Errorf("codex token refresh HTTP %d", resp.StatusCode)
	}
	var refreshed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &refreshed); err != nil || refreshed.AccessToken == "" {
		return rec, payload, fmt.Errorf("codex token refresh returned empty token")
	}
	// Preserve unknown fields in auth.json while updating tokens.
	var doc map[string]any
	if err := json.Unmarshal(payload, &doc); err != nil {
		return rec, payload, err
	}
	tokMap, _ := doc["tokens"].(map[string]any)
	if tokMap == nil {
		tokMap = map[string]any{}
	}
	tokMap["access_token"] = refreshed.AccessToken
	if refreshed.RefreshToken != "" {
		tokMap["refresh_token"] = refreshed.RefreshToken
	}
	if refreshed.IDToken != "" {
		tokMap["id_token"] = refreshed.IDToken
	}
	doc["tokens"] = tokMap
	updated, err := json.Marshal(doc)
	if err != nil {
		return rec, payload, err
	}
	newRec, _, err := parseCodexPayload(updated)
	if err != nil {
		return rec, payload, err
	}
	return newRec, updated, nil
}

func (a *CodexAdapter) FetchQuota(ctx context.Context, payload []byte, _ string) (*QuotaView, string, error) {
	_, tok, err := parseCodexPayload(payload)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.usageURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	if tok.AccountID != "" {
		req.Header.Set("ChatGPT-Account-Id", tok.AccountID)
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, "", ErrReauthRequired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("codex usage HTTP %d", resp.StatusCode)
	}
	var raw struct {
		PlanType  string `json:"plan_type"`
		RateLimit *struct {
			PrimaryWindow   *codexLimitWindow `json:"primary_window"`
			SecondaryWindow *codexLimitWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, "", err
	}
	var windows []QuotaWindow
	addWin := func(w *codexLimitWindow) {
		if w == nil {
			return
		}
		kind := "extra"
		if w.LimitWindowSeconds == 18000 {
			kind = "5h"
		} else if w.LimitWindowSeconds == 604800 {
			kind = "weekly"
		}
		rem := 1.0 - w.UsedPercent/100.0
		if rem < 0 {
			rem = 0
		}
		if rem > 1 {
			rem = 1
		}
		qw := QuotaWindow{Kind: kind, Remaining: rem}
		if w.ResetAt > 0 {
			t := time.Unix(w.ResetAt, 0).UTC()
			qw.ResetAt = &t
		}
		windows = append(windows, qw)
	}
	if raw.RateLimit != nil {
		addWin(raw.RateLimit.PrimaryWindow)
		addWin(raw.RateLimit.SecondaryWindow)
	}
	plan := strings.ToUpper(strings.TrimSpace(raw.PlanType))
	return &QuotaView{
		Groups: []QuotaGroup{{
			ID:      "codex",
			Label:   "Codex",
			Windows: windows,
		}},
		FetchedAt: time.Now().UTC(),
	}, plan, nil
}

type codexLimitWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
	ResetAt            int64   `json:"reset_at"`
}

func (a *CodexAdapter) WriteLive(ctx context.Context, payload []byte, expectedID string) error {
	dir, err := a.codexHome()
	if err != nil {
		return err
	}
	mode, err := a.storeMode(dir)
	if err != nil {
		return err
	}
	if mode == "keyring" {
		if err := a.store.Write(codexKeyringService, a.keyringAccount(dir), payload); err != nil {
			return err
		}
	} else {
		if err := writePrivateFileAtomic(filepath.Join(dir, "auth.json"), payload); err != nil {
			return err
		}
		if mode == "auto" {
			_ = a.store.Delete(codexKeyringService, a.keyringAccount(dir))
		}
	}
	live, err := a.ReadLive(ctx)
	if err != nil || live == nil || live.Record.ID != expectedID {
		return ErrVerifyFailed
	}
	return nil
}

func (a *CodexAdapter) RestoreLive(ctx context.Context, prevPayload []byte) error {
	dir, err := a.codexHome()
	if err != nil {
		return err
	}
	mode, err := a.storeMode(dir)
	if err != nil {
		return err
	}
	if len(prevPayload) == 0 {
		if mode == "keyring" || mode == "auto" {
			_ = a.store.Delete(codexKeyringService, a.keyringAccount(dir))
		}
		if err := os.Remove(filepath.Join(dir, "auth.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if mode == "keyring" {
		return a.store.Write(codexKeyringService, a.keyringAccount(dir), prevPayload)
	}
	return writePrivateFileAtomic(filepath.Join(dir, "auth.json"), prevPayload)
}

func (a *CodexAdapter) StopClient(ctx context.Context) error {
	return a.procs.Stop(ctx, a.processPatterns(), 8*time.Second, false)
}

func (a *CodexAdapter) LaunchClient(ctx context.Context) error {
	appPath := a.desktopAppPath()
	if appPath == "" {
		return ErrNotInstalled
	}
	return a.procs.LaunchApp(ctx, appPath)
}

func (a *CodexAdapter) StartLogin(ctx context.Context, _ func(string)) (*LiveCredential, error) {
	bin, ok := findExecutable("codex")
	if !ok {
		return nil, ErrNotInstalled
	}
	tmpDir, err := os.MkdirTemp("", "reroute-codex-login-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		return nil, err
	}
	cmd := proc.CommandContext(ctx, bin, "login")
	cmd.Dir = tmpDir
	cmd.Env = cleanEnvForIsolatedLogin(
		map[string]string{
			"CODEX_HOME": tmpDir,
			"PATH":       runtimeSearchPATH(),
		},
		[]string{"OPENAI_", "REROUTE_"},
		[]string{"HTTPS_PROXY", "HTTP_PROXY"},
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ErrCancelled
		}
		return nil, fmt.Errorf("codex login failed: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(tmpDir, "auth.json"))
	if err != nil {
		return nil, fmt.Errorf("codex login completed without auth.json: %w", err)
	}
	rec, _, err := parseCodexPayload(raw)
	if err != nil {
		return nil, err
	}
	return &LiveCredential{Record: rec, Payload: raw}, nil
}
