package securestore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// File stores the user's account session in a private application directory.
// It never imports or falls back to operating-system credential storage.
// File permissions protect local access; this is not encryption at rest.
type File struct{ Dir string }

func credentialName(service, account string) (string, error) {
	if service == "" || account == "" {
		return "", errors.New("invalid credential identifier")
	}
	sum := sha256.Sum256([]byte(service + "\x00" + account))
	return hex.EncodeToString(sum[:]) + ".json", nil
}
func (s File) root(create bool) (*os.Root, error) {
	if !filepath.IsAbs(s.Dir) {
		return nil, errors.New("credential directory must be absolute")
	}
	if create {
		if err := os.MkdirAll(s.Dir, 0700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid credential directory")
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("credential directory must be private (0700)")
	}
	return os.OpenRoot(s.Dir)
}
func (s File) Read(service, account string) ([]byte, error) {
	name, err := credentialName(service, account)
	if err != nil {
		return nil, err
	}
	root, err := s.root(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("credential file must be private (0600) and regular")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, errors.New("credential exceeds size limit")
	}
	return raw, nil
}
func (s File) Write(service, account string, data []byte) error {
	name, err := credentialName(service, account)
	if err != nil {
		return err
	}
	if len(data) > 1<<20 {
		return errors.New("credential exceeds size limit")
	}
	root, err := s.root(true)
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return errors.New("invalid credential file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	tempName := ".session-" + hex.EncodeToString(random[:])
	temp, err := root.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tempName)
	if err = temp.Chmod(0600); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = root.Rename(tempName, name); err != nil {
		return fmt.Errorf("save private account session: %w", err)
	}
	return nil
}
func (s File) Delete(service, account string) error {
	name, err := credentialName(service, account)
	if err != nil {
		return err
	}
	root, err := s.root(false)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return errors.New("invalid credential file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	err = root.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
