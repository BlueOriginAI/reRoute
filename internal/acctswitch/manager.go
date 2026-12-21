package acctswitch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Manager orchestrates local multi-account storage, quota refreshes, logins,
// and transactional official-client switching.
type Manager struct {
	vault    *Vault
	registry *Registry
	adapters map[Provider]Adapter

	// syncMu serializes live-credential sync, quota refresh, and switches so a
	// background refresh never races an active switch.
	syncMu sync.Mutex

	mu          sync.Mutex
	op          *Operation
	cancelLogin context.CancelFunc
	loginURL    string
	quotas      map[string]*QuotaView
	quotaErrors map[string]string
	lastRefresh map[Provider]time.Time
	lastErrors  map[Provider]string
	probeCache  map[Provider]probeState
}

type probeState struct {
	installed        bool
	desktopInstalled bool
	running          bool
	version          string
	proxyActive      bool
	activeID         string
}

// NewManager creates a Manager using configDir for metadata, store for OS
// credentials, and procs for process management.
func NewManager(configDir string, store *Vault, procs ProcessControl) *Manager {
	if store == nil {
		store = NewVault(nil)
	}
	m := &Manager{
		vault:    store,
		registry: NewRegistry(configDir),
		adapters: map[Provider]Adapter{
			ProviderAntigravity: NewAntigravityAdapter(store.Store(), procs),
			ProviderCodex:       NewCodexAdapter(store.Store(), procs),
			ProviderClaude:      NewClaudeAdapter(store.Store(), procs),
		},
		quotas:      map[string]*QuotaView{},
		quotaErrors: map[string]string{},
		lastRefresh: map[Provider]time.Time{},
		lastErrors:  map[Provider]string{},
		probeCache:  map[Provider]probeState{},
	}
	return m
}

// SetAdapter replaces a provider adapter (used in tests).
func (m *Manager) SetAdapter(p Provider, a Adapter) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.adapters[p] = a
}

func (m *Manager) beginOp(kind OperationKind, p Provider, accountID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.op != nil {
		return ErrBusy
	}
	m.op = &Operation{
		Kind:      kind,
		Provider:  p,
		AccountID: accountID,
		StartedAt: time.Now().UTC(),
	}
	return nil
}

func (m *Manager) setSwitchStep(step SwitchStep) {
	m.mu.Lock()
	if m.op != nil {
		m.op.Step = step
	}
	m.mu.Unlock()
}

func (m *Manager) endOp() {
	m.mu.Lock()
	m.op = nil
	m.cancelLogin = nil
	m.loginURL = ""
	m.mu.Unlock()
}

// PendingLoginURL returns the active OAuth URL (for copy-to-clipboard during Antigravity login).
func (m *Manager) PendingLoginURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loginURL
}

