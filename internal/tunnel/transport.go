package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/provider"
)

// DialRelay connects to a Relay node, authenticates with ticket, waits for the
// control-plane {"type":"paired"} confirmation, and adapts the binary WebSocket
// stream to a net.Conn bound to sessionCtx (never the short dial context).
func DialRelay(dialCtx, sessionCtx context.Context, relayURL, ticket string) (net.Conn, error) {
	u, err := url.Parse(strings.TrimSpace(relayURL))
	if err != nil {
		return nil, fmt.Errorf("invalid relay URL: %w", err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return nil, fmt.Errorf("unsupported relay URL scheme %q", u.Scheme)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/v1/relay"
	} else if !strings.HasSuffix(u.Path, "/v1/relay") {
		u.Path = strings.TrimRight(u.Path, "/") + "/v1/relay"
	}
	q := u.Query()
	q.Set("ticket", ticket)
	u.RawQuery = q.Encode()

	ws, _, err := websocket.Dial(dialCtx, u.String(), nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(4 << 20)

	typ, data, err := ws.Read(dialCtx)
	if err != nil {
		ws.Close(websocket.StatusInternalError, "handshake read failed")
		return nil, err
	}
	if typ != websocket.MessageText {
		ws.Close(websocket.StatusPolicyViolation, "unexpected frame type")
		return nil, errors.New("relay sent unexpected non-text handshake frame")
	}
	var msg struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &msg); err != nil || msg.Type != "paired" {
		ws.Close(websocket.StatusPolicyViolation, "pairing failed")
		return nil, errors.New("relay did not confirm pairing")
	}

	return websocket.NetConn(sessionCtx, ws, websocket.MessageBinary), nil
}

// primaryRelayTimeout bounds how long the client waits on the primary tunnel
// URL before failing over to fallbackRelayUrl, leaving headroom within the
// host relay's 15s pair timeout.
var primaryRelayTimeout = 5 * time.Second

func dialPeerRelay(dialCtx, sessionCtx context.Context, primaryURL, fallbackURL, ticket string) (net.Conn, error) {
	primary := strings.TrimSpace(primaryURL)
	fallback := strings.TrimSpace(fallbackURL)
	if primary == "" && fallback != "" {
		return DialRelay(dialCtx, sessionCtx, fallback, ticket)
	}
	if fallback == "" || fallback == primary {
		return DialRelay(dialCtx, sessionCtx, primary, ticket)
	}
	pctx, pcancel := context.WithTimeout(dialCtx, primaryRelayTimeout)
	raw, err := DialRelay(pctx, sessionCtx, primary, ticket)
	pcancel()
	if err == nil {
		return raw, nil
	}
	if dialCtx.Err() != nil {
		return nil, err
	}
	fallbackRaw, fallbackErr := DialRelay(dialCtx, sessionCtx, fallback, ticket)
	if fallbackErr == nil {
		return fallbackRaw, nil
	}
	return nil, fmt.Errorf("primary relay: %v; fallback relay: %w", err, fallbackErr)
}

func yamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 30 * time.Second
	cfg.ConnectionWriteTimeout = 60 * time.Second
	cfg.MaxStreamWindowSize = 1 << 20
	cfg.LogOutput = io.Discard
	return cfg
}

// ServeHost runs mutual TLS 1.3 (pinned to expectedClientSPKI), wraps the
// connection in yamux.Server, and serves the Host gateway behind GatewayGuard.
func ServeHost(ctx context.Context, rawConn net.Conn, id Identity, expectedClientSPKI []byte, gwHandler http.Handler) error {
	defer rawConn.Close()
	tlsCfg, err := ServerTLSConfig(id, expectedClientSPKI)
	if err != nil {
		return err
	}
	tlsConn := tls.Server(rawConn, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		return err
	}
	mux, err := yamux.Server(tlsConn, yamuxConfig())
	if err != nil {
		_ = tlsConn.Close()
		return err
	}
	defer mux.Close()

	srv := &http.Server{
		Handler:           GatewayGuard(gwHandler),
		ReadHeaderTimeout: 30 * time.Second,
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = srv.Close()
			_ = mux.Close()
		case <-done:
		}
	}()
	err = srv.Serve(mux)
	close(done)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, io.EOF) || ctx.Err() != nil {
		return nil
	}
	return err
}

// A denied peer may complete only an authenticated handshake. No model stream
// is opened. Old hosts omit ALPN and continue to speak the original protocol.
const deniedProtocol = "reroute-access-revoked"

var errPeerRevoked = errors.New("the host revoked this device's access")

func denyPeer(ctx context.Context, conn net.Conn, id Identity, spki []byte) {
	defer conn.Close()
	cfg, err := ServerTLSConfig(id, spki)
	if err != nil {
		return
	}
	cfg.NextProtos = []string{deniedProtocol}
	_ = tls.Server(conn, cfg).HandshakeContext(ctx)
}

