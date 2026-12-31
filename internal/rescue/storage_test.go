package rescue

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRescueStorage(t *testing.T) {
	dir := t.TempDir()
	bin := staticBootFixture(t, dir)
	payload, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "config")
	var settings string
	for _, symbol := range []string{"BLK_DEV_INITRD", "BINFMT_ELF", "BINFMT_SCRIPT", "DEVTMPFS", "PROC_FS", "SYSFS", "TTY", "BLK_DEV_DM", "CRYPTO_XTS", "CRYPTO_AES"} {
		settings += "CONFIG_" + symbol + "=y\n"
	}
	write(t, config, []byte(settings+"CONFIG_DM_CRYPT=m\n"))
	newPlan := func() *Plan {
		return &Plan{BusyBox: bin, shell: payload, payload: []byte("arise"), Output: filepath.Join(dir, "rescue.cpio")}
	}
	p := newPlan()
	if err := p.ConfigureNative(t.Context(), config, nil, StorageOptions{Cryptsetup: bin}); err != nil || !slices.Equal(p.Kernel.Missing, []string{"CONFIG_DM_CRYPT=m"}) || !p.Blocked() {
		t.Fatal(err, p.Kernel)
	}
	if p.Build(t.Context(), io.Discard) == nil {
		t.Fatal("published with modular dm-crypt")
	}
	if _, err := os.Stat(p.Output); !os.IsNotExist(err) {
		t.Fatal("created blocked image", err)
	}
	p = newPlan()
	if err := p.ConfigureNative(t.Context(), config, nil, StorageOptions{LVM: bin}); err != nil || p.Blocked() || len(p.StorageTools) != 1 || p.StorageTools[0].Name != "lvm" {
		t.Fatal("LVM alone should not require dm-crypt", err)
	}
	p = newPlan()
	wrong := write(t, filepath.Join(dir, "wrong"), bytes.ReplaceAll(payload, []byte("luksOpen"), []byte("noMarker")))
	if err := p.ConfigureNative(t.Context(), config, nil, StorageOptions{Cryptsetup: wrong}); err == nil || !strings.Contains(err.Error(), "luksOpen") {
		t.Fatal(err)
	}
	write(t, config, []byte(settings+"CONFIG_DM_CRYPT=y\n"))
	if err := p.ConfigureNative(t.Context(), config, nil, StorageOptions{Cryptsetup: bin, LVM: bin}); err != nil || p.Schema != "maize.rescue/v3" || len(p.StorageTools) != 2 || p.Blocked() {
		t.Fatal(err)
	}
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if err := p.Build(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(p.Output)
	if err != nil || bytes.Count(image, payload) != 3 || !bytes.Contains(image, []byte("bin/lvm\x00")) || !bytes.Contains(image, []byte("bin/cryptsetup\x00")) {
		t.Fatal("missing reviewed bytes", err)
	}
	if !bytes.Contains(image, []byte("etc/lvm/lvm.conf\x00")) || !bytes.Contains(image, []byte("udev_sync = 0 udev_rules = 0")) {
		t.Fatal("LVM activation would depend on a running udev daemon")
	}
	for _, line := range strings.Split(initScript, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "echo ") && (strings.Contains(line, "cryptsetup open") || strings.Contains(line, "lvchange")) {
			t.Fatal("unexpected automatic storage operation", line)
		}
	}
}

func TestSnapshotDrivers(t *testing.T) {
	dir := t.TempDir()
	bin := staticBootFixture(t, dir)
	payload, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	btrfs := write(t, filepath.Join(dir, "btrfs"), append(bytes.Clone(payload), "btrfs subvolume snapshot [-r]"...))
	config := write(t, filepath.Join(dir, "config"), []byte("CONFIG_BLK_DEV_INITRD=y\nCONFIG_BINFMT_ELF=y\nCONFIG_BINFMT_SCRIPT=y\nCONFIG_DEVTMPFS=y\nCONFIG_PROC_FS=y\nCONFIG_SYSFS=y\nCONFIG_TTY=y\nCONFIG_BLK_DEV_DM=y\nCONFIG_DM_THIN_PROVISIONING=y\nCONFIG_DM_SNAPSHOT=m\nCONFIG_BTRFS_FS=y\n"))
	for _, tc := range []struct {
		opts            StorageOptions
		reject, blocked bool
	}{
		{StorageOptions{Btrfs: bin}, true, false},
		{StorageOptions{LVMSnapshots: "thin"}, true, false},
		{StorageOptions{LVM: bin, LVMSnapshots: "auto"}, true, false},
		{StorageOptions{LVM: bin, LVMSnapshots: "both"}, false, true},
		{StorageOptions{LVM: bin, LVMSnapshots: "classic"}, false, true},
		{StorageOptions{Btrfs: btrfs, LVM: bin, LVMSnapshots: "thin"}, false, false},
	} {
		p := &Plan{BusyBox: bin, shell: payload, payload: []byte("arise")}
		err := p.ConfigureNative(t.Context(), config, nil, tc.opts)
		if (err != nil) != tc.reject || err == nil && p.Blocked() != tc.blocked {
			t.Fatalf("%+v: %v %+v", tc, err, p.Kernel)
		}
		if err == nil && !p.Blocked() {
			var image bytes.Buffer
			if err := p.nativeImage(&image); err != nil || !bytes.Contains(image.Bytes(), []byte("bin/btrfs\x00")) || !slices.Contains(p.Kernel.Required, "CONFIG_BTRFS_FS") {
				t.Fatal("missing btrfs tool or driver", err)
			}
		}
	}
}
