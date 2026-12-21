package provider

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/lastgood"
	"github.com/remocode/reroute/internal/proc"
)

// storeFixture replaces a test catalog while retaining the snapshot revision.
func storeFixture(f file) error {
	current, err := read()
	if err != nil {
		return err
	}
	f.revision, f.checked = current.revision, current.checked
	return store(f)
}

func TestProviderUncheckedWriteRejected(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte("unreadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := load()
	if err := store(f); err == nil {
		t.Fatal("unchecked snapshot accepted")
	}
	b, err := os.ReadFile(Path())
	if err != nil || string(b) != "unreadable" {
		t.Fatalf("catalog overwritten: %q %v", b, err)
	}
}

// Both processes read the same catalog before either writes. Exactly one
// succeeds; the other must see a conflict and preserve the winner's change.
func TestProviderConcurrentProcesses(t *testing.T) {
	if dir := os.Getenv("REROUTE_COORDINATION_TEST_DIR"); dir != "" {
		t.Setenv("XDG_CONFIG_HOME", dir)
		f, err := read()
		if err != nil {
			t.Fatal(err)
		}
		f.Providers = append(f.Providers, Provider{ID: os.Getenv("REROUTE_COORDINATION_TEST_ID")})
		fmt.Println("snapshot-ready")
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		err = store(f)
		if errors.Is(err, ErrConcurrentChange) {
			fmt.Println("write-conflict")
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("write-success")
		return
	}

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	type child struct {
		cmd   interface{ Wait() error }
		input interface {
			Write([]byte) (int, error)
			Close() error
		}
		output *bufio.Scanner
	}
	var children []child
	for _, id := range []string{"first", "second"} {
		cmd := proc.CommandContext(ctx, exe, "-test.run=^TestProviderConcurrentProcesses$", "-test.v")
		cmd.Env = append(os.Environ(), "REROUTE_COORDINATION_TEST_DIR="+dir, "REROUTE_COORDINATION_TEST_ID="+id)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		children = append(children, child{cmd, in, bufio.NewScanner(out)})
	}
	defer func() {
		cancel()
		for _, c := range children {
			c.input.Close()
			_ = c.cmd.Wait()
		}
	}()
	for _, c := range children {
		found := false
		for c.output.Scan() {
			if c.output.Text() == "snapshot-ready" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("child did not read its snapshot: %v", c.output.Err())
		}
	}
	for _, c := range children {
		if _, err := c.input.Write([]byte("go\n")); err != nil {
			t.Fatal(err)
		}
		c.input.Close()
	}
	var success, conflict int
	for _, c := range children {
		for c.output.Scan() {
			switch strings.TrimSpace(c.output.Text()) {
			case "write-success":
				success++
			case "write-conflict":
				conflict++
			}
		}
		if err := c.output.Err(); err != nil {
			t.Fatal(err)
		}
		if err := c.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("got %d successful writes and %d conflicts", success, conflict)
	}
	f, err := read()
	if err != nil || len(f.Providers) != 1 {
		t.Fatalf("winner's catalog: %+v, %v", f.Providers, err)
	}
}

func TestProviderWriteFailsWhenLockUnavailable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(Path()+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	f.Providers = append(f.Providers, Provider{ID: "not-written"})
	if err := store(f); err == nil {
		t.Fatal("write succeeded without a lock")
	}
	if _, err := os.Stat(Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("catalog changed: %v", err)
	}
}

func TestProviderRecoverySnapshotChangesWhenBackupChanges(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lastgood.Bak(Path()), []byte(`{"providers":[{"id":"old"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lastgood.Bak(Path()), []byte(`{"providers":[{"id":"new"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store(f); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("changed backup: %v", err)
	}
	current, err := read()
	if err != nil || len(current.Providers) != 1 || current.Providers[0].ID != "new" {
		t.Fatalf("recovery lost latest backup: %+v, %v", current.Providers, err)
	}
}

func TestProviderStaleSnapshotPreservesOtherSections(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stale, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if err := RestoreGroups([]Group{{ID: "group-one", Name: "Group"}}); err != nil {
		t.Fatal(err)
	}
	stale.Providers = append(stale.Providers, Provider{ID: "provider-one"})
	if err := store(stale); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("stale write: %v", err)
	}
	f, err := read()
	if err != nil || len(f.Groups) != 1 || len(f.Providers) != 0 {
		t.Fatalf("catalog after conflict: %+v, %v", f, err)
	}
}
