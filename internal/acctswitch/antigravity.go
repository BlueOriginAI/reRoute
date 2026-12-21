package acctswitch

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	agKeyringService = "gemini"
	agKeyringAccount = "antigravity"
	agKeyringPrefix  = "go-keyring-base64:"
	agOAuthClientID  = "1071006060591-tmhssin2h21lcre235vtolojh4g403ep.apps.googleusercontent.com"
	agAuthURL        = "https://accounts.google.com/o/oauth2/v2/auth"
	agTokenURL       = "https://oauth2.googleapis.com/token"
	agUserInfoURL    = "https://www.googleapis.com/oauth2/v2/userinfo"
	agCloudCodeBase  = "https://daily-cloudcode-pa.googleapis.com/v1internal"
)

var agSecretPattern = regexp.MustCompile(`GOCSPX-[A-Za-z0-9_-]{28}`)

// AntigravityAdapter manages Google Antigravity IDE credentials and quota.
type AntigravityAdapter struct {
	store        securestore.Store
	procs        ProcessControl
	httpClient   *http.Client
	tokenURL     string
	userInfoURL  string
	cloudCodeURL string
	clientSecret string // cached once validated
}

// NewAntigravityAdapter constructs an AntigravityAdapter with production defaults.
func NewAntigravityAdapter(store securestore.Store, procs ProcessControl) *AntigravityAdapter {
	if store == nil {
		store = securestore.System{}
	}
	if procs == nil {
		procs = osProcessControl{confirmExecutable: isAntigravityExecutable}
	}
	return &AntigravityAdapter{
		store:        store,
		procs:        procs,
		httpClient:   defaultHTTPClient(),
		tokenURL:     agTokenURL,
		userInfoURL:  agUserInfoURL,
		cloudCodeURL: agCloudCodeBase,
	}
}

func (a *AntigravityAdapter) Provider() Provider { return ProviderAntigravity }

func (a *AntigravityAdapter) appPath() string {
	candidates := []string{"/Applications/Antigravity.app"}
	if home, err := userHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Applications", "Antigravity.app"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return ""
}

func (a *AntigravityAdapter) fallbackTokenPath() (string, error) {
	home, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "jetski-standalone-oauth-token"), nil
}

func (a *AntigravityAdapter) processPatterns() []string {
	// A terminal can start the CLI with just "agy" as argv[0].
	return []string{"agy", "Antigravity", "language_server"}
}

func isAntigravityExecutable(path string) bool {
	if filepath.Base(path) == "agy" {
		return true
	}
	_, inside, ok := strings.Cut(path, "/Antigravity.app/Contents/")
	return ok && (inside == "MacOS/Antigravity" ||
		inside == "Resources/bin/language_server" ||
		strings.HasPrefix(inside, "Frameworks/"))
}

// readAsarVersion reads the root package.json version from an Electron app.asar
// archive without launching Antigravity.
func readAsarVersion(asarPath string) (string, error) {
	f, err := os.Open(asarPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readAsarVersionFrom(f)
}

func readAsarVersionFrom(r io.ReadSeeker) (string, error) {
	var prefix [16]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		return "", err
	}
	w0 := binary.LittleEndian.Uint32(prefix[0:4])
	size := binary.LittleEndian.Uint32(prefix[4:8])
	payload := binary.LittleEndian.Uint32(prefix[8:12])
	jsonSize := binary.LittleEndian.Uint32(prefix[12:16])
	if w0 != 4 || size < 8 || size > 4*1024*1024 || payload != size-4 || jsonSize == 0 || jsonSize > size-8 {
		return "", fmt.Errorf("invalid asar header")
	}
	headerBytes := make([]byte, jsonSize)
	if _, err := io.ReadFull(r, headerBytes); err != nil {
		return "", err
	}
	var hdr struct {
		Files struct {
			Package struct {
				Offset string `json:"offset"`
				Size   uint64 `json:"size"`
			} `json:"package.json"`
		} `json:"files"`
	}
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return "", err
	}
	entry := hdr.Files.Package
	if entry.Size == 0 || entry.Size > 64*1024 {
		return "", fmt.Errorf("invalid package.json entry in asar")
	}
	relOff, err := strconv.ParseUint(entry.Offset, 10, 64)
	if err != nil {
		return "", err
	}
	offset := relOff + 8 + uint64(size)
	total, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return "", err
	}
	if offset+entry.Size > uint64(total) {
		return "", fmt.Errorf("asar package.json out of bounds")
	}
	if _, err := r.Seek(int64(offset), io.SeekStart); err != nil {
		return "", err
	}
	pkgBytes := make([]byte, entry.Size)
	if _, err := io.ReadFull(r, pkgBytes); err != nil {
		return "", err
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(pkgBytes, &pkg); err != nil {
		return "", err
	}
	if pkg.Version == "" || pkg.Version[0] < '0' || pkg.Version[0] > '9' {
		return "", fmt.Errorf("invalid antigravity version")
	}
	for i := 0; i < len(pkg.Version); i++ {
		c := pkg.Version[i]
		ok := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '.' || c == '-' || c == '+'
		if !ok {
			return "", fmt.Errorf("invalid character in version")
		}
	}
	return pkg.Version, nil
}