func clientMux(ctx context.Context, raw net.Conn, id Identity, spki []byte) (*yamux.Session, error) {
	cfg, err := ClientTLSConfig(id, spki)
	if err != nil {
		raw.Close()
		return nil, err
	}
	cfg.NextProtos = []string{"reroute-yamux", deniedProtocol}
	conn := tls.Client(raw, cfg)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	if conn.ConnectionState().NegotiatedProtocol == deniedProtocol {
		conn.Close()
		return nil, errPeerRevoked
	}
	mux, err := yamux.Client(conn, yamuxConfig())
	if err != nil {
		conn.Close()
	}
	return mux, err
}

// The local endpoint lives until disconnect; its authenticated relay connection
// can be replaced without changing the provider, model IDs or loopback port.
type ClientSession struct {
	outgoing     *atomic.Int64
	HostDeviceID string
	HostName     string
	Mode         string
	link         atomic.Pointer[yamux.Session]
	listener     net.Listener
	cancel       context.CancelFunc
	done         chan struct{}
	retryNow     chan struct{}
	wakeMu       sync.Mutex
	inBackoff    bool
	lastDialEnd  time.Time
	lastWake     time.Time
	stateMu      sync.Mutex
	state        string
	lastErr      string
	stopErr      error
}

type redialFunc func(context.Context) (*yamux.Session, error)

func (cs *ClientSession) setLinkState(mux *yamux.Session, state, errMsg string) {
	cs.stateMu.Lock()
	cs.link.Store(mux)
	cs.state = state
	cs.lastErr = errMsg
	cs.stateMu.Unlock()
}

// Status returns the current link state ("connected", "connecting", "reconnecting", or "failed") and last error.
func (cs *ClientSession) Status() (string, string) {
	cs.stateMu.Lock()
	defer cs.stateMu.Unlock()
	return cs.state, cs.lastErr
}

// StopErr returns the fatal error that terminated reconnects, if any.
func (cs *ClientSession) StopErr() error {
	cs.stateMu.Lock()
	defer cs.stateMu.Unlock()
	return cs.stopErr
}

// RetryNow wakes an active reconnect backoff wait immediately.
func (cs *ClientSession) RetryNow() {
	if cs == nil {
		return
	}
	select {
	case cs.retryNow <- struct{}{}:
	default:
	}
}

func StartClient(handshakeCtx, sessionCtx context.Context, hostDeviceID, hostName string, rawConn net.Conn, id Identity, expectedHostSPKI []byte) (*ClientSession, error) {
	mux, err := clientMux(handshakeCtx, rawConn, id, expectedHostSPKI)
	if err != nil {
		return nil, err
	}
	return newClientSession(sessionCtx, hostDeviceID, hostName, mux, nil, nil)
}

func newClientSession(parent context.Context, deviceID, name string, mux *yamux.Session, initialErr error, redial redialFunc) (*ClientSession, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		if mux != nil {
			mux.Close()
		}
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	cs := &ClientSession{
		HostDeviceID: deviceID,
		HostName:     name,
		Mode:         "relay",
		listener:     ln,
		cancel:       cancel,
		done:         make(chan struct{}),
		retryNow:     make(chan struct{}, 1),
	}
	switch {
	case mux != nil:
		cs.setLinkState(mux, "connected", "")
	case initialErr != nil:
		cs.setLinkState(nil, "failed", initialErr.Error())
	default:
		cs.setLinkState(nil, "connecting", "")
	}
	go cs.serveLoop()
	count, untrack := gateway.TrackTunnelEndpoint(ln.Addr().String())
	cs.outgoing = count
	go func() { defer untrack(); cs.maintain(ctx, mux, initialErr, redial) }()
	return cs, nil
}

var (
	reconnectInitialDelay = 200 * time.Millisecond
	wakeReconnectCooldown = 2 * time.Second
)

func nextBackoff(delay time.Duration) time.Duration {
	if delay < 500*time.Millisecond {
		return time.Second
	}
	return min(2*delay, 30*time.Second)
}

func (cs *ClientSession) shortLabel() string {
	id := cs.HostDeviceID
	if len(id) > 8 {
		id = id[:8]
	}
	if cs.HostName != "" && id != "" {
		return cs.HostName + "/" + id
	}
	if cs.HostName != "" {
		return cs.HostName
	}
	return id
}

func redactTicket(msg string) string {
	const key = "ticket="
	for i := 0; ; {
		idx := strings.Index(msg[i:], key)
		if idx < 0 {
			return msg
		}
		start := i + idx + len(key)
		end := start
		for end < len(msg) && msg[end] != '&' && msg[end] != ' ' && msg[end] != '"' && msg[end] != '\'' {
			end++
		}
		msg = msg[:start] + "[REDACTED]" + msg[end:]
		i = start + len("[REDACTED]")
	}
}

func (cs *ClientSession) setInBackoff(v bool) {
	cs.wakeMu.Lock()
	cs.inBackoff = v
	cs.wakeMu.Unlock()
}

