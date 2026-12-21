package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/remocode/reroute/internal/catalog"
	"github.com/remocode/reroute/internal/entitlement"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	managedPrefix   = "tunnel-"
	hostStateFile   = "tunnel.json"
	heartbeatPeriod = 25 * time.Second
)

var (
	startupAttemptTimeout = 20 * time.Second
	startupRetryInitial   = 2 * time.Second
	startupRetryMax       = 30 * time.Second
)

// AccountProvider abstracts remocodeaccount.Client for testability.
type AccountProvider interface {
	LocalSession() (remocodeaccount.Session, error)
	AccessToken(ctx context.Context) (string, remocodeaccount.Session, error)
}

// EntitlementChecker abstracts Pro lease checks for testability.
type EntitlementChecker interface {
	RequireRemoteTunnel(ctx context.Context) error
}

// ProviderStore manages local remote-reroute providers backed by active client tunnels.
type ProviderStore interface {
	All() []provider.Provider
	Save(provider.Provider) error
	Delete(id string) error
}

type realProviderStore struct{}

func (realProviderStore) All() []provider.Provider { return provider.All() }
func (realProviderStore) Save(p provider.Provider) error {
	if err := provider.Save(p); err != nil {
		return err
	}
	if catalog.Changed != nil {
		catalog.Changed()
	}
	return nil
}
func (realProviderStore) Delete(id string) error {
	if err := provider.Delete(id); err != nil {
		return err
	}
	if catalog.Changed != nil {
		catalog.Changed()
	}
	return nil
}

// PeerView describes a remote peer device shown in the Account Center.
type PeerView struct {
	Outgoing deviceActivity `json:"outgoing"`
	PeerPolicy
	Concurrency  int       `json:"concurrency"`
	Queued       int       `json:"queued"`
	ActiveCalls  int       `json:"activeCalls"`
	Today        peerUsage `json:"today"`
	DeviceID     string    `json:"deviceId"`
	Name         string    `json:"name"`
	Platform     string    `json:"platform"`
	DeviceOnline bool      `json:"deviceOnline,omitempty"`
	Online       bool      `json:"online"`
	Desired      bool      `json:"desired,omitempty"`
	ConnectState string    `json:"connectState,omitempty"`
	ConnectError string    `json:"connectError,omitempty"`
	Reconnecting bool      `json:"reconnecting,omitempty"`
	Connected    bool      `json:"connected"`
	Mode         string    `json:"mode,omitempty"`
	LatencyMs    int64     `json:"latencyMs,omitempty"`
	ProviderID   string    `json:"providerId,omitempty"`
	LastSeenAt   int64     `json:"lastSeenAt"`
}

// Snapshot is returned to the desktop UI over /api/reroute/tunnel*.
type Snapshot struct {
	Incoming     hostActivity `json:"incoming"`
	SignedIn     bool         `json:"signedIn"`
	ProActive    bool         `json:"proActive"`
	DeviceID     string       `json:"deviceId,omitempty"`
	DeviceName   string       `json:"deviceName,omitempty"`
	Platform     string       `json:"platform,omitempty"`
	HostEnabled  bool         `json:"hostEnabled"`
	HostState    string       `json:"hostState"` // "off", "connecting", "online", "error"
	HostError    string       `json:"hostError,omitempty"`
	ActivePeers  int          `json:"activePeers"`
	MaxDevices   int          `json:"maxDevices"`
	UsedDevices  int          `json:"usedDevices"`
	ControlError string       `json:"controlError,omitempty"`
	Peers        []PeerView   `json:"peers"`
}

type persistedState struct {
	HostEnabled  bool              `json:"hostEnabled"`
	DeviceName   string            `json:"deviceName"`
	DesiredPeers map[string]string `json:"desiredPeers,omitempty"`
}

// ManagedProviderID returns the deterministic provider ID reserved for peer hostDeviceID.
func ManagedProviderID(deviceID string) string {
	clean := strings.ToLower(strings.TrimSpace(deviceID))
	if len(clean) >= 8 {
		clean = clean[:8]
	}
	if clean == "" {
		clean = "peer"
	}
	return managedPrefix + clean
}

// Manager coordinates Host presence, Client sessions, and managed remote-reroute providers.
type Manager struct {
	baseDir     string
	store       securestore.Store
	account     AccountProvider
	entitlement EntitlementChecker
	providers   ProviderStore
	control     *ControlClient

	clientOps     sync.Mutex
	mu            sync.Mutex
	closed        bool
	gwFunc        func() http.Handler
	presenceEpoch uint64
	startCancel   context.CancelFunc
	startDone     chan struct{}
	hostCancel    context.CancelFunc
	hostState     string // "off", "connecting", "online", "error"
	hostError     string
	peerAccess    peerAccess
	hostSessions  map[string]hostSession
	clients       map[string]*ClientSession
	lastDevices   DevicesResponse
	hasDevices    bool
}

