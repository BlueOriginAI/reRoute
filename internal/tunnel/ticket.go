package tunnel

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Ticket is a short-lived authorization issued by the control plane to pair one
// Host device and one Client device of the same account on a Relay node.
type Ticket struct {
	Version   int    `json:"v"`
	JTI       string `json:"jti"`
	AccountID string `json:"acct"`
	RoomID    string `json:"room"`
	Role      string `json:"role"` // "host" or "client"
	DeviceID  string `json:"dev"`
	PeerID    string `json:"peer"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

const ticketClockSkewSeconds = 60

// SignTicket encodes t and signs its base64url payload with HMAC-SHA256.
// The wire format is `<base64url(payload)>.<base64url(hmac)>`, matching
// the tunnel control plane signer byte-for-byte.
func SignTicket(secret []byte, t Ticket) (string, error) {
	if len(secret) < 32 {
		return "", errors.New("relay ticket secret must be at least 32 bytes")
	}
	if err := validateTicketFields(t); err != nil {
		return "", err
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sigB64, nil
}

// VerifyTicket validates a signed relay ticket string against secret and now.
func VerifyTicket(secret []byte, raw string, now time.Time) (Ticket, error) {
	if len(secret) < 32 {
		return Ticket{}, errors.New("relay ticket secret is not configured")
	}
	payloadB64, sigB64, ok := strings.Cut(raw, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return Ticket{}, errors.New("malformed relay ticket")
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != sha256.Size {
		return Ticket{}, errors.New("invalid relay ticket signature encoding")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payloadB64))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return Ticket{}, errors.New("invalid relay ticket signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return Ticket{}, errors.New("invalid relay ticket payload encoding")
	}
	var t Ticket
	if err := json.Unmarshal(payload, &t); err != nil {
		return Ticket{}, errors.New("invalid relay ticket JSON")
	}
	if err := validateTicketFields(t); err != nil {
		return Ticket{}, err
	}
	sec := now.Unix()
	if t.ExpiresAt < sec {
		return Ticket{}, errors.New("relay ticket expired")
	}
	if t.IssuedAt > sec+ticketClockSkewSeconds {
		return Ticket{}, errors.New("relay ticket issued in the future")
	}
	return t, nil
}

func validateTicketFields(t Ticket) error {
	if t.Version != 1 {
		return fmt.Errorf("unsupported ticket version %d", t.Version)
	}
	if t.JTI == "" || t.AccountID == "" || t.RoomID == "" || t.DeviceID == "" || t.PeerID == "" {
		return errors.New("relay ticket missing required identifier")
	}
	if t.Role != "host" && t.Role != "client" {
		return fmt.Errorf("invalid ticket role %q", t.Role)
	}
	if t.DeviceID == t.PeerID {
		return errors.New("relay ticket device and peer must differ")
	}
	if t.IssuedAt <= 0 || t.ExpiresAt <= t.IssuedAt {
		return errors.New("invalid relay ticket timestamps")
	}
	return nil
}
