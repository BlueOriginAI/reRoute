package remocodeaccount

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(value any) *http.Response {
	b, _ := json.Marshal(value)
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(b)))}
}
func TestRefreshRotatesWithoutExposingCredentials(t *testing.T) {
	store := &fakeStore{}
	c := New(config(), store)
	c.now = func() time.Time { return time.Unix(2000000000, 0) }
	old := tokens{Access: "old-access", Refresh: "old-refresh", ExpiresIn: 3600, ExpiresAt: 1999999900, AccountID: "fixture-account", InstallationID: "fixture-installation", Account: Account{DisplayName: "Fixture"}}
	store.b, _ = json.Marshal(old)
	var refreshes, reads atomic.Int32
	c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Origin") != "https://remocode.cc" {
			t.Error("missing broker Origin")
		}
		switch r.URL.Path {
		case "/account/api/reroute/desktop/refresh":
			refreshes.Add(1)
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["refreshToken"] != "old-refresh" {
				t.Error("wrong refresh")
			}
			next := old
			next.Access = "rotated-access"
			next.Refresh = "rotated-refresh"
			return response(next), nil
		case "/account/api/reroute/desktop/me":
			reads.Add(1)
			if r.Header.Get("Authorization") != "Bearer rotated-access" {
				t.Error("old access was reused")
			}
			return response(map[string]any{"accountId": old.AccountID, "installationId": old.InstallationID, "account": old.Account}), nil
		default:
			t.Errorf("unexpected request %s", r.URL)
			return response(nil), nil
		}
	})
	for range 2 {
		session, err := c.RequireSession(context.Background())
		if err != nil || session != (Session{AccountID: old.AccountID, InstallationID: old.InstallationID}) {
			t.Fatalf("刷新后会话错误: %+v, %v", session, err)
		}
	}
	if refreshes.Load() != 1 || reads.Load() != 1 {
		t.Fatalf("RequireSession 未复用刷新和身份验证: refresh=%d, me=%d", refreshes.Load(), reads.Load())
	}
	for range 2 {
		status := c.Status(context.Background())
		if status.State != "signedIn" {
			t.Fatalf("%+v", status)
		}
		b, _ := json.Marshal(status)
		if strings.Contains(string(b), "rotated-") {
			t.Fatal("credential exposed")
		}
	}
	if refreshes.Load() != 1 {
		t.Fatalf("refreshes=%d", refreshes.Load())
	}
	stored, err := c.read()
	if err != nil || stored.Refresh != "rotated-refresh" {
		t.Fatal("rotation not persisted")
	}
}

func TestV2RefreshRoutesToDesktopV2Endpoint(t *testing.T) {
	store := &fakeStore{}
	c := New(config(), store)
	c.now = func() time.Time { return time.Unix(2000000000, 0) }
	old := tokens{Access: "rcd2.old", Refresh: "rcr2_old_refresh_token", ExpiresIn: 3600, ExpiresAt: 1999999900, AccountID: "fixture-account", InstallationID: "fixture-installation", Account: Account{DisplayName: "Fixture"}}
	store.b, _ = json.Marshal(old)
	var v2Refreshes, meReads atomic.Int32
	c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/account/api/desktop/v2/refresh":
			v2Refreshes.Add(1)
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["refreshToken"] != old.Refresh {
				t.Errorf("wrong v2 refresh token: %q", body["refreshToken"])
			}
			next := old
			next.Access = "rcd2.rotated"
			next.Refresh = "rcr2_rotated_refresh_token"
			return response(next), nil
		case "/account/api/reroute/desktop/me":
			meReads.Add(1)
			if r.Header.Get("Authorization") != "Bearer rcd2.rotated" {
				t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
			}
			return response(map[string]any{"accountId": old.AccountID, "installationId": old.InstallationID, "account": old.Account}), nil
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			return response(nil), nil
		}
	})
	status := c.Status(context.Background())
	if status.State != "signedIn" || v2Refreshes.Load() != 1 || meReads.Load() != 1 {
		t.Fatalf("v2 refresh failed: status=%+v refreshes=%d me=%d", status, v2Refreshes.Load(), meReads.Load())
	}
	stored, err := c.read()
	if err != nil || stored.Access != "rcd2.rotated" || stored.Refresh != "rcr2_rotated_refresh_token" {
		t.Fatalf("v2 rotated tokens not persisted: %+v, %v", stored, err)
	}
}
func TestLogoutKeepsCredentialsUntilRevocationConfirmed(t *testing.T) {
	store := &fakeStore{}
	c := New(config(), store)
	token := tokens{Access: "fixture-access", Refresh: "fixture-refresh", ExpiresIn: 3600, AccountID: "fixture-account", InstallationID: "fixture-installation"}
	if err := c.keep(token); err != nil {
		t.Fatal(err)
	}
	c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		r := response(map[string]string{"error": "unavailable"})
		r.StatusCode = 503
		return r, nil
	})
	if c.Logout(context.Background()) == nil || store.b == nil {
		t.Fatal("failed revocation reported successful")
	}
	c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return response(map[string]any{"status": "completed", "providerRevoked": true}), nil
	})
	if err := c.Logout(context.Background()); err != nil || store.b != nil {
		t.Fatalf("logout failed: %v", err)
	}
	if session, err := New(config(), store).LocalSession(); !errors.Is(err, ErrSignInRequired) || session != (Session{}) {
		t.Fatalf("退出后新客户端仍有会话: %+v, %v", session, err)
	}
}

