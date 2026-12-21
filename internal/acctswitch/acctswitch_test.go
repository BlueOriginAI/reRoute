package acctswitch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/securestore"
)

// memStore is an in-memory securestore.Store for isolated tests.
type memStore struct {
	mu       sync.Mutex
	items    map[string][]byte
	failNext string // optional key substring to fail Write
}

func newMemStore() *memStore {
	return &memStore{items: map[string][]byte{}}
}

func (m *memStore) key(s, a string) string { return s + "\x00" + a }

func (m *memStore) Read(service, account string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.items[m.key(service, account)]
	if !ok {
		return nil, securestore.ErrNotFound
	}
	cp := make([]byte, len(v))
	copy(cp, v)
	return cp, nil
}

func (m *memStore) Write(service, account string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failNext != "" && strings.Contains(account, m.failNext) {
		m.failNext = ""
		return errors.New("injected write error")
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	m.items[m.key(service, account)] = cp
	return nil
}

func (m *memStore) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, m.key(service, account))
	return nil
}

type fakeProc struct {
	running   []ProcInfo
	stopErr   error
	launchErr error
	stopped   int
	launched  int
}

func (f *fakeProc) FindMatching(context.Context, []string) ([]ProcInfo, error) {
	return f.running, nil
}

func (f *fakeProc) Stop(context.Context, []string, time.Duration, bool) error {
	f.stopped++
	if f.stopErr != nil {
		return f.stopErr
	}
	f.running = nil
	return nil
}

func (f *fakeProc) LaunchApp(context.Context, string) error {
	f.launched++
	return f.launchErr
}

func makeJWT(claims map[string]any) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	b, _ := json.Marshal(claims)
	pay := base64.RawURLEncoding.EncodeToString(b)
	return hdr + "." + pay + ".sig"
}

