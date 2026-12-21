package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/securestore"
)

type memStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemStore() *memStore { return &memStore{data: make(map[string][]byte)} }

func (s *memStore) key(svc, acct string) string { return svc + "\x00" + acct }

func (s *memStore) Read(svc, acct string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data[s.key(svc, acct)]
	if !ok {
		return nil, securestore.ErrNotFound
	}
	return append([]byte(nil), b...), nil
}

func (s *memStore) Write(svc, acct string, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[s.key(svc, acct)] = append([]byte(nil), b...)
	return nil
}

func (s *memStore) Delete(svc, acct string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, s.key(svc, acct))
	return nil
}

var testSecret = []byte("0123456789abcdef0123456789abcdef-tunnel-test-secret")

const crossLanguageVector = "eyJ2IjoxLCJqdGkiOiJqdGktZml4ZWQtMSIsImFjY3QiOiJhY2N0LXV1aWQtMTIzNCIsInJvb20iOiJyb29tLXV1aWQtNTY3OCIsInJvbGUiOiJjbGllbnQiLCJkZXYiOiJhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhIiwicGVlciI6ImJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmIiLCJpYXQiOjE3MDAwMDAwMDAsImV4cCI6MTcwMDAwMDMwMH0.ozdhKMQiJlS12TRDffzChG4iqXp59yizIhZ--e5yJwQ"

func TestTicketSignVerifyAndCrossLanguageVector(t *testing.T) {
	now := time.Unix(1700000100, 0)
	tkt := Ticket{
		Version:   1,
		JTI:       "jti-fixed-1",
		AccountID: "acct-uuid-1234",
		RoomID:    "room-uuid-5678",
		Role:      "client",
		DeviceID:  strings.Repeat("a", 64),
		PeerID:    strings.Repeat("b", 64),
		IssuedAt:  1700000000,
		ExpiresAt: 1700000300,
	}
	signed, err := SignTicket(testSecret, tkt)
	if err != nil {
		t.Fatalf("SignTicket: %v", err)
	}
	if signed != crossLanguageVector {
		t.Fatalf("SignTicket = %q,\nwant vector   = %q", signed, crossLanguageVector)
	}

	got, err := VerifyTicket(testSecret, signed, now)
	if err != nil {
		t.Fatalf("VerifyTicket: %v", err)
	}
	if got != tkt {
		t.Fatalf("VerifyTicket = %+v, want %+v", got, tkt)
	}

	if _, err := VerifyTicket(testSecret, "A"+signed[1:], now); err == nil {
		t.Fatal("VerifyTicket accepted tampered payload")
	}
	if _, err := VerifyTicket(testSecret, signed, time.Unix(1700000301, 0)); err == nil {
		t.Fatal("VerifyTicket accepted expired ticket")
	}
	if _, err := VerifyTicket([]byte("wrong-secret-0123456789abcdef012345"), signed, now); err == nil {
		t.Fatal("VerifyTicket accepted wrong secret")
	}
}

func TestIdentityPersistenceAndMTLSMITMPinning(t *testing.T) {
	store := newMemStore()
	idHost1, err := LoadOrCreateIdentity(store, "acct-1")
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(acct-1): %v", err)
	}
	idHost2, err := LoadOrCreateIdentity(store, "acct-1")
	if err != nil {
		t.Fatalf("reload identity: %v", err)
	}
	if idHost1.DeviceID != idHost2.DeviceID {
		t.Fatalf("device ID rotated across loads: %q vs %q", idHost1.DeviceID, idHost2.DeviceID)
	}
	idClient, err := LoadOrCreateIdentity(store, "acct-2")
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(acct-2): %v", err)
	}
	idMITM, err := LoadOrCreateIdentity(newMemStore(), "acct-1")
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(mitm): %v", err)
	}

	// Verify corrupted identity fails instead of rotating silently.
	_ = store.Write(identityService, identityAccountKey("acct-corrupt"), []byte(`{bad json`))
	if _, err := LoadOrCreateIdentity(store, "acct-corrupt"); err == nil {
		t.Fatal("expected error loading corrupt tunnel identity")
	}

	// MITM server presenting wrong ECDSA key must be rejected by Client SPKI pinning.
	clientSide, serverSide := net.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	srvErr := make(chan error, 1)
	go func() {
		srvErr <- ServeHost(ctx, serverSide, idMITM, idClient.PublicKeySPKI, http.NotFoundHandler())
	}()

	_, err = StartClient(ctx, ctx, idHost1.DeviceID, "Host", clientSide, idClient, idHost1.PublicKeySPKI)
	cancel()
	if err == nil {
		t.Fatal("StartClient succeeded against MITM peer with unpinned key")
	}
	_ = clientSide.Close()
	_ = serverSide.Close()
	<-srvErr
}

func TestAllowedPathAndGatewayGuard(t *testing.T) {
	allowed := []string{
		"/v1/models",
		"/v1/chat/completions",
		"/v1/responses",
		"/v1/messages",
		"/messages",
		"/v1beta/models/gemini-2.5-pro:streamGenerateContent",
		"/v1/reroute/quotas",
		"/v1/reroute/quotas/history",
		provider.RemoteCardsPath,
		provider.RemoteRefreshPath,
		"/v1/reroute/limit",
	}
	for _, p := range allowed {
		if !AllowedPath(p) {
			t.Errorf("AllowedPath(%q) = false, want true", p)
		}
	}

	denied := []string{
		"/",
		"/api/state",
		"/api/settings",
		"/api/reroute/account",
		"/api/reroute/tunnel",
		"/_reroute/claude-mcp/tok",
		"/v1/reroute/heap",
		"/v1/reroute/cpu",
		"/v1/reroute/goroutines",
		"/v1/reroute/omarchy",
		"/v1/reroute/usage",
		"/v1/reroute/usage/requests",
		"/v1/reroute/route",
		"/v1/reroute/trace",
		"/v1/reroute/concurrency",
		"/v1/../api/settings",
		"/v1//models",
	}
	for _, p := range denied {
		if AllowedPath(p) {
			t.Errorf("AllowedPath(%q) = true, want false", p)
		}
	}

	var gotAddr, gotHost, gotXFF, gotAuth, gotQuery string
	h := GatewayGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAddr = r.RemoteAddr
		gotHost = r.Host
		gotXFF = r.Header.Get("X-Forwarded-For")
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
	}))

	for _, blocked := range []string{"/api/reroute/account", "/v1/reroute/heap"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, blocked, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s code = %d, want 403", blocked, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models?key=reroute-tunnel", nil)
	req.RemoteAddr = "203.0.113.5:5555"
	req.Host = "evil.example"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	req.Header.Set("Authorization", "Bearer "+TunnelDummyKey)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("allowed /v1/models code = %d, want 200", rec.Code)
	}
	if gotAddr != "127.0.0.1:0" || gotHost != "127.0.0.1" || gotXFF != "" || gotAuth != "" || gotQuery != "" {
		t.Fatalf("GatewayGuard did not sanitize request: addr=%q host=%q xff=%q auth=%q query=%q",
			gotAddr, gotHost, gotXFF, gotAuth, gotQuery)
	}
}

