package review

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, root, path, body string) string {
	t.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTimeline(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "proc/sys/kernel/osrelease", "6.11\n")
	fixture(t, root, "boot/config-6.11", "CONFIG_SATA=m\n# CONFIG_XFS_FS is not set\nCONFIG_ACPI=y\n")
	fixture(t, root, "boot/config-6.9", "CONFIG_SATA=n\n")
	fixture(t, root, "boot/config-6.10", "CONFIG_SATA=y\nCONFIG_XFS_FS=y\nCONFIG_OLD=y\n")
	fixture(t, root, "boot/config-6.10.old", "invalid")
	fixture(t, root, "boot/config-6.8-dist-bin", "CONFIG_ACPI=m\n")
	fixture(t, root, "boot/loader/entries/linux.conf", "title Gentoo\nlinux /vmlinuz-6.11\ninitrd /amd.img\ninitrd /initrd\noptions SECRET=hidden\n")
	r, err := Load(t.Context(), Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Boot) != 1 || !slices.Equal(r.Boot[0].Configs, []string{"target"}) || r.Boot[0].Kernel != "/vmlinuz-6.11" || !slices.Equal(r.Boot[0].Initrds, []string{"/amd.img", "/initrd"}) {
		t.Fatalf("boot: %+v", r.Boot)
	}
	if len(r.Sources) != 4 || r.Sources[0].Release != "6.10" || r.Sources[2].ID != "ref" || r.Sources[3].Release != "6.9" {
		t.Fatal(r.Sources)
	}
	if len(r.Rows) != 4 {
		t.Fatal(r.Rows)
	}
	for i, kind := range []string{"disabled", "modular", "missing", "new"} {
		if r.Rows[i].Change != kind {
			t.Fatal(r.Rows)
		}
	}
	if err := r.Take("OLD", "target"); err == nil {
		t.Fatal("silently disabled missing setting")
	}
	if err := r.Take("CONFIG_SATA", "h1"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Fragment(); err != nil || got != "# CONFIG_SATA is not set\n" {
		t.Fatal(got, err)
	}
	if err := r.Take("SATA", "target"); err != nil || len(r.Pending) > 0 {
		t.Fatal(err, r.Pending)
	}
}

func TestReviewConfinesDiscoveryAndReportsBadInputs(t *testing.T) {
	root := t.TempDir()
	outside := fixture(t, t.TempDir(), "secret", "CONFIG_OTHER=y\n")
	target := fixture(t, root, "target", "CONFIG_A=y\n")
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(root, "boot")); err != nil {
		t.Fatal(err)
	}
	o := Options{Root: root, Config: target, Baseline: target}
	r, err := Load(t.Context(), o)
	if err != nil || len(r.Warnings) == 0 || len(r.Rows) != 1 {
		t.Fatal(r, err)
	}
	o.Reference = fixture(t, root, "broken", "CONFIG_A=y\nCONFIG_A=m\n")
	if _, err := Load(t.Context(), o); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatal(err)
	}
}

func TestBootFormats(t *testing.T) {
	grub := parseEntries("grub.cfg", "menuentry 'Fallback kernel' --class linux {\n linuxefi /old root=hidden\n initrdefi /uc /old.img\n}\nmenuentry 'New' {\n linux /new\n}\n")
	if len(grub) != 2 || grub[0].Title != "Fallback kernel" || grub[0].Kernel != "/old" || len(grub[1].Initrds) != 0 {
		t.Fatal(grub)
	}
	sys := parseEntries("syslinux.cfg", "LABEL rescue\n KERNEL /k\n APPEND initrd=uc.img,rescue.img secret=1\n")
	if len(sys) != 1 || !slices.Equal(sys[0].Initrds, []string{"uc.img", "rescue.img"}) {
		t.Fatal(sys)
	}
}

func TestOfflineRootPrefersSavedReleasesOverRescueProc(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "boot/config-6.9", "CONFIG_A=y\n")
	fixture(t, root, "boot/config-6.10", "CONFIG_A=m\n")
	fixture(t, root, "proc/sys/kernel/osrelease", "7.0\n")
	fixture(t, root, "proc/config.gz", "CONFIG_HOST=y\n")
	r, err := Load(t.Context(), Options{Root: root})
	if err != nil || len(r.Warnings) == 0 || r.Sources[0].Release != "6.9" || r.Sources[1].Release != "6.10" || len(r.Rows) != 1 || r.Rows[0].Symbol != "CONFIG_A" {
		t.Fatal(r, err)
	}
}

func TestModuleReviewRejectsExternalVDB(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	fixture(t, root, "boot/config-6.15", "CONFIG_MODULES=y\n")
	if err := os.MkdirAll(filepath.Join(external, "db/pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(root, "var")); err != nil {
		t.Fatal(err)
	}
	if r, err := Load(t.Context(), Options{Root: root, ModuleRelease: "6.15"}); err == nil || r != nil {
		t.Fatal("read a database outside the mounted root")
	}
}