// Config configures a tunnel Manager.
type Config struct {
	BaseDir     string
	Store       securestore.Store
	Account     AccountProvider
	Entitlement EntitlementChecker
	Providers   ProviderStore
	ControlURL  string
}

// NewManager creates a Manager ready to be started after gateway setup.
func NewManager(cfg Config) (*Manager, error) {
	if cfg.Providers == nil {
		cfg.Providers = realProviderStore{}
	}
	ctrl, err := NewControlClient(cfg.ControlURL)
	if err != nil {
		return nil, err
	}
	return &Manager{
		baseDir:      cfg.BaseDir,
		store:        cfg.Store,
		account:      cfg.Account,
		entitlement:  cfg.Entitlement,
		providers:    cfg.Providers,
		control:      ctrl,
		hostState:    "off",
		hostSessions: make(map[string]hostSession),
		clients:      make(map[string]*ClientSession),
	}, nil
}

// SetGateway sets the lazy lookup for the running gateway Handler.
func (m *Manager) SetGateway(fn func() http.Handler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gwFunc = fn
}

// Start cleans up stale managed providers left over from an unexpected exit
// and bootstraps presence and persisted peer connections in the background,
// retrying transient startup failures until online or stopped.
func (m *Manager) Start() {
	m.cleanupStaleProviders()
	m.mu.Lock()
	m.startBootstrapLocked()
	m.mu.Unlock()
}

// OnSignIn bootstraps presence and persisted peer connections after desktop
// sign-in completes, even if the Account page is not kept open.
func (m *Manager) OnSignIn() {
	m.mu.Lock()
	m.startBootstrapLocked()
	m.mu.Unlock()
}

func (m *Manager) startBootstrapLocked() {
	if m.closed || m.startCancel != nil || m.hostCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.startCancel = cancel
	m.startDone = done
	go m.runBootstrapLoop(ctx, cancel, done)
}

func (m *Manager) runBootstrapLoop(ctx context.Context, cancel context.CancelFunc, done chan struct{}) {
	defer func() {
		cancel()
		m.mu.Lock()
		if m.startDone == done {
			m.startCancel = nil
			m.startDone = nil
		}
		m.mu.Unlock()
		close(done)
	}()

	backoff := startupRetryInitial
	for {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		stop := m.closed || m.hostCancel != nil
		m.mu.Unlock()
		if stop {
			return
		}

		attemptCtx, attemptCancel := context.WithTimeout(ctx, startupAttemptTimeout)
		_, retry := m.snapshot(attemptCtx, true)
		attemptCancel()
		if !retry || ctx.Err() != nil {
			return
		}

		m.mu.Lock()
		stop = m.closed || m.hostCancel != nil
		m.mu.Unlock()
		if stop {
			return
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(2*backoff, startupRetryMax)
	}
}

func (m *Manager) cleanupStaleProviders() {
	for _, p := range m.providers.All() {
		if p.IsRemoteReroute() && strings.HasPrefix(p.ID, managedPrefix) {
			_ = m.providers.Delete(p.ID)
		}
	}
}

func defaultDeviceName() string {
	h, err := os.Hostname()
	if err != nil || strings.TrimSpace(h) == "" {
		return currentPlatform()
	}
	h = strings.TrimSuffix(strings.TrimSpace(h), ".local")
	if len(h) > 64 {
		h = h[:64]
	}
	return h
}

func currentPlatform() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "windows", "linux":
		return runtime.GOOS
	default:
		return "linux"
	}
}

func (m *Manager) statePath(accountID string) string {
	sum := sha256.Sum256([]byte(accountID))
	return filepath.Join(m.baseDir, "accounts", hex.EncodeToString(sum[:]), hostStateFile)
}

func (m *Manager) readState(accountID string) persistedState {
	var st persistedState
	b, err := os.ReadFile(m.statePath(accountID))
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	if strings.TrimSpace(st.DeviceName) == "" {
		st.DeviceName = defaultDeviceName()
	}
	return st
}

