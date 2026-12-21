package provider

import (
	"errors"
	"fmt"
	"slices"
)

// StoredProviderSnapshot returns the exact saved provider, or nil if absent.
// The returned value contains secrets and must be handled accordingly.
func StoredProviderSnapshot(id string) (*Provider, error) {
	f, err := read()
	if err != nil {
		return nil, err
	}
	for i := range f.Providers {
		if f.Providers[i].ID == id {
			return &f.Providers[i], nil
		}
	}
	return nil, nil
}

// ConditionalProvider replaces or deletes one stored provider's configuration
// if it still matches expected. Keys are independent records: they are ignored
// when comparing snapshots and preserved on replacement, and a provider with
// keys cannot be deleted. A new provider is created without keys. A nil
// expected means absent; a nil replacement deletes. Snapshots can contain
// secrets and must not be logged or sent unencrypted. A conflicting edit,
// creation or deletion returns ErrConcurrentChange.
func ConditionalProvider(id string, expected, replacement *Provider) error {
	if id == "" || id != Slug(id) || id == "reroute" {
		return fmt.Errorf("invalid provider id %q", id)
	}
	if expected != nil && expected.ID != id || replacement != nil && replacement.ID != id {
		return errors.New("provider snapshot has a different id")
	}
	for attempt := 0; attempt < 16; attempt++ {
		f, err := read()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(f.Providers, func(p Provider) bool { return p.ID == id })
		if (i < 0) != (expected == nil) || i >= 0 && !sameStored(withoutStoredKeys(f.Providers[i]), withoutStoredKeys(*expected)) {
			return ErrConcurrentChange
		}
		if replacement == nil {
			if i < 0 {
				return nil
			}
			if f.Providers[i].Key != "" || len(f.Providers[i].Keys) != 0 {
				return ErrConcurrentChange
			}
			f.Providers = slices.Delete(f.Providers, i, i+1)
		} else {
			p := withoutStoredKeys(*replacement)
			p.IconURL = ""
			if i < 0 {
				f.Providers = append(f.Providers, p)
			} else {
				local := f.Providers[i]
				p.Key, p.KeyName, p.KeyProtocol, p.KeyWeight, p.Keys = local.Key, local.KeyName, local.KeyProtocol, local.KeyWeight, local.Keys
				f.Providers[i] = p
			}
		}
		if err := store(f); !errors.Is(err, ErrConcurrentChange) {
			return err
		}
	}
	return ErrConcurrentChange
}

func withoutStoredKeys(p Provider) Provider {
	p.Key, p.KeyName, p.KeyProtocol, p.KeyWeight, p.Keys = "", "", "", 0, nil
	return p
}

// StoredKey is a key and whether it was the provider's primary key when
// read. Its Key field is a secret. The primary key is always on.
type StoredKey struct {
	Account KeyAccount
	Primary bool
}

// StoredKeySnapshot returns a saved key, including its primary status, or nil
// when absent. Duplicate values cannot be addressed safely and cause a conflict.
func StoredKeySnapshot(id, key string) (*StoredKey, error) {
	if key == "" {
		return nil, errors.New("empty key")
	}
	p, err := StoredProviderSnapshot(id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrConcurrentChange
	}
	_, value, found, duplicate := storedKey(p, key)
	if duplicate {
		return nil, ErrConcurrentChange
	}
	if !found {
		return nil, nil
	}
	return &value, nil
}

