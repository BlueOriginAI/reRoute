package acctswitch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const registryFileName = "acctswitch.json"

// AccountRecord stores non-secret display metadata for a saved account.
// Tokens and cookies are never stored here; they live exclusively in Vault.
type AccountRecord struct {
	ID          string    `json:"id"`
	Provider    Provider  `json:"provider"`
	Email       string    `json:"email,omitempty"`
	Name        string    `json:"name,omitempty"`
	Workspace   string    `json:"workspace,omitempty"`
	Plan        string    `json:"plan,omitempty"`
	NeedsReauth bool      `json:"needsReauth,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	AddedAt     time.Time `json:"addedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RegistryData is the on-disk JSON schema for acctswitch.json.
type RegistryData struct {
	Version             int                   `json:"version"`
	Accounts            []AccountRecord       `json:"accounts"`
	RemovedFingerprints map[Provider][]string `json:"removedFingerprints,omitempty"`
}

// Registry manages atomic persistence of account metadata.
type Registry struct {
	path string
}

// NewRegistry creates a Registry rooted at dir (e.g. appdir.ConfigDir()).
func NewRegistry(dir string) *Registry {
	return &Registry{path: filepath.Join(dir, registryFileName)}
}

// Fingerprint computes a stable SHA-256 hex digest of a credential payload
// so removed accounts are not automatically re-adopted until the live session changes.
func Fingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Load reads acctswitch.json. A missing file returns an empty registry; a parse
// error returns an error rather than silently treating the registry as empty.
func (r *Registry) Load() (*RegistryData, error) {
	b, err := os.ReadFile(r.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &RegistryData{
				Version:             1,
				Accounts:            []AccountRecord{},
				RemovedFingerprints: map[Provider][]string{},
			}, nil
		}
		return nil, err
	}
	var data RegistryData
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, fmt.Errorf("parse %s: %w", registryFileName, err)
	}
	if data.Version == 0 {
		data.Version = 1
	}
	if data.Accounts == nil {
		data.Accounts = []AccountRecord{}
	}
	if data.RemovedFingerprints == nil {
		data.RemovedFingerprints = map[Provider][]string{}
	}
	return &data, nil
}

// Save atomically writes acctswitch.json via a temp file + sync + rename.
func (r *Registry) Save(data *RegistryData) error {
	if data == nil {
		return fmt.Errorf("nil registry data")
	}
	data.Version = 1
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writePrivateFileAtomic(r.path, b)
}

// Upsert inserts or updates an account record and clears any matching removed
// fingerprint so an explicitly re-added account stays visible.
func (d *RegistryData) Upsert(rec AccountRecord) {
	now := time.Now().UTC()
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = now
	}
	if rec.Fingerprint != "" && d.RemovedFingerprints != nil {
		list := d.RemovedFingerprints[rec.Provider]
		kept := list[:0]
		for _, fp := range list {
			if fp != rec.Fingerprint {
				kept = append(kept, fp)
			}
		}
		d.RemovedFingerprints[rec.Provider] = kept
	}
	for i := range d.Accounts {
		if d.Accounts[i].Provider == rec.Provider && d.Accounts[i].ID == rec.ID {
			if rec.AddedAt.IsZero() {
				rec.AddedAt = d.Accounts[i].AddedAt
			}
			d.Accounts[i] = rec
			return
		}
	}
	if rec.AddedAt.IsZero() {
		rec.AddedAt = now
	}
	d.Accounts = append(d.Accounts, rec)
}

// Remove deletes an account record and records its fingerprint so the live
// session is not immediately re-adopted.
func (d *RegistryData) Remove(p Provider, id string) (AccountRecord, bool) {
	for i, rec := range d.Accounts {
		if rec.Provider == p && rec.ID == id {
			d.Accounts = append(d.Accounts[:i], d.Accounts[i+1:]...)
			if rec.Fingerprint != "" {
				if d.RemovedFingerprints == nil {
					d.RemovedFingerprints = map[Provider][]string{}
				}
				if !d.IsRemovedFingerprint(p, rec.Fingerprint) {
					d.RemovedFingerprints[p] = append(d.RemovedFingerprints[p], rec.Fingerprint)
				}
			}
			return rec, true
		}
	}
	return AccountRecord{}, false
}

// IsRemovedFingerprint reports whether fp was explicitly removed by the user.
func (d *RegistryData) IsRemovedFingerprint(p Provider, fp string) bool {
	if fp == "" || d.RemovedFingerprints == nil {
		return false
	}
	for _, existing := range d.RemovedFingerprints[p] {
		if existing == fp {
			return true
		}
	}
	return false
}

// Find returns a copy of the account record if present.
func (d *RegistryData) Find(p Provider, id string) (AccountRecord, bool) {
	for _, rec := range d.Accounts {
		if rec.Provider == p && rec.ID == id {
			return rec, true
		}
	}
	return AccountRecord{}, false
}

// VaultKey returns the unique Vault storage key for an account.
func VaultKey(p Provider, id string) string {
	return string(p) + ":" + id
}

// writePrivateFileAtomic writes data to path with mode 0600 using temp + fsync + rename.
func writePrivateFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".acctswitch-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