func (m *Manager) writeState(accountID string, st persistedState) error {
	path := m.statePath(accountID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tunnel-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Snapshot returns current tunnel and peer device state for the Account Center.
func (m *Manager) Snapshot(ctx context.Context, refresh bool) Snapshot {
	snap, _ := m.snapshot(ctx, refresh)
	return snap
}

func shouldRetryAuthError(ctx context.Context, acct AccountProvider, err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	if errors.Is(err, remocodeaccount.ErrSignInRequired) || errors.Is(err, remocodeaccount.ErrNotConfigured) {
		return false
	}
	if _, localErr := acct.LocalSession(); errors.Is(localErr, remocodeaccount.ErrSignInRequired) || errors.Is(localErr, remocodeaccount.ErrNotConfigured) {
		return false
	}
	return true
}

func isRetryableControlError(ctx context.Context, err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	var ce *controlError
	if errors.As(err, &ce) {
		return ce.Status == http.StatusUnauthorized ||
			ce.Status == http.StatusRequestTimeout ||
			ce.Status == http.StatusTooManyRequests ||
			ce.Status >= 500
	}
	return true
}

func (m *Manager) snapshot(ctx context.Context, refresh bool) (Snapshot, bool) {
	snap := Snapshot{
		Platform:   currentPlatform(),
		MaxDevices: 2,
		HostState:  "off",
		Peers:      []PeerView{},
	}
	if m.account == nil || m.entitlement == nil {
		return snap, false
	}
	m.mu.Lock()
	epoch := m.presenceEpoch
	m.mu.Unlock()
	token, sess, err := m.account.AccessToken(ctx)
	if err != nil || sess.AccountID == "" {
		return snap, shouldRetryAuthError(ctx, m.account, err)
	}
	snap.SignedIn = true
	st := m.readState(sess.AccountID)
	snap.DeviceName = st.DeviceName
	snap.HostEnabled = st.HostEnabled

	id, idErr := LoadOrCreateIdentity(m.store, sess.AccountID)
	if idErr == nil {
		snap.DeviceID = id.DeviceID
	}

	proErr := m.entitlement.RequireRemoteTunnel(ctx)
	snap.ProActive = proErr == nil
	retryBootstrap := false
	if proErr != nil && !errors.Is(ctx.Err(), context.Canceled) {
		retryBootstrap = errors.Is(proErr, entitlement.ErrVerificationFailed) || errors.Is(ctx.Err(), context.DeadlineExceeded)
	}

	if snap.ProActive && (refresh || !m.hasCachedDevices()) {
		var resp DevicesResponse
		var ferr error
		if idErr == nil {
			req := RegisterDeviceRequest{
				DeviceID:    id.DeviceID,
				Name:        st.DeviceName,
				Platform:    currentPlatform(),
				PublicKey:   id.PublicKeyBase64,
				HostEnabled: st.HostEnabled,
			}
			resp, ferr = m.control.refreshDevice(ctx, token, sess, id, req)
		} else {
			resp, ferr = m.control.ListDevices(ctx, token)
		}
		m.mu.Lock()
		if epoch != m.presenceEpoch || m.closed {
			m.mu.Unlock()
			return snap, false
		}
		if ferr == nil && idErr == nil {
			m.startPresenceLocked(sess.AccountID, id)
		}
		if ferr != nil {
			snap.ControlError = ferr.Error()
			if idErr == nil {
				retryBootstrap = isRetryableControlError(ctx, ferr)
			}
		}
		if resp.Devices != nil || resp.MaxDevices > 0 {
			m.lastDevices = resp
			m.hasDevices = true
		}
		m.mu.Unlock()
	}

	today, outgoing := deviceUsageToday()
	if snap.ProActive && idErr == nil {
		if len(st.DesiredPeers) > 0 {
			needEnsure := false
			m.mu.Lock()
			if !m.closed && epoch == m.presenceEpoch {
				for peerID := range st.DesiredPeers {
					if peerID != "" && peerID != id.DeviceID && m.clients[peerID] == nil {
						needEnsure = true
						break
					}
				}
			}
			m.mu.Unlock()
			if needEnsure {
				m.ensureDesiredPeers(sess.AccountID, id)
			}
		}
		if refresh {
			var retry []*ClientSession
			m.mu.Lock()
			for _, cs := range m.clients {
				if cs.link.Load() == nil {
					retry = append(retry, cs)
				}
			}
			m.mu.Unlock()
			for _, cs := range retry {
				cs.RetryNow()
			}
		}
		st = m.readState(sess.AccountID)
	}
	m.mu.Lock()
	clients := maps.Clone(m.clients)
	m.peerAccess.mu.Lock()
	policyErr := m.peerAccess.load(m.policyPath(sess.AccountID))
	if policyErr != nil {
		snap.ControlError = policyErr.Error()
	}
	policies := maps.Clone(m.peerAccess.policies)
	active := maps.Clone(m.peerAccess.active)
	queued := map[string]int{}
	for id, q := range m.peerAccess.waiting {
		queued[id] = len(q)
	}
	m.peerAccess.mu.Unlock()
	if st.HostEnabled {
		snap.HostState = m.hostState
	}
	snap.HostError = m.hostError
	snap.ActivePeers = len(m.hostSessions)
	devices, hasDevices := m.lastDevices, m.hasDevices
	m.mu.Unlock()
	if hasDevices {
		if devices.MaxDevices > 0 {
			snap.MaxDevices = devices.MaxDevices
		}
		snap.UsedDevices = len(devices.Devices)
		for _, d := range devices.Devices {
			if d.DeviceID == snap.DeviceID {
				continue
			}
			snap.Incoming.add(today[d.DeviceID], active[d.DeviceID])
			policy := policies[d.DeviceID]
			if policyErr != nil {
				policy.Revoked = true
			}
			cs := clients[d.DeviceID]
			desired := st.DesiredPeers[d.DeviceID] != "" || cs != nil
			pv := PeerView{
				Outgoing:    deviceActivity{peerUsage: outgoing[ManagedProviderID(d.DeviceID)]},
				Concurrency: peerConcurrency, Queued: queued[d.DeviceID], PeerPolicy: policy, ActiveCalls: active[d.DeviceID], Today: today[d.DeviceID],
				DeviceID:     d.DeviceID,
				Name:         d.Name,
				Platform:     d.Platform,
				DeviceOnline: d.Online,
				Online:       d.Online && d.HostEnabled,
				Desired:      desired,
				LastSeenAt:   d.LastSeenAt,
			}
			if cs != nil {
				state, errMsg := cs.Status()
				pv.Outgoing.Active = int(cs.outgoing.Load())
				pv.ConnectState = state
				pv.ConnectError = errMsg
				pv.Connected = state == "connected"
				pv.Reconnecting = !pv.Connected
				pv.Mode = cs.Mode
				pv.LatencyMs = cs.LatencyMs()
				pv.ProviderID = ManagedProviderID(d.DeviceID)
			} else if pv.Desired {
				pv.ConnectState = "failed"
			}
			snap.Peers = append(snap.Peers, pv)
		}
		sort.Slice(snap.Peers, func(i, j int) bool {
			if snap.Peers[i].Connected != snap.Peers[j].Connected {
				return snap.Peers[i].Connected
			}
			if snap.Peers[i].Desired != snap.Peers[j].Desired {
				return snap.Peers[i].Desired
			}
			if snap.Peers[i].Online != snap.Peers[j].Online {
				return snap.Peers[i].Online
			}
			return snap.Peers[i].Name < snap.Peers[j].Name
		})
	}
	return snap, retryBootstrap
}

func (m *Manager) hasCachedDevices() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hasDevices
}

// SetHost toggles Host mode (allowing this computer to accept remote tunnel
// connections from other devices under the same account).
func (m *Manager) SetHost(ctx context.Context, enabled bool, deviceName string) (Snapshot, error) {
	if enabled {
		if err := m.entitlement.RequireRemoteTunnel(ctx); err != nil {
			return m.Snapshot(ctx, false), err
		}
	}
	token, sess, err := m.account.AccessToken(ctx)
	if err != nil {
		return m.Snapshot(ctx, false), err
	}
	id, err := LoadOrCreateIdentity(m.store, sess.AccountID)
	if err != nil {
		return m.Snapshot(ctx, false), err
	}
	st := m.readState(sess.AccountID)
	if clean := strings.TrimSpace(deviceName); clean != "" {
		if len(clean) > 64 {
			clean = clean[:64]
		}
		st.DeviceName = clean
	}
	changed := st.HostEnabled != enabled
	st.HostEnabled = enabled
	if err := m.writeState(sess.AccountID, st); err != nil {
		return m.Snapshot(ctx, false), err
	}

	resp, regErr := m.control.registerDevice(ctx, token, sess, id, RegisterDeviceRequest{
		DeviceID:    id.DeviceID,
		Name:        st.DeviceName,
		Platform:    currentPlatform(),
		PublicKey:   id.PublicKeyBase64,
		HostEnabled: enabled,
	})
	m.mu.Lock()
	if regErr == nil {
		m.lastDevices = resp
		m.hasDevices = true
	}
	if changed && m.hostCancel != nil {
		m.hostCancel()
		m.hostCancel = nil
	}
	if !enabled {
		if !m.closed {
			m.startPresenceLocked(sess.AccountID, id)
		}
		for k, session := range m.hostSessions {
			session.cancel()
			delete(m.hostSessions, k)
		}
		m.mu.Unlock()
		return m.Snapshot(ctx, false), regErr
	}
	if regErr != nil {
		m.mu.Unlock()
		return m.Snapshot(ctx, false), regErr
	}
	if m.closed {
		m.mu.Unlock()
		return m.Snapshot(ctx, false), errors.New("tunnel manager closed")
	}
	m.startPresenceLocked(sess.AccountID, id)
	m.mu.Unlock()
	return m.Snapshot(ctx, false), nil
}

// An enrolled device reports presence even when it offers no models.
func (m *Manager) startPresenceLocked(account string, id Identity) {
	if m.hostCancel != nil || m.closed {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.hostCancel = cancel
	m.hostState = "connecting"
	m.hostError = ""
	go m.runHostLoop(ctx, account, id)
}

func (m *Manager) runHostLoop(ctx context.Context, accountID string, id Identity) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := m.runHostConn(ctx, accountID, id)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		if m.hostState == "online" {
			backoff = time.Second
		}
		m.hostState = "error"
		if err != nil {
			m.hostError = err.Error()
		}
		m.mu.Unlock()

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func (m *Manager) runHostConn(ctx context.Context, accountID string, id Identity) error {
	if err := m.entitlement.RequireRemoteTunnel(ctx); err != nil {
		return err
	}
	token, sess, err := m.account.AccessToken(ctx)
	if err != nil {
		return err
	}
	if sess.AccountID != accountID {
		return errors.New("account changed")
	}
	ws, err := m.control.ConnectWS(ctx, token, id.DeviceID)
	if err != nil {
		return err
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")
	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()
	var localURL string
	if m.readState(accountID).HostEnabled {
		local, closeHost, exited, err := m.openSharedHost(connCtx, token, accountID, id)
		if err != nil {
			return err
		}
		localURL = local
		defer closeHost()
		go func() {
			select {
			case <-exited:
				cancelConn()
			case <-connCtx.Done():
			}
		}()
	}
	ctx = connCtx

	m.mu.Lock()
	if ctx.Err() != nil {
		m.mu.Unlock()
		return ctx.Err()
	}
	m.hostState = "online"
	m.hostError = ""
	m.mu.Unlock()

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		ticker := time.NewTicker(heartbeatPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				wctx, wcancel := context.WithTimeout(hbCtx, 5*time.Second)
				err := ws.Write(wctx, websocket.MessageText, []byte(`{"type":"ping"}`))
				wcancel()
				if err != nil {
					return
				}
			}
		}
	}()

	for {
		read, cancel := context.WithTimeout(ctx, 2*heartbeatPeriod+10*time.Second)
		typ, payload, err := ws.Read(read)
		cancel()
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var env struct {
			Devices         []DeviceInfo `json:"devices"`
			Type            string       `json:"type"`
			RoomID          string       `json:"roomId"`
			RelayURL        string       `json:"relayUrl"`
			Ticket          string       `json:"ticket"`
			ClientDeviceID  string       `json:"clientDeviceId"`
			ClientName      string       `json:"clientName"`
			ClientPublicKey string       `json:"clientPublicKey"`
			ExpiresAt       int64        `json:"expiresAt"`
		}
		if json.Unmarshal(payload, &env) != nil {
			continue
		}
		switch env.Type {
		case "devices_updated":
			var retry []*ClientSession
			m.mu.Lock()
			if ctx.Err() == nil && env.Devices != nil {
				m.lastDevices.Devices = env.Devices
				for _, d := range env.Devices {
					if d.Online && d.HostEnabled {
						if cs := m.clients[d.DeviceID]; cs != nil && cs.link.Load() == nil {
							retry = append(retry, cs)
						}
					}
				}
			}
			m.mu.Unlock()
			for _, cs := range retry {
				cs.RetryNow()
			}
		case "pair_request":
			pr := PairRequest{
				RoomID:          env.RoomID,
				RelayURL:        localURL,
				Ticket:          env.Ticket,
				ClientDeviceID:  env.ClientDeviceID,
				ClientName:      env.ClientName,
				ClientPublicKey: env.ClientPublicKey,
				ExpiresAt:       env.ExpiresAt,
			}
			go m.acceptPair(ctx, accountID, id, pr)
		}
	}
}

func (m *Manager) acceptPair(parentCtx context.Context, accountID string, id Identity, pr PairRequest) {
	spki, derivedID, err := DecodePublicKey(pr.ClientPublicKey)
	if err != nil || derivedID != pr.ClientDeviceID {
		log.Println("tunnel host: rejected pair with mismatched client key:", err)
		return
	}
	m.mu.Lock()
	gwFn := m.gwFunc
	m.mu.Unlock()
	if gwFn == nil {
		return
	}
	gw := gwFn()
	if gw == nil {
		return
	}
	sctx, cancel := context.WithCancel(parentCtx)
	m.mu.Lock()
	m.peerAccess.mu.Lock()
	err = m.peerAccess.load(m.policyPath(accountID))
	revoked := m.peerAccess.policies[pr.ClientDeviceID].Revoked
	m.peerAccess.mu.Unlock()
	if err != nil || parentCtx.Err() != nil || !m.readState(accountID).HostEnabled {
		m.mu.Unlock()
		cancel()
		return
	}
	if revoked {
		m.mu.Unlock()
		defer cancel()
		denialCtx, end := context.WithTimeout(sctx, 20*time.Second)
		defer end()
		if raw, e := DialRelay(denialCtx, denialCtx, pr.RelayURL, pr.Ticket); e == nil {
			denyPeer(denialCtx, raw, id, spki)
		}
		return
	}
	m.hostSessions[pr.RoomID] = hostSession{pr.ClientDeviceID, cancel}
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.hostSessions, pr.RoomID)
		m.mu.Unlock()
	}()

	dialCtx, dialCancel := context.WithTimeout(sctx, 20*time.Second)
	rawConn, err := DialRelay(dialCtx, sctx, pr.RelayURL, pr.Ticket)
	dialCancel()
	if err != nil {
		log.Println("tunnel host relay dial:", err)
		return
	}
	if err := ServeHost(sctx, rawConn, id, spki, m.peerGateway(accountID, pr, gw)); err != nil {
		log.Println("tunnel host serve:", err)
	}
}

