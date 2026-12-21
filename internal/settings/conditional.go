package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"

	"github.com/remocode/reroute/internal/filememo"
)

// PortableSnapshot reads settings strictly and returns the portable subset.
// Unknown or duplicate JSON fields make the snapshot unknown and return an error.
func PortableSnapshot() (Settings, error) {
	unlock, err := lockSettings()
	if err != nil {
		return Settings{}, err
	}
	defer unlock()
	return readPortableLocked()
}

// DefaultsPortable is the validated portable subset of the settings defaults.
func DefaultsPortable() Settings {
	s, _ := PreparePortable(Settings{Dock: true})
	return s
}

// PreparePortable normalizes and validates settings without reading or writing
// files, then removes settings that belong only to this computer.
func PreparePortable(s Settings) (Settings, error) {
	s = s.clone()
	s.KeepOwn(Settings{})
	prepared, err := prepareSettings(s)
	if err != nil {
		return Settings{}, fmt.Errorf("settings are invalid")
	}
	prepared.KeepOwn(Settings{})
	b, err := json.Marshal(prepared)
	if err != nil {
		return Settings{}, fmt.Errorf("settings could not be prepared")
	}
	var persisted Settings
	if err := json.Unmarshal(b, &persisted); err != nil {
		return Settings{}, fmt.Errorf("settings could not be prepared")
	}
	persisted = persisted.normal()
	persisted.KeepOwn(Settings{})
	return persisted, nil
}

// CompareAndSwapPortable replaces the portable settings only when expected
// still matches. Device-specific settings always come from the locked local file.
func CompareAndSwapPortable(expected, replacement Settings) (Settings, error) {
	prepared, err := PreparePortable(replacement)
	if err != nil {
		return Settings{}, err
	}
	unlock, err := lockSettings()
	if err != nil {
		return Settings{}, err
	}
	defer unlock()

	current, err := readStrictLocked()
	if err != nil {
		return Settings{}, err
	}
	currentPortable, err := PreparePortable(current)
	if err != nil {
		return Settings{}, fmt.Errorf("could not read settings at %s: invalid settings", Path())
	}
	want, err := PreparePortable(expected)
	if err != nil {
		return Settings{}, fmt.Errorf("expected settings are invalid")
	}
	if !reflect.DeepEqual(currentPortable, want) {
		return currentPortable, ErrPortableConflict
	}

	prepared.KeepOwn(current)
	if err := save(prepared, true, true); err != nil {
		return Settings{}, fmt.Errorf("could not save settings at %s", Path())
	}
	actual, err := readPortableLocked()
	if err != nil {
		return Settings{}, err
	}
	return actual, nil
}

// ErrPortableConflict means the portable settings changed since the caller's
// snapshot. The returned Settings from CompareAndSwapPortable is the current value.
var ErrPortableConflict = errors.New("portable settings changed")

func readPortableLocked() (Settings, error) {
	s, err := readStrictLocked()
	if err != nil {
		return Settings{}, err
	}
	s.KeepOwn(Settings{})
	return s, nil
}

// readStrictLocked bypasses parsed generations and rejects unknown and
// duplicate fields so a conditional save cannot silently discard future data.
func readStrictLocked() (Settings, error) {
	filememo.Look(Path())
	b, err := os.ReadFile(Path())
	if err != nil {
		if os.IsNotExist(err) {
			return Settings{Dock: true}.normal(), nil
		}
		return Settings{}, fmt.Errorf("could not read settings at %s: %w", Path(), err)
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(b)) == 0 {
		return Settings{}.normal(), nil
	}
	if err := rejectDuplicateKeys(b); err != nil {
		return Settings{}, fmt.Errorf("could not read settings at %s: invalid JSON", Path())
	}
	var s Settings
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Settings{}, fmt.Errorf("could not read settings at %s: invalid or unknown settings field", Path())
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Settings{}, fmt.Errorf("could not read settings at %s: invalid JSON", Path())
	}
	return s.normal(), nil
}

func rejectDuplicateKeys(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	var value func() error
	value = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]struct{}{}
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return fmt.Errorf("invalid object key")
				}
				if _, ok := seen[key]; ok {
					return fmt.Errorf("duplicate object key")
				}
				seen[key] = struct{}{}
				if err := value(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		case '[':
			for dec.More() {
				if err := value(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		default:
			return fmt.Errorf("invalid JSON delimiter")
		}
	}
	if err := value(); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON")
		}
		return err
	}
	return nil
}
