package remocodeaccount

import (
	"context"
	"errors"
	"github.com/remocode/reroute/internal/securestore"
	"net/http"
	"strings"
	"testing"
)

type unavailableStore struct{}

func (unavailableStore) Read(string, string) ([]byte, error) { return nil, securestore.ErrNotFound }
func (unavailableStore) Write(string, string, []byte) error {
	return errors.New("keychain authorization failed")
}
func (unavailableStore) Delete(string, string) error { return nil }
func TestStorageFailureBeforeStartingAuthorization(t *testing.T) {
	c := New(Production(), unavailableStore{})
	c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("authorization started before storage was checked")
		return nil, nil
	})
	_, err := c.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "sign-in has not started") {
		t.Fatalf("%v", err)
	}
	if c.pending != nil || c.listener != nil {
		t.Fatal("failed preflight left authorization running")
	}
}
func TestStorageProbeRemovesItsRecord(t *testing.T) {
	store := &fakeStore{}
	c := New(Production(), store)
	if err := c.checkStorage(); err != nil {
		t.Fatal(err)
	}
	if store.b != nil {
		t.Fatal("probe credential was left behind")
	}
}
