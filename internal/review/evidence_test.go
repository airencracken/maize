package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/domain"
	"github.com/airencracken/maize/internal/hardware"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
)

func TestDriverEvidence(t *testing.T) {
	tree := t.TempDir()
	fixture(t, tree, "drivers/Kbuild", `# obj-$(CONFIG_WRONG) += wifi-card.o
obj-$(CONFIG_RADIO) += wifi-card.o # ignored.o
obj-$(CONFIG_OTHER) += shared.o
obj-$(CONFIG_RADIO) += shared.o
obj-$(CONFIG_OTHER) += $(driver).o
obj-$(CONFIG_GONE) += gone.o
`)
	fixture(t, tree, "drivers/Makefile", "obj-$(CONFIG_WRONG) += wifi-card.o\n")
	outside := fixture(t, t.TempDir(), "outside", "obj-$(CONFIG_WRONG) += wifi-card.o\n")
	if err := os.Mkdir(filepath.Join(tree, "link"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(tree, "link", "Makefile")); err != nil {
		t.Fatal(err)
	}
	cat, err := kernel.ParseKconfig("Kconfig", strings.NewReader("config RADIO\n\ttristate \"Wireless\"\nconfig OTHER\n\tbool \"Other\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	inv := hardware.Inventory{LoadedModules: []string{"wifi_card", "shared", "gone", "ignored"}, Devices: []hardware.Device{
		{Bus: hardware.BusPCI, ID: hardware.Identifier{Vendor: "1234", Product: "5678", Address: "00:02.0"}, Modules: []string{"wifi_card"}},
	}}
	obs := observations(inv, strings.NewReader("1234  Acme\n\t5678  Falcon\n\t\t0000 0000  Other\n"))
	s := snapshot{drivers: map[kernel.Symbol][]Evidence{}}
	c := Coverage{}
	if err := s.match(t.Context(), tree, obs, cat, &c); err != nil {
		t.Fatal(err)
	}
	row := Row{Symbol: "CONFIG_RADIO", Evidence: s.explain("RADIO", kernel.TypeTristate)}
	if strings.Join(c.Unmatched, ",") != "gone,ignored,shared" || c.Matched != 1 || len(row.Evidence) != 2 || !row.Matches("aCME falcon") || !row.Matches("wifi_card") || !row.Matches("drivers/Kbuild:2") || row.Matches("other") {
		t.Fatalf("%+v %#v", c, row)
	}
	before, err := kernel.ParseConfig("before", strings.NewReader("CONFIG_RADIO=m\nCONFIG_PCI=y\n"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := kernel.ParseConfig("after", strings.NewReader("CONFIG_PCI=n\n"))
	if err != nil {
		t.Fatal(err)
	}
	sim := Simulator{before: before, drivers: s.drivers}
	preview := sim.compare(after, map[kernel.Symbol]kernel.State{"PCI": kernel.No()})
	for _, e := range preview.Changes {
		if e.Symbol == "CONFIG_RADIO" && e.Requested == "" && strings.Contains(strings.Join(e.Hints, " "), "Acme Falcon") {
			return
		}
	}
	t.Fatalf("missing indirect warning: %#v", preview)
}

func TestPackageEvidenceBeforeEdit(t *testing.T) {
	r := Report{Sources: []Source{{ID: "base"}, {ID: "target"}}, snapshot: &snapshot{requirements: map[kernel.Symbol][]recommend.Recommendation{
		"USER_NS": {{Symbol: "USER_NS", Desired: kernel.Yes(), AnyEnabled: true, Disposition: domain.Recommended, Detail: "namespace support", Evidence: []domain.Evidence{{Source: "sys-apps/bubblewrap-1"}}}},
	}}}
	cat, err := kernel.ParseKconfig("Kconfig", strings.NewReader("config USER_NS\n\tbool \"Users\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	r.compare(cat)
	if len(r.Rows) != 1 || !r.Rows[0].Matches("bubblewrap") || !r.Rows[0].Matches("recommended, y") || r.Rows[0].Matches("or m") {
		t.Fatal(r.Rows)
	}
}

func TestEvidenceOffline(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "boot/config-6.9", "CONFIG_WIFI=m\n")
	fixture(t, root, "proc/modules", "wifi 100 0 - Live 0x00\n")
	tree := filepath.Join(root, "linux-6.9")
	fixture(t, tree, "Kconfig", "config WIFI\n\ttristate \"Wireless\"\n")
	fixture(t, tree, "Makefile", "obj-$(CONFIG_WIFI) += wifi.o\n")
	r, err := Load(t.Context(), Options{Root: root, Tree: tree, Evidence: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Coverage == nil || r.Coverage.Observed != 0 || r.Coverage.RunningConfig != "" || !strings.Contains(strings.Join(r.Warnings, " "), "Skipped the host") || len(r.Rows) != 1 || len(r.Rows[0].Evidence) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestTargetSelectRulesBeforeEdits(t *testing.T) {
	target, err := kernel.ParseConfig("test", strings.NewReader("CONFIG_PARENT=y\nCONFIG_FEATURE=y\nCONFIG_OTHER=n\n"))
	if err != nil {
		t.Fatal(err)
	}
	cat, err := kernel.ParseKconfig("Kconfig", strings.NewReader(`config PARENT
	bool "Parent"
	select FEATURE if SOMETHING
config OTHER
	bool "Another"
	select FEATURE
config FEATURE
	bool "Feature"
`))
	if err != nil {
		t.Fatal(err)
	}
	r := Report{Sources: []Source{{ID: "base"}, {ID: "target", config: target}}, snapshot: &snapshot{}}
	r.compare(cat)
	for _, row := range r.Rows {
		if row.Symbol == "CONFIG_FEATURE" && strings.Join(row.Selectors, ",") == "CONFIG_PARENT=y has select FEATURE if SOMETHING" {
			return
		}
	}
	t.Fatal(r.Rows)
}
