package tunnel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/remocode/reroute/internal/securestore"
)

const (
	identityService       = "com.remocode.reroute.tunnel-identity"
	identityAccountPrefix = "tunnel-device-key-v1."
)

// Identity holds this desktop installation's persistent ECDSA P-256 device
// keypair for a single Remocode account, used for mTLS 1.3 peer pinning.
type Identity struct {
	Key             *ecdsa.PrivateKey
	DeviceID        string // 64 lowercase hex chars: sha256(PublicKeySPKI)
	PublicKeySPKI   []byte // DER-encoded SubjectPublicKeyInfo
	PublicKeyBase64 string
}

type storedIdentity struct {
	Version int    `json:"version"`
	Private string `json:"privateKeyPkcs8Base64"`
}

func identityAccountKey(accountID string) string {
	sum := sha256.Sum256([]byte(accountID))
	return identityAccountPrefix + hex.EncodeToString(sum[:])
}

// LoadOrCreateIdentity loads the P-256 keypair bound to accountID, generating
// and persisting one if absent. Corrupted credentials return an error instead of
// silently rotating the device key.
func LoadOrCreateIdentity(store securestore.Store, accountID string) (Identity, error) {
	if store == nil {
		return Identity{}, errors.New("device identity store is required")
	}
	if strings.TrimSpace(accountID) == "" {
		return Identity{}, errors.New("account id is required for tunnel identity")
	}
	acct := identityAccountKey(accountID)
	raw, err := store.Read(identityService, acct)
	if errors.Is(err, securestore.ErrNotFound) {
		key, genErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if genErr != nil {
			return Identity{}, genErr
		}
		der, marErr := x509.MarshalPKCS8PrivateKey(key)
		if marErr != nil {
			return Identity{}, marErr
		}
		raw, marErr = json.Marshal(storedIdentity{
			Version: 1,
			Private: base64.StdEncoding.EncodeToString(der),
		})
		if marErr != nil {
			return Identity{}, marErr
		}
		if writeErr := store.Write(identityService, acct, raw); writeErr != nil {
			return Identity{}, writeErr
		}
	} else if err != nil {
		return Identity{}, err
	}

	var stored storedIdentity
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Version != 1 {
		return Identity{}, errors.New("invalid stored tunnel identity")
	}
	der, err := base64.StdEncoding.DecodeString(stored.Private)
	if err != nil {
		return Identity{}, errors.New("invalid stored tunnel key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return Identity{}, errors.New("invalid stored tunnel key")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return Identity{}, errors.New("tunnel device key must use P-256")
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return Identity{}, err
	}
	hash := sha256.Sum256(spki)
	return Identity{
		Key:             key,
		DeviceID:        hex.EncodeToString(hash[:]),
		PublicKeySPKI:   spki,
		PublicKeyBase64: base64.StdEncoding.EncodeToString(spki),
	}, nil
}

// DecodePublicKey decodes a base64 SPKI public key received from the control
// plane and returns both the DER SPKI bytes and its expected 64-hex DeviceID.
func DecodePublicKey(b64 string) (spki []byte, deviceID string, err error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) == 0 {
		return nil, "", errors.New("invalid peer public key encoding")
	}
	pub, err := x509.ParsePKIXPublicKey(raw)
	if err != nil {
		return nil, "", errors.New("invalid peer SPKI public key")
	}
	if _, ok := pub.(*ecdsa.PublicKey); !ok {
		return nil, "", errors.New("peer public key must be ECDSA")
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}

// MakeTLSCert creates an ephemeral self-signed X.509 certificate wrapping id.Key.
// Authentication relies on TLS 1.3 handshake proof-of-possession combined with
// SPKI pinning via pinSPKI, never CA chains or hostnames.
func MakeTLSCert(id Identity) (tls.Certificate, error) {
	if id.Key == nil {
		return tls.Certificate{}, errors.New("missing device private key")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &id.Key.PublicKey, id.Key)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  id.Key,
		Leaf:        leaf,
	}, nil
}

// ClientTLSConfig builds a mutual TLS 1.3 client configuration pinned to the
// Host's SPKI public key.
func ClientTLSConfig(id Identity, expectedHostSPKI []byte) (*tls.Config, error) {
	if len(expectedHostSPKI) == 0 {
		return nil, errors.New("expected host public key is required")
	}
	cert, err := MakeTLSCert(id)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		MaxVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{cert},
		InsecureSkipVerify:    true, // TLS 1.3 CertificateVerify still proves key possession; identity is pinned in VerifyPeerCertificate.
		VerifyPeerCertificate: pinSPKI(expectedHostSPKI),
	}, nil
}

// ServerTLSConfig builds a mutual TLS 1.3 server configuration pinned to the
// Client's SPKI public key.
func ServerTLSConfig(id Identity, expectedClientSPKI []byte) (*tls.Config, error) {
	if len(expectedClientSPKI) == 0 {
		return nil, errors.New("expected client public key is required")
	}
	cert, err := MakeTLSCert(id)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		MaxVersion:            tls.VersionTLS13,
		ClientAuth:            tls.RequireAnyClientCert,
		Certificates:          []tls.Certificate{cert},
		VerifyPeerCertificate: pinSPKI(expectedClientSPKI),
	}, nil
}

func pinSPKI(expected []byte) func([][]byte, [][]*x509.Certificate) error {
	pinned := append([]byte(nil), expected...)
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return errors.New("peer presented no TLS certificate")
		}
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return errors.New("invalid peer TLS certificate")
		}
		if subtle.ConstantTimeCompare(cert.RawSubjectPublicKeyInfo, pinned) != 1 {
			return errors.New("peer certificate public key does not match pinned device key")
		}
		return nil
	}
}
