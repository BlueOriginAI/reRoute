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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	claudeKeyringBaseService = "Claude Code-credentials"
	claudeOAuthClientID      = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	claudeTokenEndpoint      = "https://platform.claude.com/v1/oauth/token"
	claudeProfileEndpoint    = "https://api.anthropic.com/api/oauth/profile"
	claudeUsageEndpoint      = "https://api.anthropic.com/api/oauth/usage"
	claudeOAuthBetaHeader    = "oauth-2025-04-20"
)

// ClaudeAdapter manages official Claude Code CLI credentials and quota.
// Claude Desktop is intentionally out of scope.
type ClaudeAdapter struct {
	store      securestore.Store
	procs      ProcessControl
	httpClient *http.Client
	tokenURL   string
	profileURL string
	usageURL   string
}

// NewClaudeAdapter constructs a ClaudeAdapter with production defaults.
func NewClaudeAdapter(store securestore.Store, procs ProcessControl) *ClaudeAdapter {
	if store == nil {
		store = securestore.System{}
	}
	if procs == nil {
		procs = osProcessControl{confirmExecutable: isClaudeExecutable, nodeEntrypoint: "/node_modules/@anthropic-ai/claude-code/cli.js"}
	}
	return &ClaudeAdapter{
		store:      store,
		procs:      procs,
		httpClient: defaultHTTPClient(),
		tokenURL:   claudeTokenEndpoint,
		profileURL: claudeProfileEndpoint,
		usageURL:   claudeUsageEndpoint,
	}
}

func (a *ClaudeAdapter) Provider() Provider { return ProviderClaude }

func (a *ClaudeAdapter) configDir() (string, bool, error) {
	if env := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); env != "" {
		return env, true, nil
	}
	home, err := userHomeDir()
	if err != nil {
		return "", false, err
	}
	return filepath.Join(home, ".claude"), false, nil
}

func (a *ClaudeAdapter) claudeJSONPath() (string, error) {
	if env := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); env != "" {
		return filepath.Join(env, ".claude.json"), nil
	}
	home, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude.json"), nil
}

func (a *ClaudeAdapter) keyringService() string {
	custom := strings.TrimSpace(os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR"))
	if custom == "" {
		custom = strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	}
	if custom == "" {
		return claudeKeyringBaseService
	}
	sum := sha256.Sum256([]byte(custom))
	return claudeKeyringBaseService + "-" + hex.EncodeToString(sum[:])[:8]
}

func (a *ClaudeAdapter) keyringAccount() string {
	if u := strings.TrimSpace(os.Getenv("USER")); u != "" {
		return u
	}
	return "default"
}

func (a *ClaudeAdapter) detectProxy(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(raw))
	return strings.Contains(lower, "anthropic_base_url") &&
		(strings.Contains(lower, "127.0.0.1") || strings.Contains(lower, "localhost"))
}

func (a *ClaudeAdapter) processPatterns() []string {
	return []string{"claude"}
}

func isClaudeExecutable(path string) bool {
	name := filepath.Base(path)
	if name == "claude" || strings.HasSuffix(path, "/node_modules/@anthropic-ai/claude-code/bin/claude.exe") {
		return true
	}
	// The native install keeps running the previous numbered binary after an update.
	return strings.HasSuffix(filepath.Dir(path), "/claude/versions") && name[0] >= '0' && name[0] <= '9'
}

func (a *ClaudeAdapter) Probe(ctx context.Context) (bool, bool, string, bool) {
	_, cliOK := findExecutable("claude")
	procs, _ := a.procs.FindMatching(ctx, a.processPatterns())
	proxyActive := false
	if dir, _, err := a.configDir(); err == nil {
		proxyActive = a.detectProxy(dir)
	}
	return cliOK || len(procs) > 0, len(procs) > 0, "", proxyActive
}

