//go:build !darwin

package acctswitch

import (
	"context"
	"time"
)

func (osProcessControl) FindMatching(context.Context, []string) ([]ProcInfo, error) {
	return nil, nil
}

func (osProcessControl) Stop(context.Context, []string, time.Duration, bool) error {
	return nil
}

func (osProcessControl) LaunchApp(context.Context, string) error {
	return ErrUnsupported
}