func TestRefreshCannotRestoreSessionAfterAnotherClientLogout(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		name := "signedOut"
		if replacement {
			name = "replacementAccount"
		}
		t.Run(name, func(t *testing.T) {
			now := time.Unix(2000000000, 0)
			store := &fakeStore{}
			a, b := New(config(), store), New(config(), store)
			a.now = func() time.Time { return now }
			b.now = a.now
			old := tokens{Access: "old-access", Refresh: "old-refresh", ExpiresIn: 3600, ExpiresAt: now.Unix() - 1, AccountID: "old-account", InstallationID: "old-installation"}
			data, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Write(service, credential, data); err != nil {
				t.Fatal(err)
			}
			next := old
			next.Access, next.Refresh = "new-access", "new-refresh"
			entered, release := make(chan struct{}), make(chan struct{})
			var enteredOnce, releaseOnce sync.Once
			a.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/account/api/reroute/desktop/refresh":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["refreshToken"] != old.Refresh {
						t.Errorf("刷新请求错误: %+v, %v", body, err)
					}
					return response(next), nil
				case "/account/api/reroute/desktop/me":
					if r.Header.Get("Authorization") != "Bearer "+next.Access {
						t.Error("身份请求未使用轮换后的令牌")
					}
					enteredOnce.Do(func() { close(entered) })
					<-release
					return response(map[string]string{"accountId": old.AccountID, "installationId": old.InstallationID}), nil
				case "/account/api/reroute/desktop/logout":
					return response(map[string]any{"status": "completed", "providerRevoked": true}), nil
				default:
					t.Errorf("意外请求: %s", r.URL.Path)
					return nil, errors.New("意外账户请求")
				}
			})
			var logouts atomic.Int32
			b.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/account/api/reroute/desktop/logout" || r.Method != http.MethodPost {
					t.Errorf("意外退出请求: %s %s", r.Method, r.URL.Path)
					return nil, errors.New("意外退出请求")
				}
				logouts.Add(1)
				return response(map[string]any{"status": "completed", "providerRevoked": true}), nil
			})
			statusDone := make(chan Status, 1)
			finished := make(chan struct{})
			t.Cleanup(func() {
				releaseOnce.Do(func() { close(release) })
				<-finished
			})
			go func() {
				defer close(finished)
				statusDone <- a.Status(context.Background())
			}()
			select {
			case <-entered:
			case status := <-statusDone:
				t.Fatalf("刷新未进入暂停的 /me: %+v", status)
			case <-time.After(5 * time.Second):
				t.Fatal("刷新未到达 /me 屏障")
			}
			if err := b.Logout(context.Background()); err != nil {
				t.Fatal(err)
			}
			if logouts.Load() != 1 {
				t.Fatalf("退出未确认提供方撤销: calls=%d", logouts.Load())
			}
			other := tokens{Access: "other-access", Refresh: "other-refresh", ExpiresIn: 3600, AccountID: "other-account", InstallationID: "other-installation"}
			if replacement {
				if err := b.keep(other); err != nil {
					t.Fatal(err)
				}
			}
			releaseOnce.Do(func() { close(release) })
			status := <-statusDone
			<-finished
			if status.State == "signedIn" {
				t.Errorf("迟到的 /me 返回了已退出账户的登录状态: %+v", status)
			}
			fresh := New(config(), store)
			fresh.now = a.now
			for i, client := range []*Client{a, b, fresh} {
				session, err := client.LocalSession()
				if replacement {
					if err != nil || session != (Session{AccountID: other.AccountID, InstallationID: other.InstallationID}) {
						t.Errorf("客户端 %d 的新账户被迟到刷新覆盖: %+v, %v", i, session, err)
					}
				} else if err == nil || session != (Session{}) {
					t.Errorf("客户端 %d 在退出后仍可授权: %+v, %v", i, session, err)
				}
			}
			stored, err := fresh.read()
			if replacement {
				if err != nil || stored.Access != other.Access || stored.Refresh != other.Refresh || stored.AccountID != other.AccountID || stored.InstallationID != other.InstallationID {
					t.Error("共享存储中的新账户凭据被迟到刷新覆盖")
				}
			} else if err == nil && validTokens(stored) && stored.ExpiresAt > now.Unix() {
				t.Error("共享存储中的有效会话被迟到刷新复活")
			}
		})
	}
}

