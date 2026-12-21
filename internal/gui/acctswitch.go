package gui

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/remocode/reroute/internal/acctswitch"
	"github.com/remocode/reroute/internal/settings"
)

var (
	acctSwitchMu  sync.Mutex
	acctSwitchMgr *acctswitch.Manager
)

func getAcctSwitchManager() *acctswitch.Manager {
	acctSwitchMu.Lock()
	defer acctSwitchMu.Unlock()
	if acctSwitchMgr == nil {
		acctSwitchMgr = acctswitch.NewManager(settings.Dir(), nil, nil)
	}
	return acctSwitchMgr
}

func notifyTrayUsage() {
	if onTrayUsage != nil {
		onTrayUsage()
	}
}

func writeAcctSwitchErr(rw http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal"
	switch {
	case errors.Is(err, acctswitch.ErrBusy):
		status = http.StatusConflict
		code = "busy"
	case errors.Is(err, acctswitch.ErrNotFound):
		status = http.StatusNotFound
		code = "not_found"
	case errors.Is(err, acctswitch.ErrReauthRequired):
		status = http.StatusUnauthorized
		code = "reauth_required"
	case errors.Is(err, acctswitch.ErrClientRunning):
		status = http.StatusConflict
		code = "client_running"
	case errors.Is(err, acctswitch.ErrVerifyFailed):
		status = http.StatusUnprocessableEntity
		code = "verify_failed"
	case errors.Is(err, acctswitch.ErrRollbackFailed):
		status = http.StatusInternalServerError
		code = "rollback_failed"
	case errors.Is(err, acctswitch.ErrNotInstalled):
		status = http.StatusBadRequest
		code = "not_installed"
	case errors.Is(err, acctswitch.ErrUnsupported):
		status = http.StatusBadRequest
		code = "unsupported"
	case errors.Is(err, acctswitch.ErrCancelled):
		status = http.StatusRequestTimeout
		code = "cancelled"
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(map[string]any{
		"error": err.Error(),
		"code":  code,
	})
}

func acctSwitchRoutes(mux *http.ServeMux, w Windows) {
	mux.HandleFunc("GET /api/acctswitch/snapshot", func(rw http.ResponseWriter, r *http.Request) {
		snap, err := getAcctSwitchManager().Snapshot(r.Context())
		if err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		writeJSON(rw, snap)
	})

	mux.HandleFunc("POST /api/acctswitch/refresh", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider acctswitch.Provider `json:"provider"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		snap, err := getAcctSwitchManager().Refresh(r.Context(), body.Provider)
		if err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		if body.Provider == "" || body.Provider == acctswitch.ProviderAntigravity {
			notifyTrayUsage()
		}
		writeJSON(rw, snap)
	})

	mux.HandleFunc("POST /api/acctswitch/login", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider acctswitch.Provider `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		acct, err := getAcctSwitchManager().StartLogin(r.Context(), body.Provider)
		if err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		if body.Provider == acctswitch.ProviderAntigravity {
			notifyTrayUsage()
		}
		writeJSON(rw, acct)
	})

	mux.HandleFunc("POST /api/acctswitch/login/cancel", func(rw http.ResponseWriter, r *http.Request) {
		ok := getAcctSwitchManager().CancelLogin()
		writeJSON(rw, map[string]bool{"cancelled": ok})
	})

	mux.HandleFunc("POST /api/acctswitch/login/copy", func(rw http.ResponseWriter, r *http.Request) {
		u := getAcctSwitchManager().PendingLoginURL()
		if u == "" {
			http.Error(rw, "no active login URL", http.StatusNotFound)
			return
		}
		if w == nil || !w.Copy(u) {
			http.Error(rw, "clipboard unavailable", http.StatusNotImplemented)
			return
		}
		writeJSON(rw, map[string]bool{"copied": true})
	})

	mux.HandleFunc("POST /api/acctswitch/switch/preview", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider  acctswitch.Provider `json:"provider"`
			AccountID string              `json:"accountId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		prev, err := getAcctSwitchManager().PrepareSwitch(r.Context(), body.Provider, body.AccountID)
		if err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		writeJSON(rw, prev)
	})

	mux.HandleFunc("POST /api/acctswitch/switch", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider  acctswitch.Provider `json:"provider"`
			AccountID string              `json:"accountId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		res, err := getAcctSwitchManager().Switch(r.Context(), body.Provider, body.AccountID)
		if err != nil {
			if res != nil && res.RollbackFailed {
				rw.Header().Set("Content-Type", "application/json")
				rw.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(rw).Encode(map[string]any{
					"error":          err.Error(),
					"code":           "rollback_failed",
					"rollbackFailed": true,
				})
				return
			}
			writeAcctSwitchErr(rw, err)
			return
		}
		if body.Provider == acctswitch.ProviderAntigravity {
			notifyTrayUsage()
		}
		writeJSON(rw, res)
	})

	mux.HandleFunc("POST /api/acctswitch/remove", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider  acctswitch.Provider `json:"provider"`
			AccountID string              `json:"accountId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := getAcctSwitchManager().RemoveAccount(r.Context(), body.Provider, body.AccountID); err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		if body.Provider == acctswitch.ProviderAntigravity {
			notifyTrayUsage()
		}
		writeJSON(rw, map[string]bool{"removed": true})
	})

	mux.HandleFunc("POST /api/acctswitch/launch", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider acctswitch.Provider `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := getAcctSwitchManager().LaunchClient(r.Context(), body.Provider); err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		writeJSON(rw, map[string]bool{"launched": true})
	})

	mux.HandleFunc("POST /api/acctswitch/stop", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider acctswitch.Provider `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := getAcctSwitchManager().StopClient(r.Context(), body.Provider); err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		writeJSON(rw, map[string]bool{"stopped": true})
	})

	mux.HandleFunc("POST /api/acctswitch/restart", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider acctswitch.Provider `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(rw, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := getAcctSwitchManager().RestartClient(r.Context(), body.Provider); err != nil {
			writeAcctSwitchErr(rw, err)
			return
		}
		writeJSON(rw, map[string]bool{"restarted": true})
	})
}
