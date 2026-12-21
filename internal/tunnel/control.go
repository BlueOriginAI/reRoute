package tunnel

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/remocode/reroute/internal/remocodeaccount"
)

// DefaultControlURL is the production Cloudflare Worker + DO tunnel control plane.
const DefaultControlURL = "https://reroute.remocode.cc"

// DeviceInfo describes one registered device in the signed-in account.
type DeviceInfo struct {
	DeviceID       string `json:"deviceId"`
	InstallationID string `json:"installationId,omitempty"`
	Name           string `json:"name"`
	Platform       string `json:"platform"`
	PublicKey      string `json:"publicKey"`
	HostEnabled    bool   `json:"hostEnabled"`
	Online         bool   `json:"online"`
	LastSeenAt     int64  `json:"lastSeenAt"`
	CreatedAt      int64  `json:"createdAt"`
}

// DevicesResponse is returned by GET /v1/tunnel/devices and POST /v1/tunnel/devices.
type DevicesResponse struct {
	Devices    []DeviceInfo `json:"devices"`
	MaxDevices int          `json:"maxDevices"`
}

// RegisterDeviceRequest registers or updates the current desktop installation.
type RegisterDeviceRequest struct {
	DeviceID    string `json:"deviceId"`
	Name        string `json:"name"`
	Platform    string `json:"platform"`
	PublicKey   string `json:"publicKey"`
	HostEnabled bool   `json:"hostEnabled"`
	Challenge   string `json:"challenge,omitempty"`
	Signature   string `json:"signature,omitempty"`
}

// SessionGrant is returned to the Client by POST /v1/tunnel/sessions.
type SessionGrant struct {
	RoomID           string `json:"roomId"`
	RelayURL         string `json:"relayUrl"`
	FallbackRelayURL string `json:"fallbackRelayUrl,omitempty"`
	Ticket           string `json:"ticket"`
	HostDeviceID     string `json:"hostDeviceId"`
	HostName         string `json:"hostName"`
	HostPublicKey    string `json:"hostPublicKey"`
	ExpiresAt        int64  `json:"expiresAt"`
}

// PairRequest is pushed to a Host over its control-plane WebSocket.
type PairRequest struct {
	RoomID          string `json:"roomId"`
	RelayURL        string `json:"relayUrl"`
	Ticket          string `json:"ticket"`
	ClientDeviceID  string `json:"clientDeviceId"`
	ClientName      string `json:"clientName"`
	ClientPublicKey string `json:"clientPublicKey"`
	ExpiresAt       int64  `json:"expiresAt"`
}

// ControlClient talks to the tunnel control plane worker.
type ControlClient struct {
	base string
	http *http.Client
}

// ResolveControlURL returns REROUTE_TUNNEL_URL if set, else DefaultControlURL.
func ResolveControlURL() string {
	if v := strings.TrimSpace(os.Getenv("REROUTE_TUNNEL_URL")); v != "" {
		return v
	}
	return DefaultControlURL
}