func (a *ClaudeAdapter) RunningProcesses(ctx context.Context) []string {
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

type claudeBundle struct {
	ClaudeAiOauth map[string]any `json:"claudeAiOauth"`
	OAuthAccount  map[string]any `json:"oauthAccount,omitempty"`
}

func parseClaudeBundle(raw []byte) (*claudeBundle, AccountRecord, error) {
	var b claudeBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, AccountRecord{}, fmt.Errorf("parse claude credentials: %w", err)
	}
	if b.ClaudeAiOauth == nil || stringClaim(b.ClaudeAiOauth, "accessToken") == "" {
		return nil, AccountRecord{}, fmt.Errorf("claude credentials missing claudeAiOauth.accessToken")
	}
	id := ""
	email := ""
	name := ""
	workspace := ""
	plan := strings.ToUpper(stringClaim(b.ClaudeAiOauth, "subscriptionType"))
	if b.OAuthAccount != nil {
		id = stringClaim(b.OAuthAccount, "accountUuid", "emailAddress")
		email = stringClaim(b.OAuthAccount, "emailAddress")
		name = stringClaim(b.OAuthAccount, "displayName", "emailAddress")
		workspace = stringClaim(b.OAuthAccount, "organizationUuid", "organizationName")
	}
	if id == "" {
		id = Fingerprint(raw)[:16]
	}
	if workspace != "" && !strings.Contains(id, ":") {
		id = id + ":" + workspace
	}
	if name == "" {
		name = email
	}
	rec := AccountRecord{
		ID:          id,
		Provider:    ProviderClaude,
		Email:       email,
		Name:        name,
		Workspace:   workspace,
		Plan:        plan,
		Fingerprint: Fingerprint(raw),
	}
	return &b, rec, nil
}

func (a *ClaudeAdapter) readNativeCreds() ([]byte, error) {
	if runtime.GOOS == "darwin" {
		if b, err := a.store.Read(a.keyringService(), a.keyringAccount()); err == nil && len(bytes.TrimSpace(b)) > 0 {
			return b, nil
		}
	}
	dir, _, err := a.configDir()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return b, nil
}

func (a *ClaudeAdapter) readOAuthAccount() map[string]any {
	p, err := a.claudeJSONPath()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(b, &doc) != nil {
		return nil
	}
	acct, _ := doc["oauthAccount"].(map[string]any)
	return acct
}

func (a *ClaudeAdapter) ReadLive(_ context.Context) (*LiveCredential, error) {
	credRaw, err := a.readNativeCreds()
	if err != nil || len(credRaw) == 0 {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(credRaw, &doc); err != nil {
		return nil, err
	}
	oauthMap, _ := doc["claudeAiOauth"].(map[string]any)
	if oauthMap == nil {
		return nil, nil
	}
	bundle := claudeBundle{
		ClaudeAiOauth: oauthMap,
		OAuthAccount:  a.readOAuthAccount(),
	}
	payload, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	_, rec, err := parseClaudeBundle(payload)
	if err != nil {
		return nil, err
	}
	return &LiveCredential{Record: rec, Payload: payload}, nil
}

func (a *ClaudeAdapter) VerifyAndRefresh(ctx context.Context, payload []byte, isActive bool) (AccountRecord, []byte, error) {
	bundle, rec, err := parseClaudeBundle(payload)
	if err != nil {
		return AccountRecord{}, nil, err
	}
	refreshTok := stringClaim(bundle.ClaudeAiOauth, "refreshToken")
	if isActive || refreshTok == "" {
		return rec, payload, nil
	}
	reqBody, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"client_id":     claudeOAuthClientID,
		"refresh_token": refreshTok,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, bytes.NewReader(reqBody))
	if err != nil {
		return rec, payload, err
	}
	req.Header.Set("Content-Type", "application/json")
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
		return rec, payload, fmt.Errorf("claude token refresh HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rec, payload, fmt.Errorf("claude token refresh HTTP %d", resp.StatusCode)
	}
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil || tokResp.AccessToken == "" {
		return rec, payload, fmt.Errorf("claude token refresh returned empty token")
	}
	bundle.ClaudeAiOauth["accessToken"] = tokResp.AccessToken
	if tokResp.RefreshToken != "" {
		bundle.ClaudeAiOauth["refreshToken"] = tokResp.RefreshToken
	}
	if tokResp.ExpiresIn > 0 {
		bundle.ClaudeAiOauth["expiresAt"] = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second).UnixMilli()
	}
	updated, err := json.Marshal(bundle)
	if err != nil {
		return rec, payload, err
	}
	_, newRec, err := parseClaudeBundle(updated)
	if err != nil {
		return rec, payload, err
	}
	return newRec, updated, nil
}

