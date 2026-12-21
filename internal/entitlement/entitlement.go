// Package entitlement implements reRoute's existing device billing protocol.
// Its permission covers reRoute Pro features (starting with encrypted cross-device
// remote tunnel); basic gateway and image/video tools remain free.
package entitlement

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/remocode/reroute/internal/appdir"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	identityService = "com.remocode.reroute.device-identity"
	identityAccount = "device-signing-key-v1"
	cacheFile       = "entitlement-device.json"
	publicKey       = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEB3wjdEXjePPZyAo6RYh19P8uJc8CXYl2Z1htHvUPcmR7PUhJJkRNke5eVRl/tOoppMvsN1McImEBvkR81WuXMA=="
)

// ErrNotCached means this account has no signed subscription status yet.
var ErrNotCached = errors.New("subscription status has not been fetched; refresh your subscription")

// ErrLeaseExpired is returned only after signature and identity checks succeed.
var ErrLeaseExpired = errors.New("signed subscription lease expired; refresh required")

var ErrProRequired = errors.New("sign in with a valid reRoute Pro subscription or trial to use remote tunnel; open Account center to sign in or subscribe")

// ErrVerificationFailed marks a transient failure while checking Pro status
// (such as an offline network or expired access token during refresh), as
// opposed to a confirmed signed-out or non-Pro state.
var ErrVerificationFailed = errors.New("subscription status could not be verified")

type proCheckError struct {
	cause error
}

func (e proCheckError) Error() string { return ErrProRequired.Error() }
func (e proCheckError) Unwrap() []error {
	return []error{ErrProRequired, ErrVerificationFailed, e.cause}
}

func proCheckFailure(err error) error {
	if err == nil || errors.Is(err, remocodeaccount.ErrSignInRequired) || errors.Is(err, remocodeaccount.ErrNotConfigured) {
		return ErrProRequired
	}
	return proCheckError{cause: err}
}

var deviceOnce sync.Once
var deviceService *Service

// Device is shared by every Pro entry point. Account sessions select separate
// device credentials and signed caches; signing out disables them all.
func Device() *Service {
	deviceOnce.Do(func() {
		deviceService = New(filepath.Join(appdir.Config(), "commercial-reroute"), "reroute-development", securestore.File{Dir: filepath.Join(appdir.Config(), "account-private")})
		deviceService.account = remocodeaccount.Desktop()
	})
	return deviceService
}

type accountSession interface {
	LocalSession() (remocodeaccount.Session, error)
	RequireSession(context.Context) (remocodeaccount.Session, error)
}

var ErrAccountChanged = errors.New("the reRoute account changed; retry from Account center")

// Status retains the old service's canUseProxy field on the wire. Only the
// ProActive predicate grants a local Pro permission in this product.
type Status struct {
	DeviceID       string `json:"deviceId"`
	AccountID      string `json:"accountId,omitempty"` // added locally only after the account session check
	Product        string `json:"product,omitempty"`
	Mode           string `json:"mode,omitempty"`
	SandboxAccount bool   `json:"sandboxAccount,omitempty"`
	State          string `json:"state"`
	TrialStartedAt *int64 `json:"trialStartedAt"`
	ExpiresAt      *int64 `json:"expiresAt"`
	CanUseProxy    bool   `json:"canUseProxy"`
	LeaseExpiresAt int64  `json:"leaseExpiresAt"`
}

func (s Status) ProActive(now time.Time) bool {
	return (s.State == "paidActive" || s.State == "trialActive") && s.CanUseProxy && s.ExpiresAt != nil && *s.ExpiresAt > now.Unix() && s.LeaseExpiresAt > now.Unix()
}

type identity struct {
	key    *ecdsa.PrivateKey
	id     string
	public string
}

type storedIdentity struct {
	Version int    `json:"version"`
	Private string `json:"privateKeyPkcs8Base64"`
}

type signedCache struct {
	Version   int    `json:"version"`
	DeviceID  string `json:"deviceId"`
	Payload   string `json:"payloadBase64"`
	Signature string `json:"signatureBase64"`
	CheckedAt int64  `json:"checkedAt"`
}

type Service struct {
	mu              sync.Mutex // serializes billing actions, which may use the network
	identityMu      sync.Mutex // protects credential creation without blocking cache reads on billing
	initialMu       sync.Mutex // coalesces first status reads for an account without a cache
	dir             string
	version         string
	store           securestore.Store
	client          *http.Client
	base            string
	verifyKey       *ecdsa.PublicKey
	now             func() time.Time
	account         accountSession
	identityAccount string
	expectedAccount string
	scopesMu        sync.Mutex
	scopes          map[string]*Service
}