// NewControlClient constructs a ControlClient validating base URL scheme/host.
func NewControlClient(base string) (*ControlClient, error) {
	if base == "" {
		base = ResolveControlURL()
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "https" && !isLoopbackHost(u.Hostname())) {
		return nil, errors.New("tunnel control URL must use https")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, errors.New("unsupported tunnel control URL scheme")
	}
	return &ControlClient{
		base: strings.TrimRight(u.String(), "/"),
		http: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func isLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

type controlError struct {
	Challenge string
	Status    int
	Code      string
	Message   string
}

func (e *controlError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("tunnel control returned HTTP %d", e.Status)
}

func (c *ControlClient) doJSON(ctx context.Context, method, path, token string, input, out any) error {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("tunnel service unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil || len(raw) > 256<<10 {
		return errors.New("invalid tunnel control response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errBody struct {
			Error struct {
				Challenge string `json:"challenge"`
				Code      string `json:"code"`
				Message   string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &errBody)
		return &controlError{
			Status:    resp.StatusCode,
			Code:      errBody.Error.Code,
			Challenge: errBody.Error.Challenge,
			Message:   errBody.Error.Message,
		}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.New("invalid tunnel control JSON")
		}
	}
	return nil
}

func (c *ControlClient) registerDevice(ctx context.Context, token string, sess remocodeaccount.Session, id Identity, req RegisterDeviceRequest) (DevicesResponse, error) {
	var out DevicesResponse
	err := c.doJSON(ctx, http.MethodPost, "/v1/tunnel/devices", token, req, &out)
	var denied *controlError
	if !errors.As(err, &denied) || denied.Status != http.StatusForbidden || denied.Code != "DEVICE_IDENTITY" || len(denied.Challenge) != 36 {
		return out, err
	}
	if id.Key == nil || id.DeviceID != req.DeviceID || sess.InstallationID == "" || sess.AccountID == "" {
		return out, err
	}
	req.Challenge = denied.Challenge
	message := strings.Join([]string{"reroute-device-rebind-v1", sess.AccountID, req.DeviceID, sess.InstallationID, req.Challenge}, "\n")
	digest := sha256.Sum256([]byte(message))
	r, s, err := ecdsa.Sign(rand.Reader, id.Key, digest[:])
	if err != nil {
		return out, err
	}
	// Web Crypto uses the fixed-width IEEE P1363 r || s representation.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	req.Signature = base64.StdEncoding.EncodeToString(sig)
	err = c.doJSON(ctx, http.MethodPost, "/v1/tunnel/devices", token, req, &out)
	return out, err
}

// Each HTTP call has its own timeout, within the caller's overall deadline.
func (c *ControlClient) refreshDevice(ctx context.Context, token string, sess remocodeaccount.Session, id Identity, req RegisterDeviceRequest) (DevicesResponse, error) {
	resp, err := c.registerDevice(ctx, token, sess, id, req)
	if err == nil || ctx.Err() != nil {
		return resp, err
	}
	list, listErr := c.ListDevices(ctx, token)
	if listErr != nil {
		return DevicesResponse{}, err
	}
	// A lost response can hide a completed registration. Explicit server errors
	// (including device limits) still accompany the list so the user can act.
	var transportErr *url.Error
	if sess.InstallationID != "" && errors.As(err, &transportErr) {
		for _, device := range list.Devices {
			if device.InstallationID == sess.InstallationID && device.DeviceID == req.DeviceID &&
				device.PublicKey == req.PublicKey && device.Name == req.Name &&
				device.Platform == req.Platform && device.HostEnabled == req.HostEnabled {
				return list, nil
			}
		}
	}
	return list, err
}

func (c *ControlClient) ListDevices(ctx context.Context, token string) (DevicesResponse, error) {
	var out DevicesResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/tunnel/devices", token, nil, &out)
	return out, err
}

func (c *ControlClient) DeleteDevice(ctx context.Context, token, deviceID string) (DevicesResponse, error) {
	var out DevicesResponse
	err := c.doJSON(ctx, http.MethodDelete, "/v1/tunnel/devices/"+url.PathEscape(deviceID), token, nil, &out)
	return out, err
}

func (c *ControlClient) CreateSession(ctx context.Context, token, clientDeviceID, hostDeviceID string) (SessionGrant, error) {
	var out SessionGrant
	err := c.doJSON(ctx, http.MethodPost, "/v1/tunnel/sessions", token, map[string]string{
		"clientDeviceId": clientDeviceID,
		"hostDeviceId":   hostDeviceID,
	}, &out)
	return out, err
}

func (c *ControlClient) ConnectWS(ctx context.Context, token, deviceID string) (*websocket.Conn, error) {
	u, err := url.Parse(c.base)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/v1/tunnel/connect"
	q := u.Query()
	q.Set("deviceId", deviceID)
	u.RawQuery = q.Encode()

	ws, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": {"Bearer " + token},
		},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(256 << 10)
	return ws, nil
}
