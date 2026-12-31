package rescue

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBootLoaderEntries(t *testing.T) {
	p := BootPlan{FS: "btrfs", Subvol: "@/root", LV: "my-vg/root-lv", Encrypted: true}
	o := BootOptions{Linux: "/EFI/gentoo.efi", Initrd: "/boot.cpio", Microcode: "/early.img"}
	for loader, want := range map[string]string{
		"grub":         "initrd /early.img /boot.cpio",
		"extlinux":     "INITRD /early.img,/boot.cpio",
		"systemd-boot": "initrd /early.img\ninitrd /boot.cpio",
		"efi-stub":     `initrd=\early.img initrd=\boot.cpio`,
	} {
		o.Loader = loader
		entry, err := p.loaderEntry(o)
		if err != nil || !strings.Contains(entry, want) || !strings.Contains(entry, "root=/dev/mapper/my--vg-root--lv rootfstype=btrfs ro rootflags=subvol=@/root") {
			t.Fatalf("%s: %s %v", loader, entry, err)
		}
	}
	o.Loader = "efi-stub"
	for _, bad := range []string{"/kernel\ninitrd /other", "/k;echo", "/../x", "/k $foo", "/boot.cpio", "/image", "relative.efi", "/./bad.efi"} {
		o.Linux = bad
		if _, err := p.loaderEntry(o); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestBootRejectsAmbiguousOrUnsafeInputs(t *testing.T) {
	o := BootOptions{Device: "/dev/nvme0n1p2", FS: "btrfs", BusyBox: "busybox", Config: "config"}
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../foo", "a/../foo", "/root", "@foo,rw", "'", "@root\nreboot", "$HOME", "."} {
		o.Subvol = bad
		if o.validate() == nil {
			t.Errorf("accepted subvol %q", bad)
		}
	}
	o.Subvol = ""
	for _, bad := range []string{"sda", "/dev/../bin", "UUID=bad", "/dev/sda\nfoo", "/dev/mapper/root"} {
		o.Device = bad
		if o.validate() == nil {
			t.Errorf("accepted device %q", bad)
		}
	}
	o.Device = "/dev/vda"
	o.LVM = "lvm"
	o.Cryptsetup = "cryptsetup"
	o.LV = "maize/root"
	if o.validate() == nil {
		t.Fatal("accepted conflicting mapper names")
	}
	for _, bad := range []string{"", "-vg/root", "vg", "vg/../root", "a/-b", "a/b\ninit", "a/b'"} {
		o.LV = bad
		if o.validate() == nil {
			t.Errorf("accepted LV %q", bad)
		}
	}
}

func staticBootFixture(t *testing.T, dir string) string {
	t.Helper()
	// An inert static ELF fixture. No input program may run during assembly.
	src := write(t, filepath.Join(dir, "fixture.go"), []byte("package main\nfunc main(){panic(\"never execute\")}\n"))
	exe := filepath.Join(dir, "tool")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", exe, src)
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOPROXY=off")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(data))
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	stub := append(data, "BusyBox v1\x00sh\x00sleep\x00mount\x00switch_root\x00findfs\x00stty\x00luksOpen\x00lvchange\x00"...)
	return write(t, exe, stub)
}

func TestXFSBootRequiresBuiltinDriver(t *testing.T) {
	dir := t.TempDir()
	o := BootOptions{Device: "/dev/vda", FS: "xfs", BusyBox: staticBootFixture(t, dir), Config: filepath.Join(dir, "config"), Output: filepath.Join(dir, "image"), Loader: "extlinux", Linux: "/kernel", Initrd: "/image"}
	const base = "CONFIG_TMPFS=y\nCONFIG_BLK_DEV_INITRD=y\nCONFIG_BINFMT_ELF=y\nCONFIG_BINFMT_SCRIPT=y\nCONFIG_DEVTMPFS=y\nCONFIG_PROC_FS=y\nCONFIG_SYSFS=y\nCONFIG_TTY=y\nCONFIG_VIRTIO_BLK=y\n"
	for _, xfs := range []string{"m", "y"} {
		write(t, o.Config, []byte(base+"CONFIG_XFS_FS="+xfs+"\n"))
		p, err := PrepareBoot(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		if xfs == "m" {
			if !slices.Equal(p.Kernel.Missing, []string{"CONFIG_XFS_FS=m"}) || p.Entry != "" || p.Build(t.Context()) == nil {
				t.Fatal("accepted modular XFS")
			}
			if _, err := os.Lstat(o.Output); !os.IsNotExist(err) {
				t.Fatal("blocked image was published")
			}
		} else if len(p.Kernel.Missing) != 0 || !strings.Contains(p.Entry, "rootfstype=xfs ro") || !strings.Contains(p.init(), "mount -t xfs -o 'ro'") {
			t.Fatal("missing XFS mount or boot options")
		} else if !strings.Contains(p.LoaderAdvice, "/boot") || strings.Contains(p.Entry, "/boot") {
			t.Fatal("expected separate EXTLINUX filesystem guidance")
		}
	}
	o.Subvol = "@root"
	if _, err := PrepareBoot(t.Context(), o); err == nil {
		t.Fatal("accepted Btrfs subvolume on XFS")
	}
}

func TestNormalBootImage(t *testing.T) {
	dir := t.TempDir()
	exe := staticBootFixture(t, dir)
	config := filepath.Join(dir, "config")
	var settings string
	for _, symbol := range []string{"TMPFS", "BLK_DEV_INITRD", "BINFMT_ELF", "BINFMT_SCRIPT", "DEVTMPFS", "PROC_FS", "SYSFS", "TTY", "BTRFS_FS", "BLK_DEV_DM", "CRYPTO_XTS", "CRYPTO_AES", "VIRTIO_BLK"} {
		settings += "CONFIG_" + symbol + "=y\n"
	}
	write(t, config, []byte(settings+"CONFIG_DM_CRYPT=m\n"))
	o := BootOptions{Device: "/dev/vda", FS: "btrfs", Subvol: "@root", Cryptsetup: exe, BusyBox: exe, LVM: exe, LV: "vg-1/lv", Config: config, Output: filepath.Join(dir, "new"), Loader: "grub", Linux: "/kernel", Initrd: "/image"}
	p, err := PrepareBoot(t.Context(), o)
	if err != nil || !slices.Equal(p.Kernel.Missing, []string{"CONFIG_DM_CRYPT=m"}) || p.Entry != "" || p.Build(t.Context()) == nil {
		t.Fatal(p, err)
	}
	write(t, config, []byte(settings+"CONFIG_DM_CRYPT=y\n"))
	p, err = PrepareBoot(t.Context(), o)
	if err != nil || len(p.Kernel.Missing) > 0 || p.Entry == "" {
		t.Fatal(p, err)
	}
	if _, err := os.Stat(o.Output); !os.IsNotExist(err) {
		t.Fatal("preview wrote output")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if p.Build(canceled) == nil {
		t.Fatal("published after cancellation")
	}
	if err := p.Build(t.Context()); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(o.Output)
	if err != nil || int64(len(body)) != p.Bytes || !p.Created || !bytes.Contains(body, []byte("bin/cryptsetup\x00")) || !bytes.Contains(body, []byte("bin/lvm\x00")) {
		t.Fatal(err)
	}
	script := p.init()
	pos := -1
	for _, step := range []string{"cryptsetup open", "lvm lvchange", "device='/dev/mapper/vg--1-lv'", "mount -t btrfs -o 'ro,subvol=@root'", "mount --move", "switch_root /newroot /sbin/init"} {
		i := strings.Index(script, step)
		if i <= pos {
			t.Fatalf("missing or misplaced %q", step)
		}
		pos = i
	}
	if strings.Contains(script, "sh -i") || strings.Contains(script, "/proc/cmdline") {
		t.Fatal("unexpected shell or command-line interpretation")
	}
	if _, err := PrepareBoot(t.Context(), o); err == nil {
		t.Fatal("existing output")
	}
	o.Output = filepath.Join(dir, "again")
	again, err := PrepareBoot(t.Context(), o)
	if err != nil || again.Build(t.Context()) != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(o.Output)
	if err != nil || !bytes.Equal(body, second) {
		t.Fatal("non-reproducible image")
	}
}