func (a *AntigravityAdapter) DesktopInstalled() bool { return a.appPath() != "" }

func (a *AntigravityAdapter) Probe(ctx context.Context) (bool, bool, string, bool) {
	app := a.appPath()
	version := ""
	if app != "" {
		if v, err := readAsarVersion(filepath.Join(app, "Contents", "Resources", "app.asar")); err == nil {
			version = v
		}
	}
	procs, _ := a.procs.FindMatching(ctx, a.processPatterns())
	running := len(procs) > 0
	_, cliInstalled := findExecutable("agy")
	return app != "" || cliInstalled || running, running, version, false
}

func (a *AntigravityAdapter) RunningProcesses(ctx context.Context) []string {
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

type agBundle struct {
	Token struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		RefreshToken string `json:"refresh_token"`
		Expiry       string `json:"expiry"`
	} `json:"token"`
	AuthMethod string `json:"auth_method"`
	IDToken    string `json:"id_token,omitempty"`
}

func decodeAGRaw(raw []byte) ([]byte, error) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, agKeyringPrefix) {
		b64 := strings.TrimPrefix(s, agKeyringPrefix)
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("decode go-keyring-base64: %w", err)
		}
		return decoded, nil
	}
	return []byte(s), nil
}

func encodeAGKeyring(jsonBytes []byte) []byte {
	if runtime.GOOS == "darwin" {
		return []byte(agKeyringPrefix + base64.StdEncoding.EncodeToString(jsonBytes))
	}
	return jsonBytes
}

func parseAGBundle(raw []byte) (*agBundle, AccountRecord, error) {
	jsonBytes, err := decodeAGRaw(raw)
	if err != nil {
		return nil, AccountRecord{}, err
	}
	var b agBundle
	if err := json.Unmarshal(jsonBytes, &b); err != nil {
		return nil, AccountRecord{}, fmt.Errorf("parse antigravity bundle: %w", err)
	}
	if b.Token.AccessToken == "" && b.Token.RefreshToken == "" {
		return nil, AccountRecord{}, fmt.Errorf("antigravity bundle missing tokens")
	}
	var id, email, name string
	if b.IDToken != "" {
		if claims, err := decodeJWTPayload(b.IDToken); err == nil {
			id = stringClaim(claims, "sub")
			email = stringClaim(claims, "email")
			name = stringClaim(claims, "name")
		}
	}
	if name == "" {
		name = email
	}
	rec := AccountRecord{
		ID:          id,
		Provider:    ProviderAntigravity,
		Email:       email,
		Name:        name,
		Fingerprint: Fingerprint(jsonBytes),
	}
	return &b, rec, nil
}

