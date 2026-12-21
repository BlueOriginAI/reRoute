//go:build darwin

package acctswitch

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/remocode/reroute/internal/proc"
	"github.com/remocode/reroute/internal/securestore"
)

const (
	securityBin       = "/usr/bin/security"
	maxSecurityCmdLen = 4096
	secNotFoundCode   = 44
)

// macSecurityStore accesses the macOS login keychain through /usr/bin/security
// so items share /usr/bin/security's ACL with Antigravity's go-keyring and
// Claude Code, avoiding prompts across ad-hoc rebuilds. Writes pass through
// `security -i` on stdin so secrets stay off the process list.
type macSecurityStore struct{}

func defaultSecretStore() securestore.Store {
	return macSecurityStore{}
}

func (macSecurityStore) Read(service, account string) ([]byte, error) {
	if service == "" || account == "" {
		return nil, fmt.Errorf("invalid credential identifier")
	}
	cmd := proc.Command(securityBin, "find-generic-password", "-s", service, "-a", account, "-w")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == secNotFoundCode {
			return nil, securestore.ErrNotFound
		}
		return nil, fmt.Errorf("security find-generic-password: %w", err)
	}
	trimmed := strings.TrimRight(string(out), "\r\n")
	// macOS `security -w` emits hex when a stored secret contains newlines or
	// non-ASCII bytes. Decode hex only if it decodes to valid JSON or UTF-8 with
	// control/non-ASCII bytes (never corrupt plain ASCII strings).
	if len(trimmed) > 0 && len(trimmed)%2 == 0 && isHexString(trimmed) {
		if dec, derr := hex.DecodeString(trimmed); derr == nil && (bytes.HasPrefix(bytes.TrimSpace(dec), []byte("{")) || bytes.HasPrefix(dec, []byte(agKeyringPrefix))) {
			return dec, nil
		}
	}
	return []byte(trimmed), nil
}

func (macSecurityStore) Write(service, account string, data []byte) error {
	if service == "" || account == "" {
		return fmt.Errorf("invalid credential identifier")
	}
	var line string
	if needsHexFlag(data) {
		line = fmt.Sprintf("add-generic-password -U -s %s -a %s -X %s\n",
			securityQuote(service), securityQuote(account), hex.EncodeToString(data))
	} else {
		line = fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n",
			securityQuote(service), securityQuote(account), securityQuote(string(data)))
	}
	if len(line) > maxSecurityCmdLen {
		return fmt.Errorf("secret exceeds keychain interactive line limit")
	}
	cmd := proc.Command(securityBin, "-i")
	cmd.Stdin = strings.NewReader(line)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("security add-generic-password: %w", err)
	}
	// `security -i` exits 0 even on command failure, so non-empty stderr is the error signal.
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return fmt.Errorf("security add-generic-password: %s", msg)
	}
	return nil
}

func (macSecurityStore) Delete(service, account string) error {
	if service == "" || account == "" {
		return nil
	}
	cmd := proc.Command(securityBin, "delete-generic-password", "-s", service, "-a", account)
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == secNotFoundCode {
			return nil
		}
		return fmt.Errorf("security delete-generic-password: %w", err)
	}
	return nil
}

func securityQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func needsHexFlag(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return true
		}
	}
	return false
}
