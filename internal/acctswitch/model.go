// Package acctswitch manages local multi-account credentials and direct
// official-client switching for Antigravity, Codex, and Claude Code.
// It never proxies model requests, syncs credentials to the cloud, auto-rotates
// accounts, or emits telemetry.
package acctswitch

import (
	"errors"
	"time"
)

// Provider identifies a supported official client.
type Provider string

const (
	ProviderAntigravity Provider = "antigravity"
	ProviderCodex       Provider = "codex"
	ProviderClaude      Provider = "claude"
)

// AllProviders lists the providers in the menu bar tab order.
var AllProviders = []Provider{
	ProviderAntigravity,
	ProviderCodex,
	ProviderClaude,
}

// Valid reports whether p is a supported provider.
func (p Provider) Valid() bool {
	switch p {
	case ProviderAntigravity, ProviderCodex, ProviderClaude:
		return true
	default:
		return false
	}
}

// Sentinel errors returned by switch and storage operations.
var (
	ErrBusy           = errors.New("another account operation is already in progress")
	ErrNotFound       = errors.New("account not found")
	ErrVerifyFailed   = errors.New("credential verification failed after write")
	ErrRollbackFailed = errors.New("failed to restore previous credential after write error")
	ErrClientRunning  = errors.New("official client did not exit within timeout")
	ErrReauthRequired = errors.New("account session expired; please sign in again")
	ErrUnsupported    = errors.New("unsupported client credential configuration")
	ErrNotInstalled   = errors.New("official client is not installed")
	ErrCancelled      = errors.New("operation cancelled")
)

// OperationKind identifies the active exclusive user operation.
type OperationKind string

const (
	OpIdle       OperationKind = ""
	OpAdding     OperationKind = "adding"
	OpSwitching  OperationKind = "switching"
	OpRemoving   OperationKind = "removing"
	OpLaunching  OperationKind = "launching"
	OpRefreshing OperationKind = "refreshing"
)

// SwitchStep identifies the current phase of an account switch.
type SwitchStep string

const (
	StepPreparing SwitchStep = "preparing"
	StepClosing   SwitchStep = "closing"
	StepWriting   SwitchStep = "writing"
	StepLaunching SwitchStep = "launching"
)

// Operation describes an in-progress user operation shown in the panel.
type Operation struct {
	Kind      OperationKind `json:"kind"`
	Provider  Provider      `json:"provider,omitempty"`
	AccountID string        `json:"accountId,omitempty"`
	Step      SwitchStep    `json:"step,omitempty"`
	HasURL    bool          `json:"hasUrl,omitempty"`
	StartedAt time.Time     `json:"startedAt,omitempty"`
}

// Snapshot is the sanitized state served to the panel UI. It never contains
// tokens, refresh tokens, or cookies.
type Snapshot struct {
	Providers map[Provider]ProviderSnapshot `json:"providers"`
	Operation *Operation                    `json:"operation,omitempty"`
	UpdatedAt time.Time                     `json:"updatedAt"`
}

// ProviderSnapshot holds the display status and saved accounts for one client.
type ProviderSnapshot struct {
	Provider         Provider      `json:"provider"`
	Installed        bool          `json:"installed"`
	DesktopInstalled bool          `json:"desktopInstalled"`
	Running          bool          `json:"running"`
	Version          string        `json:"version,omitempty"`
	ActiveID         string        `json:"activeId,omitempty"`
	ProxyActive      bool          `json:"proxyActive,omitempty"`
	Accounts         []AccountView `json:"accounts"`
	LastError        string        `json:"lastError,omitempty"`
	LastRefreshAt    *time.Time    `json:"lastRefreshAt,omitempty"`
}

// AccountView is the UI-safe representation of a saved account.
type AccountView struct {
	ID          string     `json:"id"`
	Provider    Provider   `json:"provider"`
	Email       string     `json:"email,omitempty"`
	Name        string     `json:"name,omitempty"`
	Workspace   string     `json:"workspace,omitempty"`
	Plan        string     `json:"plan,omitempty"`
	Active      bool       `json:"active"`
	NeedsReauth bool       `json:"needsReauth,omitempty"`
	Quota       *QuotaView `json:"quota,omitempty"`
	QuotaError  string     `json:"quotaError,omitempty"`
	AddedAt     time.Time  `json:"addedAt,omitempty"`
}

// QuotaView holds remaining-allowance bars for an account.
type QuotaView struct {
	Groups    []QuotaGroup `json:"groups"`
	FetchedAt time.Time    `json:"fetchedAt"`
}

// QuotaGroup represents one model family row (e.g. Gemini, Claude, Argon, or Codex).
type QuotaGroup struct {
	ID      string        `json:"id"`
	Label   string        `json:"label"`
	Windows []QuotaWindow `json:"windows"`
}

// QuotaWindow represents one rate-limit window (e.g. 5h or weekly).
type QuotaWindow struct {
	Kind      string     `json:"kind"` // "5h", "weekly", or "extra"
	Label     string     `json:"label,omitempty"`
	Remaining float64    `json:"remaining"` // 0.0 to 1.0
	ResetAt   *time.Time `json:"resetAt,omitempty"`
}

// SwitchPreview is returned before a confirmed switch so the user knows which
// processes will be closed and whether a proxy conflict exists.
type SwitchPreview struct {
	Provider      Provider `json:"provider"`
	AccountID     string   `json:"accountId"`
	AccountLabel  string   `json:"accountLabel"`
	Processes     []string `json:"processes"`
	ProxyActive   bool     `json:"proxyActive"`
	ClientRunning bool     `json:"clientRunning"`
}

// SwitchResult reports the outcome of a confirmed switch.
type SwitchResult struct {
	Switched       bool   `json:"switched"`
	LaunchFailed   bool   `json:"launchFailed,omitempty"`
	RollbackFailed bool   `json:"rollbackFailed,omitempty"`
	Message        string `json:"message,omitempty"`
}
