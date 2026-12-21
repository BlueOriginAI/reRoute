//go:build !dev

package gui

import (
	"context"

	"github.com/remocode/reroute/internal/provider"
)

func devTrayUsageChanged() {}

func devTrayUsageCards(context.Context, []string) ([]provider.SubscriptionQuota, bool, error) {
	return nil, false, nil
}
