// SPDX-License-Identifier: GPL-3.0-only
package rescue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func migrationFile(t *testing.T, data string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "evidence")
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func preview(t *testing.T, o MigrationOptions) *Migration {
	t.Helper()
	p, err := MigrateBoot(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEquivalentBootMigrations(t *testing.T) {
	const outer = "6d880951-1bad-412c-8da3-50e549ee5ca1"
	const common = "rootfstype=btrfs rootflags=subvol=/@,compress=zstd ro"
	d := preview(t, MigrationOptions{From: "dracut", Configs: []string{
		migrationFile(t, "add_drivers=\" nvme \"\nadd_dracutmodules+=\" crypt lvm \"\n"),
		migrationFile(t, "add_drivers+=' xhci_pci nvme ' # USB\nkernel_cmdline=\"rd.luks.uuid=luks-"+outer+" rd.lvm.lv=vg-main/root\""),
	}, Cmdline: migrationFile(t, "root=/dev/mapper/vg--main-root "+common)})
	g := preview(t, MigrationOptions{From: "genkernel", Configs: []string{
		migrationFile(t, "LVM=yes\nLUKS=true\nMODULES_DISK='xhci_pci nvme'\n"),
	}, Cmdline: migrationFile(t, "root=/dev/ram0 init=/linuxrc real_root=/dev/vg-main/root dolvm crypt_root=UUID="+outer+" "+common), LV: "vg-main/root"})
	for _, p := range []*Migration{d, g} {
		if len(p.Blockers) != 0 || !p.ReadOnly || !p.Encrypted || p.Device != "UUID="+outer || p.Subvol != "@" || !slices.Equal(p.Drivers, []string{"nvme", "xhci_pci"}) {
			t.Fatalf("%+v", p)
		}
		for _, k := range []string{"CONFIG_BLK_DEV_INITRD", "CONFIG_BTRFS_FS", "CONFIG_DM_CRYPT"} {
			if !slices.Contains(p.Required, k) {
				t.Fatal(p.Required)
			}
		}
		for _, argv := range [][]string{p.Boot, p.Stage} {
			for _, arg := range []string{"--cryptsetup", "--lvm", "vg-main/root", "@", "UUID=" + outer} {
				if !slices.Contains(argv, arg) {
					t.Fatal(argv)
				}
			}
			if slices.Contains(argv, "--apply") || slices.Contains(argv, p.Root) {
				t.Fatal(argv)
			}
		}
	}
	if !slices.Equal(d.Boot, g.Boot) || !slices.Equal(d.Stage, g.Stage) {
		t.Fatal(d, g)
	}
}

func TestMigrationStorageAndKernel(t *testing.T) {
	o := MigrationOptions{From: "dracut", Cmdline: migrationFile(t, "root=/dev/mapper/vg-root rd.lvm.lv=vg/root rootfstype=xfs")}
	if p := preview(t, o); len(p.Blockers) == 0 || len(p.Boot) > 0 {
		t.Fatal(p)
	}
	o.Device = "/dev/nvme0n1p2"
	p := preview(t, o)
	if len(p.Blockers) > 0 || !slices.Contains(p.Required, "CONFIG_BLK_DEV_NVME") || !slices.Contains(p.Stage, o.Device) {
		t.Fatal(p)
	}
	cfg := strings.Join(p.Required, "=y\n") + "=y\n"
	o.KernelConfig = migrationFile(t, strings.ReplaceAll(cfg, "CONFIG_XFS_FS=y", "CONFIG_XFS_FS=m"))
	p = preview(t, o)
	if len(p.Blockers) == 0 || !slices.Equal(p.Kernel.Missing, []string{"CONFIG_XFS_FS=m"}) || !slices.Equal(p.Suggested, []string{"CONFIG_XFS_FS=y"}) || len(p.Stage)+len(p.Boot) != 0 {
		t.Fatal(p)
	}
	o.KernelConfig = migrationFile(t, cfg)
	p = preview(t, o)
	if len(p.Blockers) > 0 || !slices.Contains(p.Boot, o.KernelConfig) {
		t.Fatal(p)
	}
	o = MigrationOptions{From: "genkernel", Configs: []string{migrationFile(t, "LUKS=yes\nLVM=no")}, Device: "/dev/vda", FS: "ext4"}
	if p := preview(t, o); len(p.Blockers) == 0 {
		t.Fatal(p)
	}
	o.Storage = "plain"
	if p := preview(t, o); len(p.Blockers) != 0 || p.Encrypted {
		t.Fatal(p)
	}
}

func TestMigrationRejectsAmbiguity(t *testing.T) {
	for _, line := range []string{
		"misc=\"one root=/dev/vda two\"", "-- root=/dev/vda",
		"root=/dev/vda root=/dev/vdb", "root=/dev/sda crypt_root=/dev/sda",
		"root=/dev/mapper/vg-root rd.lvm.lv=vg/other crypt_root=/dev/sda",
		"root=/dev/vda dolvm", "root=/dev/mapper/unknown", "root=/dev/sda rd.luks.uuid=a rd.luks.uuid=b",
		"root=/dev/sda rootflags=subvolid=5", "root=/dev/sda rootflags=subvol=../secret",
		"root=/dev/sda rd.luks.key=secret", "root=/dev/sda domdadm", "root=/dev/vda init=/custom/init", "root=/dev/sda\nroot=/dev/vda",
	} {
		p := preview(t, MigrationOptions{From: "dracut", FS: "btrfs", Cmdline: migrationFile(t, line)})
		if len(p.Blockers) == 0 || len(p.Stage)+len(p.Boot) > 0 {
			t.Fatal(line, p)
		}
	}
}

func TestMigrationNeverSourcesSettings(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "secret")
	o := MigrationOptions{From: "dracut", Configs: []string{migrationFile(t, "add_drivers=\"$(touch "+marker+")\"\n")}, Cmdline: migrationFile(t, "root=/dev/vda rootfstype=ext4 rd.luks.key=secret")}
	p := preview(t, o)
	data, err := json.Marshal(p)
	if err != nil || strings.Contains(string(data), "secret") || len(p.Blockers) < 2 || len(p.Boot) > 0 {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := syscall.Mkfifo(dir+"/fifo", 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(o.Cmdline, dir+"/link"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir + "/fifo", dir + "/link", dir, dir + "/missing", migrationFile(t, "a\x00"), migrationFile(t, strings.Repeat("a", 1<<20+1))} {
		if _, err := MigrateBoot(t.Context(), MigrationOptions{From: "genkernel", Cmdline: path}); err == nil {
			t.Fatal(path)
		}
	}
}

func TestGenkernelMappedRoot(t *testing.T) {
	for _, root := range []string{"/dev/mapper/vg--fast-root--lv", "/dev/vg-fast/root-lv"} {
		o := MigrationOptions{From: "genkernel", Cmdline: migrationFile(t, "root="+root+" crypt_root=/dev/nvme0n1p3 dolvm"), FS: "xfs"}
		p := preview(t, o)
		if len(p.Blockers) > 0 || p.LV != "vg-fast/root-lv" || !slices.Contains(p.Boot, p.LV) {
			t.Fatal(p)
		}
		o.LV = "vg/other"
		if p := preview(t, o); len(p.Blockers) == 0 || len(p.Stage) > 0 {
			t.Fatal(p)
		}
	}
}