func (m *Manager) setDesiredPeer(accountID, hostDeviceID, peerName string, desired bool) error {
	st := m.readState(accountID)
	if desired {
		if st.DesiredPeers == nil {
			st.DesiredPeers = make(map[string]string)
		}
		if strings.TrimSpace(peerName) == "" {
			peerName = st.DesiredPeers[hostDeviceID]
		}
		if strings.TrimSpace(peerName) == "" {
			peerName = "Remote reRoute"
		}
		if cur, ok := st.DesiredPeers[hostDeviceID]; ok && cur == peerName {
			return nil
		}
		st.DesiredPeers[hostDeviceID] = peerName
		return m.writeState(accountID, st)
	}
	if _, ok := st.DesiredPeers[hostDeviceID]; !ok {
		return nil
	}
	delete(st.DesiredPeers, hostDeviceID)
	return m.writeState(accountID, st)
}

func (m *Manager) peerDisplayNameLocked(hostDeviceID, fallback string) string {
	if m.hasDevices {
		for _, d := range m.lastDevices.Devices {
			if d.DeviceID == hostDeviceID && strings.TrimSpace(d.Name) != "" {
				return d.Name
			}
		}
	}
	if strings.TrimSpace(fallback) != "" {
		return fallback
	}
	return "Remote reRoute"
}

