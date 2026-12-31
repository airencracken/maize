package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckXFSBoot(t *testing.T) {
	dir := t.TempDir()
	config, image := filepath.Join(dir, "kernel.config"), filepath.Join(dir, "root.img")
	const cfg = "CONFIG_TMPFS=y\nCONFIG_BLK_DEV_INITRD=y\nCONFIG_BINFMT_ELF=y\nCONFIG_BINFMT_SCRIPT=y\nCONFIG_DEVTMPFS=y\nCONFIG_PROC_FS=y\nCONFIG_SYSFS=y\nCONFIG_TTY=y\nCONFIG_VIRTIO_BLK=y\nCONFIG_XFS_FS=y\n# CONFIG_XFS_SUPPORT_V4 is not set\n"
	sb := make([]byte, 512)
	copy(sb, "XFSB")
	binary.BigEndian.PutUint32(sb[4:], 4096)
	binary.BigEndian.PutUint64(sb[8:], 90112)
	binary.BigEndian.PutUint64(sb[48:], 32768)
	binary.BigEndian.PutUint16(sb[100:], 0xb4a4)
	binary.BigEndian.PutUint16(sb[102:], 512)
	binary.BigEndian.PutUint16(sb[104:], 256)
	sb[120], sb[121], sb[122] = 12, 9, 8
	binary.BigEndian.PutUint32(sb[200:], 0x28a)
	for path, data := range map[string][]byte{config: []byte(cfg), image: sb} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := []string{"--check", "--kernel-config", config, "--device", "/dev/vda", "--fs", "xfs", "--loader", "extlinux", "--boot-xfs", image}
	var out, stderr bytes.Buffer
	if rc := runBoot(cmd, &out, &stderr); rc != 0 || !strings.Contains(out.String(), "ftype=1") || !strings.Contains(out.String(), "shortform") || strings.Contains(out.String(), "CONFIG_XFS_SUPPORT_V4") {
		t.Fatalf("boot-only: %d %s %s", rc, out.String(), stderr.String())
	}
	out.Reset()
	cmd = append(cmd, "--root-xfs", image, "--json")
	var doc struct {
		Kernel     struct{ Missing []string } `json:"kernel_check"`
		LoaderRisk string                     `json:"loader_risk"`
		Entry      string
		CheckOnly  bool `json:"check_only"`
	}
	if rc := runBoot(cmd, &out, &stderr); rc != 1 || json.Unmarshal(out.Bytes(), &doc) != nil || !doc.CheckOnly || doc.LoaderRisk != "syslinux_xfs_v4_ftype" || doc.Entry != "" || strings.Join(doc.Kernel.Missing, ",") != "CONFIG_XFS_SUPPORT_V4=n" {
		t.Fatalf("root: %d %s %s", rc, out.String(), stderr.String())
	}
	target := filepath.Join(dir, "boot.cpio")
	if runBoot(append(cmd, "--output", target), &out, &stderr) == 0 {
		t.Fatal("accepted --check --output")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