// ConditionalKey changes a single key identified by its full value. A nil
// expected requires that key to be absent; a nil replacement deletes it.
// The primary status is part of the comparison, so a local primary switch
// conflicts instead of being undone. A new key becomes primary only if none
// exists. Deleting the primary promotes the first enabled remaining key;
// if other keys exist but none is enabled, the deletion is refused. Deleting
// the final key leaves no primary. Other keys are preserved.
// The provider must already exist. Key values must not be logged.
func ConditionalKey(id, key string, expected *StoredKey, replacement *KeyAccount) error {
	if key == "" || expected != nil && expected.Account.Key != key {
		return errors.New("invalid key snapshot")
	}
	if replacement != nil {
		if replacement.Key != key {
			return errors.New("replacement must keep the same key value")
		}
		if err := keyProtocolOK(replacement.Protocol); err != nil {
			return err
		}
		if replacement.Weight < 0 || replacement.Weight > MaxKeyWeight {
			return errors.New("invalid key weight")
		}
	}
	for attempt := 0; attempt < 16; attempt++ {
		f, err := read()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(f.Providers, func(p Provider) bool { return p.ID == id })
		if i < 0 {
			return ErrConcurrentChange
		}
		p := &f.Providers[i]
		index, current, found, duplicate := storedKey(p, key)
		if duplicate || found != (expected != nil) || found && current != *expected {
			return ErrConcurrentChange
		}
		if replacement != nil && replacement.Key != key {
			_, _, exists, dup := storedKey(p, replacement.Key)
			if exists || dup {
				return ErrConcurrentChange
			}
		}
		switch {
		case !found && replacement == nil:
			return nil
		case !found:
			if p.Key == "" && !replacement.Off {
				p.setFirst(*replacement)
			} else {
				p.Keys = append(p.Keys, *replacement)
			}
		case index >= 0 && replacement == nil:
			p.Keys = slices.Delete(p.Keys, index, index+1)
		case index >= 0:
			p.Keys[index] = *replacement
		case replacement == nil:
			next := slices.IndexFunc(p.Keys, func(k KeyAccount) bool { return !k.Off && k.Key != "" })
			if next < 0 && len(p.Keys) != 0 {
				return errors.New("cannot remove the primary key while all remaining keys are off")
			}
			p.setFirst(KeyAccount{})
			if next >= 0 {
				p.setFirst(p.Keys[next])
				p.Keys = slices.Delete(p.Keys, next, next+1)
			}
		default:
			if replacement.Off {
				return errors.New("primary key cannot be off")
			}
			p.setFirst(*replacement)
		}
		if err := store(f); !errors.Is(err, ErrConcurrentChange) {
			return err
		}
	}
	return ErrConcurrentChange
}

func storedKey(p *Provider, key string) (int, StoredKey, bool, bool) {
	index, count := 0, 0
	var result StoredKey
	if p.Key == key {
		index, count, result = -1, 1, StoredKey{Account: p.first(), Primary: true}
	}
	for i, k := range p.Keys {
		if k.Key == key {
			index, count, result = i, count+1, StoredKey{Account: k}
		}
	}
	return index, result, count > 0, count > 1
}

// ConditionalProviderSnapshot atomically compares and replaces a complete saved
// provider, including its keys. Batch rollback uses this to undo only its own
// exact writes; unrelated providers and concurrent edits are preserved.
func ConditionalProviderSnapshot(id string, expected, replacement *Provider) error {
	if id == "" || id != Slug(id) || id == "reroute" || expected != nil && expected.ID != id || replacement != nil && replacement.ID != id {
		return errors.New("invalid provider snapshot identity")
	}
	if replacement != nil {
		seen := map[string]bool{}
		keys := append([]KeyAccount{{Key: replacement.Key, Protocol: replacement.KeyProtocol, Weight: replacement.KeyWeight}}, replacement.Keys...)
		for _, k := range keys {
			if k.Key == "" {
				continue
			}
			if seen[k.Key] {
				return errors.New("duplicate provider key")
			}
			seen[k.Key] = true
			if err := keyProtocolOK(k.Protocol); err != nil {
				return err
			}
			if k.Weight < 0 || k.Weight > MaxKeyWeight {
				return errors.New("invalid key weight")
			}
		}
	}
	for attempt := 0; attempt < 16; attempt++ {
		f, err := read()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(f.Providers, func(p Provider) bool { return p.ID == id })
		if (i < 0) != (expected == nil) || i >= 0 && !sameStored(f.Providers[i], *expected) {
			return ErrConcurrentChange
		}
		if replacement == nil {
			if i < 0 {
				return nil
			}
			f.Providers = slices.Delete(f.Providers, i, i+1)
		} else if i < 0 {
			f.Providers = append(f.Providers, *replacement)
		} else {
			f.Providers[i] = *replacement
		}
		if err := store(f); !errors.Is(err, ErrConcurrentChange) {
			return err
		}
	}
	return ErrConcurrentChange
}
