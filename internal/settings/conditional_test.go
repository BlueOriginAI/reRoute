package settings

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/proc"
)

func TestPreparePortableAndDefaults(t *testing.T) {
	got, err := PreparePortable(Settings{Theme: "dark", TrayUsageEvery: 3, UpdateEvery: 360, TextSize: DefaultTextSize(), Proxy: "http://user:secret@example.com:8080", Dock: true, Port: 9000})
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "dark" || got.Dock || got.Port != 0 || got.Proxy != "" {
		t.Fatalf("portable preparation = %+v", got)
	}
	defaults := (Settings{Dock: true}).normal()
	defaults.KeepOwn(Settings{})
	if !reflect.DeepEqual(DefaultsPortable(), defaults) {
		t.Fatalf("portable defaults = %+v", DefaultsPortable())
	}
}

func TestPortableSnapshotAndCompareAndSwap(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	missing, err := PortableSnapshot()
	if err != nil || !reflect.DeepEqual(missing, DefaultsPortable()) {
		t.Fatalf("missing-file snapshot = %+v, %v; defaults = %+v", missing, err, DefaultsPortable())
	}
	zero, err := PreparePortable(Settings{})
	if err != nil || !reflect.DeepEqual(zero, DefaultsPortable()) {
		t.Fatalf("zero preparation = %+v, %v; defaults = %+v", zero, err, DefaultsPortable())
	}
	local := Settings{Theme: "light", Proxy: "direct", Port: 9999, Dock: true, KeepAwake: true}
	if err := Save(local); err != nil {
		t.Fatal(err)
	}
	before, err := PortableSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	replacement := before.clone()
	replacement.Theme = "dark"
	replacement.Proxy = "http://elsewhere.invalid:8080"
	prepared, err := PreparePortable(replacement)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := CompareAndSwapPortable(before, replacement)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, prepared) {
		t.Fatalf("actual = %+v, prepared = %+v", actual, prepared)
	}
	stored := Load()
	if stored.Theme != "dark" || stored.Proxy != "direct" || stored.Port != 9999 || !stored.Dock || !stored.KeepAwake {
		t.Fatalf("local KeepOwn fields were not preserved: %+v", stored)
	}
	stale, err := CompareAndSwapPortable(before, Settings{Theme: "light"})
	if !errors.Is(err, ErrPortableConflict) || stale.Theme != "dark" {
		t.Fatalf("stale CAS = %+v, %v", stale, err)
	}
}

func TestPortableCASConflictIgnoresLocalFields(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := Save(Settings{Theme: "light", Proxy: "direct", Port: 9999}); err != nil {
		t.Fatal(err)
	}
	expected, err := PortableSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(Settings{Theme: "light", Proxy: "http://local.invalid:8080", Port: 12345}); err != nil {
		t.Fatal(err)
	}
	actual, err := CompareAndSwapPortable(expected, Settings{Theme: "dark"})
	if err != nil || actual.Theme != "dark" {
		t.Fatalf("local-only change affected CAS: %+v, %v", actual, err)
	}
}

func TestPortableSnapshotRejectsUnknownAndDuplicateFields(t *testing.T) {
	for _, body := range []string{
		`{"theme":"dark","futureSetting":true}`,
		`{"theme":"light","theme":"dark"}`,
		`{"theme":"dark","otel":{"enabled":true,"enabled":false}}`,
	} {
		t.Run(body, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if err := os.MkdirAll(Dir(), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(Path(), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := PortableSnapshot(); err == nil {
				t.Fatal("invalid JSON accepted")
			}
		})
	}
}

func TestPortableCASLockFailure(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := Save(Settings{Theme: "light"}); err != nil {
		t.Fatal(err)
	}
	old := acquireSettingsFileLock
	acquireSettingsFileLock = func(string, time.Duration) (func(), bool) { return func() {}, false }
	t.Cleanup(func() { acquireSettingsFileLock = old })
	if _, err := PortableSnapshot(); err == nil {
		t.Fatal("snapshot proceeded without file lock")
	}
	if _, err := CompareAndSwapPortable(Settings{Theme: "light"}, Settings{Theme: "dark"}); err == nil {
		t.Fatal("CAS proceeded without file lock")
	}
	if err := Save(Settings{Theme: "dark"}); err == nil {
		t.Fatal("Save proceeded without file lock")
	}
	if err := SetGatewayConversations(true); err == nil {
		t.Fatal("SetGatewayConversations proceeded without file lock")
	}
	if err := EditCheckinOff(func(v []string) []string { return append(v, "provider|account") }); err == nil {
		t.Fatal("EditCheckinOff proceeded without file lock")
	}
	if err := EditUsageAliases(func(v map[string]string) (map[string]string, error) { return v, nil }); err == nil {
		t.Fatal("EditUsageAliases proceeded without file lock")
	}
	if err := SetRedactModel(true); err == nil {
		t.Fatal("SetRedactModel proceeded without file lock")
	}
}

func TestPortableCASConcurrentSubprocessEdits(t *testing.T) {
	if mode := os.Getenv("SETTINGS_CAS_HELPER"); mode != "" {
		if err := EditUsageAliases(func(aliases map[string]string) (map[string]string, error) {
			if aliases == nil {
				aliases = map[string]string{}
			}
			aliases[mode] = "alias-" + mode
			return aliases, nil
		}); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := Save(Settings{Theme: "system"}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, theme := range []string{"light", "dark"} {
		theme := theme
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			cmd := proc.Command(os.Args[0], "-test.run=^TestPortableCASConcurrentSubprocessEdits$")
			cmd.Env = append(os.Environ(), "SETTINGS_CAS_HELPER="+theme)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("subprocess save %s: %v: %s", theme, err, out)
			}
		}()
	}
	close(start)
	wg.Wait()
	got := Load()
	if got.Theme != "system" || !reflect.DeepEqual(got.UsageAliases, map[string]string{"light": "alias-light", "dark": "alias-dark"}) {
		t.Fatalf("subprocess edits lost an update: %+v", got)
	}
	b, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	var parsed Settings
	if err := json.Unmarshal(b, &parsed); err != nil || parsed.Theme != got.Theme || !reflect.DeepEqual(parsed.UsageAliases, got.UsageAliases) {
		t.Fatalf("file is not a complete final snapshot: %v, %+v", err, parsed)
	}
}