func TestDesktopSharesClient(t *testing.T) {
	if Desktop() != Desktop() || Desktop().config != Production() {
		t.Fatal("桌面账户未共享生产配置客户端")
	}
}

func TestLocalSession(t *testing.T) {
	now := time.Unix(2000000000, 0)
	valid := tokens{Access: "fixture-access", Refresh: "fixture-refresh", ExpiresIn: 3600, ExpiresAt: now.Unix() + 3600, AccountID: "fixture-account", InstallationID: "fixture-installation"}
	for _, name := range []string{"signedOut", "valid", "expired", "atExpiry", "badJSON", "missingAccess", "missingRefresh", "missingAccount", "missingInstallation", "missingExpiry", "invalidLifetime", "notConfigured"} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			c := New(config(), store)
			c.now = func() time.Time { return now }
			c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("本机会话校验触发了网络请求")
				return nil, nil
			})
			credential := valid
			wantErr := ErrSignInRequired
			switch name {
			case "valid":
				wantErr = nil
			case "expired":
				credential.ExpiresAt = now.Unix() - 1
				wantErr = ErrSessionExpired
			case "atExpiry":
				credential.ExpiresAt = now.Unix()
				wantErr = ErrSessionExpired
			case "missingAccess":
				credential.Access = ""
			case "missingRefresh":
				credential.Refresh = ""
			case "missingAccount":
				credential.AccountID = ""
			case "missingInstallation":
				credential.InstallationID = ""
			case "missingExpiry":
				credential.ExpiresAt = 0
			case "invalidLifetime":
				credential.ExpiresIn = 0
			case "notConfigured":
				c.config = Config{}
				wantErr = ErrNotConfigured
			}
			if name != "signedOut" {
				store.b, _ = json.Marshal(credential)
			}
			if name == "badJSON" {
				store.b = []byte("{")
			}
			before := string(store.b)
			for _, require := range []bool{false, true} {
				if require && errors.Is(wantErr, ErrSessionExpired) {
					continue
				}
				var session Session
				var err error
				if require {
					session, err = c.RequireSession(context.Background())
				} else {
					session, err = c.LocalSession()
				}
				if wantErr == nil && err != nil || wantErr != nil && err == nil {
					t.Fatalf("require=%v: err=%v, want=%v", require, err, wantErr)
				}
				if (name == "signedOut" || name == "expired" || name == "atExpiry" || name == "notConfigured") && !errors.Is(err, wantErr) {
					t.Fatalf("require=%v: err=%v, want=%v", require, err, wantErr)
				}
				want := Session{}
				if wantErr == nil {
					want = Session{AccountID: valid.AccountID, InstallationID: valid.InstallationID}
				}
				if session != want {
					t.Fatalf("session=%+v, want=%+v", session, want)
				}
			}
			if string(store.b) != before {
				t.Fatal("本机会话校验修改了凭据")
			}
			if name == "notConfigured" && store.reads != 0 {
				t.Fatal("无效配置读取了凭据")
			}
		})
	}
}

type unreadableSessionStore struct{ fakeStore }

func (*unreadableSessionStore) Read(string, string) ([]byte, error) {
	return nil, errors.New("模拟安全存储读取失败")
}

