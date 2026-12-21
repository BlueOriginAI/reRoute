//go:build darwin && cgo

package gui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/remocode/reroute/internal/provider"
)

func TestTrayImageAntigravityIcon(t *testing.T) {
	bird, err := os.ReadFile("tray.png")
	if err != nil {
		t.Fatal(err)
	}
	card := provider.SubscriptionQuota{
		Provider: trayAntigravityGemini5h,
		Name:     "Antigravity · test@example.com",
		Icon:     "antigravity",
		Windows:  []provider.QuotaWindow{{Name: "Gemini 5h", Used: 66, Span: 5 * time.Hour}},
	}
	cells, label, _ := trayUsageView([]provider.SubscriptionQuota{card}, time.Now(), true, false)
	if label != "34%" || len(cells) != 1 {
		t.Fatalf("unexpected view: label=%q cells=%+v", label, cells)
	}
	for _, dark := range []bool{false, true} {
		b, w, h := trayImagePNG(cells, bird, 22, 2, dark, false)
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("dark=%v decode: %v", dark, err)
		}
		if h != 44 || w <= 56 {
			t.Fatalf("dark=%v unexpected size %dx%d", dark, w, h)
		}
		// Icon sits beside the 44px bird and 4px gap; digits follow it.
		iconInk := inkIn(img, image.Rect(46, 0, 78, h), dark)
		digitInk := inkIn(img, image.Rect(78, 0, w, h), dark)
		if iconInk < 40 || digitInk < 40 {
			t.Fatalf("dark=%v missing ink: icon=%d digit=%d", dark, iconInk, digitInk)
		}
	}
}
