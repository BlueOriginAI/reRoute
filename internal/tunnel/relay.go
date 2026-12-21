package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// RelayConfig configures a stateless opaque WebSocket frame relay node.
type RelayConfig struct {
	Secret             []byte
	MaxRoomsPerAccount int
	MaxRooms           int
	PairTimeout        time.Duration
	MaxSessionDuration time.Duration
	MaxMessageBytes    int64
	Now                func() time.Time
}

type relaySlot struct {
	ticket Ticket
	ws     *websocket.Conn
	done   func()
}

type relayRoom struct {
	mu       sync.Mutex
	first    *relaySlot
	paired   bool
	closed   bool
	pairedCh chan struct{}
	closeCh  chan struct{}
	peerWS   *websocket.Conn
	err      error
}

func (rm *relayRoom) cancelWith(err error) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.closed {
		return
	}
	rm.closed = true
	rm.err = err
	select {
	case <-rm.pairedCh:
	default:
		close(rm.pairedCh)
	}
	select {
	case <-rm.closeCh:
	default:
		close(rm.closeCh)
	}
}

// RelayServer is the standalone VPS relay data-plane handler. It verifies
// short-lived tickets issued by the control plane, pairs matching host/client
// WebSockets, and forwards opaque binary frames without inspecting payloads.
type RelayServer struct {
	cfg RelayConfig

	mu        sync.Mutex
	rooms     map[string]*relayRoom
	acctRooms map[string]int
	seenJTI   map[string]int64 // jti -> expiresAt unix seconds
	mux       *http.ServeMux
}