func New(dir, version string, store securestore.Store) *Service {
	der, _ := base64.StdEncoding.DecodeString(publicKey)
	parsed, _ := x509.ParsePKIXPublicKey(der)
	return &Service{dir: dir, version: version, store: store, verifyKey: parsed.(*ecdsa.PublicKey), now: time.Now,
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// scope selects the device key and signed cache belonging to the signed-in
// account. Different accounts never share billing credentials.
func (s *Service) scope(ctx context.Context, refresh bool) (*Service, remocodeaccount.Session, error) {
	if s.account == nil {
		return s, remocodeaccount.Session{}, nil
	}
	session, err := s.account.LocalSession()
	if refresh && errors.Is(err, remocodeaccount.ErrSessionExpired) {
		session, err = s.account.RequireSession(ctx)
	}
	if err != nil || session.AccountID == "" || session.InstallationID == "" {
		if err == nil {
			err = remocodeaccount.ErrSignInRequired
		}
		return nil, remocodeaccount.Session{}, err
	}
	hash := sha256.Sum256([]byte(session.AccountID))
	key := hex.EncodeToString(hash[:])
	s.scopesMu.Lock()
	defer s.scopesMu.Unlock()
	if s.scopes == nil {
		s.scopes = make(map[string]*Service)
	}
	if s.scopes[key] == nil {
		child := New(filepath.Join(s.dir, "accounts", key), s.version, s.store)
		child.identityAccount = identityAccount + ".account." + key
		if _, ok := s.account.(interface {
			Entitlement(context.Context, string, bool) ([]byte, string, error)
		}); ok {
			child.expectedAccount = session.AccountID
		}
		child.client, child.base, child.verifyKey, child.now = s.client, s.base, s.verifyKey, s.now
		s.scopes[key] = child
	}
	return s.scopes[key], session, nil
}

func (s *Service) checkSession(session remocodeaccount.Session) error {
	if s.account == nil {
		return nil
	}
	current, err := s.account.LocalSession()
	if err != nil || current != session {
		return ErrAccountChanged
	}
	return nil
}

// loadIdentity does not replace unreadable credentials. A missing credential is
// created only by an explicit billing action, never by a status poll.
func (s *Service) loadIdentity(create bool) (identity, error) {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	account := s.identityAccount
	if account == "" {
		account = identityAccount
	}
	raw, err := s.store.Read(identityService, account)
	if errors.Is(err, securestore.ErrNotFound) && create {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return identity{}, e
		}
		der, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			return identity{}, e
		}
		raw, e = json.Marshal(storedIdentity{1, base64.StdEncoding.EncodeToString(der)})
		if e != nil {
			return identity{}, e
		}
		if e = s.store.Write(identityService, account, raw); e != nil {
			return identity{}, e
		}
	} else if err != nil {
		return identity{}, err
	}
	var stored storedIdentity
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Version != 1 {
		return identity{}, errors.New("invalid stored device identity")
	}
	der, err := base64.StdEncoding.DecodeString(stored.Private)
	if err != nil {
		return identity{}, errors.New("invalid stored device key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return identity{}, errors.New("invalid stored device key")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return identity{}, errors.New("device key must use P-256")
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return identity{}, err
	}
	hash := sha256.Sum256(spki)
	return identity{key, hex.EncodeToString(hash[:]), base64.StdEncoding.EncodeToString(spki)}, nil
}

// Status fetches an account's signed lease when absent or expired. Cached stays
// local-only so permission checks can read an existing lease without waiting.
func (s *Service) Status(ctx context.Context) (Status, error) {
	status, err := s.Cached()
	if s.account == nil || (!errors.Is(err, ErrNotCached) && !errors.Is(err, ErrLeaseExpired) && !errors.Is(err, remocodeaccount.ErrSessionExpired)) {
		return status, err
	}
	scoped, session, err := s.scope(ctx, true)
	if err != nil {
		return Status{State: "unavailable"}, err
	}
	scoped.initialMu.Lock()
	defer scoped.initialMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Status{State: "unavailable"}, err
	}
	if err := s.checkSession(session); err != nil {
		return Status{State: "unavailable"}, err
	}
	status, err = s.Cached()
	if errors.Is(err, ErrNotCached) || errors.Is(err, ErrLeaseExpired) {
		status, err = s.Refresh(ctx)
	}
	if sessionErr := s.checkSession(session); sessionErr != nil {
		return Status{State: "unavailable"}, sessionErr
	}
	return status, err
}

func (s *Service) Cached() (Status, error) {
	scoped, session, err := s.scope(context.Background(), false)
	if err != nil {
		state := "unavailable"
		if errors.Is(err, remocodeaccount.ErrSignInRequired) {
			state = "signedOut"
		}
		return Status{State: state}, err
	}
	// Cache files are replaced atomically; a valid offline lease never waits
	// for an account page's billing request to complete.
	status, err := scoped.cached()
	status.AccountID = session.AccountID
	if sessionErr := s.checkSession(session); sessionErr != nil {
		return Status{State: "unavailable"}, sessionErr
	}
	return status, err
}

