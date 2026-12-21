package remocodeaccount

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/remocode/reroute/internal/appdir"
	"github.com/remocode/reroute/internal/filelock"
	"github.com/remocode/reroute/internal/securestore"
)

var errSessionChanged = errors.New("the account session changed; refresh Account center")

// Credential changes share a short OS lock even when the app and MCP run in
// separate processes. Network requests never hold this lock. Fail closed if
// the lock cannot be acquired; an unlocked read/compare/write can revive logout.
func (c *Client) changeCredentials(change func() error) error {
	c.credentialMu.Lock()
	defer c.credentialMu.Unlock()
	if _, err := appdir.Home(); err != nil {
		return err
	}
	unlock, held := filelock.Lock(filepath.Join(appdir.Config(), "account-session.lock"), 250*time.Millisecond)
	defer unlock()
	if !held {
		return errors.New("account credentials are busy or cannot be locked")
	}
	return change()
}

// replaceCredentials commits only if the record used for a request still
// exists unchanged. An empty expected record means a new sign-in, not permission
// to replace a session another process has just established.
func (c *Client) replaceCredentials(expected tokens, next *tokens) error {
	return c.changeCredentials(func() error {
		current, err := c.readStored()
		if errors.Is(err, securestore.ErrNotFound) {
			if expected != (tokens{}) {
				return errSessionChanged
			}
		} else if err != nil {
			return err
		} else if current != expected {
			return errSessionChanged
		}
		if next == nil {
			return c.store.Delete(service, credential)
		}
		return c.writeStored(*next)
	})
}

func (c *Client) writeStored(t tokens) error {
	if !validTokens(t) || t.ExpiresAt <= 0 {
		return errors.New("invalid account token response")
	}
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return c.store.Write(service, credential, data)
}

// Check private account storage before opening the browser, so an unwritable
// directory cannot consume authorization and only then fail to keep the session.
func (c *Client) checkStorage() error {
	account := "storage-check-" + randomString()
	data := []byte("reRoute credential storage availability check")
	if err := c.store.Write(service, account, data); err != nil {
		return fmt.Errorf("secure credential storage is unavailable; sign-in has not started: %w", err)
	}
	stored, readErr := c.store.Read(service, account)
	deleteErr := c.store.Delete(service, account)
	if readErr != nil {
		return fmt.Errorf("cannot read secure credential storage: %w", readErr)
	}
	if deleteErr != nil {
		return fmt.Errorf("cannot remove credential storage check: %w", deleteErr)
	}
	if !bytes.Equal(stored, data) {
		return errors.New("secure credential storage verification failed")
	}
	return nil
}