func (a *ClaudeAdapter) FetchQuota(ctx context.Context, payload []byte, _ string) (*QuotaView, string, error) {
	bundle, rec, err := parseClaudeBundle(payload)
	if err != nil {
		return nil, "", err
	}
	accessTok := stringClaim(bundle.ClaudeAiOauth, "accessToken")
	plan := rec.Plan

	doGet := func(u string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+accessTok)
		req.Header.Set("anthropic-beta", claudeOAuthBetaHeader)
		resp, err := a.httpClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, out, nil
	}

	if status, body, err := doGet(a.profileURL); err == nil && status >= 200 && status < 300 {
		var prof struct {
			Account *struct {
				SubscriptionType string `json:"subscription_type"`
			} `json:"account"`
		}
		if json.Unmarshal(body, &prof) == nil && prof.Account != nil && prof.Account.SubscriptionType != "" {
			plan = strings.ToUpper(prof.Account.SubscriptionType)
		}
	}

	status, body, err := doGet(a.usageURL)
	if err != nil {
		return nil, plan, err
	}
	if status == http.StatusUnauthorized {
		return nil, plan, ErrReauthRequired
	}
	if status < 200 || status >= 300 {
		return nil, plan, fmt.Errorf("claude usage HTTP %d", status)
	}
	type claudeBucket struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    string  `json:"resets_at"`
	}
	var usage struct {
		FiveHour       *claudeBucket `json:"five_hour"`
		SevenDay       *claudeBucket `json:"seven_day"`
		SevenDayOpus   *claudeBucket `json:"seven_day_opus"`
		SevenDaySonnet *claudeBucket `json:"seven_day_sonnet"`
	}
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, plan, err
	}
	makeWin := func(kind string, b *claudeBucket) *QuotaWindow {
		if b == nil {
			return nil
		}
		rem := 1.0 - b.Utilization/100.0
		if rem < 0 {
			rem = 0
		}
		if rem > 1 {
			rem = 1
		}
		qw := &QuotaWindow{Kind: kind, Remaining: rem}
		if b.ResetsAt != "" {
			if t, terr := time.Parse(time.RFC3339, b.ResetsAt); terr == nil {
				qw.ResetAt = &t
			}
		}
		return qw
	}
	var wins []QuotaWindow
	if w := makeWin("5h", usage.FiveHour); w != nil {
		wins = append(wins, *w)
	}
	if w := makeWin("weekly", usage.SevenDay); w != nil {
		wins = append(wins, *w)
	}
	groups := []QuotaGroup{{
		ID:      "claude",
		Label:   "Claude",
		Windows: wins,
	}}
	if w := makeWin("weekly", usage.SevenDaySonnet); w != nil {
		groups = append(groups, QuotaGroup{ID: "sonnet", Label: "Sonnet", Windows: []QuotaWindow{*w}})
	}
	if w := makeWin("weekly", usage.SevenDayOpus); w != nil {
		groups = append(groups, QuotaGroup{ID: "opus", Label: "Opus", Windows: []QuotaWindow{*w}})
	}
	return &QuotaView{Groups: groups, FetchedAt: time.Now().UTC()}, plan, nil
}

func (a *ClaudeAdapter) WriteLive(ctx context.Context, payload []byte, expectedID string) error {
	bundle, _, err := parseClaudeBundle(payload)
	if err != nil {
		return err
	}
	// Preserve any non-OAuth keys in existing credentials storage.
	credDoc := map[string]any{}
	if existing, err := a.readNativeCreds(); err == nil && len(existing) > 0 {
		_ = json.Unmarshal(existing, &credDoc)
	}
	credDoc["claudeAiOauth"] = bundle.ClaudeAiOauth
	credBytes, err := json.Marshal(credDoc)
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := a.store.Write(a.keyringService(), a.keyringAccount(), credBytes); err != nil {
			return err
		}
	}
	dir, _, err := a.configDir()
	if err != nil {
		return err
	}
	credPath := filepath.Join(dir, ".credentials.json")
	if runtime.GOOS != "darwin" {
		if err := writePrivateFileAtomic(credPath, credBytes); err != nil {
			return err
		}
	} else if _, err := os.Stat(credPath); err == nil {
		if err := writePrivateFileAtomic(credPath, credBytes); err != nil {
			return err
		}
	}

	// Update only oauthAccount in ~/.claude.json, preserving all other settings.
	if bundle.OAuthAccount != nil {
		cjPath, err := a.claudeJSONPath()
		if err != nil {
			return err
		}
		cjDoc := map[string]any{}
		if b, err := os.ReadFile(cjPath); err == nil && len(bytes.TrimSpace(b)) > 0 {
			if err := json.Unmarshal(b, &cjDoc); err != nil {
				return fmt.Errorf("parse .claude.json: %w", err)
			}
		}
		cjDoc["oauthAccount"] = bundle.OAuthAccount
		out, err := json.MarshalIndent(cjDoc, "", "  ")
		if err != nil {
			return err
		}
		if err := writePrivateFileAtomic(cjPath, append(out, '\n')); err != nil {
			return err
		}
	}

	live, err := a.ReadLive(ctx)
	if err != nil || live == nil || live.Record.ID != expectedID {
		return ErrVerifyFailed
	}
	return nil
}