// CancelLogin cancels an in-progress login flow if one is running.
func (m *Manager) CancelLogin() bool {
	m.mu.Lock()
	cancel := m.cancelLogin
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// Snapshot returns the current sanitized UI snapshot without triggering network calls.
func (m *Manager) Snapshot(ctx context.Context) (*Snapshot, error) {
	reg, err := m.registry.Load()
	if err != nil {
		return nil, err
	}
	// Light local probe for each provider outside locks.
	probes := map[Provider]probeState{}
	for _, p := range AllProviders {
		ad := m.adapters[p]
		if ad == nil {
			continue
		}
		inst, run, ver, proxy := ad.Probe(ctx)
		deskInst := inst
		if desktop, ok := ad.(interface{ DesktopInstalled() bool }); ok {
			deskInst = desktop.DesktopInstalled()
		} else if p == ProviderClaude {
			deskInst = false
		}
		activeID := ""
		if live, lerr := ad.ReadLive(ctx); lerr == nil && live != nil {
			activeID = live.Record.ID
		}
		probes[p] = probeState{
			installed:        inst,
			desktopInstalled: deskInst,
			running:          run,
			version:          ver,
			proxyActive:      proxy,
			activeID:         activeID,
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for p, st := range probes {
		m.probeCache[p] = st
	}
	var opCopy *Operation
	if m.op != nil {
		cp := *m.op
		opCopy = &cp
	}

	out := &Snapshot{
		Providers: make(map[Provider]ProviderSnapshot, len(AllProviders)),
		Operation: opCopy,
		UpdatedAt: time.Now().UTC(),
	}
	for _, p := range AllProviders {
		st := m.probeCache[p]
		ps := ProviderSnapshot{
			Provider:         p,
			Installed:        st.installed,
			DesktopInstalled: st.desktopInstalled,
			Running:          st.running,
			Version:          st.version,
			ActiveID:         st.activeID,
			ProxyActive:      st.proxyActive,
			Accounts:         []AccountView{},
			LastError:        m.lastErrors[p],
		}
		if t, ok := m.lastRefresh[p]; ok && !t.IsZero() {
			tc := t
			ps.LastRefreshAt = &tc
		}
		for _, rec := range reg.Accounts {
			if rec.Provider != p || legacyAntigravityID(rec) {
				continue
			}
			key := VaultKey(p, rec.ID)
			av := AccountView{
				ID:          rec.ID,
				Provider:    rec.Provider,
				Email:       rec.Email,
				Name:        rec.Name,
				Workspace:   rec.Workspace,
				Plan:        rec.Plan,
				Active:      st.activeID != "" && rec.ID == st.activeID,
				NeedsReauth: rec.NeedsReauth,
				Quota:       m.quotas[key],
				QuotaError:  m.quotaErrors[key],
				AddedAt:     rec.AddedAt,
			}
			ps.Accounts = append(ps.Accounts, av)
		}
		// Active account first, then alphabetical by email/name.
		sort.SliceStable(ps.Accounts, func(i, j int) bool {
			if ps.Accounts[i].Active != ps.Accounts[j].Active {
				return ps.Accounts[i].Active
			}
			return ps.Accounts[i].Email < ps.Accounts[j].Email
		})
		out.Providers[p] = ps
	}
	return out, nil
}

// Older versions saved the first 16 hex digits of the credential fingerprint
// as an account ID when neither the ID token nor Google supplied a subject.
func legacyAntigravityID(rec AccountRecord) bool {
	return rec.Provider == ProviderAntigravity && len(rec.ID) == 16 &&
		len(rec.Fingerprint) == 64 && strings.HasPrefix(rec.Fingerprint, rec.ID)
}

// Recover the account under its Google ID before retiring the placeholder.
// Keep an existing canonical sign-in, which may be newer than the alias.
func (m *Manager) recoverAntigravityAliases(ctx context.Context, reg *RegistryData, ad Adapter) error {
	for _, old := range slices.Clone(reg.Accounts) {
		if !legacyAntigravityID(old) {
			continue
		}
		oldKey := VaultKey(old.Provider, old.ID)
		payload, err := m.vault.Read(oldKey)
		if err != nil {
			continue // retry on a later refresh
		}
		_, rec, err := parseAGBundle(payload)
		if err != nil {
			continue
		}
		if rec.ID == "" {
			rec, payload, err = ad.VerifyAndRefresh(ctx, payload, false)
			if err != nil || rec.ID == "" {
				continue
			}
		}
		key := VaultKey(rec.Provider, rec.ID)
		if key == oldKey {
			continue
		}
		_, exists := reg.Find(rec.Provider, rec.ID)
		if _, err := m.vault.Read(key); errors.Is(err, ErrNotFound) {
			if err := m.vault.Write(key, payload); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if !exists {
			rec.AddedAt, rec.Plan = old.AddedAt, old.Plan
			reg.Upsert(rec)
		}
		reg.Accounts = slices.DeleteFunc(reg.Accounts, func(r AccountRecord) bool {
			return r.Provider == old.Provider && r.ID == old.ID
		})
		if err := m.registry.Save(reg); err != nil {
			return err
		}
		if err := m.vault.Delete(oldKey); err != nil {
			return err
		}
	}
	return nil
}

// HasAntigravity reports locally whether Antigravity is installed or has any
// saved accounts in the switcher registry, without touching the network or OS keychain.
func (m *Manager) HasAntigravity(ctx context.Context) bool {
	if reg, err := m.registry.Load(); err == nil {
		for _, rec := range reg.Accounts {
			if rec.Provider == ProviderAntigravity && !legacyAntigravityID(rec) {
				return true
			}
		}
	}
	ad := m.adapters[ProviderAntigravity]
	if ad == nil {
		return false
	}
	installed, _, _, _ := ad.Probe(ctx)
	return installed
}

func cloneQuotaView(q *QuotaView) *QuotaView {
	if q == nil {
		return nil
	}
	out := &QuotaView{
		FetchedAt: q.FetchedAt,
		Groups:    make([]QuotaGroup, len(q.Groups)),
	}
	for i, g := range q.Groups {
		ws := make([]QuotaWindow, len(g.Windows))
		for j, w := range g.Windows {
			if w.ResetAt != nil {
				t := *w.ResetAt
				w.ResetAt = &t
			}
			ws[j] = w
		}
		out.Groups[i] = QuotaGroup{ID: g.ID, Label: g.Label, Windows: ws}
	}
	return out
}

// ActiveAntigravityQuota returns the currently active Antigravity account's
// quota view. When maxAge <= 0 it returns cached state without network requests.
func (m *Manager) ActiveAntigravityQuota(ctx context.Context, maxAge time.Duration) (AccountView, error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	reg, err := m.registry.Load()
	if err != nil {
		return AccountView{}, err
	}
	ad := m.adapters[ProviderAntigravity]
	if ad == nil {
		return AccountView{}, ErrUnsupported
	}

	if maxAge <= 0 {
		m.mu.Lock()
		activeID := m.probeCache[ProviderAntigravity].activeID
		var picked *AccountRecord
		var cached *QuotaView
		for i := range reg.Accounts {
			rec := &reg.Accounts[i]
			if rec.Provider != ProviderAntigravity || legacyAntigravityID(*rec) {
				continue
			}
			if activeID != "" {
				if rec.ID == activeID {
					picked = rec
					cached = cloneQuotaView(m.quotas[VaultKey(ProviderAntigravity, rec.ID)])
					break
				}
				continue
			}
			if q := m.quotas[VaultKey(ProviderAntigravity, rec.ID)]; q != nil {
				picked = rec
				cached = cloneQuotaView(q)
				break
			}
			if picked == nil {
				picked = rec
			}
		}
		m.mu.Unlock()
		if picked == nil {
			return AccountView{}, ErrNotFound
		}
		return AccountView{
			ID:        picked.ID,
			Provider:  ProviderAntigravity,
			Email:     picked.Email,
			Name:      picked.Name,
			Workspace: picked.Workspace,
			Plan:      picked.Plan,
			Active:    true,
			Quota:     cached,
		}, nil
	}

	live, lerr := ad.ReadLive(ctx)
	if lerr != nil {
		return AccountView{}, lerr
	}
	if live == nil {
		return AccountView{}, ErrNotFound
	}

	rec := live.Record
	payload := live.Payload
	activeID := rec.ID
	dirty := false

	if activeID == "" {
		for _, saved := range reg.Accounts {
			if saved.Provider == ProviderAntigravity && !legacyAntigravityID(saved) && saved.Fingerprint == rec.Fingerprint {
				activeID = saved.ID
				rec.ID = saved.ID
				if rec.Email == "" {
					rec.Email = saved.Email
				}
				if rec.Name == "" {
					rec.Name = saved.Name
				}
				rec.Plan = saved.Plan
				break
			}
		}
		if activeID == "" && !reg.IsRemovedFingerprint(ProviderAntigravity, rec.Fingerprint) {
			if newRec, newPayload, verr := ad.VerifyAndRefresh(ctx, payload, true); verr == nil && newRec.ID != "" {
				rec, payload = newRec, newPayload
				activeID = rec.ID
			}
		}
	}

	if activeID != "" {
		if saved, ok := reg.Find(ProviderAntigravity, activeID); ok {
			if rec.Plan == "" {
				rec.Plan = saved.Plan
			}
			if rec.Email == "" {
				rec.Email = saved.Email
			}
			if rec.Name == "" {
				rec.Name = saved.Name
			}
			if rec.Workspace == "" {
				rec.Workspace = saved.Workspace
			}
		}
	}

	cacheKey := VaultKey(ProviderAntigravity, activeID)
	if activeID == "" {
		cacheKey = VaultKey(ProviderAntigravity, rec.Fingerprint)
	}

	m.mu.Lock()
	if activeID != "" {
		st := m.probeCache[ProviderAntigravity]
		st.activeID = activeID
		m.probeCache[ProviderAntigravity] = st
	}
	cached := cloneQuotaView(m.quotas[cacheKey])
	m.mu.Unlock()

	if cached != nil && !cached.FetchedAt.IsZero() && time.Since(cached.FetchedAt) < maxAge {
		return AccountView{
			ID:        rec.ID,
			Provider:  ProviderAntigravity,
			Email:     rec.Email,
			Name:      rec.Name,
			Workspace: rec.Workspace,
			Plan:      rec.Plan,
			Active:    true,
			Quota:     cached,
		}, nil
	}

	if activeID != "" && !reg.IsRemovedFingerprint(ProviderAntigravity, rec.Fingerprint) {
		saved, exists := reg.Find(ProviderAntigravity, activeID)
		if !exists || saved.Fingerprint != rec.Fingerprint {
			if err := m.vault.Write(cacheKey, payload); err == nil {
				reg.Upsert(rec)
				dirty = true
			}
		}
	}

	_, _, ver, _ := ad.Probe(ctx)
	qv, plan, qerr := ad.FetchQuota(ctx, payload, ver)
	if errors.Is(qerr, ErrReauthRequired) {
		if newRec, newPayload, rerr := ad.VerifyAndRefresh(ctx, payload, false); rerr == nil && (activeID == "" || newRec.ID == activeID) {
			if newRec.Plan == "" {
				newRec.Plan = rec.Plan
			}
			rec, payload = newRec, newPayload
			activeID = rec.ID
			cacheKey = VaultKey(ProviderAntigravity, activeID)
			if !reg.IsRemovedFingerprint(ProviderAntigravity, rec.Fingerprint) {
				if err := m.vault.Write(cacheKey, payload); err == nil {
					reg.Upsert(rec)
					dirty = true
				}
			}
			qv, plan, qerr = ad.FetchQuota(ctx, payload, ver)
		} else if errors.Is(rerr, ErrReauthRequired) {
			if saved, ok := reg.Find(ProviderAntigravity, activeID); ok {
				saved.NeedsReauth = true
				reg.Upsert(saved)
				dirty = true
			}
		}
	}

	if qerr == nil {
		m.mu.Lock()
		m.quotas[cacheKey] = qv
		delete(m.quotaErrors, cacheKey)
		m.lastRefresh[ProviderAntigravity] = time.Now().UTC()
		if activeID != "" {
			st := m.probeCache[ProviderAntigravity]
			st.activeID = activeID
			m.probeCache[ProviderAntigravity] = st
		}
		m.mu.Unlock()
		if plan != "" && plan != rec.Plan {
			rec.Plan = plan
			rec.NeedsReauth = false
			if activeID != "" && !reg.IsRemovedFingerprint(ProviderAntigravity, rec.Fingerprint) {
				reg.Upsert(rec)
				dirty = true
			}
		}
		if dirty {
			_ = m.registry.Save(reg)
		}
		return AccountView{
			ID:        rec.ID,
			Provider:  ProviderAntigravity,
			Email:     rec.Email,
			Name:      rec.Name,
			Workspace: rec.Workspace,
			Plan:      rec.Plan,
			Active:    true,
			Quota:     cloneQuotaView(qv),
		}, nil
	}

	m.mu.Lock()
	m.quotaErrors[cacheKey] = qerr.Error()
	m.mu.Unlock()
	if dirty {
		_ = m.registry.Save(reg)
	}
	return AccountView{
		ID:         rec.ID,
		Provider:   ProviderAntigravity,
		Email:      rec.Email,
		Name:       rec.Name,
		Workspace:  rec.Workspace,
		Plan:       rec.Plan,
		Active:     true,
		Quota:      cached,
		QuotaError: qerr.Error(),
	}, qerr
}

// Refresh adopts any unremoved active official sign-in and refreshes quota/plan
// for saved accounts of provider p (or all providers when p is empty).
func (m *Manager) Refresh(ctx context.Context, p Provider) (*Snapshot, error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	targets := AllProviders
	if p != "" {
		if !p.Valid() {
			return nil, fmt.Errorf("unknown provider %q", p)
		}
		targets = []Provider{p}
	}

	reg, err := m.registry.Load()
	if err != nil {
		return nil, err
	}
	dirty := false

	for _, prov := range targets {
		ad := m.adapters[prov]
		if ad == nil {
			continue
		}
		if prov == ProviderAntigravity {
			if err := m.recoverAntigravityAliases(ctx, reg, ad); err != nil {
				return nil, err
			}
		}
		_, _, ver, _ := ad.Probe(ctx)
		live, lerr := ad.ReadLive(ctx)
		activeID := ""
		if lerr == nil && live != nil {
			activeID = live.Record.ID
			if prov == ProviderAntigravity && activeID == "" && !reg.IsRemovedFingerprint(prov, live.Record.Fingerprint) {
				var rec AccountRecord
				var payload []byte
				rec, payload, lerr = ad.VerifyAndRefresh(ctx, live.Payload, true)
				if lerr == nil {
					live = &LiveCredential{Record: rec, Payload: payload}
					activeID = rec.ID
				}
			}
			if activeID != "" && !reg.IsRemovedFingerprint(prov, live.Record.Fingerprint) {
				if err := m.vault.Write(VaultKey(prov, live.Record.ID), live.Payload); err == nil {
					reg.Upsert(live.Record)
					dirty = true
				}
			}
		}

		for i := range reg.Accounts {
			rec := reg.Accounts[i]
			if rec.Provider != prov || legacyAntigravityID(rec) {
				continue
			}
			key := VaultKey(prov, rec.ID)
			payload, verr := m.vault.Read(key)
			if verr != nil {
				m.mu.Lock()
				m.quotaErrors[key] = "credential unavailable in OS keychain"
				m.mu.Unlock()
				continue
			}
			qv, plan, qerr := ad.FetchQuota(ctx, payload, ver)
			if (errors.Is(qerr, ErrReauthRequired) || (prov == ProviderAntigravity && rec.Email == "")) && (prov == ProviderAntigravity || rec.ID != activeID) {
				if newRec, newPayload, rerr := ad.VerifyAndRefresh(ctx, payload, false); rerr == nil && newRec.ID == rec.ID {
					if err := m.vault.Write(key, newPayload); err != nil {
						return nil, err
					}
					newRec.Plan = rec.Plan
					rec = newRec
					reg.Upsert(rec)
					dirty = true
					qv, plan, qerr = ad.FetchQuota(ctx, newPayload, ver)
				} else if errors.Is(rerr, ErrReauthRequired) {
					rec.NeedsReauth = true
					reg.Upsert(rec)
					dirty = true
				}
			}
			m.mu.Lock()
			if qerr != nil {
				m.quotaErrors[key] = qerr.Error()
			} else {
				m.quotas[key] = qv
				delete(m.quotaErrors, key)
			}
			m.mu.Unlock()
			if plan != "" && plan != rec.Plan {
				rec.Plan = plan
				rec.NeedsReauth = false
				reg.Upsert(rec)
				dirty = true
			}
		}

		m.mu.Lock()
		m.lastRefresh[prov] = time.Now().UTC()
		if lerr != nil {
			m.lastErrors[prov] = lerr.Error()
		} else {
			delete(m.lastErrors, prov)
		}
		m.mu.Unlock()
	}

	if dirty {
		if err := m.registry.Save(reg); err != nil {
			return nil, err
		}
	}
	return m.Snapshot(ctx)
}

// StartLogin runs interactive login for provider p and saves the new account
// to Vault + Registry without disturbing the currently active official client.
func (m *Manager) StartLogin(ctx context.Context, p Provider) (*AccountView, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("unknown provider %q", p)
	}
	ad := m.adapters[p]
	if ad == nil {
		return nil, ErrUnsupported
	}
	if err := m.beginOp(OpAdding, p, ""); err != nil {
		return nil, err
	}
	loginCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	m.mu.Lock()
	m.cancelLogin = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.endOp()
	}()

	cred, err := ad.StartLogin(loginCtx, func(u string) {
		m.mu.Lock()
		m.loginURL = u
		if m.op != nil {
			m.op.HasURL = u != ""
		}
		m.mu.Unlock()
	})
	if err != nil {
		return nil, err
	}

	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	reg, err := m.registry.Load()
	if err != nil {
		return nil, err
	}
	if err := m.vault.Write(VaultKey(p, cred.Record.ID), cred.Payload); err != nil {
		return nil, err
	}
	reg.Upsert(cred.Record)
	if err := m.registry.Save(reg); err != nil {
		return nil, err
	}
	return &AccountView{
		ID:        cred.Record.ID,
		Provider:  cred.Record.Provider,
		Email:     cred.Record.Email,
		Name:      cred.Record.Name,
		Workspace: cred.Record.Workspace,
		Plan:      cred.Record.Plan,
	}, nil
}

// PrepareSwitch inspects the target account, running processes, and proxy status
// before the user confirms the switch.
func (m *Manager) PrepareSwitch(ctx context.Context, p Provider, accountID string) (*SwitchPreview, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("unknown provider %q", p)
	}
	ad := m.adapters[p]
	if ad == nil {
		return nil, ErrUnsupported
	}
	reg, err := m.registry.Load()
	if err != nil {
		return nil, err
	}
	rec, ok := reg.Find(p, accountID)
	if !ok {
		return nil, ErrNotFound
	}
	_, running, _, proxyActive := ad.Probe(ctx)
	procs := ad.RunningProcesses(ctx)
	label := rec.Name
	if label == "" {
		label = rec.Email
	}
	if label == "" {
		label = rec.ID
	}
	return &SwitchPreview{
		Provider:      p,
		AccountID:     accountID,
		AccountLabel:  label,
		Processes:     procs,
		ProxyActive:   proxyActive,
		ClientRunning: running,
	}, nil
}

// Switch performs the full confirmed transactional switch sequence:
// Preparing -> Closing -> Backup & Write + Verify (with Rollback on error) -> Launching.
func (m *Manager) Switch(ctx context.Context, p Provider, accountID string) (*SwitchResult, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("unknown provider %q", p)
	}
	ad := m.adapters[p]
	if ad == nil {
		return nil, ErrUnsupported
	}
	if err := m.beginOp(OpSwitching, p, accountID); err != nil {
		return nil, err
	}
	defer m.endOp()

	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	// 1. Preparing: load target credential and verify/refresh identity.
	m.setSwitchStep(StepPreparing)
	reg, err := m.registry.Load()
	if err != nil {
		return nil, err
	}
	targetRec, ok := reg.Find(p, accountID)
	if !ok {
		return nil, ErrNotFound
	}
	targetKey := VaultKey(p, accountID)
	targetPayload, err := m.vault.Read(targetKey)
	if err != nil {
		return nil, err
	}

	liveBefore, _ := ad.ReadLive(ctx)
	isActive := liveBefore != nil && liveBefore.Record.ID == accountID
	verifiedRec, updatedPayload, err := ad.VerifyAndRefresh(ctx, targetPayload, isActive)
	if err != nil {
		if errors.Is(err, ErrReauthRequired) {
			targetRec.NeedsReauth = true
			reg.Upsert(targetRec)
			_ = m.registry.Save(reg)
		}
		return nil, err
	}
	if p == ProviderAntigravity && verifiedRec.ID != accountID {
		return nil, fmt.Errorf("Google account identity differs from the selected account")
	}
	if Fingerprint(updatedPayload) != Fingerprint(targetPayload) {
		if err := m.vault.Write(targetKey, updatedPayload); err != nil {
			return nil, err
		}
		targetPayload = updatedPayload
		verifiedRec.NeedsReauth = false
		reg.Upsert(verifiedRec)
		_ = m.registry.Save(reg)
	}

	// 2. Closing: gracefully stop official client processes before touching native files.
	m.setSwitchStep(StepClosing)
	if err := ad.StopClient(ctx); err != nil {
		return nil, err
	}

	// Capture outgoing live credential after writers have stopped, and persist if saved.
	var prevPayload []byte
	if outgoing, oerr := ad.ReadLive(ctx); oerr == nil && outgoing != nil {
		prevPayload = outgoing.Payload
		if _, saved := reg.Find(p, outgoing.Record.ID); saved {
			_ = m.vault.Write(VaultKey(p, outgoing.Record.ID), outgoing.Payload)
		}
	}

	// 3. Writing: atomic transactional write + readback verification + automatic rollback.
	m.setSwitchStep(StepWriting)
	txErr := ApplyTransaction(
		func() error {
			return ad.WriteLive(ctx, targetPayload, verifiedRec.ID)
		},
		func() error {
			return ad.RestoreLive(ctx, prevPayload)
		},
	)
	if txErr != nil {
		if errors.Is(txErr, ErrRollbackFailed) {
			return &SwitchResult{
				Switched:       false,
				RollbackFailed: true,
				Message:        txErr.Error(),
			}, txErr
		}
		return nil, txErr
	}

	// 4. Launching: reopen official client. Launch failure does NOT roll back a
	// verified credential switch; it reports LaunchFailed so user can reopen manually.
	m.setSwitchStep(StepLaunching)
	if lerr := ad.LaunchClient(ctx); lerr != nil && !errors.Is(lerr, ErrNotInstalled) {
		return &SwitchResult{
			Switched:     true,
			LaunchFailed: true,
			Message:      lerr.Error(),
		}, nil
	}
	return &SwitchResult{Switched: true}, nil
}

