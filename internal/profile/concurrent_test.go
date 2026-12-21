package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/remocode/reroute/internal/proc"
)

func TestProfileConcurrentProcesses(t *testing.T) {
	if id := os.Getenv("REROUTE_PROFILE_TEST_CHILD"); id != "" {
		for i := 0; i < 20; i++ {
			if err := Save(fmt.Sprintf("%s-%d", id, i), Profile{Fields: map[string]string{"model": id}}); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, "config"))
	t.Setenv("APPDATA", filepath.Join(h, "config"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	children := make([]func() error, 0, 4)
	var startErr error
	for i := 0; i < 4; i++ {
		c := proc.Command(exe, "-test.run=^TestProfileConcurrentProcesses$")
		c.Env = append(os.Environ(), fmt.Sprintf("REROUTE_PROFILE_TEST_CHILD=%d", i))
		if err := c.Start(); err != nil {
			startErr = err
			break
		}
		children = append(children, c.Wait)
	}
	for _, wait := range children {
		if err := wait(); err != nil {
			t.Error(err)
		}
	}
	if startErr != nil {
		t.Fatal(startErr)
	}
	ps, err := Load()
	if err != nil || len(ps) != 80 {
		t.Fatalf("profiles=%d err=%v", len(ps), err)
	}
}

func TestProfileCompareAndSwapConcurrent(t *testing.T) {
	sandbox(t)
	original := Profile{Fields: map[string]string{"field": "original"}}
	if err := Save("shared", original); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, value := range []string{"one", "two"} {
		wg.Add(1)
		go func(v string) {
			defer wg.Done()
			next := Profile{Fields: map[string]string{"field": v}}
			results <- CompareAndSwap("shared", &original, &next)
		}(value)
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes %d conflicts %d", successes, conflicts)
	}
	ps, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := CompareAndSwap("shared", &original, nil); !errors.Is(err, ErrConflict) {
		t.Fatal("stale delete", err)
	}
	current := ps["shared"]
	if err := CompareAndSwap("shared", &current, nil); err != nil {
		t.Fatal(err)
	}
}

func TestProfileUnavailableLockDoesNotWrite(t *testing.T) {
	sandbox(t)
	if err := os.MkdirAll(filepath.Dir(Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(Path()+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	err := Save("name", Profile{})
	if !errors.Is(err, ErrLocked) {
		t.Fatal("lock failure", err)
	}
	if _, err := os.Stat(Path()); !os.IsNotExist(err) {
		t.Fatal("profile file created", err)
	}
}

func TestProfileConflictDoesNotExposeValues(t *testing.T) {
	sandbox(t)
	if err := Save("name", Profile{Fields: map[string]string{"field": "private-secret"}}); err != nil {
		t.Fatal(err)
	}
	expected := Profile{Fields: map[string]string{"field": "other-secret"}}
	err := CompareAndSwap("name", &expected, nil)
	if !errors.Is(err, ErrConflict) || strings.Contains(err.Error(), "secret") {
		t.Fatal("conflict error", err)
	}
}
