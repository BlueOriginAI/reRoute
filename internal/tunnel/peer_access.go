package tunnel

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/remocode/reroute/internal/access"
	"github.com/remocode/reroute/internal/steady"
	"github.com/remocode/reroute/internal/usage"
)

const (
	peerConcurrency  = 16
	peerQueueSize    = 16
	peerQueueTimeout = time.Minute
)

// Policies are local to the host and account. All sessions of one device
// reserve from the same counter until the response (including SSE) ends.
type PeerPolicy struct {
	Revoked bool `json:"revoked"`
}

type peerAccess struct {
	mu       sync.Mutex
	path     string
	policies map[string]PeerPolicy
	active   map[string]int
	waiting  map[string][]*peerWaiter
}

func (a *peerAccess) load(path string) error {
	if a.path == path && a.policies != nil {
		return nil
	}
	b, err := os.ReadFile(path)
	policies := map[string]PeerPolicy{}
	if err == nil {
		if err := json.Unmarshal(b, &policies); err != nil {
			return err
		}
		if policies == nil {
			return errors.New("invalid device access file")
		}

	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	a.path, a.policies = path, policies
	if a.active == nil {
		a.active = map[string]int{}
		a.waiting = map[string][]*peerWaiter{}
	}
	return nil
}

func (m *Manager) policyPath(account string) string {
	return filepath.Join(filepath.Dir(m.statePath(account)), "peer-access.json")
}

type hostSession struct {
	peer   string
	cancel context.CancelFunc
}

// UpdatePeerAccess persists first, then interrupts any sessions of the revoked peer.
func (m *Manager) UpdatePeerAccess(id string, revoked bool) error {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != id {
		return errors.New("invalid device access update")
	}
	sess, err := m.account.LocalSession()
	if err != nil {
		return err
	}
	if sess.AccountID == "" {
		return errors.New("sign in to manage devices")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a := &m.peerAccess
	a.mu.Lock()
	defer a.mu.Unlock()
	path := m.policyPath(sess.AccountID)
	if err := a.load(path); err != nil {
		return err
	}
	next := maps.Clone(a.policies)
	next[id] = PeerPolicy{Revoked: revoked}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := steady.WriteFile(path, b, 0600); err != nil {
		return err
	}
	a.policies = next
	if revoked {
		for _, w := range a.waiting[id] {
			close(w.ready)
		}
		delete(a.waiting, id)
		for _, s := range m.hostSessions {
			if s.peer == id {
				s.cancel()
			}
		}
	}
	return nil
}

func peerUsageID(deviceID string) string { return access.TunnelDevicePrefix + deviceID }

type peerWaiter struct {
	ready   chan struct{}
	granted bool
}

// releaseLocked transfers an occupied slot to the oldest waiter.
func (a *peerAccess) releaseLocked(id string) {
	queue := a.waiting[id]
	if len(queue) > 0 {
		next := queue[0]
		a.removeWaiter(id, 0)
		next.granted = true
		close(next.ready)
		return
	}
	a.active[id]--
	if a.active[id] == 0 {
		delete(a.active, id)
	}
}

func (a *peerAccess) removeWaiter(id string, i int) {
	queue := slices.Delete(a.waiting[id], i, i+1)
	if len(queue) == 0 {
		delete(a.waiting, id)
	} else {
		a.waiting[id] = queue
	}
}

func (a *peerAccess) admit(ctx context.Context, path, id string, counted bool) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.path != path || a.policies == nil || a.policies[id].Revoked {
		return http.StatusForbidden
	}
	if !counted {
		return http.StatusOK
	}
	if a.active[id] < peerConcurrency {
		a.active[id]++
		return http.StatusOK
	}
	if len(a.waiting[id]) >= peerQueueSize {
		return http.StatusTooManyRequests
	}
	waiter := &peerWaiter{ready: make(chan struct{})}
	a.waiting[id] = append(a.waiting[id], waiter)
	a.mu.Unlock()
	wait, cancel := context.WithTimeout(ctx, peerQueueTimeout)
	defer cancel()
	select {
	case <-waiter.ready:
	case <-wait.Done():
	}
	a.mu.Lock()
	if waiter.granted {
		if wait.Err() == nil && !a.policies[id].Revoked && a.path == path {
			return http.StatusOK
		}
		a.releaseLocked(id)
	} else if i := slices.Index(a.waiting[id], waiter); i >= 0 {
		a.removeWaiter(id, i)
	} else {
		// Revocation rejected this waiter, even if access was restored since.
		return http.StatusForbidden
	}
	if a.policies[id].Revoked || a.path != path {
		return http.StatusForbidden
	}
	return http.StatusTooManyRequests
}

func (m *Manager) peerGateway(account string, peer PairRequest, next http.Handler) http.Handler {
	path := m.policyPath(account)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := &m.peerAccess
		counted := r.Method == http.MethodPost && !strings.HasPrefix(r.URL.Path, "/v1/reroute/")
		switch code := a.admit(r.Context(), path, peer.ClientDeviceID, counted); code {
		case http.StatusForbidden:
			http.Error(w, "device access is revoked", code)
			return
		case http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "device request queue is full or its wait timed out", code)
			return
		}
		if counted {
			defer func() { a.mu.Lock(); a.releaseLocked(peer.ClientDeviceID); a.mu.Unlock() }()
		}
		if r.Context().Err() != nil {
			return
		}

		who := access.Identity{KeyID: peerUsageID(peer.ClientDeviceID), KeyName: peer.ClientName, LocalProvidersOnly: true, Quotas: true,
			// another computer's caller: it is served what the Gateway
			// page exposes, as a gateway key's is (access.Identity.External)
			External: true}
		next.ServeHTTP(w, r.WithContext(access.WithIdentity(r.Context(), who)))
	})
}

type peerUsage struct {
	Calls  int `json:"calls"`
	Tokens int `json:"tokens"`
}

func deviceUsageToday() (inbound, outbound map[string]peerUsage) {
	summary := usage.SummarizeTop(usage.Today, 0)
	inbound, outbound = map[string]peerUsage{}, map[string]peerUsage{}
	for _, g := range summary.CallerKeys {
		if id, ok := strings.CutPrefix(g.CallerKeyID, access.TunnelDevicePrefix); ok {
			inbound[id] = peerUsage{g.Calls, g.Tokens()}
		}
	}
	for _, g := range summary.Models {
		if strings.HasPrefix(g.Provider, managedPrefix) {
			total := outbound[g.Provider]
			total.Calls += g.Calls
			total.Tokens += g.Tokens()
			outbound[g.Provider] = total
		}
	}
	return inbound, outbound
}

type deviceActivity struct {
	peerUsage
	Active int `json:"active"`
}

type hostActivity struct {
	deviceActivity
	Devices int `json:"devices"`
}

func (h *hostActivity) add(u peerUsage, active int) {
	if u.Calls > 0 || u.Tokens > 0 || active > 0 {
		h.Devices++
	}
	h.Calls += u.Calls
	h.Tokens += u.Tokens
	h.Active += active
}
