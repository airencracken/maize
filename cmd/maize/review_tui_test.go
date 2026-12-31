//go:build tui

package main

import (
	"github.com/airencracken/maize/internal/kernel"
	"os"
	"path/filepath"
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

func TestPreviewDiscardsStaleResults(t *testing.T) {
	r := &review.Report{Schema: "maize.review/v2", Sources: []review.Source{{ID: "base"}, {ID: "target"}},
		Rows:    []review.Row{{Symbol: "CONFIG_FOO", Values: map[string]string{"base": "y", "target": "m"}, Change: "changed"}},
		Pending: map[string]string{}}
	d := &desk{report: r, width: 100, height: 24}
	d.evaluate = func(req map[kernel.Symbol]kernel.State) (*review.Preview, error) {
		return &review.Preview{Rejected: len(req)}, nil
	}
	d.filter()
	first := d.Init()
	if _, cmd := d.Update(tea.KeyPressMsg{Code: tea.KeySpace}); cmd != nil || r.Pending["CONFIG_FOO"] != "base" {
		t.Fatal("expected queued change")
	}
	_, second := d.Update(first())
	if r.Preview != nil || second == nil {
		t.Fatal("stale result accepted")
	}
	if err := writeFragment(r, filepath.Join(t.TempDir(), "blocked")); err == nil {
		t.Fatal("export during evaluation")
	}
	d.Update(second())
	if r.Preview.Rejected != 1 || d.busy {
		t.Fatal("new result lost")
	}
	d.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	if !strings.Contains(d.render(), "1 rejected") {
		t.Fatal(d.render())
	}
}

func TestLivePreviewCacheTracksValuesAndRetriesFailures(t *testing.T) {
	r := &review.Report{Sources: []review.Source{{ID: "base"}, {ID: "target"}}, Rows: []review.Row{
		{Symbol: "CONFIG_FOO", Values: map[string]string{"base": "y", "target": "n"}},
	}, Pending: map[string]string{}}
	calls := 0
	d := &desk{report: r, evaluate: func(req map[kernel.Symbol]kernel.State) (*review.Preview, error) {
		calls++
		if calls == 1 {
			return nil, os.ErrInvalid
		}
		return &review.Preview{Release: req["FOO"].ConfigValue()}, nil
	}}
	for _, id := range []string{"base", "base", "set:m", "set:y"} {
		r.Pending["CONFIG_FOO"] = id
		if cmd := d.refresh(); cmd != nil {
			d.Update(cmd())
		}
	}
	if calls != 3 || r.Preview == nil || r.Preview.Release != "y" || d.failure != "" {
		t.Fatal(calls, r.Preview, d.failure)
	}
}

func TestBootViewShowsExternalModules(t *testing.T) {
	d := &desk{width: 110, height: 25, plain: true, report: &review.Report{Modules: &review.ModuleReport{Release: "6.15-custom", Packages: []review.ModuleOwner{{CPV: "sys-fs/zfs-2", State: "target_missing"}}}}}
	d.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if screen := d.render(); !strings.Contains(screen, "6.15-custom") || !strings.Contains(screen, "sys-fs/zfs-2") || !strings.Contains(screen, "Rebuild candidate") {
		t.Fatal(screen)
	}
}

func TestNormalBootConfirmation(t *testing.T) {
	s := rescueScreen{title: "Normal boot", text: "Image withheld", width: 90, height: 10}
	if !strings.Contains(s.View().Content, "Normal boot") || strings.Contains(s.View().Content, "y create") {
		t.Fatal(s.View())
	}
	s.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if s.confirmed {
		t.Fatal("confirmed a blocked image")
	}
	s.build = true
	s.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if !s.confirmed {
		t.Fatal("ready image was not confirmed")
	}
}

func TestEvidenceKeys(t *testing.T) {
	d := desk{hasEvidence: true, plain: true, width: 100, height: 26, report: &review.Report{
		Sources: []review.Source{{ID: "target"}}, Rows: []review.Row{
			{Symbol: "CONFIG_A", Change: "changed"},
			{Symbol: "CONFIG_B", Change: "same", Running: "y", Evidence: []review.Evidence{{Kind: "device", Detail: "Renoir", Source: "Kbuild:2"}}},
		},
	}}
	d.filter()
	d.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	if len(d.items) != 1 || d.items[0] != 1 || !strings.Contains(d.render(), "Renoir") || !strings.Contains(d.render(), "Running kernel") {
		t.Fatal(d.render())
	}
	d.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if len(d.items) != 2 {
		t.Fatal(d.render())
	}
}

func TestStorageFocusAndWarning(t *testing.T) {
	d := desk{plain: true, width: 90, height: 22, report: &review.Report{
		Sources: []review.Source{{ID: "base"}, {ID: "target"}}, Storage: &review.StorageReview{},
		Rows:    []review.Row{{Symbol: "CONFIG_A", Change: "changed"}, {Symbol: "CONFIG_DM_CRYPT", Change: "same", Evidence: []review.Evidence{{Kind: "storage", Detail: "cryptroot"}}}},
		Preview: &review.Preview{StorageChanges: 1},
	}, evaluate: func(map[kernel.Symbol]kernel.State) (*review.Preview, error) { return nil, nil }}
	d.filter()
	d.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if len(d.items) != 1 || d.items[0] != 1 || !strings.Contains(d.render(), "cryptroot") || !strings.Contains(d.render(), "Check root (1)") {
		t.Fatal(d.render())
	}
	d.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if !strings.Contains(d.render(), "Storage and boot") {
		t.Fatal(d.render())
	}
}