func (a *AntigravityAdapter) resolveUserInfo(ctx context.Context, accessToken string) (id, email, name string, err error) {
	if accessToken == "" {
		return "", "", "", fmt.Errorf("empty access token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.userInfoURL, nil)
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", "", "", ErrReauthRequired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", "", fmt.Errorf("google userinfo HTTP %d", resp.StatusCode)
	}
	var info struct {
		ID    string `json:"id"`
		Sub   string `json:"sub"`
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return "", "", "", err
	}
	uid := info.ID
	if uid == "" {
		uid = info.Sub
	}
	if uid == "" {
		return "", "", "", fmt.Errorf("google userinfo missing id")
	}
	return uid, info.Email, info.Name, nil
}

func (a *AntigravityAdapter) ReadLive(ctx context.Context) (*LiveCredential, error) {
	var raw []byte
	if b, err := a.store.Read(agKeyringService, agKeyringAccount); err == nil && len(bytes.TrimSpace(b)) > 0 {
		raw = b
	} else if err != nil && !errors.Is(err, securestore.ErrNotFound) && !errors.Is(err, securestore.ErrUnavailable) {
		// Fall through to fallback file if keyring failed transiently, else try file.
	}
	if len(raw) == 0 {
		p, err := a.fallbackTokenPath()
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		raw = b
	}
	jsonBytes, err := decodeAGRaw(raw)
	if err != nil {
		return nil, err
	}
	bundle, rec, err := parseAGBundle(jsonBytes)
	if err != nil {
		return nil, err
	}
	if uid, email, name, uerr := a.resolveUserInfo(ctx, bundle.Token.AccessToken); uerr == nil {
		rec.ID = uid
		if email != "" {
			rec.Email = email
		}
		if name != "" {
			rec.Name = name
		}
	}
	return &LiveCredential{Record: rec, Payload: jsonBytes}, nil
}

func (a *AntigravityAdapter) discoverClientSecret(ctx context.Context) (string, error) {
	if a.clientSecret != "" {
		return a.clientSecret, nil
	}
	app := a.appPath()
	if app == "" {
		return "", ErrNotInstalled
	}
	binDir := filepath.Join(app, "Contents", "Resources", "bin")
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return "", fmt.Errorf("scan antigravity bin: %w", err)
	}
	seen := map[string]struct{}{}
	var candidates []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(binDir, e.Name()))
		if err != nil {
			continue
		}
		for _, m := range agSecretPattern.FindAll(data, -1) {
			s := string(m)
			if _, ok := seen[s]; !ok {
				seen[s] = struct{}{}
				candidates = append(candidates, s)
			}
		}
	}
	for _, cand := range candidates {
		form := url.Values{
			"client_id":     {agOAuthClientID},
			"client_secret": {cand},
			"grant_type":    {"refresh_token"},
			"refresh_token": {"reroute-probe"},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := a.httpClient.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if strings.Contains(string(body), "invalid_grant") {
			a.clientSecret = cand
			return cand, nil
		}
	}
	return "", fmt.Errorf("could not discover Antigravity OAuth client secret")
}

