package gateway

import (
	"bytes"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestTunnelOutboundActivityCountsOnlyModelRequests(t *testing.T) {
	addr := "127.0.0.1:23901"
	count, stop := TrackTunnelEndpoint(addr)
	defer stop()
	transport := tunnelActivityTransport{roundTripFunc(func(r *http.Request) (*http.Response, error) { return httptest.NewRecorder().Result(), nil })}
	for _, tc := range []struct {
		method, path string
		active       int64
	}{{"POST", "/v1/messages", 1}, {"GET", "/v1/models", 0}, {"POST", "/v1/reroute/quotas/refresh", 0}} {
		r := httptest.NewRequest(tc.method, "http://"+addr+tc.path, nil)
		resp, err := transport.RoundTrip(r)
		if err != nil || count.Load() != tc.active {
			t.Fatalf("%s: %d, %v", tc.path, count.Load(), err)
		}
		resp.Body.Close()
		if count.Load() != 0 {
			t.Fatal("finished request still active")
		}
	}
}

func TestTunnelTransportCompressesLargePostBodies(t *testing.T) {
	addr := "127.0.0.1:23902"
	count, stop := TrackTunnelEndpoint(addr)
	defer stop()

	var (
		gotEncoding string
		gotLength   int64
		gotWire     []byte
		gotBody     []byte
	)
	transport := tunnelActivityTransport{roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotEncoding = r.Header.Get("Content-Encoding")
		gotLength = r.ContentLength
		var err error
		gotWire, err = io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if r.GetBody != nil {
			gb, err := r.GetBody()
			if err != nil {
				return nil, err
			}
			gotBody, err = io.ReadAll(gb)
			_ = gb.Close()
			if err != nil {
				return nil, err
			}
		} else {
			gotBody = nil
		}
		return httptest.NewRecorder().Result(), nil
	})}

	// 1. Large repetitive JSON POST (>= 4 KiB) is zstd-compressed with working GetBody,
	//    and accepted by gateway's decodedBody end-to-end.
	large := []byte(`{"model":"m","messages":[{"role":"user","content":"` + strings.Repeat("tunnel context block ", 3200) + `"}]}`)
	req := httptest.NewRequest(http.MethodPost, "http://"+addr+"/v1/messages", bytes.NewReader(large))
	req.ContentLength = int64(len(large))
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("large RoundTrip: %v", err)
	}
	resp.Body.Close()
	if count.Load() != 0 {
		t.Fatalf("active count after large close = %d, want 0", count.Load())
	}
	if gotEncoding != "zstd" {
		t.Fatalf("Content-Encoding = %q, want zstd", gotEncoding)
	}
	if gotLength <= 0 || gotLength != int64(len(gotWire)) || len(gotWire) >= len(large)/4 {
		t.Fatalf("wire length = %d (ContentLength=%d), raw=%d; want <25%%", len(gotWire), gotLength, len(large))
	}
	if !bytes.Equal(gotWire, gotBody) {
		t.Fatal("GetBody did not match compressed wire bytes")
	}
	dec, err := zstd.NewReader(bytes.NewReader(gotWire))
	if err != nil {
		t.Fatalf("zstd.NewReader: %v", err)
	}
	plain, err := io.ReadAll(dec)
	dec.Close()
	if err != nil || !bytes.Equal(plain, large) {
		t.Fatalf("decoded mismatch: err=%v len=%d want=%d", err, len(plain), len(large))
	}
	// Verify gateway's request body decoder accepts the exact forwarded request.
	checkReq := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(gotWire))
	checkReq.Header.Set("Content-Encoding", gotEncoding)
	checkReq.ContentLength = gotLength
	gwDec, status, err := readBoundedRequestBody(httptest.NewRecorder(), checkReq, requestLimits{})
	if err != nil || status != 0 || !bytes.Equal(gwDec, large) {
		t.Fatalf("gateway decodedBody failed: status=%d err=%v len=%d", status, err, len(gwDec))
	}

	// 2. Small POST (< 4 KiB) is left uncompressed.
	small := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	reqSmall := httptest.NewRequest(http.MethodPost, "http://"+addr+"/v1/messages", bytes.NewReader(small))
	reqSmall.ContentLength = int64(len(small))
	resp, err = transport.RoundTrip(reqSmall)
	if err != nil {
		t.Fatalf("small RoundTrip: %v", err)
	}
	resp.Body.Close()
	if gotEncoding != "" || !bytes.Equal(gotWire, small) {
		t.Fatalf("small body modified: enc=%q len=%d", gotEncoding, len(gotWire))
	}

	// 3. Already-encoded POST keeps its Content-Encoding untouched.
	reqGzip := httptest.NewRequest(http.MethodPost, "http://"+addr+"/v1/messages", bytes.NewReader(large))
	reqGzip.ContentLength = int64(len(large))
	reqGzip.Header.Set("Content-Encoding", "gzip")
	resp, err = transport.RoundTrip(reqGzip)
	if err != nil {
		t.Fatalf("gzip RoundTrip: %v", err)
	}
	resp.Body.Close()
	if gotEncoding != "gzip" || !bytes.Equal(gotWire, large) {
		t.Fatalf("gzip body re-encoded: enc=%q len=%d", gotEncoding, len(gotWire))
	}

	// 4. Incompressible random payload (>= 4 KiB) is sent uncompressed with exact bytes.
	randPayload := make([]byte, 16<<10)
	if _, err := rand.Read(randPayload); err != nil {
		t.Fatal(err)
	}
	reqRand := httptest.NewRequest(http.MethodPost, "http://"+addr+"/v1/messages", bytes.NewReader(randPayload))
	reqRand.ContentLength = int64(len(randPayload))
	resp, err = transport.RoundTrip(reqRand)
	if err != nil {
		t.Fatalf("random RoundTrip: %v", err)
	}
	resp.Body.Close()
	if gotEncoding != "" || !bytes.Equal(gotWire, randPayload) {
		t.Fatalf("incompressible payload compressed or altered: enc=%q len=%d", gotEncoding, len(gotWire))
	}
}
