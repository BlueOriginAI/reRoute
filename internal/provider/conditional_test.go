package provider

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestConditionalKeysPreserveOthers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := Provider{ID: "relay", Name: "relay", Key: "key-0", KeyName: "first"}
	for i := 1; i < 10; i++ {
		p.Keys = append(p.Keys, KeyAccount{Key: fmt.Sprintf("key-%d", i), Name: fmt.Sprintf("name-%d", i)})
	}
	other := Provider{ID: "other", Name: "other"}
	if err := storeFixture(file{Providers: []Provider{p, other}, Groups: []Group{{ID: "group"}}}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 10; i++ {
		key := fmt.Sprintf("key-%d", i)
		expected := StoredKey{Account: p.Keys[i-1]}
		updated := expected.Account
		updated.Off = true
		if err := ConditionalKey("relay", key, &expected, &updated); err != nil {
			t.Fatal(err)
		}
		expected.Account = updated
		if i%2 == 0 {
			if err := ConditionalKey("relay", key, &expected, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	got := f.Providers[0]
	if got.Key != "key-0" || len(got.Keys) != 5 || len(f.Providers) != 2 || f.Providers[1].ID != "other" || len(f.Groups) != 1 {
		t.Fatalf("unexpected catalog: %+v", f)
	}
	for i, k := range got.Keys {
		if k.Key != fmt.Sprintf("key-%d", 2*i+1) || !k.Off {
			t.Fatalf("key %d: %+v", i, k)
		}
	}
}

func TestConditionalKeyPrimaryAndConflicts(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := Provider{ID: "relay", Key: "a", Keys: []KeyAccount{{Key: "b", Off: true}, {Key: "c"}}}
	if err := storeFixture(file{Providers: []Provider{p}}); err != nil {
		t.Fatal(err)
	}
	a := StoredKey{Account: p.first(), Primary: true}
	if err := ConditionalKey("relay", "a", &a, nil); err != nil {
		t.Fatal(err)
	}
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if f.Providers[0].Key != "c" || len(f.Providers[0].Keys) != 1 || f.Providers[0].Keys[0].Key != "b" {
		t.Fatalf("bad primary promotion: %+v", f.Providers[0])
	}
	if err := ConditionalKey("relay", "a", &a, nil); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("deleted key conflict: %v", err)
	}
	old := StoredKey{Account: KeyAccount{Key: "c"}}
	if err := ConditionalKey("relay", "c", &old, nil); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("primary changed: %v", err)
	}
	old = StoredKey{Account: KeyAccount{Key: "b"}}
	if err := ConditionalKey("relay", "b", &old, nil); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("key edited: %v", err)
	}
}

func TestConditionalProviderConflictsAndDelete(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := Provider{ID: "relay", Name: "original", Key: "secret"}
	q := Provider{ID: "other", Name: "other"}
	if err := storeFixture(file{Providers: []Provider{p, q}, Groups: []Group{{ID: "group"}}}); err != nil {
		t.Fatal(err)
	}
	updated := p
	updated.Name = "local"
	if err := ConditionalProvider("relay", &p, &updated); err != nil {
		t.Fatal(err)
	}
	if err := ConditionalProvider("relay", &p, nil); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("local edit overwritten: %v", err)
	}
	if err := ConditionalProvider("relay", &updated, nil); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("provider with keys deleted: %v", err)
	}
	key := StoredKey{Account: p.first(), Primary: true}
	if err := ConditionalKey("relay", "secret", &key, nil); err != nil {
		t.Fatal(err)
	}
	if err := ConditionalProvider("relay", &updated, nil); err != nil {
		t.Fatal(err)
	}
	if err := ConditionalProvider("relay", &updated, &p); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("deleted provider resurrected: %v", err)
	}
	f, err := read()
	if err != nil || len(f.Providers) != 1 || f.Providers[0].ID != "other" || len(f.Groups) != 1 {
		t.Fatalf("other records lost: %+v %v", f, err)
	}
}

func TestConditionalProviderKeepsIndependentKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := Provider{ID: "relay", Name: "original", Key: "old", KeyName: "primary", KeyWeight: 3, Keys: []KeyAccount{{Key: "other", Off: true}}}
	if err := storeFixture(file{Providers: []Provider{p}}); err != nil {
		t.Fatal(err)
	}
	local := StoredKey{Account: p.first(), Primary: true}
	changed := local.Account
	changed.Name = "local name"
	if err := ConditionalKey("relay", "old", &local, &changed); err != nil {
		t.Fatal(err)
	}
	replacement := Provider{ID: "relay", Name: "updated", Key: "remote", Keys: []KeyAccount{{Key: "remote-other"}}}
	if err := ConditionalProvider("relay", &p, &replacement); err != nil {
		t.Fatal(err)
	}
	got, err := StoredProviderSnapshot("relay")
	if err != nil || got == nil || got.Name != "updated" || got.Key != "old" || got.KeyName != "local name" || got.KeyWeight != 3 || len(got.Keys) != 1 || got.Keys[0] != p.Keys[0] {
		t.Fatalf("local keys lost: %+v %v", got, err)
	}
	if err := ConditionalProvider("new", nil, &Provider{ID: "new", Key: "remote"}); err != nil {
		t.Fatal(err)
	}
	created, err := StoredProviderSnapshot("new")
	if err != nil || created == nil || created.Key != "" || len(created.Keys) != 0 {
		t.Fatalf("new configuration brought keys: %+v %v", created, err)
	}
}

func TestConditionalDeletePrimaryWithDisabledKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := Provider{ID: "relay", Key: "active", Keys: []KeyAccount{{Key: "disabled", Off: true}}}
	if err := storeFixture(file{Providers: []Provider{p}}); err != nil {
		t.Fatal(err)
	}
	primary := StoredKey{Account: p.first(), Primary: true}
	if err := ConditionalKey("relay", "active", &primary, nil); err == nil {
		t.Fatal("deleted the only enabled key")
	}
	got, err := StoredProviderSnapshot("relay")
	if err != nil || got == nil || got.Key != "active" || len(got.Keys) != 1 || got.Keys[0] != p.Keys[0] {
		t.Fatalf("keys changed after refusal: %+v %v", got, err)
	}
	secondary := StoredKey{Account: p.Keys[0]}
	if err := ConditionalKey("relay", "disabled", &secondary, nil); err != nil {
		t.Fatal(err)
	}
	if err := ConditionalKey("relay", "active", &primary, nil); err != nil {
		t.Fatalf("deleting final key: %v", err)
	}
}

func TestConditionalKeysConcurrent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := Provider{ID: "relay", Key: "primary"}
	for i := 0; i < 10; i++ {
		p.Keys = append(p.Keys, KeyAccount{Key: fmt.Sprintf("key-%d", i)})
	}
	if err := storeFixture(file{Providers: []Provider{p}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for _, k := range p.Keys {
		wg.Add(1)
		go func(k KeyAccount) {
			defer wg.Done()
			before := StoredKey{Account: k}
			k.Off = true
			errs <- ConditionalKey("relay", k.Key, &before, &k)
		}(k)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range f.Providers[0].Keys {
		if !k.Off {
			t.Fatalf("concurrent edit lost: %+v", k)
		}
	}
}