func TestRelayAntiReplayAndE2EERoundTripZeroPlaintext(t *testing.T) {
	relay, err := NewRelayServer(RelayConfig{
		Secret:             testSecret,
		MaxRoomsPerAccount: 5,
		MaxRooms:           100,
		PairTimeout:        5 * time.Second,
		MaxSessionDuration: time.Minute,
	})
	if err != nil {
		t.Fatalf("NewRelayServer: %v", err)
	}

	// Capture every response body / wire frame seen at relay HTTP layer isn't raw ws bytes unless wrapped,
	// so wrap RelayServer inside a capturing proxy listener using net.Listener? Even simpler: check our
	// Client<->Host encrypted conn wrapper OR inspect RelayServer pump! Wait: wrap the net.Conn before TLS!
	relaySrv := httptest.NewServer(relay)
	defer relaySrv.Close()

	store := newMemStore()
	idHost, err := LoadOrCreateIdentity(store, "acct-host")
	if err != nil {
		t.Fatal(err)
	}
	idClient, err := LoadOrCreateIdentity(store, "acct-client")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	hostTicket, err := SignTicket(testSecret, Ticket{
		Version: 1, JTI: "jti-host-1", AccountID: "acct-e2ee", RoomID: "room-e2ee",
		Role: "host", DeviceID: idHost.DeviceID, PeerID: idClient.DeviceID,
		IssuedAt: now, ExpiresAt: now + 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientTicket, err := SignTicket(testSecret, Ticket{
		Version: 1, JTI: "jti-client-1", AccountID: "acct-e2ee", RoomID: "room-e2ee",
		Role: "client", DeviceID: idClient.DeviceID, PeerID: idHost.DeviceID,
		IssuedAt: now, ExpiresAt: now + 300,
	})
	if err != nil {
		t.Fatal(err)
	}

	const secretPrompt = "SUPER_SECRET_USER_PROMPT_987654"
	const secretReply = "SUPER_SECRET_MODEL_REPLY_123456"

	gwMux := http.NewServeMux()
	gwMux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"claude-sonnet"}]}`)
	})
	gwMux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), secretPrompt) {
			http.Error(w, "missing prompt", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, chunk := range []string{
			"data: {\"choices\":[{\"delta\":{\"content\":\"",
			secretReply,
			"\"}}]}\n\n",
			"data: [DONE]\n\n",
		} {
			_, _ = io.WriteString(w, chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
	})
	gwMux.HandleFunc("GET /v1/reroute/quotas", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	gwMux.HandleFunc("GET /api/reroute/account", func(w http.ResponseWriter, r *http.Request) {
		t.Error("GUI route reached Host handler despite GatewayGuard!")
		w.WriteHeader(http.StatusOK)
	})

	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	defer sessionCancel()

	type wireTap struct {
		mu  sync.Mutex
		buf bytes.Buffer
	}
	var tap wireTap

	tapConn := func(c net.Conn) net.Conn {
		return &recordingConn{Conn: c, onData: func(p []byte) {
			tap.mu.Lock()
			tap.buf.Write(p)
			tap.mu.Unlock()
		}}
	}

	hostReady := make(chan error, 1)
	go func() {
		dctx, dcancel := context.WithTimeout(sessionCtx, 5*time.Second)
		defer dcancel()
		raw, err := DialRelay(dctx, sessionCtx, relaySrv.URL, hostTicket)
		if err != nil {
			hostReady <- err
			return
		}
		hostReady <- ServeHost(sessionCtx, tapConn(raw), idHost, idClient.PublicKeySPKI, gwMux)
	}()

	dctx, dcancel := context.WithTimeout(sessionCtx, 5*time.Second)
	rawClient, err := DialRelay(dctx, sessionCtx, relaySrv.URL, clientTicket)
	dcancel()
	if err != nil {
		t.Fatalf("client DialRelay: %v", err)
	}

	cs, err := StartClient(sessionCtx, sessionCtx, idHost.DeviceID, "Home Mac", tapConn(rawClient), idClient, idHost.PublicKeySPKI)
	if err != nil {
		t.Fatalf("StartClient: %v", err)
	}
	defer cs.Close()

	base := "http://" + cs.LocalAddr()
	hc := &http.Client{Timeout: 5 * time.Second}

	// 1. /v1/models succeeds
	resp, err := hc.Get(base + "/v1/models")
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "claude-sonnet") {
		t.Fatalf("/v1/models = %d %s", resp.StatusCode, body)
	}

	// 2. Streaming SSE /v1/chat/completions succeeds
	req, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(`{"messages":[{"role":"user","content":"`+secretPrompt+`"}]}`))
	req.Header.Set("Content-Type", "application/json")
	sresp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("POST /v1/chat/completions: %v", err)
	}
	var gotSSE strings.Builder
	scanner := bufio.NewScanner(sresp.Body)
	for scanner.Scan() {
		gotSSE.WriteString(scanner.Text())
	}
	sresp.Body.Close()
	if !strings.Contains(gotSSE.String(), secretReply) {
		t.Fatalf("SSE response missing reply: %q", gotSSE.String())
	}

	// 3. /v1/reroute/quotas succeeds, while /api/reroute/account returns 403
	qresp, err := hc.Get(base + "/v1/reroute/quotas")
	if err != nil {
		t.Fatalf("GET /v1/reroute/quotas: %v", err)
	}
	qresp.Body.Close()
	if qresp.StatusCode != http.StatusOK {
		t.Fatalf("/v1/reroute/quotas status = %d", qresp.StatusCode)
	}
	aresp, err := hc.Get(base + "/api/reroute/account")
	if err != nil {
		t.Fatalf("GET /api/reroute/account: %v", err)
	}
	aresp.Body.Close()
	if aresp.StatusCode != http.StatusForbidden {
		t.Fatalf("/api/reroute/account over tunnel = %d, want 403", aresp.StatusCode)
	}

	// 4. Latency ping works over mux.
	if lat := cs.LatencyMs(); lat <= 0 {
		t.Fatalf("LatencyMs = %d, want > 0", lat)
	}

	// 5. Wire tap must NEVER observe plaintext prompt or reply (everything over relay is TLS 1.3 encrypted).
	tap.mu.Lock()
	wireBytes := tap.buf.String()
	tap.mu.Unlock()
	if strings.Contains(wireBytes, secretPrompt) || strings.Contains(wireBytes, secretReply) {
		t.Fatal("plaintext prompt or reply leaked onto relay wire")
	}

	// 6. Replaying a consumed ticket JTI must be rejected by RelayServer with 401.
	replayReq, _ := http.NewRequest(http.MethodGet, relaySrv.URL+"/v1/relay?ticket="+clientTicket, nil)
	replayResp, err := http.DefaultClient.Do(replayReq)
	if err != nil {
		t.Fatalf("replay request: %v", err)
	}
	replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed ticket status = %d, want 401", replayResp.StatusCode)
	}

	_ = cs.Close()
	sessionCancel()
	if err := <-hostReady; err != nil {
		t.Fatalf("ServeHost: %v", err)
	}
}

type recordingConn struct {
	net.Conn
	onData func([]byte)
}

func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.onData != nil {
		c.onData(p[:n])
	}
	return n, err
}

func (c *recordingConn) Write(p []byte) (int, error) {
	if len(p) > 0 && c.onData != nil {
		c.onData(p)
	}
	return c.Conn.Write(p)
}

// --- Fake control plane + account/entitlement/provider mocks for Manager lifecycle test ---

type fakeAccount struct {
	mu      sync.Mutex
	session remocodeaccount.Session
	token   string
	err     error
}

func (a *fakeAccount) LocalSession() (remocodeaccount.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return remocodeaccount.Session{}, a.err
	}
	return a.session, nil
}

func (a *fakeAccount) AccessToken(context.Context) (string, remocodeaccount.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return "", remocodeaccount.Session{}, a.err
	}
	return a.token, a.session, nil
}

type fakeEntitlement struct {
	mu  sync.Mutex
	err error
}

func (e *fakeEntitlement) RequireRemoteTunnel(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

type fakeProviderStore struct {
	mu    sync.Mutex
	items map[string]provider.Provider
}

func newFakeProviderStore() *fakeProviderStore {
	return &fakeProviderStore{items: make(map[string]provider.Provider)}
}

func (s *fakeProviderStore) All() []provider.Provider {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]provider.Provider, 0, len(s.items))
	for _, p := range s.items {
		out = append(out, p)
	}
	return out
}

func (s *fakeProviderStore) Save(p provider.Provider) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[p.ID] = p
	return nil
}

func (s *fakeProviderStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

// The process fixture speaks only the local helper protocol; both sides still use
// the real host relay, signed tickets, pinned TLS, yamux and the model gateway.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Getenv("REROUTE_TEST_CONNECT_HELPER") == "1" {
		switch os.Args[1] {
		case "claim-v2":
			fmt.Println("{}")
			return
		case "attach-v2":
			fmt.Println(os.Getpid())
			io.Copy(io.Discard, os.Stdin)
			return
		}
	}
	os.Exit(m.Run())
}
func sharedHostFixture(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REROUTE_TEST_CONNECT_HELPER", "1")
	t.Setenv("REMOCODE_CONNECT_PATH", exe)
}

type fakeControlHub struct {
	mu            sync.Mutex
	devices       map[string]DeviceInfo
	sockets       map[string]*websocket.Conn
	relay         string
	clientPrimary string
	routeKey      []byte
}

func newFakeControlHub(relayURL string) *fakeControlHub {
	return &fakeControlHub{
		devices: make(map[string]DeviceInfo),
		sockets: make(map[string]*websocket.Conn),
		relay:   relayURL,
	}
}

func (h *fakeControlHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/v1/tunnel/host/attach":
		var in struct {
			Port         int
			TicketSecret string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Port <= 0 || len(in.TicketSecret) != 64 {
			http.Error(w, "invalid registration", 400)
			return
		}
		h.mu.Lock()
		h.relay = fmt.Sprintf("http://127.0.0.1:%d", in.Port)
		h.routeKey = []byte(in.TicketSecret)
		h.mu.Unlock()
		json.NewEncoder(w).Encode(routeLease{Grant: "fixture", Lease: "fixture", Group: "fixture"})
	case r.URL.Path == "/v1/tunnel/host/release":
		json.NewEncoder(w).Encode(map[string]bool{"released": true})
	case r.URL.Path == "/v1/tunnel/devices" && r.Method == http.MethodGet:
		h.mu.Lock()
		defer h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(h.listLocked())
	case r.URL.Path == "/v1/tunnel/devices" && r.Method == http.MethodPost:
		var in RegisterDeviceRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		h.devices[in.DeviceID] = DeviceInfo{
			DeviceID:    in.DeviceID,
			Name:        in.Name,
			Platform:    in.Platform,
			PublicKey:   in.PublicKey,
			HostEnabled: in.HostEnabled,
			Online:      h.sockets[in.DeviceID] != nil,
			LastSeenAt:  time.Now().Unix(),
		}
		resp := h.listLocked()
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(resp)
	case strings.HasPrefix(r.URL.Path, "/v1/tunnel/devices/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(r.URL.Path, "/v1/tunnel/devices/")
		h.mu.Lock()
		delete(h.devices, id)
		resp := h.listLocked()
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(resp)
	case r.URL.Path == "/v1/tunnel/connect" && r.Method == http.MethodGet:
		id := r.URL.Query().Get("deviceId")
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.mu.Lock()
		h.sockets[id] = ws
		if d, ok := h.devices[id]; ok {
			d.Online = true
			h.devices[id] = d
		}
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			if h.sockets[id] == ws {
				delete(h.sockets, id)
				if d, ok := h.devices[id]; ok {
					d.Online = false
					h.devices[id] = d
				}
			}
			h.mu.Unlock()
			ws.Close(websocket.StatusNormalClosure, "bye")
		}()
		for {
			_, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			var ping struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &ping) == nil && ping.Type == "ping" {
				_ = ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"pong"}`))
			}
		}
	case r.URL.Path == "/v1/tunnel/sessions" && r.Method == http.MethodPost:
		var in struct {
			ClientDeviceID string `json:"clientDeviceId"`
			HostDeviceID   string `json:"hostDeviceId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		host, okH := h.devices[in.HostDeviceID]
		client, okC := h.devices[in.ClientDeviceID]
		hostWS := h.sockets[in.HostDeviceID]
		url, primary, key := h.relay, h.clientPrimary, h.routeKey
		h.mu.Unlock()
		if !okH || !okC || hostWS == nil || !host.HostEnabled || len(key) == 0 {
			http.Error(w, "host unavailable", http.StatusConflict)
			return
		}
		now := time.Now().Unix()
		room := "room-" + rand.Text()
		ht, _ := SignTicket(key, Ticket{
			Version: 1, JTI: room + "-h", AccountID: "acct-mgr", RoomID: room,
			Role: "host", DeviceID: in.HostDeviceID, PeerID: in.ClientDeviceID,
			IssuedAt: now, ExpiresAt: now + 300,
		})
		ct, _ := SignTicket(key, Ticket{
			Version: 1, JTI: room + "-c", AccountID: "acct-mgr", RoomID: room,
			Role: "client", DeviceID: in.ClientDeviceID, PeerID: in.HostDeviceID,
			IssuedAt: now, ExpiresAt: now + 300,
		})
		pairMsg, _ := json.Marshal(map[string]any{
			"type":            "pair_request",
			"roomId":          room,
			"relayUrl":        url,
			"ticket":          ht,
			"clientDeviceId":  in.ClientDeviceID,
			"clientName":      client.Name,
			"clientPublicKey": client.PublicKey,
			"expiresAt":       now + 300,
		})
		if err := hostWS.Write(r.Context(), websocket.MessageText, pairMsg); err != nil {
			http.Error(w, "host ws write failed", http.StatusConflict)
			return
		}
		relayURL, fallbackURL := url, ""
		if primary != "" {
			relayURL, fallbackURL = primary, url
		}
		_ = json.NewEncoder(w).Encode(SessionGrant{
			RoomID:           room,
			RelayURL:         relayURL,
			FallbackRelayURL: fallbackURL,
			Ticket:           ct,
			HostDeviceID:     host.DeviceID,
			HostName:         host.Name,
			HostPublicKey:    host.PublicKey,
			ExpiresAt:        now + 300,
		})
	default:
		http.NotFound(w, r)
	}
}

func (h *fakeControlHub) listLocked() DevicesResponse {
	devs := make([]DeviceInfo, 0, len(h.devices))
	for _, d := range h.devices {
		d.Online = h.sockets[d.DeviceID] != nil
		devs = append(devs, d)
	}
	return DevicesResponse{Devices: devs, MaxDevices: 5}
}

func TestManagerHostClientLifecycleAndProGate(t *testing.T) {
	sharedHostFixture(t)
	relay, err := NewRelayServer(RelayConfig{Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(relay)
	defer relaySrv.Close()

	hub := newFakeControlHub(relaySrv.URL)
	hubSrv := httptest.NewServer(hub)
	defer hubSrv.Close()

	acct := remocodeaccount.Session{AccountID: "acct-mgr", InstallationID: "inst-1"}
	hostAcct := &fakeAccount{session: acct, token: "tok-host"}
	clientAcct := &fakeAccount{session: acct, token: "tok-client"}
	ent := &fakeEntitlement{}

	hostProviders := newFakeProviderStore()
	clientProviders := newFakeProviderStore()
	// Seed a stale crash leftover managed provider; Start() must clean it up.
	_ = clientProviders.Save(provider.Provider{
		ID:     "tunnel-deadbeef",
		Name:   "Stale",
		Preset: provider.RemoteReroutePreset,
		Chat:   "http://127.0.0.1:9999/v1",
	})

	hostMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     hostAcct,
		Entitlement: ent,
		Providers:   hostProviders,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hostMgr.Close()

	hostMgr.SetGateway(func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" {
				_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5"}]}`)
				return
			}
			http.NotFound(w, r)
		})
	})

	clientMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     clientAcct,
		Entitlement: ent,
		Providers:   clientProviders,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientMgr.Close()
	clientMgr.Start()

	// Stale leftover provider must have been pruned synchronously by Start().
	if len(clientProviders.All()) != 0 {
		t.Fatalf("stale managed providers not cleaned on Start: %+v", clientProviders.All())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Gate: non-Pro account cannot enable Host.
	ent.mu.Lock()
	ent.err = errors.New("pro required")
	ent.mu.Unlock()
	if _, err := hostMgr.SetHost(ctx, true, "Office iMac"); err == nil {
		t.Fatal("SetHost succeeded without Pro entitlement")
	}
	ent.mu.Lock()
	ent.err = nil
	ent.mu.Unlock()

	// Enable Host on Host Manager and wait until Host WS becomes online.
	hostSnap, err := hostMgr.SetHost(ctx, true, "Office iMac")
	if err != nil {
		t.Fatalf("host SetHost(true): %v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		snap := hostMgr.Snapshot(ctx, false)
		if snap.HostState == "online" {
			hostSnap = snap
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if hostSnap.HostState != "online" {
		t.Fatalf("host failed to reach online state: %+v", hostSnap)
	}

	// Client fetches snapshot and connects to Office iMac.
	clientSnap := clientMgr.Snapshot(ctx, true)
	if len(clientSnap.Peers) != 1 || clientSnap.Peers[0].DeviceID != hostSnap.DeviceID || !clientSnap.Peers[0].Online {
		t.Fatalf("unexpected client peer list: %+v", clientSnap.Peers)
	}

	// The desktop connect handler's request ends before the agent opens a stream.
	requestCtx, finishRequest := context.WithCancel(ctx)
	connectedSnap, err := clientMgr.ConnectPeer(requestCtx, hostSnap.DeviceID)
	finishRequest()
	if err != nil {
		t.Fatalf("ConnectPeer: %v", err)
	}
	if len(connectedSnap.Peers) != 1 || !connectedSnap.Peers[0].Connected || connectedSnap.Peers[0].Mode != "relay" {
		t.Fatalf("unexpected connected peer snapshot: %+v", connectedSnap.Peers)
	}

	// Verify managed remote-reroute provider points at loopback and serves traffic from Host.
	provs := clientProviders.All()
	if len(provs) != 1 {
		t.Fatalf("expected 1 managed provider, got %+v", provs)
	}
	p := provs[0]
	wantID := ManagedProviderID(hostSnap.DeviceID)
	if p.ID != wantID || !p.IsRemoteReroute() || p.Key != TunnelDummyKey {
		t.Fatalf("unexpected managed provider: %+v", p)
	}
	resp, err := http.Get(strings.TrimSuffix(p.Chat, "/v1") + "/v1/models")
	if err != nil {
		t.Fatalf("GET via managed loopback provider (%s): %v", p.Chat, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "gpt-5") {
		t.Fatalf("unexpected gateway answer via tunnel: %d %s", resp.StatusCode, body)
	}

	// Interrupt the data plane while the device presence sockets remain up.
	// The agent keeps using its original bridge address throughout recovery.
	clientMgr.mu.Lock()
	for _, peer := range clientMgr.clients {
		if live := peer.link.Load(); live != nil {
			_ = live.Close()
		}
	}
	clientMgr.mu.Unlock()
	probe := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	defer probe.CloseIdleConnections()
	url := strings.TrimSuffix(p.Chat, "/v1") + "/v1/models"
	sawReconnect := false
	for {
		result, e := probe.Get(url)
		if e == nil {
			b, _ := io.ReadAll(result.Body)
			result.Body.Close()
			if result.StatusCode == 503 && strings.Contains(string(b), "remote_tunnel_reconnecting") {
				sawReconnect = true
			}
			if sawReconnect && result.StatusCode == 200 && strings.Contains(string(b), "gpt-5") {
				break
			}
		}
		if ctx.Err() != nil {
			t.Fatalf("same bridge did not recover, saw 503=%v: %v", sawReconnect, e)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rows := clientProviders.All(); len(rows) != 1 || rows[0].ID != p.ID || rows[0].Chat != p.Chat {
		t.Fatal("provider changed during recovery")
	}
	hostView := hostMgr.Snapshot(ctx, true)
	if len(hostView.Peers) != 1 || !hostView.Peers[0].DeviceOnline || hostView.Peers[0].Online {
		t.Fatal("client-only presence must not offer models", hostView.Peers)
	}
	// Disconnect removes managed provider cleanly.
	discSnap, err := clientMgr.DisconnectPeer(ctx, hostSnap.DeviceID)
	if err != nil {
		t.Fatalf("DisconnectPeer: %v", err)
	}
	if len(discSnap.Peers) != 1 || discSnap.Peers[0].Connected {
		t.Fatalf("expected disconnected peer, got %+v", discSnap.Peers)
	}
	if len(clientProviders.All()) != 0 {
		t.Fatalf("managed provider left behind after disconnect: %+v", clientProviders.All())
	}

	// The host can revoke a client while its authenticated tunnel is active.
	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); err != nil {
		t.Fatal(err)
	}
	clientMgr.mu.Lock()
	session := clientMgr.clients[hostSnap.DeviceID]
	clientMgr.mu.Unlock()
	if session == nil {
		t.Fatal("missing reconnected session")
	}
	if err := hostMgr.UpdatePeerAccess(clientSnap.DeviceID, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-session.Done():
	case <-ctx.Done():
		t.Fatal("revoking the peer did not close its active tunnel")
	}

	// Logout removes the account session before notifying the tunnel manager.
	hostAcct.mu.Lock()
	hostAcct.err = remocodeaccount.ErrSignInRequired
	hostAcct.mu.Unlock()
	hostMgr.OnSignOut()
	if st := hostMgr.Snapshot(ctx, false); st.HostState != "off" {
		t.Fatalf("expected host off after OnSignOut, got %+v", st)
	}
}

func TestManagerOverLimitFallsBackToListAndReregistersAfterRemoval(t *testing.T) {
	idOld, err := LoadOrCreateIdentity(newMemStore(), "acct-limit")
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}
	var mu sync.Mutex
	devices := []DeviceInfo{
		{DeviceID: idOld.DeviceID, Name: "Old Mac", Platform: "macos", PublicKey: idOld.PublicKeyBase64, Online: true, HostEnabled: true},
		{DeviceID: strings.Repeat("d", 64), Name: "Office PC", Platform: "windows", PublicKey: "PK_OFF", Online: false, HostEnabled: false},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/v1/tunnel/devices" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(DevicesResponse{Devices: append([]DeviceInfo(nil), devices...), MaxDevices: 2})
		case r.URL.Path == "/v1/tunnel/devices" && r.Method == http.MethodPost:
			var req RegisterDeviceRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			found := false
			for i := range devices {
				if devices[i].DeviceID == req.DeviceID {
					devices[i].Name = req.Name
					devices[i].HostEnabled = req.HostEnabled
					found = true
					break
				}
			}
			if !found {
				if len(devices) >= 2 {
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`{"error":{"code":"DEVICE_LIMIT_REACHED","message":"You can register up to 2 devices on your current plan."}}`))
					return
				}
				devices = append(devices, DeviceInfo{DeviceID: req.DeviceID, Name: req.Name, Platform: req.Platform, PublicKey: req.PublicKey, HostEnabled: req.HostEnabled})
			}
			_ = json.NewEncoder(w).Encode(DevicesResponse{Devices: append([]DeviceInfo(nil), devices...), MaxDevices: 2})
		case strings.HasPrefix(r.URL.Path, "/v1/tunnel/devices/") && r.Method == http.MethodDelete:
			target := strings.TrimPrefix(r.URL.Path, "/v1/tunnel/devices/")
			kept := devices[:0]
			for _, d := range devices {
				if d.DeviceID != target {
					kept = append(kept, d)
				}
			}
			devices = kept
			_ = json.NewEncoder(w).Encode(DevicesResponse{Devices: append([]DeviceInfo(nil), devices...), MaxDevices: 2})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{token: "tok", session: remocodeaccount.Session{AccountID: "acct-limit"}},
		Entitlement: &fakeEntitlement{},
		Providers:   newFakeProviderStore(),
		ControlURL:  srv.URL,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Over-limit Snapshot still populates existing peers and MaxDevices via ListDevices fallback.
	snap := mgr.Snapshot(ctx, true)
	if !strings.Contains(snap.ControlError, "2 devices") {
		t.Fatalf("expected limit ControlError, got %q", snap.ControlError)
	}
	if snap.MaxDevices != 2 || snap.UsedDevices != 2 || len(snap.Peers) != 2 {
		t.Fatalf("expected fallback device list with 2 peers, got %+v", snap)
	}

	// Removing one old device immediately re-registers the new machine into the freed slot.
	afterRemove, err := mgr.RemoveDevice(ctx, strings.Repeat("d", 64))
	if err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	if afterRemove.ControlError != "" {
		t.Fatalf("expected ControlError cleared after slot freed, got %q", afterRemove.ControlError)
	}
	if afterRemove.UsedDevices != 2 || len(afterRemove.Peers) != 1 || afterRemove.Peers[0].DeviceID != idOld.DeviceID {
		t.Fatalf("unexpected device list after removal + re-register: %+v", afterRemove)
	}
}

func TestManagerDesiredPeerSurvivesOfflineTransientErrorsAndRestart(t *testing.T) {
	sharedHostFixture(t)
	relay, err := NewRelayServer(RelayConfig{Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(relay)
	defer relaySrv.Close()

	hub := newFakeControlHub(relaySrv.URL)
	var sessMu sync.Mutex
	var sessStatus int
	var sessCode, sessMsg string
	setSessionErr := func(status int, code, msg string) {
		sessMu.Lock()
		sessStatus, sessCode, sessMsg = status, code, msg
		sessMu.Unlock()
	}
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tunnel/sessions" && r.Method == http.MethodPost {
			sessMu.Lock()
			st, code, msg := sessStatus, sessCode, sessMsg
			sessMu.Unlock()
			if st != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(st)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": code, "message": msg},
				})
				return
			}
		}
		hub.ServeHTTP(w, r)
	}))
	defer hubSrv.Close()

	acct := remocodeaccount.Session{AccountID: "acct-desired", InstallationID: "inst-desired"}
	hostAcct := &fakeAccount{session: acct, token: "tok-host"}
	clientAcct := &fakeAccount{session: acct, token: "tok-client"}
	ent := &fakeEntitlement{}
	clientStore := newMemStore()
	clientBase := t.TempDir()

	hostMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     hostAcct,
		Entitlement: ent,
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hostMgr.Close()
	hostMgr.SetGateway(func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" {
				_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5"}]}`)
				return
			}
			http.NotFound(w, r)
		})
	})

	clientProviders := newFakeProviderStore()
	clientMgr, err := NewManager(Config{
		BaseDir:     clientBase,
		Store:       clientStore,
		Account:     clientAcct,
		Entitlement: ent,
		Providers:   clientProviders,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientMgr.Start()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Register host initially with hosting off and wait until it is visible as online+hosting-off.
	hostSnap, err := hostMgr.SetHost(ctx, false, "Office iMac")
	if err != nil {
		t.Fatalf("host SetHost(false): %v", err)
	}
	var clientSnap Snapshot
	for {
		clientSnap = clientMgr.Snapshot(ctx, true)
		if len(clientSnap.Peers) == 1 && clientSnap.Peers[0].DeviceOnline {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("expected 1 deviceOnline peer, got %+v", clientSnap.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if clientSnap.Peers[0].Online || clientSnap.Peers[0].Desired {
		t.Fatalf("expected 1 hosting-off non-desired peer, got %+v", clientSnap.Peers)
	}

	// 1. Newly requesting a hosting-off peer is rejected without persisting Desired or a bridge.
	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); !errors.Is(err, ErrHostDisabled) {
		t.Fatalf("ConnectPeer while host disabled: got %v, want ErrHostDisabled", err)
	}
	if afterReject := clientMgr.Snapshot(ctx, false); len(afterReject.Peers) != 1 || afterReject.Peers[0].Desired || len(clientProviders.All()) != 0 {
		t.Fatalf("rejected ConnectPeer must not persist desired peer or provider, got peers=%+v providers=%+v", afterReject.Peers, clientProviders.All())
	}

	// 2. Enabling host lets ConnectPeer establish the tunnel and save DesiredPeers.
	if _, err := hostMgr.SetHost(ctx, true, "Office iMac"); err != nil {
		t.Fatalf("host SetHost(true): %v", err)
	}
	for {
		hs := hostMgr.Snapshot(ctx, false)
		cs := clientMgr.Snapshot(ctx, true)
		if hs.HostState == "online" && len(cs.Peers) == 1 && cs.Peers[0].Online {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("host did not become connectable after SetHost(true): host=%+v peers=%+v", hs, cs.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	snap1, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID)
	if err != nil {
		t.Fatalf("ConnectPeer after host enabled: %v", err)
	}
	if len(snap1.Peers) != 1 || !snap1.Peers[0].Desired || !snap1.Peers[0].Connected || snap1.Peers[0].ConnectState != "connected" || snap1.Peers[0].ConnectError != "" {
		t.Fatalf("expected desired+connected peer snapshot, got %+v", snap1.Peers)
	}
	if len(clientProviders.All()) != 1 {
		t.Fatalf("expected managed provider saved for desired peer, got %+v", clientProviders.All())
	}
	bridgeAddr := clientProviders.All()[0].Chat
	resp, err := http.Get(strings.TrimSuffix(bridgeAddr, "/v1") + "/v1/models")
	if err != nil {
		t.Fatalf("GET via auto-connected bridge: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected bridge status: %d", resp.StatusCode)
	}

	clientMgr.mu.Lock()
	session := clientMgr.clients[hostSnap.DeviceID]
	clientMgr.mu.Unlock()
	if session == nil {
		t.Fatal("missing active client session")
	}

	// 3. Transient control errors (409 HOST_DISABLED, 401 UNAUTHORIZED) keep Desired=true and session alive.
	setSessionErr(http.StatusConflict, "HOST_DISABLED", "Remote connections are currently disabled on this host device.")
	clientMgr.mu.Lock()
	for _, peer := range clientMgr.clients {
		if live := peer.link.Load(); live != nil {
			_ = live.Close()
		}
	}
	clientMgr.mu.Unlock()
	for {
		s := clientMgr.Snapshot(ctx, false)
		if len(s.Peers) == 1 && s.Peers[0].Desired && !s.Peers[0].Connected && s.Peers[0].ConnectState == "failed" {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("peer did not enter failed state on HOST_DISABLED: %+v", s.Peers)
		}
		time.Sleep(50 * time.Millisecond)
	}
	setSessionErr(http.StatusUnauthorized, "UNAUTHORIZED", "Desktop credential rejected.")
	_ = clientMgr.Snapshot(ctx, true)
	for {
		s := clientMgr.Snapshot(ctx, false)
		if len(s.Peers) == 1 && s.Peers[0].Desired && s.Peers[0].ConnectState == "failed" && strings.Contains(s.Peers[0].ConnectError, "Desktop credential rejected") {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("peer did not reflect transient 401 error: %+v", s.Peers)
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case <-session.Done():
		t.Fatal("client session shut down on transient control error instead of retrying")
	default:
	}

	setSessionErr(0, "", "")
	_ = clientMgr.Snapshot(ctx, true)
	for {
		s := clientMgr.Snapshot(ctx, false)
		if len(s.Peers) == 1 && s.Peers[0].Desired && s.Peers[0].Connected && s.Peers[0].ConnectState == "connected" {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("desired peer did not recover after transient errors cleared: %+v", s.Peers)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 4. Restarting Manager with the same BaseDir & Store auto-restores DesiredPeers.
	clientMgr.Close()
	clientProviders2 := newFakeProviderStore()
	clientMgr2, err := NewManager(Config{
		BaseDir:     clientBase,
		Store:       clientStore,
		Account:     clientAcct,
		Entitlement: ent,
		Providers:   clientProviders2,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientMgr2.Start()
	for {
		s := clientMgr2.Snapshot(ctx, false)
		if len(s.Peers) == 1 && s.Peers[0].Desired && s.Peers[0].Connected && s.Peers[0].ConnectState == "connected" {
			break
		}
		if ctx.Err() != nil {
			clientMgr2.Close()
			t.Fatalf("new Manager did not auto-restore desired peer: %+v", s.Peers)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 5. Explicit DisconnectPeer clears DesiredPeers so a subsequent restart stays disconnected.
	discSnap, err := clientMgr2.DisconnectPeer(ctx, hostSnap.DeviceID)
	if err != nil {
		clientMgr2.Close()
		t.Fatalf("DisconnectPeer: %v", err)
	}
	if len(discSnap.Peers) != 1 || discSnap.Peers[0].Desired || discSnap.Peers[0].Connected || len(clientProviders2.All()) != 0 {
		clientMgr2.Close()
		t.Fatalf("expected cleared desired peer after DisconnectPeer, got %+v providers=%+v", discSnap.Peers, clientProviders2.All())
	}
	clientMgr2.Close()

	clientProviders3 := newFakeProviderStore()
	clientMgr3, err := NewManager(Config{
		BaseDir:     clientBase,
		Store:       clientStore,
		Account:     clientAcct,
		Entitlement: ent,
		Providers:   clientProviders3,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientMgr3.Close()
	clientMgr3.Start()
	snap3 := clientMgr3.Snapshot(ctx, true)
	if len(snap3.Peers) != 1 || snap3.Peers[0].Desired || snap3.Peers[0].Connected || len(clientProviders3.All()) != 0 {
		t.Fatalf("unexpected auto-reconnect after explicit DisconnectPeer: %+v providers=%+v", snap3.Peers, clientProviders3.All())
	}
}

func TestYamuxConfigToleratesSlowLink(t *testing.T) {
	cfg := yamuxConfig()
	if !cfg.EnableKeepAlive {
		t.Fatal("EnableKeepAlive = false, want true")
	}
	if cfg.KeepAliveInterval < 30*time.Second || cfg.KeepAliveInterval >= 60*time.Second {
		t.Fatalf("KeepAliveInterval = %v, want in [30s, 60s)", cfg.KeepAliveInterval)
	}
	if cfg.ConnectionWriteTimeout < 60*time.Second {
		t.Fatalf("ConnectionWriteTimeout = %v, want >= 60s", cfg.ConnectionWriteTimeout)
	}
	if cfg.MaxStreamWindowSize < 1<<20 {
		t.Fatalf("MaxStreamWindowSize = %d, want >= %d", cfg.MaxStreamWindowSize, 1<<20)
	}
}

func TestReconnectingReplyLargePostBody(t *testing.T) {
	redial := func(ctx context.Context) (*yamux.Session, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	cs, err := newClientSession(context.Background(), strings.Repeat("a", 64), "Host", nil, errors.New("reconnecting"), redial)
	if err != nil {
		t.Fatalf("newClientSession: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	payload := bytes.Repeat([]byte("A"), 2<<20)
	client := &http.Client{Timeout: 5 * time.Second}
	url := "http://" + cs.LocalAddr() + "/v1/responses"
	for i := range 5 {
		resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("attempt %d: unexpected transport error: %v", i+1, err)
		}
		body, rerr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if rerr != nil {
			t.Fatalf("attempt %d: read 503 body: %v", i+1, rerr)
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("attempt %d: status = %d, want 503", i+1, resp.StatusCode)
		}
		if resp.Header.Get(provider.TunnelStateHeader) != "reconnecting" {
			t.Fatalf("attempt %d: %s = %q, want reconnecting", i+1, provider.TunnelStateHeader, resp.Header.Get(provider.TunnelStateHeader))
		}
		if !strings.Contains(string(body), "remote_tunnel_reconnecting") {
			t.Fatalf("attempt %d: unexpected body %q", i+1, string(body))
		}
	}
}

func TestClientSessionTrafficWakesLongBackoffAndRedactsTickets(t *testing.T) {
	if got := redactTicket(`dial wss://relay.example/v1/relay?ticket=sec123.sig&foo=1 failed`); strings.Contains(got, "sec123") || !strings.Contains(got, "ticket=[REDACTED]&foo=1") {
		t.Fatalf("redactTicket = %q", got)
	}

	origDelay, origCooldown := reconnectInitialDelay, wakeReconnectCooldown
	reconnectInitialDelay = 30 * time.Second
	wakeReconnectCooldown = 10 * time.Millisecond
	t.Cleanup(func() {
		reconnectInitialDelay = origDelay
		wakeReconnectCooldown = origCooldown
	})

	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
	})
	srvMux, err := yamux.Server(serverConn, yamuxConfig())
	if err != nil {
		t.Fatalf("yamux.Server: %v", err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ok-after-wake")
		}),
	}
	go srv.Serve(srvMux)
	t.Cleanup(func() {
		_ = srv.Close()
		_ = srvMux.Close()
	})

	var redials atomic.Int32
	redial := func(ctx context.Context) (*yamux.Session, error) {
		if redials.Add(1) == 1 {
			return nil, errors.New("temporary dial failure")
		}
		return yamux.Client(clientConn, yamuxConfig())
	}
	cs, err := newClientSession(context.Background(), strings.Repeat("b", 64), "Host", nil, errors.New("reconnecting"), redial)
	if err != nil {
		t.Fatalf("newClientSession: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	// startupRestore=false enters a 30s reconnectInitialDelay before redial #1 unless woken.
	deadline := time.Now().Add(5 * time.Second)
	for {
		cs.wakeMu.Lock()
		sleeping := cs.inBackoff
		cs.wakeMu.Unlock()
		if sleeping {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ClientSession did not enter backoff wait")
		}
		time.Sleep(5 * time.Millisecond)
	}

	hc := &http.Client{Timeout: 3 * time.Second}
	url := "http://" + cs.LocalAddr() + "/v1/models"
	// Request 1 returns 503 and wakes redial #1 (which fails and re-enters 1s backoff).
	resp, err := hc.Get(url)
	if err != nil {
		t.Fatalf("GET 1: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("GET 1 status = %d, want 503", resp.StatusCode)
	}

	deadline = time.Now().Add(5 * time.Second)
	for redials.Load() < 1 || func() bool { cs.wakeMu.Lock(); defer cs.wakeMu.Unlock(); return !cs.inBackoff }() {
		if time.Now().After(deadline) {
			t.Fatalf("redial #1 did not settle into backoff: redials=%d", redials.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(wakeReconnectCooldown + 5*time.Millisecond)

	// Request 2 wakes redial #2 immediately instead of waiting 1s.
	resp, err = hc.Get(url)
	if err != nil {
		t.Fatalf("GET 2: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()

	deadline = time.Now().Add(5 * time.Second)
	for {
		st, _ := cs.Status()
		if st == "connected" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session did not reconnect after traffic wakeup: status=%q redials=%d", st, redials.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	resp, err = hc.Get(url)
	if err != nil {
		t.Fatalf("GET 3: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok-after-wake" {
		t.Fatalf("GET 3 = %d %q, want 200 ok-after-wake", resp.StatusCode, string(body))
	}
}

func TestManagerConnectPeerFallsBackToFallbackRelayURL(t *testing.T) {
	sharedHostFixture(t)
	var primaryHits atomic.Int32
	failingPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.WriteHeader(530)
		_, _ = io.WriteString(w, "error code: 1033")
	}))
	defer failingPrimary.Close()

	hub := newFakeControlHub("")
	hub.clientPrimary = failingPrimary.URL
	hubSrv := httptest.NewServer(hub)
	defer hubSrv.Close()

	acct := remocodeaccount.Session{AccountID: "acct-fallback", InstallationID: "inst-fallback"}
	ent := &fakeEntitlement{}

	hostMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: acct, token: "tok-host"},
		Entitlement: ent,
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hostMgr.Close()
	hostMgr.SetGateway(func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/models" {
				_, _ = io.WriteString(w, `{"data":[{"id":"fallback-ok"}]}`)
				return
			}
			http.NotFound(w, r)
		})
	})

	clientProviders := newFakeProviderStore()
	clientMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: acct, token: "tok-client"},
		Entitlement: ent,
		Providers:   clientProviders,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientMgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hostSnap, err := hostMgr.SetHost(ctx, true, "Fallback Host")
	if err != nil {
		t.Fatalf("host SetHost: %v", err)
	}
	for {
		if s := hostMgr.Snapshot(ctx, false); s.HostState == "online" {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("host did not come online")
		}
		time.Sleep(20 * time.Millisecond)
	}

	snap, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID)
	if err != nil {
		t.Fatalf("ConnectPeer: %v", err)
	}
	if primaryHits.Load() == 0 {
		t.Fatal("expected primary relay URL to be attempted before fallback")
	}
	if len(snap.Peers) != 1 || !snap.Peers[0].Connected || snap.Peers[0].ConnectState != "connected" {
		t.Fatalf("expected connected peer via fallbackRelayUrl, got %+v", snap.Peers)
	}
	provs := clientProviders.All()
	if len(provs) != 1 {
		t.Fatalf("expected 1 managed provider, got %+v", provs)
	}
	resp, err := http.Get(strings.TrimSuffix(provs[0].Chat, "/v1") + "/v1/models")
	if err != nil {
		t.Fatalf("GET via fallback tunnel bridge: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "fallback-ok") {
		t.Fatalf("bridge /v1/models = %d %q", resp.StatusCode, body)
	}
}

func TestDialPeerRelayFallbackOnPrimaryTimeoutAndCancel(t *testing.T) {
	origTimeout := primaryRelayTimeout
	primaryRelayTimeout = 150 * time.Millisecond
	t.Cleanup(func() { primaryRelayTimeout = origTimeout })

	relay, err := NewRelayServer(RelayConfig{
		Secret:      testSecret,
		PairTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	fallbackSrv := httptest.NewServer(relay)
	defer fallbackSrv.Close()

	stalledRelease := make(chan struct{})
	stalledPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-stalledRelease:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(stalledRelease)
		stalledPrimary.Close()
	}()

	now := time.Now().Unix()
	devA := strings.Repeat("a", 64)
	devB := strings.Repeat("b", 64)
	hostTicket, err := SignTicket(testSecret, Ticket{
		Version: 1, JTI: "jti-to-host", AccountID: "acct-to", RoomID: "room-to",
		Role: "host", DeviceID: devA, PeerID: devB, IssuedAt: now, ExpiresAt: now + 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	clientTicket, err := SignTicket(testSecret, Ticket{
		Version: 1, JTI: "jti-to-client", AccountID: "acct-to", RoomID: "room-to",
		Role: "client", DeviceID: devB, PeerID: devA, IssuedAt: now, ExpiresAt: now + 300,
	})
	if err != nil {
		t.Fatal(err)
	}

	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	defer sessionCancel()

	hostErr := make(chan error, 1)
	go func() {
		dctx, dcancel := context.WithTimeout(sessionCtx, 5*time.Second)
		defer dcancel()
		c, e := DialRelay(dctx, sessionCtx, fallbackSrv.URL, hostTicket)
		if c != nil {
			_ = c.Close()
		}
		hostErr <- e
	}()

	dialCtx, dialCancel := context.WithTimeout(sessionCtx, 5*time.Second)
	defer dialCancel()
	raw, err := dialPeerRelay(dialCtx, sessionCtx, stalledPrimary.URL, fallbackSrv.URL, clientTicket)
	if err != nil {
		t.Fatalf("dialPeerRelay after primary timeout: %v", err)
	}
	_ = raw.Close()
	if err := <-hostErr; err != nil {
		t.Fatalf("host DialRelay: %v", err)
	}

	// Cancelled parent context must not attempt fallback.
	var fallbackHits atomic.Int32
	countedFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer countedFallback.Close()

	cancelledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := dialPeerRelay(cancelledCtx, sessionCtx, stalledPrimary.URL, countedFallback.URL, clientTicket); err == nil {
		t.Fatal("expected error with cancelled parent context")
	}
	if fallbackHits.Load() != 0 {
		t.Fatalf("fallbackHits = %d, want 0 when parent context cancelled", fallbackHits.Load())
	}

	// When both primary and fallback fail, report both causes.
	fail530 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(530)
	}))
	defer fail530.Close()
	bothCtx, bothCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer bothCancel()
	_, err = dialPeerRelay(bothCtx, sessionCtx, fail530.URL, countedFallback.URL, clientTicket)
	if err == nil || !strings.Contains(err.Error(), "primary relay:") || !strings.Contains(err.Error(), "fallback relay:") {
		t.Fatalf("expected combined primary+fallback error, got %v", err)
	}
}

func TestManagerConnectPeerRejectsDisabledOrOfflineHost(t *testing.T) {
	sharedHostFixture(t)
	relay, err := NewRelayServer(RelayConfig{Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(relay)
	defer relaySrv.Close()

	hub := newFakeControlHub(relaySrv.URL)
	var sessMu sync.Mutex
	var sessStatus int
	var sessCode, sessMsg string
	setSessionErr := func(status int, code, msg string) {
		sessMu.Lock()
		sessStatus, sessCode, sessMsg = status, code, msg
		sessMu.Unlock()
	}
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tunnel/sessions" && r.Method == http.MethodPost {
			sessMu.Lock()
			st, code, msg := sessStatus, sessCode, sessMsg
			sessMu.Unlock()
			if st != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(st)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": code, "message": msg},
				})
				return
			}
		}
		hub.ServeHTTP(w, r)
	}))
	defer hubSrv.Close()

	acct := remocodeaccount.Session{AccountID: "acct-reject", InstallationID: "inst-reject"}
	hostMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: acct, token: "tok-host"},
		Entitlement: &fakeEntitlement{},
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	hostClosed := false
	defer func() {
		if !hostClosed {
			hostMgr.Close()
		}
	}()
	hostMgr.SetGateway(func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	})

	clientProviders := newFakeProviderStore()
	clientMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: acct, token: "tok-client"},
		Entitlement: &fakeEntitlement{},
		Providers:   clientProviders,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientMgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Online peer with hostEnabled=false -> ErrHostDisabled.
	hostSnap, err := hostMgr.SetHost(ctx, false, "MacBook Air")
	if err != nil {
		t.Fatalf("SetHost(false): %v", err)
	}
	for {
		s := clientMgr.Snapshot(ctx, true)
		if len(s.Peers) == 1 && s.Peers[0].DeviceOnline {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("host did not report deviceOnline: %+v", s.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); !errors.Is(err, ErrHostDisabled) {
		t.Fatalf("ConnectPeer disabled host = %v, want ErrHostDisabled", err)
	}
	if s := clientMgr.Snapshot(ctx, false); len(s.Peers) != 1 || s.Peers[0].Desired || len(clientProviders.All()) != 0 {
		t.Fatalf("disabled host persisted desired state: peers=%+v providers=%+v", s.Peers, clientProviders.All())
	}

	// 2. Enable then take host offline -> ErrHostOffline.
	if _, err := hostMgr.SetHost(ctx, true, "MacBook Air"); err != nil {
		t.Fatalf("SetHost(true): %v", err)
	}
	for {
		hs := hostMgr.Snapshot(ctx, false)
		cs := clientMgr.Snapshot(ctx, true)
		if hs.HostState == "online" && len(cs.Peers) == 1 && cs.Peers[0].Online {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("host did not come online: host=%+v peers=%+v", hs, cs.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 3. Stale view race: devices still list Online && HostEnabled, but /sessions rejects with 409.
	setSessionErr(http.StatusConflict, "HOST_DISABLED", "Remote connections are currently disabled on this host device.")
	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); !errors.Is(err, ErrHostDisabled) {
		t.Fatalf("ConnectPeer stale HOST_DISABLED = %v, want ErrHostDisabled", err)
	}
	if s := clientMgr.Snapshot(ctx, false); len(s.Peers) != 1 || s.Peers[0].Desired || len(clientProviders.All()) != 0 {
		t.Fatalf("stale HOST_DISABLED persisted desired state: peers=%+v providers=%+v", s.Peers, clientProviders.All())
	}

	setSessionErr(http.StatusConflict, "HOST_OFFLINE", "Host device is offline.")
	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); !errors.Is(err, ErrHostOffline) {
		t.Fatalf("ConnectPeer stale HOST_OFFLINE = %v, want ErrHostOffline", err)
	}
	if s := clientMgr.Snapshot(ctx, false); len(s.Peers) != 1 || s.Peers[0].Desired || len(clientProviders.All()) != 0 {
		t.Fatalf("stale HOST_OFFLINE persisted desired state: peers=%+v providers=%+v", s.Peers, clientProviders.All())
	}
	setSessionErr(0, "", "")

	// 4. Genuine offline host after closing host Manager -> ErrHostOffline.
	hostMgr.Close()
	hostClosed = true
	for {
		s := clientMgr.Snapshot(ctx, true)
		if len(s.Peers) == 1 && !s.Peers[0].DeviceOnline && !s.Peers[0].Online {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("host did not go offline after Close: %+v", s.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); !errors.Is(err, ErrHostOffline) {
		t.Fatalf("ConnectPeer offline host = %v, want ErrHostOffline", err)
	}
	if s := clientMgr.Snapshot(ctx, false); len(s.Peers) != 1 || s.Peers[0].Desired || len(clientProviders.All()) != 0 {
		t.Fatalf("offline host persisted desired state: peers=%+v providers=%+v", s.Peers, clientProviders.All())
	}
}

func TestManagerCloseKeepingProvidersPreservesManagedProviders(t *testing.T) {
	sharedHostFixture(t)
	relay, err := NewRelayServer(RelayConfig{Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(relay)
	defer relaySrv.Close()

	hub := newFakeControlHub(relaySrv.URL)
	hubSrv := httptest.NewServer(hub)
	defer hubSrv.Close()

	acct := remocodeaccount.Session{AccountID: "acct-keep", InstallationID: "inst-1"}
	ent := &fakeEntitlement{}

	hostMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: acct, token: "tok-host"},
		Entitlement: ent,
		Providers:   newFakeProviderStore(),
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hostMgr.Close()
	hostMgr.SetGateway(func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	})

	clientProviders := newFakeProviderStore()
	clientMgr, err := NewManager(Config{
		BaseDir:     t.TempDir(),
		Store:       newMemStore(),
		Account:     &fakeAccount{session: acct, token: "tok-client"},
		Entitlement: ent,
		Providers:   clientProviders,
		ControlURL:  hubSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clientMgr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hostSnap, err := hostMgr.SetHost(ctx, true, "Office Mac")
	if err != nil {
		t.Fatalf("SetHost: %v", err)
	}
	for {
		hs := hostMgr.Snapshot(ctx, false)
		cs := clientMgr.Snapshot(ctx, true)
		if hs.HostState == "online" && len(cs.Peers) == 1 && cs.Peers[0].Online {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("host did not come online: host=%+v peers=%+v", hs, cs.Peers)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := clientMgr.ConnectPeer(ctx, hostSnap.DeviceID); err != nil {
		t.Fatalf("ConnectPeer: %v", err)
	}
	wantID := ManagedProviderID(hostSnap.DeviceID)
	if got := clientProviders.All(); len(got) != 1 || got[0].ID != wantID {
		t.Fatalf("expected managed provider %q before handover close, got %+v", wantID, got)
	}

	// Simulate handover replacement writing a new port for the same managed provider
	// before the old process finishes shutting down its tunnel manager.
	replacement := clientProviders.All()[0]
	replacement.Chat = "http://127.0.0.1:65432/v1"
	if err := clientProviders.Save(replacement); err != nil {
		t.Fatalf("Save replacement: %v", err)
	}

	clientMgr.CloseKeepingProviders()

	got := clientProviders.All()
	if len(got) != 1 || got[0].ID != wantID || got[0].Chat != replacement.Chat {
		t.Fatalf("CloseKeepingProviders clobbered replacement provider: %+v", got)
	}
}