func TestRequireSessionDoesNotRequestOnStorageFailure(t *testing.T) {
	c := New(config(), &unreadableSessionStore{})
	c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("读取凭据失败后访问了网络")
		return nil, nil
	})
	if session, err := c.RequireSession(context.Background()); err == nil || errors.Is(err, ErrSignInRequired) || session != (Session{}) {
		t.Fatalf("读取失败仍返回会话或被当成未登录: %+v, %v", session, err)
	}
}

func TestLogoutDoesNotClaimUnconfirmedRevocation(t *testing.T) {
	for _, status := range []string{"pending", "local_authorization_revoked"} {
		t.Run(status, func(t *testing.T) {
			store := &fakeStore{}
			c := New(config(), store)
			if err := c.keep(tokens{Access: "fixture-access", Refresh: "fixture-refresh", ExpiresIn: 3600, AccountID: "fixture-account", InstallationID: "fixture-installation"}); err != nil {
				t.Fatal(err)
			}
			c.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				return response(map[string]any{"status": status, "providerRevoked": false}), nil
			})
			if err := c.Logout(context.Background()); err == nil {
				t.Fatal("未确认提供方撤销却报告退出成功")
			}
			_, err := New(config(), store).LocalSession()
			if status == "pending" && err != nil {
				t.Fatalf("撤销未确认时删除了凭据: %v", err)
			}
			if status == "local_authorization_revoked" && !errors.Is(err, ErrSignInRequired) {
				t.Fatalf("本机授权撤销确认后仍保留会话: %v", err)
			}
		})
	}
}

func TestRequireSessionRejectsFailedRefreshValidation(t *testing.T) {
	for _, failure := range []string{"refresh", "me", "identity"} {
		t.Run(failure, func(t *testing.T) {
			store := &fakeStore{}
			c := New(config(), store)
			c.now = func() time.Time { return time.Unix(2000000000, 0) }
			old := tokens{Access: "old-access", Refresh: "old-refresh", ExpiresIn: 3600, ExpiresAt: 1999999900, AccountID: "fixture-account", InstallationID: "fixture-installation"}
			store.b, _ = json.Marshal(old)
			c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/account/api/reroute/desktop/refresh":
					if failure == "refresh" {
						return nil, errors.New("模拟刷新失败")
					}
					next := old
					next.Access, next.Refresh = "new-access", "new-refresh"
					return response(next), nil
				case "/account/api/reroute/desktop/me":
					if failure == "me" {
						return nil, errors.New("模拟身份读取失败")
					}
					return response(map[string]string{"accountId": "other-account", "installationId": old.InstallationID}), nil
				default:
					t.Fatalf("意外请求: %s", r.URL.Path)
					return nil, nil
				}
			})
			if session, err := c.RequireSession(context.Background()); !errors.Is(err, ErrSessionExpired) || session != (Session{}) {
				t.Fatalf("刷新验证失败仍返回会话: %+v, %v", session, err)
			}
			if session, err := c.LocalSession(); err == nil || session != (Session{}) {
				t.Fatalf("刷新验证失败却持久化了可用会话: %+v, %v", session, err)
			}
		})
	}
}