func (a *AntigravityAdapter) VerifyAndRefresh(ctx context.Context, payload []byte, _ bool) (AccountRecord, []byte, error) {
	bundle, rec, err := parseAGBundle(payload)
	if err != nil {
		return AccountRecord{}, nil, err
	}
	if bundle.Token.RefreshToken == "" {
		return rec, payload, ErrReauthRequired
	}
	secret, err := a.discoverClientSecret(ctx)
	if err != nil {
		// If we cannot discover the secret (e.g. offline/uninstalled), try validating
		// the current access token directly.
		if uid, email, name, uerr := a.resolveUserInfo(ctx, bundle.Token.AccessToken); uerr == nil {
			rec.ID = uid
			if email != "" {
				rec.Email = email
			}
			if name != "" {
				rec.Name = name
			}
			return rec, payload, nil
		}
		return rec, payload, err
	}
	form := url.Values{
		"client_id":     {agOAuthClientID},
		"client_secret": {secret},
		"grant_type":    {"refresh_token"},
		"refresh_token": {bundle.Token.RefreshToken},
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
	if strings.Contains(string(body), "invalid_grant") {
		return rec, payload, ErrReauthRequired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rec, payload, fmt.Errorf("google token refresh HTTP %d", resp.StatusCode)
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		IDToken     string `json:"id_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil || tokResp.AccessToken == "" {
		return rec, payload, fmt.Errorf("google token refresh returned empty access_token")
	}

	var doc map[string]any
	if err := json.Unmarshal(payload, &doc); err != nil {
		return rec, payload, err
	}
	tokMap, _ := doc["token"].(map[string]any)
	if tokMap == nil {
		tokMap = map[string]any{}
	}
	tokMap["access_token"] = tokResp.AccessToken
	if tokResp.TokenType != "" {
		tokMap["token_type"] = tokResp.TokenType
	}
	if tokResp.ExpiresIn > 0 {
		tokMap["expiry"] = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second).Format(time.RFC3339Nano)
	}
	doc["token"] = tokMap
	if tokResp.IDToken != "" {
		doc["id_token"] = tokResp.IDToken
	}
	updated, err := json.Marshal(doc)
	if err != nil {
		return rec, payload, err
	}
	_, newRec, err := parseAGBundle(updated)
	if err != nil {
		return rec, payload, err
	}
	if uid, email, name, uerr := a.resolveUserInfo(ctx, tokResp.AccessToken); uerr == nil {
		newRec.ID = uid
		if email != "" {
			newRec.Email = email
		}
		if name != "" {
			newRec.Name = name
		}
	}
	if newRec.ID == "" {
		return rec, payload, fmt.Errorf("Google account identity unavailable after token refresh")
	}
	return newRec, updated, nil
}

func (a *AntigravityAdapter) FetchQuota(ctx context.Context, payload []byte, version string) (*QuotaView, string, error) {
	bundle, _, err := parseAGBundle(payload)
	if err != nil {
		return nil, "", err
	}
	if version == "" {
		if app := a.appPath(); app != "" {
			version, _ = readAsarVersion(filepath.Join(app, "Contents", "Resources", "app.asar"))
		}
	}
	ua := "reRoute/1.0 (antigravity/hub/" + version + ")"
	if version == "" {
		ua = "reRoute/1.0 (antigravity/hub/2.32.2)"
	}

	postCloudCode := func(method string, bodyObj any) (int, []byte, error) {
		b, _ := json.Marshal(bodyObj)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cloudCodeURL+method, bytes.NewReader(b))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+bundle.Token.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		resp, err := a.httpClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		return resp.StatusCode, out, nil
	}

	// Plan and quota are handled independently so an expired subscription still
	// updates to FREE even when quota returns HTTP 403.
	plan := ""
	if status, body, err := postCloudCode(":loadCodeAssist", map[string]any{
		"metadata": map[string]any{"ideType": "ANTIGRAVITY"},
	}); err == nil && status >= 200 && status < 300 {
		var ca struct {
			PaidTier *struct {
				ID string `json:"id"`
			} `json:"paidTier"`
			CurrentTier *struct {
				ID string `json:"id"`
			} `json:"currentTier"`
		}
		if json.Unmarshal(body, &ca) == nil {
			tier := ""
			if ca.PaidTier != nil && ca.PaidTier.ID != "" {
				tier = strings.ToLower(ca.PaidTier.ID)
			} else if ca.CurrentTier != nil {
				tier = strings.ToLower(ca.CurrentTier.ID)
			}
			switch {
			case strings.Contains(tier, "ultra"):
				plan = "ULTRA"
			case strings.Contains(tier, "pro"):
				plan = "PRO"
			case tier != "":
				plan = "FREE"
			}
		}
	}

	status, body, err := postCloudCode(":retrieveUserQuotaSummary", map[string]any{})
	if err != nil {
		return nil, plan, err
	}
	if status == http.StatusUnauthorized {
		return nil, plan, ErrReauthRequired
	}
	if status < 200 || status >= 300 {
		return nil, plan, fmt.Errorf("antigravity quota HTTP %d", status)
	}
	var summary struct {
		Groups []struct {
			DisplayName string `json:"displayName"`
			Description string `json:"description"`
			Buckets     []struct {
				ID                string   `json:"id"`
				Window            string   `json:"window"`
				RemainingFraction *float64 `json:"remainingFraction"`
				ResetTime         string   `json:"resetTime"`
			} `json:"buckets"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(body, &summary); err != nil {
		return nil, plan, err
	}
	var groups []QuotaGroup
	for _, g := range summary.Groups {
		label := strings.TrimSpace(g.DisplayName)
		low := strings.ToLower(label)
		id := low
		switch {
		case strings.Contains(low, "argon"):
			label = "Argon"
			id = "argon"
		case strings.Contains(low, "gemini"):
			label = "Gemini"
			id = "gemini"
		case strings.Contains(low, "claude"):
			label = "Claude"
			id = "claude"
		}
		var wins []QuotaWindow
		for _, bk := range g.Buckets {
			// Proto3 JSON omits 0.0, so absent remainingFraction means exhausted (0.0).
			rem := 0.0
			if bk.RemainingFraction != nil {
				rem = *bk.RemainingFraction
			}
			if rem < 0 {
				rem = 0
			}
			if rem > 1 {
				rem = 1
			}
			kind := "extra"
			wLow := strings.ToLower(bk.Window)
			if strings.Contains(wLow, "5h") {
				kind = "5h"
			} else if strings.Contains(wLow, "week") || strings.Contains(strings.ToLower(bk.ID), "weekly") {
				kind = "weekly"
			}
			qw := QuotaWindow{Kind: kind, Remaining: rem}
			if bk.ResetTime != "" {
				if t, terr := time.Parse(time.RFC3339, bk.ResetTime); terr == nil {
					qw.ResetAt = &t
				}
			}
			wins = append(wins, qw)
		}
		if len(wins) > 0 {
			groups = append(groups, QuotaGroup{ID: id, Label: label, Windows: wins})
		}
	}
	return &QuotaView{Groups: groups, FetchedAt: time.Now().UTC()}, plan, nil
}

func (a *AntigravityAdapter) WriteLive(ctx context.Context, payload []byte, expectedID string) error {
	jsonBytes, err := decodeAGRaw(payload)
	if err != nil {
		return err
	}
	if err := a.store.Write(agKeyringService, agKeyringAccount, encodeAGKeyring(jsonBytes)); err != nil {
		return err
	}
	p, err := a.fallbackTokenPath()
	if err != nil {
		return err
	}
	if err := writePrivateFileAtomic(p, jsonBytes); err != nil {
		return err
	}
	// Read back both keyring and file to verify consistency.
	krRaw, err := a.store.Read(agKeyringService, agKeyringAccount)
	if err != nil {
		return ErrVerifyFailed
	}
	krJSON, err := decodeAGRaw(krRaw)
	if err != nil || Fingerprint(krJSON) != Fingerprint(jsonBytes) {
		return ErrVerifyFailed
	}
	fileRaw, err := os.ReadFile(p)
	if err != nil || Fingerprint(fileRaw) != Fingerprint(jsonBytes) {
		return ErrVerifyFailed
	}
	if expectedID != "" {
		_, rec, perr := parseAGBundle(krJSON)
		if perr != nil {
			return ErrVerifyFailed
		}
		if rec.ID != expectedID {
			if uid, _, _, uerr := a.resolveUserInfo(ctx, func() string {
				b, _, _ := parseAGBundle(krJSON)
				if b != nil {
					return b.Token.AccessToken
				}
				return ""
			}()); uerr != nil || uid != expectedID {
				return ErrVerifyFailed
			}
		}
	}
	return nil
}

func (a *AntigravityAdapter) RestoreLive(_ context.Context, prevPayload []byte) error {
	p, err := a.fallbackTokenPath()
	if err != nil {
		return err
	}
	if len(prevPayload) == 0 {
		_ = a.store.Delete(agKeyringService, agKeyringAccount)
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	jsonBytes, err := decodeAGRaw(prevPayload)
	if err != nil {
		return err
	}
	if err := a.store.Write(agKeyringService, agKeyringAccount, encodeAGKeyring(jsonBytes)); err != nil {
		return err
	}
	return writePrivateFileAtomic(p, jsonBytes)
}

func (a *AntigravityAdapter) StopClient(ctx context.Context) error {
	return a.procs.Stop(ctx, a.processPatterns(), 8*time.Second, true)
}

func (a *AntigravityAdapter) LaunchClient(ctx context.Context) error {
	app := a.appPath()
	if app == "" {
		return ErrNotInstalled
	}
	return a.procs.LaunchApp(ctx, app)
}

func (a *AntigravityAdapter) StartLogin(ctx context.Context, onURL func(string)) (*LiveCredential, error) {
	secret, err := a.discoverClientSecret(ctx)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth-callback", port)

	var stateBuf [16]byte
	var verifierBuf [32]byte
	_, _ = rand.Read(stateBuf[:])
	_, _ = rand.Read(verifierBuf[:])
	state := hex.EncodeToString(stateBuf[:])
	verifier := base64.RawURLEncoding.EncodeToString(verifierBuf[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	scopes := strings.Join([]string{
		"openid",
		"email",
		"profile",
		"https://www.googleapis.com/auth/cloud-platform",
		"https://www.googleapis.com/auth/aicode",
		"https://www.googleapis.com/auth/cclog",
		"https://www.googleapis.com/auth/experimentsandconfigs",
	}, " ")

	params := url.Values{
		"client_id":             {agOAuthClientID},
		"redirect_uri":          {redirectURI},
		"response_type":         {"code"},
		"scope":                 {scopes},
		"access_type":           {"offline"},
		"prompt":                {"select_account consent"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	authURL := agAuthURL + "?" + params.Encode()
	if onURL != nil {
		onURL(authURL)
	}

	type cbResult struct {
		code string
		err  error
	}
	ch := make(chan cbResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth-callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "Invalid state", http.StatusBadRequest)
			return
		}
		if e := q.Get("error"); e != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<h3>Sign-in cancelled or failed. You may close this tab.</h3>")
			select {
			case ch <- cbResult{err: fmt.Errorf("oauth error: %s", e)}:
			default:
			}
			return
		}
		code := q.Get("code")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<h3>Sign-in complete. Return to reRoute.</h3>")
		select {
		case ch <- cbResult{code: code}:
		default:
		}
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	// Best-effort open in default browser; if it fails, caller can still copy URL.
	if runtime.GOOS == "darwin" {
		_ = proc.CommandContext(ctx, "/usr/bin/open", authURL).Start()
	}

	var code string
	select {
	case <-ctx.Done():
		return nil, ErrCancelled
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		code = res.code
	}

	form := url.Values{
		"client_id":     {agOAuthClientID},
		"client_secret": {secret},
		"code":          {code},
		"code_verifier": {verifier},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirectURI},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("google token exchange HTTP %d", resp.StatusCode)
	}
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		TokenType    string `json:"token_type"`
		IDToken      string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil || tokResp.AccessToken == "" {
		return nil, fmt.Errorf("google token exchange returned invalid response")
	}
	if tokResp.TokenType == "" {
		tokResp.TokenType = "Bearer"
	}
	bundle := agBundle{
		AuthMethod: "consumer",
		IDToken:    tokResp.IDToken,
	}
	bundle.Token.AccessToken = tokResp.AccessToken
	bundle.Token.RefreshToken = tokResp.RefreshToken
	bundle.Token.TokenType = tokResp.TokenType
	bundle.Token.Expiry = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second).Format(time.RFC3339Nano)
	payload, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	_, rec, err := parseAGBundle(payload)
	if err != nil {
		return nil, err
	}
	if uid, email, name, uerr := a.resolveUserInfo(ctx, tokResp.AccessToken); uerr == nil {
		rec.ID = uid
		if email != "" {
			rec.Email = email
		}
		if name != "" {
			rec.Name = name
		}
	}
	if rec.ID == "" {
		return nil, fmt.Errorf("Google account identity unavailable after sign-in")
	}
	return &LiveCredential{Record: rec, Payload: payload}, nil
}