func (m *Manager) startClientSession(accountID string, id Identity, hostDeviceID, displayName string, sctx context.Context, cancel context.CancelFunc, mux *yamux.Session, initialErr error) error {
	if sctx == nil || cancel == nil {
		sctx, cancel = context.WithCancel(context.Background())
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = "Remote reRoute"
	}
	recoverLink := func(life context.Context) (*yamux.Session, error) {
		dial, end := context.WithTimeout(life, 30*time.Second)
		defer end()
		if err := m.entitlement.RequireRemoteTunnel(dial); err != nil {
			return nil, err
		}
		t, current, e := m.account.AccessToken(dial)
		if e != nil {
			return nil, e
		}
		if current.AccountID != accountID {
			return nil, errAccountChanged
		}
		// CreateSession verifies the current Pro entitlement on the control plane.
		link, _, e := m.pair(dial, life, t, id, hostDeviceID)
		return link, e
	}
	cs, err := newClientSession(sctx, hostDeviceID, displayName, mux, initialErr, recoverLink)
	if err != nil {
		cancel()
		return err
	}

	provID := ManagedProviderID(hostDeviceID)
	if err := m.providers.Save(provider.Provider{
		ID:     provID,
		Name:   displayName + " (Tunnel)",
		Preset: provider.RemoteReroutePreset,
		Chat:   "http://" + cs.LocalAddr(),
		Key:    TunnelDummyKey,
	}); err != nil {
		cancel()
		_ = cs.Close()
		return err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		_ = cs.Close()
		_ = m.providers.Delete(provID)
		return errors.New("tunnel manager closed")
	}
	m.clients[hostDeviceID] = cs
	m.mu.Unlock()

	go func() {
		<-cs.Done()
		cancel()
		m.clientOps.Lock()
		defer m.clientOps.Unlock()
		m.mu.Lock()
		cur := m.clients[hostDeviceID]
		if cur == cs {
			delete(m.clients, hostDeviceID)
		}
		m.mu.Unlock()
		if cur == cs {
			_ = m.providers.Delete(provID)
			if stopErr := cs.StopErr(); isPermanentPeerRemoval(stopErr) {
				_ = m.setDesiredPeer(accountID, hostDeviceID, "", false)
			}
		}
	}()
	return nil
}