func TestIdentityRejectionDisablesLocalSession(t *testing.T) {
	for _, lifetime := range []struct {
		name    string
		seconds int64
	}{{"unexpired", 3600}, {"nearExpiry", 30}} {
		for _, failure := range []string{"unauthorized", "forbidden", "accountMismatch", "installationMismatch"} {
			t.Run(lifetime.name+"/"+failure, func(t *testing.T) {
				now := time.Unix(2000000000, 0)
				store := &fakeStore{}
				c := New(config(), store)
				c.now = func() time.Time { return now }
				old := tokens{Access: "old-access", Refresh: "old-refresh", ExpiresIn: 3600, ExpiresAt: now.Unix() + lifetime.seconds, AccountID: "fixture-account", InstallationID: "fixture-installation"}
				store.b, _ = json.Marshal(old)
				var refreshes, reads int
				c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
					switch r.URL.Path {
					case "/account/api/reroute/desktop/refresh":
						refreshes++
						var body map[string]string
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["refreshToken"] != old.Refresh {
							t.Errorf("刷新请求错误: %+v, %v", body, err)
						}
						next := old
						next.Access, next.Refresh = "new-access", "new-refresh"
						return response(next), nil
					case "/account/api/reroute/desktop/me":
						reads++
						access := old.Access
						if lifetime.seconds <= 60 {
							access = "new-access"
						}
						if r.Header.Get("Authorization") != "Bearer "+access {
							t.Error("身份验证使用了错误的令牌")
						}
						if failure == "unauthorized" || failure == "forbidden" {
							resp := response(map[string]string{"error": "identity rejected"})
							resp.StatusCode = http.StatusUnauthorized
							if failure == "forbidden" {
								resp.StatusCode = http.StatusForbidden
							}
							return resp, nil
						}
						account, installation := old.AccountID, old.InstallationID
						if failure == "accountMismatch" {
							account = "other-account"
						} else {
							installation = "other-installation"
						}
						return response(map[string]string{"accountId": account, "installationId": installation}), nil
					case "/account/api/reroute/desktop/logout":
						return response(map[string]any{"status": "completed", "providerRevoked": true}), nil
					default:
						t.Errorf("意外请求: %s", r.URL.Path)
						return nil, errors.New("意外账户请求")
					}
				})
				if session, err := c.LocalSession(); err != nil || session == (Session{}) {
					t.Fatalf("身份拒绝前旧会话不可用: %+v, %v", session, err)
				}
				if status := c.Status(context.Background()); status.State == "signedIn" {
					t.Errorf("明确身份拒绝后仍报告登录: %+v", status)
				}
				wantRefreshes := 0
				if lifetime.seconds <= 60 {
					wantRefreshes = 1
				}
				if reads != 1 || refreshes != wantRefreshes {
					t.Errorf("未覆盖预期身份验证路径: refresh=%d, me=%d", refreshes, reads)
				}
				fresh := New(config(), store)
				fresh.now = c.now
				for i, client := range []*Client{c, fresh} {
					if session, err := client.LocalSession(); err == nil || session != (Session{}) {
						t.Errorf("客户端 %d 在明确身份拒绝后仍可本地授权: %+v, %v", i, session, err)
					}
				}
			})
		}
	}
}

func TestTemporaryIdentityFailureKeepsUnexpiredOfflineSession(t *testing.T) {
	for _, failure := range []string{"network", "unavailable"} {
		t.Run(failure, func(t *testing.T) {
			now := time.Unix(2000000000, 0)
			store := &fakeStore{}
			c := New(config(), store)
			c.now = func() time.Time { return now }
			old := tokens{Access: "old-access", Refresh: "old-refresh", ExpiresIn: 3600, ExpiresAt: now.Unix() + 3600, AccountID: "fixture-account", InstallationID: "fixture-installation"}
			store.b, _ = json.Marshal(old)
			reads := 0
			c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/account/api/reroute/desktop/me" {
					t.Errorf("意外请求: %s", r.URL.Path)
					return nil, errors.New("意外账户请求")
				}
				reads++
				if r.Header.Get("Authorization") != "Bearer "+old.Access {
					t.Error("身份验证使用了错误的令牌")
				}
				if failure == "network" {
					return nil, errors.New("模拟临时网络故障")
				}
				resp := response(map[string]string{"error": "temporarily unavailable"})
				resp.StatusCode = http.StatusServiceUnavailable
				return resp, nil
			})
			if status := c.Status(context.Background()); status.State == "signedIn" {
				t.Errorf("临时身份读取失败被报告为在线验证成功: %+v", status)
			}
			if reads != 1 {
				t.Fatalf("未请求身份接口: me=%d", reads)
			}
			fresh := New(config(), store)
			fresh.now = c.now
			for i, client := range []*Client{c, fresh} {
				if session, err := client.LocalSession(); err != nil || session != (Session{AccountID: old.AccountID, InstallationID: old.InstallationID}) {
					t.Errorf("客户端 %d 因临时故障丢失未过期离线会话: %+v, %v", i, session, err)
				}
			}
		})
	}
}

