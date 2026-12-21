package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/remocode/reroute/internal/lastgood"
)

// CloudAuths reads actual credentials, failing closed rather than exporting an
// unreadable store as an empty account. The result is for trusted native code.
func CloudAuths() (map[string]json.RawMessage, error) {
	b, err := os.ReadFile(AuthPath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, errors.New("subscription credential store is unreadable")
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(b, &entries) != nil || entries == nil {
		return nil, errors.New("subscription credential store is unreadable")
	}
	return entries, nil
}

func equalCloudAuth(a, b json.RawMessage) bool {
	var x, y any
	if len(a) == 0 {
		a = []byte("null")
	}
	if len(b) == 0 {
		b = []byte("null")
	}
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xb, yb)
}

// CompareAndSwapCloudAuth shares the host's short, synchronous credential lock.
// Running hosts invalidate loader caches when the underlying auth changes.
func CompareAndSwapCloudAuth(key string, expected, replacement json.RawMessage) error {
	if ProviderOf(key) != "workbuddy" && ProviderOf(key) != "workbuddy-ai" {
		return errors.New("unsupported cloud subscription")
	}
	if err := os.MkdirAll(filepath.Dir(AuthPath()), 0700); err != nil {
		return err
	}
	err := func() error {
		unlock := lockAuth()
		defer unlock()
		all, err := CloudAuths()
		if err != nil {
			return err
		}
		if !equalCloudAuth(all[key], expected) {
			return errors.New("subscription credentials changed; review again")
		}
		if len(replacement) == 0 || bytes.Equal(replacement, []byte("null")) {
			delete(all, key)
		} else {
			var value map[string]any
			if json.Unmarshal(replacement, &value) != nil || value == nil {
				return errors.New("invalid subscription credentials")
			}
			all[key] = bytes.Clone(replacement)
		}
		b, err := json.MarshalIndent(all, "", "  ")
		if err != nil {
			return err
		}
		if err := lastgood.Keep(AuthPath(), validAuth, 0600); err != nil {
			return err
		}
		return writeWhole(AuthPath(), append(b, '\n'))
	}()
	if err == nil {
		changed()
	}
	return err
}