func (m *Manager) ensureDesiredPeers(accountID string, id Identity) {
	m.clientOps.Lock()
	defer m.clientOps.Unlock()
	st := m.readState(accountID)
	if len(st.DesiredPeers) == 0 {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	devices, hasDevices := m.lastDevices, m.hasDevices
	m.mu.Unlock()

	for peerID, savedName := range st.DesiredPeers {
		if peerID == "" || peerID == id.DeviceID {
			continue
		}
		m.mu.Lock()
		exists := m.clients[peerID] != nil || m.closed
		m.mu.Unlock()
		if exists {
			continue
		}
		name := savedName
		if hasDevices && len(devices.Devices) > 0 {
			found := false
			for _, d := range devices.Devices {
				if d.DeviceID == peerID {
					found = true
					if strings.TrimSpace(d.Name) != "" {
						name = d.Name
					}
					break
				}
			}
			if !found {
				continue
			}
		}
		if err := m.startClientSession(accountID, id, peerID, name, nil, nil, nil, nil); err != nil {
			log.Println("tunnel client restore:", err)
		}
	}
}

// ConnectPeer persists the user's intent to stay connected to hostDeviceID,
// opens an E2EE tunnel (or keeps auto-retrying if temporarily unreachable), and
// registers a managed remote-reroute provider pointing at the local bridge port.
// Newly requested peers must currently be online and accepting remote calls;
// otherwise ConnectPeer returns ErrHostDisabled or ErrHostOffline without
// persisting desired state.
func (m *Manager) ConnectPeer(ctx context.Context, hostDeviceID string) (Snapshot, error) {
	m.clientOps.Lock()
	if err := m.entitlement.RequireRemoteTunnel(ctx); err != nil {
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), err
	}
	token, sess, err := m.account.AccessToken(ctx)
	if err != nil {
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), err
	}
	id, err := LoadOrCreateIdentity(m.store, sess.AccountID)
	if err != nil {
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), err
	}
	st := m.readState(sess.AccountID)
	_, alreadyDesired := st.DesiredPeers[hostDeviceID]
	resp, regErr := m.control.registerDevice(ctx, token, sess, id, RegisterDeviceRequest{
		DeviceID:    id.DeviceID,
		Name:        st.DeviceName,
		Platform:    currentPlatform(),
		PublicKey:   id.PublicKeyBase64,
		HostEnabled: st.HostEnabled,
	})
	if regErr != nil && !m.hasCachedDevices() {
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), regErr
	}
	m.mu.Lock()
	if regErr == nil {
		m.lastDevices = resp
		m.hasDevices = true
		if !m.closed {
			m.startPresenceLocked(sess.AccountID, id)
		}
	}
	if !alreadyDesired && m.clients[hostDeviceID] == nil {
		if err := m.checkPeerConnectableLocked(hostDeviceID); err != nil {
			m.mu.Unlock()
			m.clientOps.Unlock()
			return m.Snapshot(ctx, false), err
		}
	}
	peerName := m.peerDisplayNameLocked(hostDeviceID, st.DesiredPeers[hostDeviceID])
	old := m.clients[hostDeviceID]
	m.mu.Unlock()

	if old != nil {
		if err := m.setDesiredPeer(sess.AccountID, hostDeviceID, peerName, true); err != nil {
			m.clientOps.Unlock()
			return m.Snapshot(ctx, false), err
		}
		old.RetryNow()
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), nil
	}

	sctx, cancel := context.WithCancel(context.Background())
	mux, remoteName, pairErr := m.pair(ctx, sctx, token, id, hostDeviceID)
	if strings.TrimSpace(remoteName) != "" {
		peerName = remoteName
	}
	if !alreadyDesired {
		if unavail := hostUnavailableError(pairErr); unavail != nil {
			cancel()
			m.clientOps.Unlock()
			return m.Snapshot(ctx, false), unavail
		}
	}
	if pairErr != nil && stopReconnect(pairErr) {
		cancel()
		if alreadyDesired {
			_ = m.setDesiredPeer(sess.AccountID, hostDeviceID, "", false)
		}
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), pairErr
	}
	if err := m.setDesiredPeer(sess.AccountID, hostDeviceID, peerName, true); err != nil {
		cancel()
		if mux != nil {
			_ = mux.Close()
		}
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), err
	}
	if err := m.startClientSession(sess.AccountID, id, hostDeviceID, peerName, sctx, cancel, mux, pairErr); err != nil {
		m.clientOps.Unlock()
		return m.Snapshot(ctx, false), err
	}
	m.clientOps.Unlock()
	return m.Snapshot(ctx, false), nil
}

