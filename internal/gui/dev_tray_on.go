//go:build dev

package gui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"github.com/remocode/reroute/internal/provider"
)

var devTrayWake atomic.Pointer[chan struct{}]

// devTrayUsageChanged wakes the shell without holding up a settings write or
// a provider's account-change hook. The bridge coalesces pending notifications.
func devTrayUsageChanged() {
	if wake := devTrayWake.Load(); wake != nil {
		select {
		case *wake <- struct{}{}:
		default:
		}
	}
}

// devTrayUsageBridge belongs to the backend's lifetime. Only the shell has a
// native tray callback; provider refreshes and settings writes happen here.
func devTrayUsageBridge(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	wake := make(chan struct{}, 1)
	devTrayWake.Store(&wake)
	onTrayUsage = devTrayUsageChanged
	provider.OnSubscriptionUsage(devTrayUsageChanged)
	provider.OnServedMoved(devTrayUsageChanged)
	control := os.Getenv("REROUTE_DEV_CONTROL")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				requestCtx, stop := context.WithTimeout(ctx, 2*time.Second)
				req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://"+control+"/tray-usage", nil)
				if err == nil {
					var res *http.Response
					res, err = backendClient.Do(req)
					if err == nil {
						res.Body.Close()
						if res.StatusCode != http.StatusNoContent {
							err = fmt.Errorf("status %d", res.StatusCode)
						}
					}
				}
				stop()
				if err != nil && ctx.Err() == nil {
					log.Println("dev tray:", err)
				}
			}
		}
	}()
	// Also refresh after a backend restart, when the shell may have old cards.
	devTrayUsageChanged()
	return func() {
		devTrayWake.CompareAndSwap(&wake, nil)
		provider.OnSubscriptionUsage(nil)
		provider.OnServedMoved(nil)
		cancel()
		<-done
	}
}

// devTrayUsageCards reads the backend's cards in a split shell, including its
// in-memory current-account and quota state. A failed read is handled too, so
// callers can retain their last good cards rather than use stale local state.
func devTrayUsageCards(ctx context.Context, ids []string) (cards []provider.SubscriptionQuota, handled bool, err error) {
	if devRole() != "shell" {
		return nil, false, nil
	}
	q := url.Values{"id": ids}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+os.Getenv("REROUTE_DEV_BACKEND")+"/api/dev/tray-usage?"+q.Encode(), nil)
	if err != nil {
		return nil, true, err
	}
	res, err := backendClient.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, true, fmt.Errorf("dev tray: status %d", res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&cards); err != nil {
		return nil, true, err
	}
	return cards, true, nil
}