func (s *Service) cached() (Status, error) {
	raw, err := readBounded(filepath.Join(s.dir, cacheFile), 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return Status{State: "unavailable"}, ErrNotCached
	}
	if err != nil {
		return Status{State: "unavailable"}, err
	}
	id, err := s.loadIdentity(false)
	if err != nil {
		return Status{State: "unavailable"}, err
	}
	var cache signedCache
	if err := json.Unmarshal(raw, &cache); err != nil || cache.Version != 1 || cache.CheckedAt < 0 || cache.CheckedAt > s.now().Unix()+60 || cache.DeviceID != id.id {
		return Status{State: "unavailable"}, errors.New("invalid device entitlement cache")
	}
	payload, err := base64.StdEncoding.DecodeString(cache.Payload)
	if err != nil {
		return Status{State: "unavailable"}, errors.New("invalid cached payload")
	}
	return s.verify(payload, cache.Signature, id.id)
}

// RequireRemoteTunnel uses the account-bound Pro entitlement, including an active
// trial, without activating a trial or accepting another account's cached lease.
func (s *Service) RequireRemoteTunnel(ctx context.Context) error {
	return s.RequirePro(ctx)
}

func (s *Service) RequirePro(ctx context.Context) error {
	if s.account != nil {
		scoped, session, err := s.scope(ctx, true)
		if err != nil {
			return proCheckFailure(err)
		}
		status, cacheErr := scoped.cached()
		if cacheErr != nil || !status.ProActive(s.now()) {
			status, err = s.Refresh(ctx)
			if err != nil {
				return proCheckFailure(err)
			}
			if !status.ProActive(s.now()) {
				return ErrProRequired
			}
		}
		if err := s.checkSession(session); err != nil {
			if _, lerr := s.account.LocalSession(); errors.Is(lerr, remocodeaccount.ErrSignInRequired) || errors.Is(lerr, remocodeaccount.ErrNotConfigured) {
				return ErrProRequired
			}
			return proCheckFailure(err)
		}
		return nil
	}
	status, err := s.Cached()
	if err == nil && status.ProActive(s.now()) {
		return nil
	}
	// Never register a new device or activate a trial from a feature request.
	_, identityErr := s.loadIdentity(false)
	if identityErr != nil {
		return ErrProRequired
	}
	status, err = s.Refresh(ctx)
	if err != nil {
		return proCheckFailure(err)
	}
	if !status.ProActive(s.now()) {
		return ErrProRequired
	}
	return nil
}

