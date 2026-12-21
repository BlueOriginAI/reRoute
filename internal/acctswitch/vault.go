package acctswitch

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/remocode/reroute/internal/securestore"
)

const (
	// VaultService is the OS credential store service name for saved multi-account
	// session bundles. Kept separate from reRoute's gateway and cloud sync entries.
	VaultService = "reroute.acctswitch"

	// maxChunkBytes stays comfortably below Windows Credential Manager's 2560-byte
	// blob limit while remaining fast on macOS Keychain.
	maxChunkBytes = 1800
)

type chunkIndex struct {
	Gen    string `json:"gen"`
	Chunks int    `json:"chunks"`
}

// Vault stores and retrieves account credential bundles in the OS credential store.
// Large bundles are split into bounded chunks and published atomically via a
// generation index so a partial write never corrupts the previous generation.
type Vault struct {
	store   securestore.Store
	service string
}

// NewVault constructs a Vault backed by store (defaults to OS keychain store).
func NewVault(store securestore.Store) *Vault {
	if store == nil {
		store = defaultSecretStore()
	}
	return &Vault{store: store, service: VaultService}
}

func (v *Vault) indexKey(key string) string {
	return key + ":idx"
}

func (v *Vault) chunkKey(key, gen string, i int) string {
	return fmt.Sprintf("%s:%s:%d", key, gen, i)
}

func newGeneration() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Write stores payload under key using chunked generation-indexed writes.
// Previous generation chunks are cleaned up only after the new index is committed.
func (v *Vault) Write(key string, payload []byte) error {
	if key == "" {
		return fmt.Errorf("empty vault key")
	}
	var prev *chunkIndex
	if raw, err := v.store.Read(v.service, v.indexKey(key)); err == nil {
		var idx chunkIndex
		if json.Unmarshal(raw, &idx) == nil && idx.Gen != "" && idx.Chunks > 0 {
			prev = &idx
		}
	}

	encoded := base64.StdEncoding.EncodeToString(payload)
	gen, err := newGeneration()
	if err != nil {
		return err
	}

	chunks := (len(encoded) + maxChunkBytes - 1) / maxChunkBytes
	if chunks == 0 {
		chunks = 1
	}

	written := 0
	cleanupNew := func() {
		for i := 0; i < written; i++ {
			_ = v.store.Delete(v.service, v.chunkKey(key, gen, i))
		}
	}

	for i := 0; i < chunks; i++ {
		start := i * maxChunkBytes
		end := start + maxChunkBytes
		if end > len(encoded) {
			end = len(encoded)
		}
		if err := v.store.Write(v.service, v.chunkKey(key, gen, i), []byte(encoded[start:end])); err != nil {
			cleanupNew()
			return fmt.Errorf("vault chunk %d write: %w", i, err)
		}
		written++
	}

	idxBytes, err := json.Marshal(chunkIndex{Gen: gen, Chunks: chunks})
	if err != nil {
		cleanupNew()
		return err
	}
	if err := v.store.Write(v.service, v.indexKey(key), idxBytes); err != nil {
		cleanupNew()
		return fmt.Errorf("vault index write: %w", err)
	}

	if prev != nil && prev.Gen != gen {
		for i := 0; i < prev.Chunks; i++ {
			_ = v.store.Delete(v.service, v.chunkKey(key, prev.Gen, i))
		}
	}
	return nil
}

// Read retrieves the payload stored under key.
func (v *Vault) Read(key string) ([]byte, error) {
	if key == "" {
		return nil, fmt.Errorf("empty vault key")
	}
	rawIdx, err := v.store.Read(v.service, v.indexKey(key))
	if err != nil {
		if errors.Is(err, securestore.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var idx chunkIndex
	if err := json.Unmarshal(rawIdx, &idx); err != nil || idx.Gen == "" || idx.Chunks <= 0 {
		return nil, fmt.Errorf("corrupt vault index for %s", key)
	}
	var buf []byte
	for i := 0; i < idx.Chunks; i++ {
		part, err := v.store.Read(v.service, v.chunkKey(key, idx.Gen, i))
		if err != nil {
			return nil, fmt.Errorf("vault chunk %d read: %w", i, err)
		}
		buf = append(buf, part...)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(buf))
	if err != nil {
		return nil, fmt.Errorf("vault payload decode: %w", err)
	}
	return decoded, nil
}

// Delete removes the index and all chunks for key.
func (v *Vault) Delete(key string) error {
	if key == "" {
		return nil
	}
	var idx chunkIndex
	if rawIdx, err := v.store.Read(v.service, v.indexKey(key)); err == nil {
		_ = json.Unmarshal(rawIdx, &idx)
	}
	if err := v.store.Delete(v.service, v.indexKey(key)); err != nil && !errors.Is(err, securestore.ErrNotFound) {
		return err
	}
	for i := 0; i < idx.Chunks; i++ {
		_ = v.store.Delete(v.service, v.chunkKey(key, idx.Gen, i))
	}
	return nil
}

// Store exposes the underlying securestore.Store for reading/writing native
// client keychain entries (e.g. Antigravity, Codex, Claude Code).
func (v *Vault) Store() securestore.Store {
	return v.store
}
