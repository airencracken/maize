package app_test

import (
	"context"
	"github.com/airencracken/maize/internal/app"
	"github.com/airencracken/maize/internal/domain"
	maizegentoo "github.com/airencracken/maize/internal/gentooling"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditKeepBuiltinIsActuallyKept(t *testing.T) {
	c, err := kernel.ParseConfig("working", strings.NewReader("CONFIG_BTRFS_FS=y\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := recommend.Kernel(c, []domain.Decision{{Capability: "filesystem.btrfs", Disposition: domain.Recommended}}, recommend.KernelBindings())
	if err != nil {
		t.Fatal(err)
	}
	if r[0].Action != recommend.ActionKeep {
		t.Fatalf("recommendation is not keep: %+v", r[0])
	}
	proposal, err := app.CandidateConfig(app.Inspection{CurrentConfig: c, Recommendations: r})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := kernel.ParseSymbol("BTRFS_FS")
	e, _ := proposal.Get(s)
	if e.State != kernel.Yes() {
		t.Fatalf("keep recommendation downgraded working built-in Btrfs from y to %s", e.State.ConfigValue())
	}
}

func TestAuditAbsentDisabledSymbolSatisfiesRequirement(t *testing.T) {
	c, err := kernel.ParseConfig("target", strings.NewReader("CONFIG_OTHER=y\n"))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := kernel.ParseSymbol("REMOVED")
	err = app.ValidateRequiredRecommendations(kernel.TargetValidation{Config: c}, []recommend.Recommendation{{Symbol: s, Desired: kernel.No(), Disposition: domain.Required}})
	if err != nil {
		t.Fatalf("removed/undefined symbol is disabled but rejected: %v", err)
	}
}

func TestAuditBooleanKernelPolicyCanEnableBoolean(t *testing.T) {
	tree := t.TempDir()
	write := func(name string, data []byte, mode os.FileMode) {
		p := filepath.Join(tree, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	conf, err := os.ReadFile("/usr/src/linux-6.0.5-gentoo/scripts/kconfig/conf")
	if err != nil {
		t.Skip("real Kconfig conf unavailable")
	}
	write("scripts/kconfig/conf", conf, 0755)
	write("Makefile", []byte("olddefconfig:\n\t@true\n"), 0644)
	write("Kconfig", []byte("mainmenu \"Audit\"\nconfig BOOLEAN\n\tbool \"Boolean requirement\"\n\tdefault n\n"), 0644)
	c, err := kernel.ParseConfig("working", strings.NewReader("# CONFIG_BOOLEAN is not set\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := recommend.PackageKernelPolicy(c, []maizegentoo.PackageKernelRequirement{{Symbol: "BOOLEAN", Active: true, Expectation: maizegentoo.KernelEnabled, Severity: maizegentoo.KernelFatal}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := app.CandidateConfig(app.Inspection{CurrentConfig: c, Recommendations: r})
	if err != nil {
		t.Fatal(err)
	}
	v, err := kernel.ValidateTarget(context.Background(), tree, proposal)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.ValidateRequiredRecommendations(v, r); err != nil {
		t.Fatalf("plain boolean can be enabled, but Maize requested m and target rejected it: %v", err)
	}
}

func TestRequiredPackageEnabledPolicyAcceptsModules(t *testing.T) {
	config, err := kernel.ParseConfig("working", strings.NewReader("# CONFIG_DRIVER is not set\n"))
	if err != nil {
		t.Fatal(err)
	}
	recommendations, err := recommend.PackageKernelPolicy(config, []maizegentoo.PackageKernelRequirement{{
		Symbol: "DRIVER", Active: true, Expectation: maizegentoo.KernelEnabled, Severity: maizegentoo.KernelFatal,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"y", "m", "n"} {
		resolved, err := kernel.ParseConfig("target", strings.NewReader("CONFIG_DRIVER="+state+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		err = app.ValidateRequiredRecommendations(kernel.TargetValidation{Config: resolved}, recommendations)
		if (state == "n") != (err != nil) {
			t.Fatalf("enabled requirement with target %s: %v", state, err)
		}
	}
}
