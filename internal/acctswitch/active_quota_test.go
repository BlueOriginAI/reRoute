package acctswitch

import (
	"context"
	"errors"
	"testing"
	"time"
)

type activeQuotaTestAdapter struct {
	stubAdapter
	installed  bool
	readLive   func(context.Context) (*LiveCredential, error)
	fetchQuota func(context.Context, []byte, string) (*QuotaView, string, error)
	verify     func(context.Context, []byte, bool) (AccountRecord, []byte, error)
	readCalls  int
	fetchCalls int
}

func (a *activeQuotaTestAdapter) Probe(context.Context) (bool, bool, string, bool) {
	return a.installed, false, "1.0.0", false
}

func (a *activeQuotaTestAdapter) ReadLive(ctx context.Context) (*LiveCredential, error) {
	a.readCalls++
	if a.readLive != nil {
		return a.readLive(ctx)
	}
	return a.stubAdapter.ReadLive(ctx)
}

func (a *activeQuotaTestAdapter) FetchQuota(ctx context.Context, payload []byte, ver string) (*QuotaView, string, error) {
	a.fetchCalls++
	if a.fetchQuota != nil {
		return a.fetchQuota(ctx, payload, ver)
	}
	return a.stubAdapter.FetchQuota(ctx, payload, ver)
}

func (a *activeQuotaTestAdapter) VerifyAndRefresh(ctx context.Context, payload []byte, isActive bool) (AccountRecord, []byte, error) {
	if a.verify != nil {
		return a.verify(ctx, payload, isActive)
	}
	return a.stubAdapter.VerifyAndRefresh(ctx, payload, isActive)
}

func TestHasAntigravityLocalOnly(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir, NewVault(newMemStore()), &fakeProc{})
	ad := &activeQuotaTestAdapter{
		stubAdapter: stubAdapter{provider: ProviderAntigravity},
		readLive: func(context.Context) (*LiveCredential, error) {
			t.Fatal("HasAntigravity must not read live keychain or call network")
			return nil, nil
		},
		fetchQuota: func(context.Context, []byte, string) (*QuotaView, string, error) {
			t.Fatal("HasAntigravity must not fetch quota")
			return nil, "", nil
		},
	}
	mgr.SetAdapter(ProviderAntigravity, ad)

	if mgr.HasAntigravity(context.Background()) {
		t.Fatal("expected HasAntigravity false when uninstalled and no saved accounts")
	}

	ad.installed = true
	if !mgr.HasAntigravity(context.Background()) {
		t.Fatal("expected HasAntigravity true when installed")
	}

	ad.installed = false
	reg, err := mgr.registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert(AccountRecord{ID: "ag-1", Provider: ProviderAntigravity, Email: "ag@example.test"})
	if err := mgr.registry.Save(reg); err != nil {
		t.Fatal(err)
	}
	if !mgr.HasAntigravity(context.Background()) {
		t.Fatal("expected HasAntigravity true with saved account")
	}
}

