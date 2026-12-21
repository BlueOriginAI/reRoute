package entitlement

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAccountStatusRenewsExpiredLease(t *testing.T) {
	for _, outcome := range []string{"renewed", "offline", "subscription expired", "invalid signature"} {
		t.Run(outcome, func(t *testing.T) {
			s, key := fixture(t)
			account := &webBillingAccount{key: key, t: t}
			account.signIn("account-a", "installation-a")
			s.account = account
			if _, err := s.Refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			now := s.now().Add(301 * time.Second)
			s.now = func() time.Time { return now }
			// Existing account scopes retain the clock function they were created with.
			for _, child := range s.scopes {
				child.now = s.now
			}
			if outcome == "invalid signature" {
				scoped, _, err := s.scope(context.Background(), false)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(scoped.dir, cacheFile)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var cache signedCache
				if err = json.Unmarshal(raw, &cache); err != nil {
					t.Fatal(err)
				}
				cache.Signature = base64.StdEncoding.EncodeToString(make([]byte, 64))
				raw, _ = json.Marshal(cache)
				if err = os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			cached, err := s.Cached()
			if err == nil || cached.CanUseProxy || account.calls != 1 {
				t.Fatalf("expired cache granted access or read the network: %+v %v calls=%d", cached, err, account.calls)
			}
			account.mutate = func(v *Status) {
				v.LeaseExpiresAt = now.Unix() + 300
				if outcome == "subscription expired" {
					v.State = "expired"
					v.CanUseProxy = false
					expired := now.Unix() - 1
					v.ExpiresAt = &expired
				}
			}
			if outcome == "offline" {
				account.err = errors.New("offline")
			}
			got, err := s.Status(context.Background())
			if outcome == "offline" || outcome == "invalid signature" {
				if err == nil || got.CanUseProxy {
					t.Fatalf("unexpected grant: %+v %v", got, err)
				}
				want := 2
				if outcome == "invalid signature" {
					want = 1
				}
				if account.calls != want {
					t.Fatalf("calls=%d want=%d", account.calls, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ProActive(now) != (outcome == "renewed") {
				t.Fatalf("unexpected status %+v", got)
			}
			if account.calls != 2 || account.trials != 0 {
				t.Fatalf("calls=%d trials=%d", account.calls, account.trials)
			}
			if _, err = s.Status(context.Background()); err != nil || account.calls != 2 {
				t.Fatalf("renewed lease not reused: %v calls=%d", err, account.calls)
			}
		})
	}
}