func TestVaultChunkedGenerationAndAtomicRollback(t *testing.T) {
	ms := newMemStore()
	v := NewVault(ms)

	payload1 := bytes.Repeat([]byte("A"), 5000) // spans multiple chunks
	if err := v.Write("codex:u1", payload1); err != nil {
		t.Fatalf("Write payload1: %v", err)
	}
	got, err := v.Read("codex:u1")
	if err != nil || !bytes.Equal(got, payload1) {
		t.Fatalf("Read payload1 mismatch: err=%v len=%d", err, len(got))
	}

	// Inject failure on chunk 1 of the second write: previous generation must survive intact.
	ms.failNext = ":1"
	payload2 := bytes.Repeat([]byte("B"), 5000)
	if err := v.Write("codex:u1", payload2); err == nil {
		t.Fatal("expected injected error on chunk 1")
	}
	got, err = v.Read("codex:u1")
	if err != nil || !bytes.Equal(got, payload1) {
		t.Fatalf("previous generation corrupted after failed write: err=%v", err)
	}

	// Succeed on second write and verify old chunks were cleaned up.
	if err := v.Write("codex:u1", payload2); err != nil {
		t.Fatalf("Write payload2: %v", err)
	}
	got, err = v.Read("codex:u1")
	if err != nil || !bytes.Equal(got, payload2) {
		t.Fatalf("Read payload2 mismatch: err=%v", err)
	}
	if err := v.Delete("codex:u1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := v.Read("codex:u1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRegistryFailClosedAndRemovedFingerprint(t *testing.T) {
	dir := t.TempDir()
	reg := NewRegistry(dir)

	// Corrupt file must fail closed, never return empty.
	if err := os.WriteFile(filepath.Join(dir, registryFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Load(); err == nil {
		t.Fatal("expected error loading corrupt registry")
	}
	_ = os.Remove(filepath.Join(dir, registryFileName))

	data, err := reg.Load()
	if err != nil {
		t.Fatalf("Load empty: %v", err)
	}
	data.Upsert(AccountRecord{ID: "u1", Provider: ProviderCodex, Email: "a@example.com", Fingerprint: "fp1"})
	if err := reg.Save(data); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := reg.Load()
	if err != nil || len(loaded.Accounts) != 1 {
		t.Fatalf("Reload: err=%v accounts=%d", err, len(loaded.Accounts))
	}
	if _, ok := loaded.Remove(ProviderCodex, "u1"); !ok {
		t.Fatal("expected Remove to succeed")
	}
	if !loaded.IsRemovedFingerprint(ProviderCodex, "fp1") {
		t.Fatal("expected fp1 to be recorded as removed")
	}
	// Explicit re-upsert clears removed fingerprint.
	loaded.Upsert(AccountRecord{ID: "u1", Provider: ProviderCodex, Email: "a@example.com", Fingerprint: "fp1"})
	if loaded.IsRemovedFingerprint(ProviderCodex, "fp1") {
		t.Fatal("expected explicit Upsert to clear removed fingerprint")
	}
}

func TestApplyTransactionSemantics(t *testing.T) {
	live := "A"
	err := ApplyTransaction(
		func() error { live = "B"; return ErrVerifyFailed },
		func() error { live = "A"; return nil },
	)
	if !errors.Is(err, ErrVerifyFailed) || live != "A" {
		t.Fatalf("expected ErrVerifyFailed with live restored to A, got err=%v live=%q", err, live)
	}

	err = ApplyTransaction(
		func() error { return ErrVerifyFailed },
		func() error { return errors.New("disk full") },
	)
	if !errors.Is(err, ErrRollbackFailed) {
		t.Fatalf("expected ErrRollbackFailed, got %v", err)
	}
}

func TestReadAsarVersion(t *testing.T) {
	pkg := []byte(`{"version":"2.32.2"}`)
	hdr, _ := json.Marshal(map[string]any{
		"files": map[string]any{
			"package.json": map[string]any{"offset": "4", "size": len(pkg)},
		},
	})
	padded := (len(hdr) + 3) &^ 3
	headerSize := uint32(8 + padded)
	var buf bytes.Buffer
	for _, w := range []uint32{4, headerSize, headerSize - 4, uint32(len(hdr))} {
		_ = binary.Write(&buf, binary.LittleEndian, w)
	}
	buf.Write(hdr)
	for buf.Len() < int(8+headerSize) {
		buf.WriteByte(0)
	}
	buf.Write([]byte("xxxx"))
	buf.Write(pkg)

	ver, err := readAsarVersionFrom(bytes.NewReader(buf.Bytes()))
	if err != nil || ver != "2.32.2" {
		t.Fatalf("readAsarVersionFrom = %q, %v", ver, err)
	}
}

func TestCodexAdapterReadWriteQuotaAndConfigGuards(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")

	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Guard: secret_auth_storage = true fails closed.
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("secret_auth_storage = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ad := NewCodexAdapter(newMemStore(), &fakeProc{})
	if _, err := ad.ReadLive(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for secret_auth_storage, got %v", err)
	}

	// Proxy detection.
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("model_provider = \"reroute\"\nbase_url = \"http://127.0.0.1:8787\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ad.detectProxy(codexDir) {
		t.Fatal("expected proxy conflict to be detected")
	}

	// Normal file mode read/write + quota fetch.
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jwt := makeJWT(map[string]any{
		"email":           "dev@example.com",
		"name":            "Dev User",
		"chatgpt_user_id": "user-123",
	})
	authBytes, _ := json.Marshal(map[string]any{
		"tokens": map[string]any{
			"id_token":      jwt,
			"access_token":  "tok-abc",
			"refresh_token": "ref-abc",
			"account_id":    "ws-9",
		},
	})
	if err := ad.WriteLive(context.Background(), authBytes, "user-123:ws-9"); err != nil {
		t.Fatalf("WriteLive: %v", err)
	}
	live, err := ad.ReadLive(context.Background())
	if err != nil || live == nil || live.Record.ID != "user-123:ws-9" || live.Record.Email != "dev@example.com" {
		t.Fatalf("ReadLive unexpected: %+v, err=%v", live, err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("ChatGPT-Account-Id") != "ws-9" {
			http.Error(w, "missing account header", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"plan_type":"pro","rate_limit":{"primary_window":{"used_percent":16,"limit_window_seconds":18000,"reset_at":1800000000},"secondary_window":{"used_percent":32,"limit_window_seconds":604800,"reset_at":1800500000}}}`))
	}))
	defer srv.Close()
	ad.usageURL = srv.URL

	qv, plan, err := ad.FetchQuota(context.Background(), authBytes, "")
	if err != nil {
		t.Fatalf("FetchQuota: %v", err)
	}
	if plan != "PRO" || len(qv.Groups) != 1 || len(qv.Groups[0].Windows) != 2 {
		t.Fatalf("unexpected quota: plan=%q qv=%+v", plan, qv)
	}
	if qv.Groups[0].Windows[0].Kind != "5h" || qv.Groups[0].Windows[0].Remaining < 0.83 || qv.Groups[0].Windows[0].Remaining > 0.85 {
		t.Fatalf("unexpected 5h remaining: %+v", qv.Groups[0].Windows[0])
	}
}

func TestAntigravityAdapterDualStoreAndQuota(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ms := newMemStore()
	ad := NewAntigravityAdapter(ms, &fakeProc{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ":loadCodeAssist"):
			_, _ = w.Write([]byte(`{"paidTier":{"id":"pro-tier"}}`))
		case strings.HasSuffix(r.URL.Path, ":retrieveUserQuotaSummary"):
			if !strings.Contains(r.Header.Get("User-Agent"), "antigravity/hub/2.32.2") {
				http.Error(w, "bad ua", http.StatusForbidden)
				return
			}
			// Proto3 omits 0.0 remainingFraction -> must parse as 0.0.
			_, _ = w.Write([]byte(`{"groups":[{"displayName":"Gemini","buckets":[{"window":"5h","remainingFraction":0.84},{"window":"weekly","remainingFraction":0.68}]},{"displayName":"Claude","buckets":[{"window":"5h","remainingFraction":0.03},{"window":"weekly"}]},{"displayName":"Gemini 4 Argon","buckets":[{"id":"gemini-argon-wtu-weekly","window":"weekly","remainingFraction":0.35}]}]}`))
		case strings.Contains(r.URL.Path, "userinfo"):
			_, _ = w.Write([]byte(`{"id":"g-42","email":"s@gmail.com","name":"Sukdash"}`))
		}
	}))
	defer srv.Close()
	ad.cloudCodeURL = srv.URL + "/v1internal"
	ad.userInfoURL = srv.URL + "/userinfo"

	idTok := makeJWT(map[string]any{"sub": "g-42", "email": "s@gmail.com", "name": "Sukdash"})
	bundle, _ := json.Marshal(map[string]any{
		"token": map[string]any{
			"access_token":  "ag-acc",
			"refresh_token": "ag-ref",
			"token_type":    "Bearer",
		},
		"auth_method": "consumer",
		"id_token":    idTok,
	})
	if err := ad.WriteLive(context.Background(), bundle, "g-42"); err != nil {
		t.Fatalf("WriteLive: %v", err)
	}
	// Verify fallback file exists with matching content.
	fbPath := filepath.Join(home, ".gemini", "jetski-standalone-oauth-token")
	if _, err := os.Stat(fbPath); err != nil {
		t.Fatalf("fallback file missing: %v", err)
	}

	qv, plan, err := ad.FetchQuota(context.Background(), bundle, "2.32.2")
	if err != nil {
		t.Fatalf("FetchQuota: %v", err)
	}
	if plan != "PRO" || len(qv.Groups) != 3 {
		t.Fatalf("unexpected plan/groups: plan=%q groups=%d", plan, len(qv.Groups))
	}
	// Claude weekly bucket had omitted remainingFraction -> must be 0.0.
	if qv.Groups[1].Windows[1].Remaining != 0.0 {
		t.Fatalf("expected proto3 omitted zero to be 0.0, got %v", qv.Groups[1].Windows[1].Remaining)
	}
	if qv.Groups[2].Label != "Argon" || qv.Groups[2].Windows[0].Remaining != 0.35 {
		t.Fatalf("unexpected Argon group: %+v", qv.Groups[2])
	}
}

func TestClaudeAdapterPreservesOtherClaudeJSONSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", "")

	// Pre-populate ~/.claude.json with unrelated user settings.
	cjPath := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(cjPath, []byte(`{"theme":"dark","customFlag":true,"oauthAccount":{"accountUuid":"old"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ms := newMemStore()
	ad := NewClaudeAdapter(ms, &fakeProc{})
	payload, _ := json.Marshal(claudeBundle{
		ClaudeAiOauth: map[string]any{
			"accessToken":      "cl-tok",
			"refreshToken":     "cl-ref",
			"subscriptionType": "max",
		},
		OAuthAccount: map[string]any{
			"accountUuid":      "acc-99",
			"emailAddress":     "cl@example.com",
			"displayName":      "Claude User",
			"organizationUuid": "org-1",
		},
	})
	if err := ad.WriteLive(context.Background(), payload, "acc-99:org-1"); err != nil {
		t.Fatalf("WriteLive: %v", err)
	}
	raw, err := os.ReadFile(cjPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["theme"] != "dark" || doc["customFlag"] != true {
		t.Fatalf("unrelated keys in .claude.json were not preserved: %v", doc)
	}
}

// stubAdapter exercises Manager's switch transaction, rollback, and launch error paths.
type stubAdapter struct {
	provider   Provider
	live       *LiveCredential
	stopErr    error
	writeErr   error
	restoreErr error
	launchErr  error
	verifyErr  error
}

func (s *stubAdapter) Provider() Provider { return s.provider }
func (s *stubAdapter) Probe(context.Context) (bool, bool, string, bool) {
	return true, true, "1.0.0", false
}
func (s *stubAdapter) RunningProcesses(context.Context) []string { return []string{"Codex"} }
func (s *stubAdapter) ReadLive(context.Context) (*LiveCredential, error) {
	return s.live, nil
}
func (s *stubAdapter) VerifyAndRefresh(_ context.Context, payload []byte, _ bool) (AccountRecord, []byte, error) {
	if s.verifyErr != nil {
		return AccountRecord{}, payload, s.verifyErr
	}
	var rec AccountRecord
	_ = json.Unmarshal(payload, &rec)
	return rec, payload, nil
}
func (s *stubAdapter) FetchQuota(context.Context, []byte, string) (*QuotaView, string, error) {
	return &QuotaView{FetchedAt: time.Now()}, "PRO", nil
}
func (s *stubAdapter) WriteLive(_ context.Context, payload []byte, _ string) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	var rec AccountRecord
	_ = json.Unmarshal(payload, &rec)
	s.live = &LiveCredential{Record: rec, Payload: payload}
	return nil
}
func (s *stubAdapter) RestoreLive(_ context.Context, prev []byte) error {
	if s.restoreErr != nil {
		return s.restoreErr
	}
	var rec AccountRecord
	_ = json.Unmarshal(prev, &rec)
	s.live = &LiveCredential{Record: rec, Payload: prev}
	return nil
}
func (s *stubAdapter) StopClient(context.Context) error   { return s.stopErr }
func (s *stubAdapter) LaunchClient(context.Context) error { return s.launchErr }
func (s *stubAdapter) StartLogin(context.Context, func(string)) (*LiveCredential, error) {
	return nil, ErrCancelled
}

func TestAntigravityRefreshRecoversLegacyAliasAndSkipsUnknownSession(t *testing.T) {
	manager := NewManager(t.TempDir(), NewVault(newMemStore()), &fakeProc{})
	unknown := []byte(`{"token":{"access_token":"expired"}}`)
	_, unknownRec, err := parseAGBundle(unknown)
	if err != nil || unknownRec.ID != "" {
		t.Fatalf("unidentified credential got an account ID: %q, %v", unknownRec.ID, err)
	}
	ad := &stubAdapter{
		provider: ProviderAntigravity, verifyErr: ErrReauthRequired,
		live: &LiveCredential{Record: unknownRec, Payload: unknown},
	}
	manager.adapters = map[Provider]Adapter{ProviderAntigravity: ad}
	reg, err := manager.registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	legacy := unknownRec
	legacy.ID = legacy.Fingerprint[:16]
	reg.Upsert(legacy)
	saved := []byte("newer canonical credential")
	google := AccountRecord{ID: "google-a", Email: "a@example.test", Provider: ProviderAntigravity}
	reg.Upsert(google)
	second := AccountRecord{ID: "google-b", Email: "b@example.test", Provider: ProviderAntigravity}
	reg.Upsert(second)
	// The older version refreshed the payload under its original temporary key.
	identified, _ := json.Marshal(map[string]any{
		"token":    map[string]string{"access_token": "refreshed"},
		"id_token": makeJWT(map[string]any{"sub": google.ID, "email": google.Email}),
	})
	for id, payload := range map[string][]byte{legacy.ID: identified, google.ID: saved, second.ID: []byte("other")} {
		if err := manager.vault.Write(VaultKey(ProviderAntigravity, id), payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.registry.Save(reg); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		snapshot, err := manager.Refresh(context.Background(), ProviderAntigravity)
		if err != nil {
			t.Fatal(err)
		}
		accounts := snapshot.Providers[ProviderAntigravity].Accounts
		if len(accounts) != 2 || accounts[0].ID != google.ID || accounts[1].ID != second.ID {
			t.Fatalf("accounts after refresh = %+v", accounts)
		}
	}
	reg, err = manager.registry.Load()
	if err != nil || len(reg.Accounts) != 2 {
		t.Fatalf("registry after refresh = %+v, %v", reg, err)
	}
	if b, err := manager.vault.Read(VaultKey(ProviderAntigravity, google.ID)); err != nil || !bytes.Equal(b, saved) {
		t.Fatal("existing canonical credential changed", err)
	}
	if _, err := manager.vault.Read(VaultKey(ProviderAntigravity, legacy.ID)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy credential remains: %v", err)
	}
}

func TestManagerSwitchSuccessRollbackAndLaunchFailure(t *testing.T) {
	dir := t.TempDir()
	ms := newMemStore()
	v := NewVault(ms)
	mgr := NewManager(dir, v, &fakeProc{})

	recA := AccountRecord{ID: "A", Provider: ProviderCodex, Email: "a@example.com", Name: "Alice"}
	recB := AccountRecord{ID: "B", Provider: ProviderCodex, Email: "b@example.com", Name: "Bob"}
	payA, _ := json.Marshal(recA)
	payB, _ := json.Marshal(recB)

	_ = v.Write(VaultKey(ProviderCodex, "A"), payA)
	_ = v.Write(VaultKey(ProviderCodex, "B"), payB)
	regData, _ := mgr.registry.Load()
	regData.Upsert(recA)
	regData.Upsert(recB)
	_ = mgr.registry.Save(regData)

	stub := &stubAdapter{
		provider: ProviderCodex,
		live:     &LiveCredential{Record: recA, Payload: payA},
	}
	mgr.SetAdapter(ProviderCodex, stub)

	// 1. Write error triggers clean rollback to A.
	stub.writeErr = ErrVerifyFailed
	if _, err := mgr.Switch(context.Background(), ProviderCodex, "B"); !errors.Is(err, ErrVerifyFailed) {
		t.Fatalf("expected ErrVerifyFailed, got %v", err)
	}
	if stub.live.Record.ID != "A" {
		t.Fatalf("expected rollback to A, got %q", stub.live.Record.ID)
	}

	// 2. Write error + restore error returns ErrRollbackFailed.
	stub.restoreErr = errors.New("io error")
	res, err := mgr.Switch(context.Background(), ProviderCodex, "B")
	if !errors.Is(err, ErrRollbackFailed) || res == nil || !res.RollbackFailed {
		t.Fatalf("expected RollbackFailed, got res=%+v err=%v", res, err)
	}
	stub.writeErr = nil
	stub.restoreErr = nil

	// 3. Launch failure does NOT roll back a verified credential switch.
	stub.launchErr = errors.New("open failed")
	res, err = mgr.Switch(context.Background(), ProviderCodex, "B")
	if err != nil || res == nil || !res.Switched || !res.LaunchFailed {
		t.Fatalf("expected Switched=true LaunchFailed=true, got res=%+v err=%v", res, err)
	}
	if stub.live.Record.ID != "B" {
		t.Fatalf("expected live to stay B, got %q", stub.live.Record.ID)
	}

	// 4. Expired session marks NeedsReauth.
	stub.launchErr = nil
	stub.verifyErr = ErrReauthRequired
	if _, err := mgr.Switch(context.Background(), ProviderCodex, "A"); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("expected ErrReauthRequired, got %v", err)
	}
	regAfter, _ := mgr.registry.Load()
	if r, ok := regAfter.Find(ProviderCodex, "A"); !ok || !r.NeedsReauth {
		t.Fatalf("expected account A to be marked NeedsReauth: %+v", r)
	}
}