func TestActiveAntigravityQuotaCacheRefreshReauthAndErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	vault := NewVault(newMemStore())
	mgr := NewManager(dir, vault, &fakeProc{})

	// Saved inactive account should never be fetched by ActiveAntigravityQuota.
	reg, err := mgr.registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert(AccountRecord{ID: "ag-other", Provider: ProviderAntigravity, Email: "other@example.test"})
	if err := mgr.registry.Save(reg); err != nil {
		t.Fatal(err)
	}
	_ = vault.Write(VaultKey(ProviderAntigravity, "ag-other"), []byte("other"))

	activeRec := AccountRecord{ID: "ag-active", Provider: ProviderAntigravity, Email: "active@example.test", Name: "Active User"}
	activePayload := []byte("token-v1")
	now := time.Now().UTC()
	var nextFetch func(context.Context, []byte, string) (*QuotaView, string, error)
	var nextVerify func(context.Context, []byte, bool) (AccountRecord, []byte, error)

	ad := &activeQuotaTestAdapter{
		stubAdapter: stubAdapter{provider: ProviderAntigravity},
		installed:   true,
		readLive: func(context.Context) (*LiveCredential, error) {
			return &LiveCredential{Record: activeRec, Payload: activePayload}, nil
		},
		fetchQuota: func(c context.Context, p []byte, v string) (*QuotaView, string, error) {
			return nextFetch(c, p, v)
		},
		verify: func(c context.Context, p []byte, active bool) (AccountRecord, []byte, error) {
			return nextVerify(c, p, active)
		},
	}
	mgr.SetAdapter(ProviderAntigravity, ad)

	// 1. Fresh fetch populates quota + cache without touching ag-other.
	nextFetch = func(_ context.Context, p []byte, _ string) (*QuotaView, string, error) {
		if string(p) != "token-v1" {
			t.Fatalf("unexpected payload %q", p)
		}
		return &QuotaView{
			FetchedAt: time.Now().UTC(),
			Groups:    []QuotaGroup{{ID: "gemini", Label: "Gemini", Windows: []QuotaWindow{{Kind: "5h", Remaining: 0.42}}}},
		}, "PRO", nil
	}
	av, err := mgr.ActiveAntigravityQuota(ctx, time.Minute)
	if err != nil {
		t.Fatalf("initial fetch: %v", err)
	}
	if av.Email != "active@example.test" || av.Plan != "PRO" || av.Quota == nil || av.Quota.Groups[0].Windows[0].Remaining != 0.42 {
		t.Fatalf("unexpected view: %+v", av)
	}
	if ad.fetchCalls != 1 {
		t.Fatalf("expected 1 active fetch call, got %d", ad.fetchCalls)
	}

	// 2. Cache hit within maxAge avoids FetchQuota.
	av2, err := mgr.ActiveAntigravityQuota(ctx, time.Minute)
	if err != nil || av2.Quota == nil || av2.Quota.Groups[0].Windows[0].Remaining != 0.42 {
		t.Fatalf("cache hit failed: %+v, err=%v", av2, err)
	}
	if ad.fetchCalls != 1 {
		t.Fatalf("expected cache hit without fetch, got %d", ad.fetchCalls)
	}

	// Mutating returned Quota must not corrupt manager cache.
	av2.Quota.Groups[0].Windows[0].Remaining = 0.01

	// 3. Cache-only (maxAge=0) skips both ReadLive and FetchQuota.
	readsBefore := ad.readCalls
	avCached, err := mgr.ActiveAntigravityQuota(ctx, 0)
	if err != nil || avCached.Quota == nil || avCached.Quota.Groups[0].Windows[0].Remaining != 0.42 {
		t.Fatalf("cache-only failed: %+v, err=%v", avCached, err)
	}
	if ad.readCalls != readsBefore || ad.fetchCalls != 1 {
		t.Fatalf("maxAge=0 made unexpected calls: reads %d->%d fetch=%d", readsBefore, ad.readCalls, ad.fetchCalls)
	}

	// 4. Expired cache triggers refresh, including 401 -> VerifyAndRefresh -> retry.
	mgr.mu.Lock()
	mgr.quotas[VaultKey(ProviderAntigravity, "ag-active")].FetchedAt = now.Add(-10 * time.Minute)
	mgr.mu.Unlock()
	nextFetch = func(_ context.Context, p []byte, _ string) (*QuotaView, string, error) {
		if string(p) == "token-v1" {
			return nil, "", ErrReauthRequired
		}
		return &QuotaView{
			FetchedAt: time.Now().UTC(),
			Groups:    []QuotaGroup{{ID: "gemini", Label: "Gemini", Windows: []QuotaWindow{{Kind: "5h", Remaining: 0.34}}}},
		}, "ULTRA", nil
	}
	nextVerify = func(context.Context, []byte, bool) (AccountRecord, []byte, error) {
		return activeRec, []byte("token-v2"), nil
	}
	av3, err := mgr.ActiveAntigravityQuota(ctx, 30*time.Second)
	if err != nil || av3.Plan != "ULTRA" || av3.Quota == nil || av3.Quota.Groups[0].Windows[0].Remaining != 0.34 {
		t.Fatalf("reauth retry failed: %+v, err=%v", av3, err)
	}

	// 5. Stale fallback returned on error after cache expiry.
	mgr.mu.Lock()
	mgr.quotas[VaultKey(ProviderAntigravity, "ag-active")].FetchedAt = now.Add(-10 * time.Minute)
	mgr.mu.Unlock()
	nextFetch = func(context.Context, []byte, string) (*QuotaView, string, error) {
		return nil, "", errors.New("network timeout")
	}
	avErr, err := mgr.ActiveAntigravityQuota(ctx, 30*time.Second)
	if err == nil || avErr.Quota == nil || avErr.Quota.Groups[0].Windows[0].Remaining != 0.34 {
		t.Fatalf("expected error with stale cached quota preserved, got av=%+v err=%v", avErr, err)
	}

	// 6. Signed out returns ErrNotFound.
	ad.readLive = func(context.Context) (*LiveCredential, error) { return nil, nil }
	if _, err := mgr.ActiveAntigravityQuota(ctx, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound when signed out, got %v", err)
	}
}
