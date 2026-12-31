package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/rescue"
)

func TestManualStorageRequiresNativeConfig(t *testing.T) {
	for _, args := range [][]string{
		{"--native", "busybox", "--cryptsetup", "cryptsetup"},
		{"--base", "other.cpio", "--lvm", "lvm", "--kernel-config", "config"},
		{"--lvm", "lvm"},
		{"--btrfs", "btrfs"},
		{"--lvm-snapshots", "thin"},
	} {
		var out, stderr bytes.Buffer
		if code := runRescue(args, &out, &stderr); code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "--kernel-config") {
			t.Fatalf("%v: %d %s %s", args, code, out.String(), stderr.String())
		}
	}
}

func TestManualStoragePreview(t *testing.T) {
	p := &rescue.Plan{BusyBox: "busybox", StorageTools: []rescue.BootTool{{Name: "lvm", Path: "static-lvm", Digest: "review-me"}}}
	text := rescueText(p)
	for _, part := range []string{"static-lvm as /bin/lvm", "review-me", "manually", "root shell"} {
		if !strings.Contains(text, part) {
			t.Fatal(text)
		}
	}
}

func TestSnapshotPreview(t *testing.T) {
	p := &rescue.Plan{BusyBox: "busybox", Kernel: &rescue.KernelCheck{Required: []string{"CONFIG_BTRFS_FS", "CONFIG_DM_THIN_PROVISIONING"}, Missing: []string{"CONFIG_DM_THIN_PROVISIONING=m"}}}
	text := rescueText(p)
	for _, want := range []string{"nested subvolumes", "Thin LVM snapshots", "Image withheld", "CONFIG_DM_THIN_PROVISIONING=m"} {
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
	}
	if strings.Contains(text, "Classic LVM") {
		t.Fatal(text)
	}
}