func (s *Service) verify(payload []byte, signature, device string) (Status, error) {
	invalid := func() (Status, error) {
		return Status{State: "unavailable"}, errors.New("invalid or expired signed entitlement")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || len(sig) != 64 {
		return invalid()
	}
	hash := sha256.Sum256(payload)
	if !ecdsa.Verify(s.verifyKey, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return invalid()
	}
	var status Status
	if err := json.Unmarshal(payload, &status); err != nil || status.DeviceID != device {
		return invalid()
	}
	// Only a server-signed account exception permits sandbox subscriptions.
	if s.expectedAccount != "" && (status.Product != "reroute" || status.AccountID != s.expectedAccount ||
		(status.Mode != "live" && !(status.Mode == "test" && status.SandboxAccount))) {
		return invalid()
	}
	switch status.State {
	case "trialAvailable", "expired", "unavailable":
		if status.CanUseProxy {
			return invalid()
		}
	case "trialActive", "paidActive":
		if !status.CanUseProxy || status.ExpiresAt == nil {
			return invalid()
		}
		if *status.ExpiresAt <= s.now().Unix() {
			return Status{State: "unavailable"}, ErrLeaseExpired
		}
	default:
		// Production never accepts development overrides, even in a signed payload.
		return invalid()
	}
	if status.LeaseExpiresAt <= s.now().Unix() {
		return Status{State: "unavailable"}, ErrLeaseExpired
	}
	return status, nil
}

func canonical(path string, now int64, nonce string, body []byte) []byte {
	hash := sha256.Sum256(body)
	return fmt.Appendf(nil, "POST\n%s\n%d\n%s\n%x", path, now, nonce, hash)
}

func (s *Service) request(ctx context.Context, id identity, resource string, value any) ([]byte, string, error) {
	if s.base == "" {
		return nil, "", errors.New("legacy device billing endpoint is disabled")
	}
	body, err := json.Marshal(value)
	if err != nil {
		return nil, "", err
	}
	path := "/v1/" + resource
	now, nonce := s.now().Unix(), uuid.NewString()
	digest := sha256.Sum256(canonical(path, now, nonce, body))
	r, v, err := ecdsa.Sign(rand.Reader, id.key, digest[:])
	if err != nil {
		return nil, "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	v.FillBytes(sig[32:])
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-remocode-device-id", id.id)
	req.Header.Set("x-remocode-device-public-key", id.public)
	req.Header.Set("x-remocode-device-timestamp", fmt.Sprint(now))
	req.Header.Set("x-remocode-device-nonce", nonce)
	req.Header.Set("x-remocode-device-signature", base64.StdEncoding.EncodeToString(sig))
	req.Header.Set("x-remocode-billing-build", "remocode-billing-environment:live")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", errors.New("billing service could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("billing service returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, "", errors.New("invalid billing response")
	}
	return raw, resp.Header.Get("x-remocode-entitlement-signature"), nil
}

func (s *Service) register(ctx context.Context) (identity, error) {
	id, err := s.loadIdentity(true)
	if err != nil {
		return identity{}, err
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	_, _, err = s.request(ctx, id, "devices/register", map[string]string{"platform": platform, "deviceName": platform, "appVersion": s.version})
	return id, err
}

func (s *Service) persist(ctx context.Context, id identity, resource string, body any) (Status, error) {
	raw, sig, err := s.request(ctx, id, resource, body)
	if err != nil {
		return Status{State: "unavailable"}, err
	}
	status, err := s.verify(raw, sig, id.id)
	if err != nil {
		return status, err
	}
	cache := signedCache{1, id.id, base64.StdEncoding.EncodeToString(raw), sig, s.now().Unix()}
	data, err := json.Marshal(cache)
	if err == nil {
		err = writePrivate(filepath.Join(s.dir, cacheFile), data)
	}
	return status, err
}

func (s *Service) Refresh(ctx context.Context) (Status, error) {
	return s.statusAction(ctx, "entitlements/verify")
}
func (s *Service) ConfirmTrial(ctx context.Context) (Status, error) {
	return s.statusAction(ctx, "trials/confirm")
}
func (s *Service) statusAction(ctx context.Context, action string) (Status, error) {
	if s.account != nil {
		scoped, session, err := s.scope(ctx, true)
		if err != nil {
			return Status{State: "unavailable"}, err
		}
		var status Status
		if account, ok := s.account.(interface {
			Entitlement(context.Context, string, bool) ([]byte, string, error)
		}); ok {
			scoped.mu.Lock()
			id, identityErr := scoped.loadIdentity(true)
			if identityErr != nil {
				err = identityErr
			} else {
				var raw []byte
				var signature string
				raw, signature, err = account.Entitlement(ctx, id.id, action == "trials/confirm")
				if err == nil {
					status, err = scoped.verify(raw, signature, id.id)
				}
				if err == nil {
					cache := signedCache{1, id.id, base64.StdEncoding.EncodeToString(raw), signature, scoped.now().Unix()}
					data, marshalErr := json.Marshal(cache)
					err = marshalErr
					if err == nil {
						err = writePrivate(filepath.Join(scoped.dir, cacheFile), data)
					}
				}
			}
			scoped.mu.Unlock()
		} else {
			status, err = scoped.statusAction(ctx, action)
		}
		status.AccountID = session.AccountID
		if sessionErr := s.checkSession(session); sessionErr != nil {
			return Status{State: "unavailable"}, sessionErr
		}
		return status, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.register(ctx)
	if err != nil {
		return Status{State: "unavailable"}, err
	}
	return s.persist(ctx, id, action, map[string]any{})
}

func (s *Service) BillingURL(ctx context.Context, checkout bool) (string, error) {
	if s.account != nil {
		scoped, session, err := s.scope(ctx, true)
		if err != nil {
			return "", err
		}
		link, err := scoped.BillingURL(ctx, checkout)
		if sessionErr := s.checkSession(session); sessionErr != nil {
			return "", sessionErr
		}
		return link, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := s.register(ctx)
	if err != nil {
		return "", err
	}
	resource, body := "billing/portal-sessions", map[string]string{}
	if checkout {
		resource = "billing/checkout-sessions"
		body["requestId"] = uuid.NewString()
	}
	raw, _, err := s.request(ctx, id, resource, body)
	if err != nil {
		return "", err
	}
	var result struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", errors.New("invalid checkout response")
	}
	u, err := url.Parse(result.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || (u.Host != "checkout.stripe.com" && u.Host != "billing.stripe.com") {
		return "", errors.New("untrusted billing URL")
	}
	return result.URL, nil
}

func readBounded(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if int64(len(b)) > max {
		return nil, errors.New("file exceeds size limit")
	}
	return b, err
}
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".entitlement-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