var (
	// ErrHostDisabled indicates the target peer has remote hosting disabled.
	ErrHostDisabled = errors.New("remote connections are currently disabled on this host device")
	// ErrHostOffline indicates the target peer is currently offline.
	ErrHostOffline = errors.New("host device is offline")
)

var errAccountChanged = errors.New("tunnel account changed")
var errHostKey = errors.New("host device public key verification failed")

func (m *Manager) checkPeerConnectableLocked(hostDeviceID string) error {
	if !m.hasDevices {
		return nil
	}
	for _, d := range m.lastDevices.Devices {
		if d.DeviceID == hostDeviceID {
			if !d.Online {
				return ErrHostOffline
			}
			if !d.HostEnabled {
				return ErrHostDisabled
			}
			return nil
		}
	}
	return nil
}

func hostUnavailableError(err error) error {
	var e *controlError
	if !errors.As(err, &e) {
		return nil
	}
	switch e.Code {
	case "HOST_DISABLED":
		return ErrHostDisabled
	case "HOST_OFFLINE":
		return ErrHostOffline
	default:
		return nil
	}
}

func isPermanentPeerRemoval(err error) bool {
	if errors.Is(err, errPeerRevoked) {
		return true
	}
	var e *controlError
	return errors.As(err, &e) && e.Code == "DEVICE_NOT_FOUND"
}

