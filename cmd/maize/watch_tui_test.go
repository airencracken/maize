//go:build tui

package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/maize/internal/review"
)

func TestWatchNavigation(t *testing.T) {
	d := watchDesk{width: 100, height: 28, plain: true}
	press := func(k rune) { d.Update(tea.KeyPressMsg{Code: k, Text: string(k)}) }
	events := []review.DeviceEvent{{Action: "connected", Driver: "bound"}, {Action: "present", Label: "bad\x1b[1m", Candidates: []review.Candidate{{Module: "uvcvideo", Source: "reference", Symbol: "CONFIG_USB_VIDEO_CLASS", Running: "n"}}}}
	d.Update(watchMsg{report: review.DeviceReport{Time: time.Now(), Events: events}})
	press('j')
	screen := d.render()
	if !strings.Contains(screen, "CONFIG_USB_VIDEO_CLASS=n") || !strings.Contains(screen, "disabled") || strings.Contains(screen, "\x1b") {
		t.Fatal(screen)
	}
	press('u')
	if len(d.visible()) != 1 || !strings.Contains(d.render(), "Unbound events") {
		t.Fatal(d.render())
	}
	press('u')
	press('j')
	d.Update(watchMsg{report: review.DeviceReport{Time: time.Now(), Events: events[:1]}})
	if d.pos != 2 {
		t.Fatal("lost selection")
	}
	press('g')
	d.Update(watchMsg{report: review.DeviceReport{Time: time.Now(), Events: make([]review.DeviceEvent, 210)}})
	if d.pos != 0 || len(d.records) != 200 {
		t.Fatal(d.pos, len(d.records))
	}
}

func TestDriverReviewNavigation(t *testing.T) {
	d := desk{canReview: true, unobserved: true, hasEvidence: true, report: &review.Report{Rows: []review.Row{
		{Symbol: "CONFIG_USB", Evidence: []review.Evidence{{Kind: "device"}}},
		{Symbol: "CONFIG_CAMERA", Unobserved: &review.Unobserved{Module: "camera"}},
	}}}
	d.filter()
	if len(d.items) != 1 || d.items[0] != 1 {
		t.Fatal(d.items)
	}
	for _, key := range []rune{'e', 'i'} {
		d.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		if len(d.items) != 1 || (d.items[0] == 1) != (key == 'i') {
			t.Fatal(key, d.items)
		}
	}
}
