package gallery

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type legacyCopy struct {
	mu   sync.Mutex
	done bool
}

var legacyCopies sync.Map

// Copy only the old gallery's own regular images and their prompt sidecars.
// Original files remain in place. Each destination file is committed atomically.
func copyLegacy(home, dir string) error {
	value, _ := legacyCopies.LoadOrStore(dir, &legacyCopy{})
	state := value.(*legacyCopy)
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.done {
		return nil
	}
	const marker = ".legacy-copied-v1"
	if info, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("invalid gallery migration marker")
		}
		state.done = true
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	source, err := os.OpenRoot(filepath.Join(home, ".remocodebar", "image-mcp"))
	if errors.Is(err, os.ErrNotExist) {
		state.done = true
		return nil
	}
	if err != nil {
		return err
	}
	defer source.Close()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	target, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer target.Close()
	listing, err := source.Open(".")
	if err != nil {
		return err
	}
	entries, err := listing.ReadDir(-1)
	listing.Close()
	if err != nil {
		return err
	}
	copyFile := func(name string, limit int64) error {
		if _, err := regular(source, name, limit); err != nil {
			return err
		}
		f, err := source.Open(name)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		f.Close()
		if err != nil {
			return err
		}
		if int64(len(data)) > limit {
			return errors.New("legacy gallery file exceeds size limit")
		}
		_, targetErr := target.Lstat(name)
		existed := targetErr == nil
		if targetErr != nil && !errors.Is(targetErr, os.ErrNotExist) {
			return targetErr
		}
		if err = archiveFile(target, name, data); err != nil {
			return err
		}
		if existed {
			return nil
		}
		info, err := source.Stat(name)
		if err != nil {
			return err
		}
		return target.Chtimes(name, info.ModTime(), info.ModTime())
	}
	for _, entry := range entries {
		if !valid(entry.Name()) || entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			continue
		}
		if err = copyFile(entry.Name(), maxImage); err != nil {
			return fmt.Errorf("copy legacy gallery image %s: %w", entry.Name(), err)
		}
		meta := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())) + ".json"
		info, metaErr := source.Lstat(meta)
		if errors.Is(metaErr, os.ErrNotExist) {
			continue
		}
		if metaErr != nil {
			return metaErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if err = copyFile(meta, 256<<10); err != nil {
			return fmt.Errorf("copy legacy gallery prompt %s: %w", meta, err)
		}
	}
	if err = archiveFile(target, marker, []byte("1\n")); err != nil {
		return err
	}
	state.done = true
	return nil
}
