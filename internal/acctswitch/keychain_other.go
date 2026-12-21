//go:build !darwin

package acctswitch

import "github.com/remocode/reroute/internal/securestore"

func defaultSecretStore() securestore.Store {
	return securestore.System{}
}
