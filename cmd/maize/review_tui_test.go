//go:build tui

package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/maize/internal/review"
	"github.com/charmbracelet/x/ansi"
)

func TestReviewKeys(t *testing.T) {
	d := &desk{width: 84, height: 20, plain: true, report: &review.Report{
		Sources: []review.Source{{ID: "base", Path: "old"}, {ID: "target", Path: "new"}},
		Rows:    []review.Row{{Symbol: "CONFIG_XFS_FS", Values: map[string]string{"base": "y", "target": "m"}, Change: "modular"}, {Symbol: "CONFIG_PCI", Values: map[string]string{"target": "y", "base": "y"}, Change: "same"}},
		Pending: map[string]string{},
	}}
	d.filter()
	keys := func(keys string) {
		for _, k := range keys {
			d.Update(tea.KeyPressMsg{Code: k, Text: string(k)})
		}
	}
	if len(d.items) != 1 || !strings.Contains(d.render(), "CONFIG_XFS_FS") {
		t.Fatal(d.render())
	}
	keys(" p")
	if !d.pending || len(d.report.Pending) != 1 || len(d.items) != 1 {
		t.Fatal(d.render())
	}
	keys("u")
	if len(d.items) != 0 {
		t.Fatal("undo failed")
	}
	keys("p/pci")
	d.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(d.render(), "CONFIG_PCI") {
		t.Fatal(d.render())
	}
	keys("b")
	if !strings.Contains(d.render(), "Boot entries") {
		t.Fatal(d.render())
	}
	keys("b")
	for _, width := range []int{64, 80, 130} {
		d.width = width
		lines := strings.Split(d.render(), "\n")
		if len(lines) != d.height {
			t.Fatalf("height %d", len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Fatalf("line exceeds %d: %s", width, line)
			}
		}
	}
}
