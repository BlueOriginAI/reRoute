package tunnel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/remocode/reroute/internal/remocodeaccount"
)

type deviceRefreshTransport func(*http.Request) (*http.Response, error)

func (fn deviceRefreshTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestDeviceRefreshAfterRegisterTimeout(t *testing.T) {
	for _, installation := range []string{"current", "different"} {
		t.Run(installation, func(t *testing.T) {
			mgr, err := NewManager(Config{
				BaseDir: t.TempDir(), Store: newMemStore(), Providers: newFakeProviderStore(),
				Account:     &fakeAccount{token: "fixture", session: remocodeaccount.Session{AccountID: "acct", InstallationID: "current"}},
				Entitlement: &fakeEntitlement{},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer mgr.Close()
			mgr.hostCancel = func() {} // presence is already running
			synctest.Test(t, func(t *testing.T) {
				var posted RegisterDeviceRequest
				lists := 0
				mgr.control.http.Transport = deviceRefreshTransport(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodPost {
						if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
							t.Fatal(err)
						}
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					if err := r.Context().Err(); err != nil {
						return nil, err
					}
					lists++
					body, err := json.Marshal(DevicesResponse{MaxDevices: 4, Devices: []DeviceInfo{{
						DeviceID: posted.DeviceID, InstallationID: installation, Name: posted.Name,
						Platform: posted.Platform, PublicKey: posted.PublicKey, HostEnabled: posted.HostEnabled,
					}}})
					if err != nil {
						t.Fatal(err)
					}
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
				})
				got := mgr.Snapshot(context.Background(), true)
				if lists != 1 || got.UsedDevices != 1 || got.MaxDevices != 4 {
					t.Fatalf("registration timeout prevented a fresh device list: reads=%d used=%d limit=%d", lists, got.UsedDevices, got.MaxDevices)
				}
				if (got.ControlError == "") != (installation == "current") {
					t.Fatalf("incorrect registration state for installation %q: %q", installation, got.ControlError)
				}
			})
		})
	}
}
