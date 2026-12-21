package gateway

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/remocode/reroute/internal/provider"
)

const (
	tunnelCompressMinBytes = 4 << 10
	tunnelCompressMaxBytes = 64 << 20
)

// Each client bridge owns one loopback address for its lifetime. Count actual
// outbound HTTP requests until the response body is closed (including streams).
var tunnelActivity sync.Map // loopback host:port -> *atomic.Int64

func TrackTunnelEndpoint(addr string) (*atomic.Int64, func()) {
	count := new(atomic.Int64)
	tunnelActivity.Store(addr, count)
	return count, func() { tunnelActivity.CompareAndDelete(addr, count) }
}

type tunnelActivityTransport struct{ next http.RoundTripper }

func (t tunnelActivityTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost || r.URL.Hostname() != "127.0.0.1" || strings.HasPrefix(r.URL.Path, "/v1/reroute/") {
		return t.next.RoundTrip(r)
	}
	v, ok := tunnelActivity.Load(r.URL.Host)
	if !ok {
		return t.next.RoundTrip(r)
	}
	n := v.(*atomic.Int64)
	n.Add(1)
	out, release, err := compressTunnelRequest(r)
	if err != nil {
		n.Add(-1)
		return nil, err
	}
	defer release()
	resp, err := t.next.RoundTrip(out)
	if err != nil || resp == nil || resp.Body == nil {
		n.Add(-1)
		return resp, err
	}
	resp.Body = &tunnelActivityBody{ReadCloser: resp.Body, count: n}
	return resp, nil
}

// compressTunnelRequest shrinks large known-length POST bodies before they enter
// the single multiplexed relay WebSocket; Host gateways already decode zstd.
func compressTunnelRequest(r *http.Request) (*http.Request, func(), error) {
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength < tunnelCompressMinBytes || r.ContentLength > tunnelCompressMaxBytes {
		return r, func() {}, nil
	}
	if enc := strings.TrimSpace(r.Header.Get("Content-Encoding")); enc != "" && !strings.EqualFold(enc, "identity") {
		return r, func() {}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, tunnelCompressMaxBytes+1))
	_ = r.Body.Close()
	if err != nil {
		return nil, nil, err
	}
	out := r.Clone(r.Context())
	if len(raw) >= tunnelCompressMinBytes && len(raw) <= tunnelCompressMaxBytes {
		z := provider.EncodeZstd(raw)
		if len(z)+64 < len(raw) {
			provider.SetBody(out, z)
			out.Header.Del("Content-Length")
			out.Header.Set("Content-Encoding", "zstd")
			return out, func() { provider.LetGo(out) }, nil
		}
	}
	provider.SetBody(out, raw)
	return out, func() { provider.LetGo(out) }, nil
}

type tunnelActivityBody struct {
	io.ReadCloser
	count *atomic.Int64
	once  sync.Once
}

func (b *tunnelActivityBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() { b.count.Add(-1) })
	return err
}
