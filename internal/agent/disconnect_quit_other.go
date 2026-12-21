//go:build !darwin

package agent

import (
	"context"
	"time"
)

func (*Agent) CanQuitOnDisconnect() bool                            { return false }
func (*Agent) QuitAfterDisconnect(context.Context, time.Time) error { return nil }
