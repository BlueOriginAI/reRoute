package securestore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPrivateFileCredentials(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "account-private")
	store := File{Dir: dir}
	if _, err := store.Read("service", "account"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := store.Write("service", "account", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := store.Write("service", "other", []byte("separate")); err != nil {
		t.Fatal(err)
	}
	if err := store.Write("service", "account", []byte("replacement")); err != nil {
		t.Fatal(err)
	}
	got, err := store.Read("service", "account")
	if err != nil || !bytes.Equal(got, []byte("replacement")) {
		t.Fatalf("%q %v", got, err)
	}
	name, _ := credentialName("service", "account")
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("credential permissions: %o", info.Mode().Perm())
	}
	if err := store.Delete("service", "account"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("service", "account"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := store.Read("service", "other"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("service", "account"); err != nil {
		t.Fatal(err)
	}
}
func TestPrivateFileRefusesLinksAndPublicFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink and mode checks")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, "private")
	store := File{Dir: dir}
	if err := store.Write("service", "account", []byte("value")); err != nil {
		t.Fatal(err)
	}
	name, _ := credentialName("service", "account")
	path := filepath.Join(dir, name)
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("service", "account"); err == nil {
		t.Fatal("public credential file accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "outside")
	if err := os.WriteFile(target, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("service", "account"); err == nil {
		t.Fatal("symlink read accepted")
	}
	if err := store.Write("service", "account", []byte("changed")); err == nil {
		t.Fatal("symlink write accepted")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "unchanged" {
		t.Fatal("outside file changed")
	}
}