// RemoveAccount removes an account from Vault and Registry and records its
// fingerprint so the active native session is not re-adopted automatically.
func (m *Manager) RemoveAccount(ctx context.Context, p Provider, accountID string) error {
	if !p.Valid() {
		return fmt.Errorf("unknown provider %q", p)
	}
	if err := m.beginOp(OpRemoving, p, accountID); err != nil {
		return err
	}
	defer m.endOp()

	m.syncMu.Lock()
	defer m.syncMu.Unlock()

	reg, err := m.registry.Load()
	if err != nil {
		return err
	}
	if _, ok := reg.Remove(p, accountID); !ok {
		return ErrNotFound
	}
	if err := m.vault.Delete(VaultKey(p, accountID)); err != nil {
		return err
	}
	if err := m.registry.Save(reg); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.quotas, VaultKey(p, accountID))
	delete(m.quotaErrors, VaultKey(p, accountID))
	m.mu.Unlock()
	return nil
}

// LaunchClient opens or focuses the official client without modifying credentials.
func (m *Manager) LaunchClient(ctx context.Context, p Provider) error {
	if !p.Valid() {
		return fmt.Errorf("unknown provider %q", p)
	}
	ad := m.adapters[p]
	if ad == nil {
		return ErrUnsupported
	}
	if err := m.beginOp(OpLaunching, p, ""); err != nil {
		return err
	}
	defer m.endOp()
	return ad.LaunchClient(ctx)
}

// StopClient gracefully stops the official client without modifying credentials.
func (m *Manager) StopClient(ctx context.Context, p Provider) error {
	if !p.Valid() {
		return fmt.Errorf("unknown provider %q", p)
	}
	ad := m.adapters[p]
	if ad == nil {
		return ErrUnsupported
	}
	if err := m.beginOp(OpLaunching, p, ""); err != nil {
		return err
	}
	defer m.endOp()
	return ad.StopClient(ctx)
}

// RestartClient gracefully stops and relaunches the official client without modifying credentials.
func (m *Manager) RestartClient(ctx context.Context, p Provider) error {
	if !p.Valid() {
		return fmt.Errorf("unknown provider %q", p)
	}
	ad := m.adapters[p]
	if ad == nil {
		return ErrUnsupported
	}
	if err := m.beginOp(OpLaunching, p, ""); err != nil {
		return err
	}
	defer m.endOp()
	if err := ad.StopClient(ctx); err != nil {
		return err
	}
	return ad.LaunchClient(ctx)
}