func TestRequireSessionRecoversRotatedTokensAfterTemporaryIdentityFailure(t *testing.T) {
	for _, failure := range []string{"network", "unavailable"} {
		t.Run(failure, func(t *testing.T) {
			now := time.Unix(2000000000, 0)
			store := &fakeStore{}
			c := New(config(), store)
			c.now = func() time.Time { return now }
			old := tokens{Access: "old-access", Refresh: "old-refresh", ExpiresIn: 3600, ExpiresAt: now.Unix() - 1, AccountID: "fixture-account", InstallationID: "fixture-installation"}
			store.b, _ = json.Marshal(old)
			next := old
			next.Access, next.Refresh = "new-access", "new-refresh"
			oldRefreshes, reads := 0, 0
			c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/account/api/reroute/desktop/refresh":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("刷新请求无法解析: %v", err)
						return nil, err
					}
					if body["refreshToken"] == old.Refresh {
						oldRefreshes++
						if oldRefreshes == 1 {
							return response(next), nil
						}
						t.Error("再次消费了轮换后已失效的旧 refresh token")
					} else if body["refreshToken"] == next.Refresh {
						return response(next), nil
					} else {
						t.Error("刷新请求使用了未知令牌")
					}
					resp := response(map[string]string{"error": "invalid_grant"})
					resp.StatusCode = http.StatusUnauthorized
					return resp, nil
				case "/account/api/reroute/desktop/me":
					reads++
					if r.Header.Get("Authorization") != "Bearer "+next.Access {
						t.Error("恢复身份时未使用轮换后的 access token")
					}
					if reads == 1 {
						if failure == "network" {
							return nil, errors.New("模拟临时身份网络故障")
						}
						resp := response(map[string]string{"error": "temporarily unavailable"})
						resp.StatusCode = http.StatusServiceUnavailable
						return resp, nil
					}
					return response(map[string]string{"accountId": old.AccountID, "installationId": old.InstallationID}), nil
				default:
					t.Errorf("意外请求: %s", r.URL.Path)
					return nil, errors.New("意外账户请求")
				}
			})
			if session, err := c.RequireSession(context.Background()); err == nil || session != (Session{}) {
				t.Errorf("轮换后身份尚未验证却返回会话: %+v, %v", session, err)
			}
			if oldRefreshes != 1 || reads != 1 {
				t.Fatalf("第一次请求未覆盖轮换后身份失败: refresh=%d, me=%d", oldRefreshes, reads)
			}
			fresh := New(config(), store)
			fresh.now = c.now
			for i, client := range []*Client{c, fresh} {
				if session, err := client.LocalSession(); err == nil || session != (Session{}) {
					t.Errorf("客户端 %d 将待验证轮换令牌用于本地授权: %+v, %v", i, session, err)
				}
			}
			if session, err := c.RequireSession(context.Background()); err != nil || session != (Session{AccountID: old.AccountID, InstallationID: old.InstallationID}) {
				t.Errorf("临时身份故障恢复后无法恢复会话: %+v, %v", session, err)
			}
			if oldRefreshes != 1 || reads != 2 {
				t.Errorf("恢复未复用轮换结果重新验证身份: oldRefresh=%d, me=%d", oldRefreshes, reads)
			}
			stored, err := fresh.read()
			if err != nil || stored.Access != next.Access || stored.Refresh != next.Refresh {
				t.Error("恢复后共享存储未保留轮换令牌")
			}
			if session, err := fresh.LocalSession(); err != nil || session != (Session{AccountID: old.AccountID, InstallationID: old.InstallationID}) {
				t.Errorf("恢复后新客户端无法本地授权: %+v, %v", session, err)
			}
		})
	}
}

func TestLocalSessionDoesNotWaitForAccountRead(t *testing.T) {
	c := New(config(), &fakeStore{})
	if err := c.keep(tokens{Access: "fixture-access", Refresh: "fixture-refresh", ExpiresIn: 3600, AccountID: "fixture-account", InstallationID: "fixture-installation"}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	c.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/account/api/reroute/desktop/me" {
			t.Errorf("意外请求: %s", r.URL.Path)
		}
		close(entered)
		<-release
		return response(map[string]string{"accountId": "fixture-account", "installationId": "fixture-installation"}), nil
	})
	statusDone := make(chan Status, 1)
	localFinished := make(chan struct{})
	go func() { statusDone <- c.Status(context.Background()) }()
	t.Cleanup(func() {
		close(release)
		if status := <-statusDone; status.State != "signedIn" {
			t.Errorf("账户读取失败: %+v", status)
		}
		<-localFinished
	})
	<-entered
	localDone := make(chan error, 1)
	go func() {
		defer close(localFinished)
		session, err := c.LocalSession()
		if err == nil && session != (Session{AccountID: "fixture-account", InstallationID: "fixture-installation"}) {
			err = errors.New("本机会话身份不匹配")
		}
		localDone <- err
	}()
	select {
	case err := <-localDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		// 先释放网络请求，让失败路径也能回收全部协程。
		t.Error("本机会话被暂停的 /me 请求阻塞")
	}
}