func stopReconnect(err error) bool {
	var e *controlError
	if errors.As(err, &e) {
		return e.Code == "DEVICE_NOT_FOUND"
	}
	return errors.Is(err, errAccountChanged) || errors.Is(err, errHostKey) || errors.Is(err, errPeerRevoked) || errors.Is(err, remocodeaccount.ErrSignInRequired)
}

func (m *Manager) pair(ctx, life context.Context, token string, id Identity, peer string) (*yamux.Session, string, error) {
	dial, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	grant, err := m.control.CreateSession(dial, token, id.DeviceID, peer)
	if err != nil {
		return nil, "", err
	}
	spki, derived, err := DecodePublicKey(grant.HostPublicKey)
	if err != nil || derived != peer {
		return nil, "", errHostKey
	}
	raw, err := dialPeerRelay(dial, life, grant.RelayURL, grant.FallbackRelayURL, grant.Ticket)
	if err != nil {
		return nil, "", err
	}
	mux, err := clientMux(dial, raw, id, spki)
	return mux, grant.HostName, err
}

// DisconnectPeer clears the user's desired connection state, closes any active
// client tunnel, and removes its managed provider.
func (m *Manager) DisconnectPeer(ctx context.Context, hostDeviceID string) (Snapshot, error) {
	m.clientOps.Lock()
	if sess, err := m.account.LocalSession(); err == nil && sess.AccountID != "" {
		_ = m.setDesiredPeer(sess.AccountID, hostDeviceID, "", false)
	}
	m.mu.Lock()
	cs := m.clients[hostDeviceID]
	if cs != nil {
		delete(m.clients, hostDeviceID)
	}
	m.mu.Unlock()
	if cs != nil {
		_ = cs.Close()
	}
	_ = m.providers.Delete(ManagedProviderID(hostDeviceID))
	m.clientOps.Unlock()
	return m.Snapshot(ctx, false), nil
}

// RemoveDevice unregisters a device from the control plane and disconnects if active.
func (m *Manager) RemoveDevice(ctx context.Context, deviceID string) (Snapshot, error) {
	_, _ = m.DisconnectPeer(ctx, deviceID)
	token, sess, err := m.account.AccessToken(ctx)
	if err != nil {
		return m.Snapshot(ctx, false), err
	}
	id, idErr := LoadOrCreateIdentity(m.store, sess.AccountID)
	if idErr == nil && id.DeviceID == deviceID {
		_, _ = m.SetHost(ctx, false, "")
	}
	resp, err := m.control.DeleteDevice(ctx, token, deviceID)
	m.mu.Lock()
	if err == nil {
		m.lastDevices = resp
		m.hasDevices = true
	}
	m.mu.Unlock()
	if err == nil && (idErr != nil || id.DeviceID != deviceID) {
		return m.Snapshot(ctx, true), nil
	}
	return m.Snapshot(ctx, false), err
}

// OnSignOut tears down all tunnel state and managed providers immediately.
func (m *Manager) OnSignOut() {
	m.teardown(false, false)
}

// Close shuts down the tunnel Manager on application exit.
func (m *Manager) Close() {
	m.teardown(true, false)
}

// CloseKeepingProviders shuts down the tunnel Manager without removing
// managed tunnel-* providers, used when handing the gateway over to a new
// process that already owns them.
func (m *Manager) CloseKeepingProviders() {
	m.teardown(true, true)
}

func (m *Manager) teardown(permanent, keepProviders bool) {
	m.mu.Lock()
	m.presenceEpoch++
	if permanent {
		m.closed = true
	}
	if m.startCancel != nil {
		m.startCancel()
		m.startCancel = nil
	}
	startDone := m.startDone
	m.startDone = nil
	m.mu.Unlock()

	if startDone != nil {
		<-startDone
	}

	m.clientOps.Lock()
	m.mu.Lock()
	// Re-check in case OnSignIn raced with a non-permanent teardown (OnSignOut).
	var extraDone chan struct{}
	if m.startCancel != nil {
		m.startCancel()
		m.startCancel = nil
		extraDone = m.startDone
		m.startDone = nil
	}
	if m.hostCancel != nil {
		m.hostCancel()
		m.hostCancel = nil
	}
	for k, session := range m.hostSessions {
		session.cancel()
		delete(m.hostSessions, k)
	}
	m.hostState = "off"
	m.hostError = ""
	clients := make([]*ClientSession, 0, len(m.clients))
	for k, cs := range m.clients {
		clients = append(clients, cs)
		delete(m.clients, k)
	}
	m.hasDevices = false
	m.lastDevices = DevicesResponse{}
	m.mu.Unlock()

	for _, cs := range clients {
		_ = cs.Close()
		if !keepProviders {
			_ = m.providers.Delete(ManagedProviderID(cs.HostDeviceID))
		}
	}
	m.clientOps.Unlock()

	if extraDone != nil {
		<-extraDone
	}
}