// NewRelayServer validates cfg and constructs a RelayServer HTTP handler.
func NewRelayServer(cfg RelayConfig) (*RelayServer, error) {
	if len(cfg.Secret) < 32 {
		return nil, errors.New("relay secret must be at least 32 bytes")
	}
	if cfg.MaxRoomsPerAccount <= 0 {
		cfg.MaxRoomsPerAccount = 5
	}
	if cfg.MaxRooms <= 0 {
		cfg.MaxRooms = 1000
	}
	if cfg.PairTimeout <= 0 {
		cfg.PairTimeout = 15 * time.Second
	}
	if cfg.MaxSessionDuration <= 0 {
		cfg.MaxSessionDuration = 24 * time.Hour
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = 4 << 20
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &RelayServer{
		cfg:       cfg,
		rooms:     make(map[string]*relayRoom),
		acctRooms: make(map[string]int),
		seenJTI:   make(map[string]int64),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/relay", s.handleRelay)
	s.mux = mux
	return s, nil
}

func (s *RelayServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *RelayServer) handleHealth(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	active, waiting := 0, 0
	for _, rm := range s.rooms {
		rm.mu.Lock()
		if rm.paired {
			active++
		} else {
			waiting++
		}
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":           true,
		"activeRooms":  active,
		"waitingRooms": waiting,
	})
}

func extractTicket(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	return strings.TrimSpace(r.URL.Query().Get("ticket"))
}

func (s *RelayServer) handleRelay(w http.ResponseWriter, r *http.Request) {
	now := s.cfg.Now()
	t, err := VerifyTicket(s.cfg.Secret, extractTicket(r), now)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	roomKey := t.AccountID + ":" + t.RoomID

	s.mu.Lock()
	nowUnix := now.Unix()
	for jti, exp := range s.seenJTI {
		if exp < nowUnix {
			delete(s.seenJTI, jti)
		}
	}
	if _, replayed := s.seenJTI[t.JTI]; replayed {
		s.mu.Unlock()
		http.Error(w, "ticket already used", http.StatusUnauthorized)
		return
	}
	rm, exists := s.rooms[roomKey]
	if !exists {
		if len(s.rooms) >= s.cfg.MaxRooms || s.acctRooms[t.AccountID] >= s.cfg.MaxRoomsPerAccount {
			s.mu.Unlock()
			http.Error(w, "too many relay sessions", http.StatusTooManyRequests)
			return
		}
		rm = &relayRoom{
			pairedCh: make(chan struct{}),
			closeCh:  make(chan struct{}),
		}
		s.rooms[roomKey] = rm
		s.acctRooms[t.AccountID]++
	}
	s.seenJTI[t.JTI] = t.ExpiresAt
	s.mu.Unlock()

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		s.cleanupUnpaired(roomKey, t.AccountID, rm)
		return
	}
	ws.SetReadLimit(s.cfg.MaxMessageBytes)

	rm.mu.Lock()
	if rm.closed || rm.paired {
		rm.mu.Unlock()
		ws.Close(websocket.StatusPolicyViolation, "room unavailable")
		return
	}
	if rm.first == nil {
		rm.first = &relaySlot{ticket: t, ws: ws}
		rm.mu.Unlock()

		// Wait until partner pairs or PairTimeout/cancel triggers.
		timer := time.NewTimer(s.cfg.PairTimeout)
		defer timer.Stop()
		select {
		case <-rm.pairedCh:
		case <-r.Context().Done():
			rm.cancelWith(r.Context().Err())
		case <-timer.C:
			rm.cancelWith(errors.New("pair timeout"))
		}

		rm.mu.Lock()
		paired := rm.paired
		peer := rm.peerWS
		rm.mu.Unlock()

		if !paired || peer == nil {
			s.deleteRoom(roomKey, t.AccountID, rm)
			ws.Close(websocket.StatusNormalClosure, "pair canceled")
			return
		}

		// Peer 1 pumps ws -> peer until closed or MaxSessionDuration expires.
		sessionCtx, cancel := context.WithTimeout(context.Background(), s.cfg.MaxSessionDuration)
		defer cancel()
		go func() {
			<-rm.closeCh
			cancel()
		}()
		pumpWS(sessionCtx, ws, peer)
		rm.cancelWith(nil)
		s.deleteRoom(roomKey, t.AccountID, rm)
		ws.Close(websocket.StatusNormalClosure, "closed")
		peer.Close(websocket.StatusNormalClosure, "closed")
		return
	}

	first := rm.first
	if !ticketsPair(first.ticket, t) {
		rm.mu.Unlock()
		rm.cancelWith(errors.New("peer mismatch"))
		s.deleteRoom(roomKey, t.AccountID, rm)
		first.ws.Close(websocket.StatusPolicyViolation, "peer mismatch")
		ws.Close(websocket.StatusPolicyViolation, "peer mismatch")
		return
	}

	// Send {"type":"paired"} control notice to both peers BEFORE unblocking
	// Peer 1's pump so binary frames strictly follow the control signal.
	ctrlCtx, ctrlCancel := context.WithTimeout(r.Context(), 5*time.Second)
	err1 := first.ws.Write(ctrlCtx, websocket.MessageText, []byte(`{"type":"paired"}`))
	err2 := ws.Write(ctrlCtx, websocket.MessageText, []byte(`{"type":"paired"}`))
	ctrlCancel()
	if err1 != nil || err2 != nil {
		rm.mu.Unlock()
		rm.cancelWith(errors.New("control handshake failed"))
		s.deleteRoom(roomKey, t.AccountID, rm)
		first.ws.Close(websocket.StatusInternalError, "handshake failed")
		ws.Close(websocket.StatusInternalError, "handshake failed")
		return
	}

	rm.peerWS = ws
	rm.paired = true
	close(rm.pairedCh)
	rm.mu.Unlock()

	sessionCtx, cancel := context.WithTimeout(context.Background(), s.cfg.MaxSessionDuration)
	defer cancel()
	go func() {
		<-rm.closeCh
		cancel()
	}()
	pumpWS(sessionCtx, ws, first.ws)
	rm.cancelWith(nil)
	s.deleteRoom(roomKey, t.AccountID, rm)
	ws.Close(websocket.StatusNormalClosure, "closed")
	first.ws.Close(websocket.StatusNormalClosure, "closed")
}

func (s *RelayServer) cleanupUnpaired(roomKey, acct string, rm *relayRoom) {
	rm.mu.Lock()
	shouldDelete := rm.first == nil && !rm.paired
	rm.mu.Unlock()
	if shouldDelete {
		rm.cancelWith(errors.New("accept failed"))
		s.deleteRoom(roomKey, acct, rm)
	}
}

func (s *RelayServer) deleteRoom(roomKey, acct string, rm *relayRoom) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.rooms[roomKey]; ok && cur == rm {
		delete(s.rooms, roomKey)
		if s.acctRooms[acct] > 1 {
			s.acctRooms[acct]--
		} else {
			delete(s.acctRooms, acct)
		}
	}
}

func ticketsPair(a, b Ticket) bool {
	if a.AccountID != b.AccountID || a.RoomID != b.RoomID {
		return false
	}
	if a.Role == b.Role {
		return false
	}
	return a.DeviceID == b.PeerID && b.DeviceID == a.PeerID
}

func pumpWS(ctx context.Context, src, dst *websocket.Conn) {
	for {
		typ, r, err := src.Reader(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageBinary {
			// Only opaque binary frames are forwarded after pairing.
			return
		}
		w, err := dst.Writer(ctx, websocket.MessageBinary)
		if err != nil {
			return
		}
		if _, err := io.Copy(w, r); err != nil {
			_ = w.Close()
			return
		}
		if err := w.Close(); err != nil {
			return
		}
	}
}