// wakeReconnect nudges an idle backoff wait when incoming traffic arrives on the
// bridge, rate-limited so bursts do not hammer the control plane.
func (cs *ClientSession) wakeReconnect() {
	if cs == nil {
		return
	}
	now := time.Now()
	cs.wakeMu.Lock()
	canWake := cs.inBackoff &&
		(cs.lastDialEnd.IsZero() || now.Sub(cs.lastDialEnd) >= wakeReconnectCooldown) &&
		(cs.lastWake.IsZero() || now.Sub(cs.lastWake) >= wakeReconnectCooldown)
	if canWake {
		cs.lastWake = now
	}
	cs.wakeMu.Unlock()
	if canWake {
		cs.RetryNow()
	}
}

func (cs *ClientSession) maintain(ctx context.Context, mux *yamux.Session, initialErr error, redial redialFunc) {
	defer close(cs.done)
	defer cs.listener.Close()
	defer cs.cancel()
	for {
		startupRestore := mux == nil && initialErr == nil
		if mux != nil {
			select {
			case <-ctx.Done():
				mux.Close()
				return
			case <-mux.CloseChan():
			}
			cs.setLinkState(nil, "reconnecting", "")
			log.Printf("tunnel: link closed (%s), reconnecting", cs.shortLabel())
		}
		if redial == nil {
			return
		}
		firstDelay := reconnectInitialDelay
		if startupRestore {
			firstDelay = 0
		}
		mux = nil
		initialErr = nil
		attempt := 0
		for delay := firstDelay; ; delay = nextBackoff(delay) {
			if delay > 0 {
				cs.setInBackoff(true)
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					cs.setInBackoff(false)
					return
				case <-cs.retryNow:
					timer.Stop()
				case <-timer.C:
				}
				cs.setInBackoff(false)
			}
			if ctx.Err() != nil {
				return
			}
			attempt++
			next, err := redial(ctx)
			cs.wakeMu.Lock()
			cs.lastDialEnd = time.Now()
			cs.wakeMu.Unlock()
			if err == nil {
				mux = next
				cs.setLinkState(next, "connected", "")
				if !startupRestore || attempt > 1 {
					log.Printf("tunnel: reconnected (%s)", cs.shortLabel())
				}
				break
			}
			if stopReconnect(err) {
				cs.stateMu.Lock()
				cs.stopErr = err
				cs.stateMu.Unlock()
				return
			}
			errMsg := redactTicket(err.Error())
			if ctx.Err() == nil {
				log.Printf("tunnel: reconnect failed (%s): %s", cs.shortLabel(), errMsg)
			}
			cs.setLinkState(nil, "failed", errMsg)
		}
	}
}

func (cs *ClientSession) serveLoop() {
	for {
		conn, err := cs.listener.Accept()
		if err != nil {
			return
		}
		mux := cs.link.Load()
		if mux == nil || mux.IsClosed() {
			cs.wakeReconnect()
			go reconnectingReply(conn)
			continue
		}
		go cs.bridgeConn(conn, mux)
	}
}

// All calls on the bridge are HTTP. Let the caller see a transient upstream
// error during repair, rather than a vanished model or a refused TCP port.
func reconnectingReply(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, err := http.ReadRequest(bufio.NewReader(io.LimitReader(conn, 64<<10)))
	if err != nil {
		return
	}
	body := `{"error":{"type":"remote_tunnel_reconnecting","message":"remote reRoute tunnel is reconnecting"}}`
	fmt.Fprintf(conn, "HTTP/1.1 503 Service Unavailable\r\n%s: reconnecting\r\nContent-Type: application/json\r\nConnection: close\r\nRetry-After: 1\r\nContent-Length: %d\r\n\r\n%s", provider.TunnelStateHeader, len(body), body)
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
	// Drain the full unread request body directly from conn (not req.Body, which is
	// capped at 64 KiB) so large POST senders read the 503 cleanly instead of RST/EPIPE.
	_, _ = io.Copy(io.Discard, io.LimitReader(conn, 16<<20))
}

func (cs *ClientSession) bridgeConn(local net.Conn, mux *yamux.Session) {
	stream, err := mux.Open()
	if err != nil {
		cs.wakeReconnect()
		reconnectingReply(local)
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(stream, local)
		_ = stream.Close()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(local, stream)
		_ = local.Close()
	}()
	wg.Wait()
}

// LocalAddr returns the loopback host:port listening for remote-reroute traffic.
func (cs *ClientSession) LocalAddr() string {
	return cs.listener.Addr().String()
}

// LatencyMs measures round-trip time over the multiplexed mTLS tunnel.
func (cs *ClientSession) LatencyMs() int64 {
	mux := cs.link.Load()
	if mux == nil {
		return -1
	}
	d, err := mux.Ping()
	if err != nil {
		return -1
	}
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms
}

// Done is closed when the client session shuts down or disconnects.
func (cs *ClientSession) Done() <-chan struct{} {
	return cs.done
}

// Close closes the client tunnel and its loopback listener.
func (cs *ClientSession) Close() error {
	cs.cancel()
	<-cs.done
	return nil
}