func (a *ClaudeAdapter) RestoreLive(ctx context.Context, prevPayload []byte) error {
	if len(prevPayload) == 0 {
		if runtime.GOOS == "darwin" {
			_ = a.store.Delete(a.keyringService(), a.keyringAccount())
		}
		if dir, _, err := a.configDir(); err == nil {
			_ = os.Remove(filepath.Join(dir, ".credentials.json"))
		}
		return nil
	}
	_, rec, err := parseClaudeBundle(prevPayload)
	if err != nil {
		return err
	}
	return a.WriteLive(ctx, prevPayload, rec.ID)
}

func (a *ClaudeAdapter) StopClient(ctx context.Context) error {
	return a.procs.Stop(ctx, a.processPatterns(), 8*time.Second, false)
}

func (a *ClaudeAdapter) LaunchClient(_ context.Context) error {
	// Claude Code is a CLI; launching is not applicable when Claude Desktop is excluded.
	return nil
}

func (a *ClaudeAdapter) StartLogin(ctx context.Context, _ func(string)) (*LiveCredential, error) {
	bin, ok := findExecutable("claude")
	if !ok {
		return nil, ErrNotInstalled
	}
	tmpDir, err := os.MkdirTemp("", "reroute-claude-login-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(tmpDir))
	tmpKeyringSvc := claudeKeyringBaseService + "-" + hex.EncodeToString(sum[:])[:8]
	defer func() {
		if runtime.GOOS == "darwin" {
			_ = a.store.Delete(tmpKeyringSvc, a.keyringAccount())
		}
	}()

	cmd := proc.CommandContext(ctx, bin, "auth", "login")
	cmd.Dir = tmpDir
	cmd.Env = cleanEnvForIsolatedLogin(
		map[string]string{
			"CLAUDE_CONFIG_DIR":               tmpDir,
			"CLAUDE_SECURESTORAGE_CONFIG_DIR": tmpDir,
			"PATH":                            runtimeSearchPATH(),
		},
		[]string{"ANTHROPIC_", "REROUTE_"},
		[]string{"HTTPS_PROXY", "HTTP_PROXY"},
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ErrCancelled
		}
		return nil, fmt.Errorf("claude auth login failed: %w", err)
	}
	var credRaw []byte
	if runtime.GOOS == "darwin" {
		if b, err := a.store.Read(tmpKeyringSvc, a.keyringAccount()); err == nil && len(b) > 0 {
			credRaw = b
		}
	}
	if len(credRaw) == 0 {
		b, err := os.ReadFile(filepath.Join(tmpDir, ".credentials.json"))
		if err != nil {
			return nil, fmt.Errorf("claude auth login completed without credentials: %w", err)
		}
		credRaw = b
	}
	var doc map[string]any
	if err := json.Unmarshal(credRaw, &doc); err != nil {
		return nil, err
	}
	oauthMap, _ := doc["claudeAiOauth"].(map[string]any)
	if oauthMap == nil {
		return nil, fmt.Errorf("claude auth login missing claudeAiOauth")
	}
	var oauthAcct map[string]any
	if b, err := os.ReadFile(filepath.Join(tmpDir, ".claude.json")); err == nil {
		var cj map[string]any
		if json.Unmarshal(b, &cj) == nil {
			oauthAcct, _ = cj["oauthAccount"].(map[string]any)
		}
	}
	payload, err := json.Marshal(claudeBundle{
		ClaudeAiOauth: oauthMap,
		OAuthAccount:  oauthAcct,
	})
	if err != nil {
		return nil, err
	}
	_, rec, err := parseClaudeBundle(payload)
	if err != nil {
		return nil, err
	}
	return &LiveCredential{Record: rec, Payload: payload}, nil
}
