package review

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/storage"
)

func TestStorageConsequences(t *testing.T) {
	cfg := func(text string) kernel.Config {
		c, err := kernel.ParseConfig("test", strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := cfg("CONFIG_XFS_FS=y\nCONFIG_DM_CRYPT=m\nCONFIG_BLK_DEV_DM=m\nCONFIG_BLK_DEV_NVME=y\n")
	tr := storage.Trace{Mount: "/", Filesystem: "xfs", Nodes: []storage.Node{
		{Name: "dm-1", Mapping: "vg-root", Kind: "lvm"}, {Name: "dm-0", Mapping: "cryptroot", Kind: "luks2"}, {Name: "nvme0n1", Kind: "disk", Driver: "nvme"},
	}}
	s := storageChecks(tr, before)
	sim := Simulator{before: before, storage: s.evidence()}
	if len(sim.storage["BLK_DEV_DM"]) != 1 || len(sim.storage["NVME_CORE"]) == 0 || len(sim.storage["XFS_FS"]) == 0 {
		t.Fatal(s)
	}
	if len(sim.storage["BLK_DEV_INITRD"]) == 0 {
		t.Fatal("early userspace not identified")
	}
	after := cfg("CONFIG_XFS_FS=m\nCONFIG_BLK_DEV_DM=n\nCONFIG_BLK_DEV_NVME=y\n")
	p := sim.compare(after, map[kernel.Symbol]kernel.State{"BLK_DEV_DM": kernel.No()})
	if p.StorageChanges != 3 {
		t.Fatal(p)
	}
	var indirect, modular bool
	for _, e := range p.Changes {
		switch e.Symbol {
		case "CONFIG_DM_CRYPT":
			indirect = e.Requested == "" && strings.Contains(e.Boot, "cryptroot") && strings.Contains(e.Boot, "prevent mounting root")
		case "CONFIG_XFS_FS":
			modular = strings.Contains(e.Boot, "initramfs")
		}
	}
	if !indirect || !modular {
		t.Fatal(p)
	}
	if p := sim.compare(before, map[kernel.Symbol]kernel.State{"XFS_FS": kernel.No()}); p.StorageChanges != 0 || p.Rejected != 1 {
		t.Fatal(p)
	}
}

func TestStorageImage(t *testing.T) {
	var buf bytes.Buffer
	add := func(name string, mode int, payload string) {
		fmt.Fprintf(&buf, "070701%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%s%c", 1, mode, 0, 0, 1, 0, len(payload), 0, 0, 0, 0, len(name)+1, 0, name, 0)
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
		buf.WriteString(payload)
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
	}
	add("./init", 0100755, "init")
	add("arise", 0100755, "already included")
	add("lib/modules/6.8/kernel/dm-mod.ko", 0100644, "wrong release")
	add("usr/lib/modules/6.9/kernel/dm_crypt.ko.zst", 0100644, "driver")
	add("usr/share/cryptsetup", 0100755, "wrong directory")
	add("usr/sbin/cryptsetup", 0100644, "no executable bit")
	add("sbin/lvm", 0100755, "tool")
	add("TRAILER!!!", 0, "")
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	if _, err := w.Write(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{buf.Bytes(), gz.Bytes()} {
		img := fixture(t, t.TempDir(), "initramfs", string(data))
		s := StorageReview{Release: "6.9", Checks: []StorageCheck{{Symbol: "CONFIG_BLK_DEV_DM", File: "dm-mod.ko"}, {Symbol: "CONFIG_DM_CRYPT", File: "dm-crypt.ko"}, {File: "cryptsetup"}, {File: "lvm"}}}
		if err := s.checkImage(img); err != nil {
			t.Fatal(err)
		}
		if s.Checks[0].Found != "" || s.Checks[1].Found == "" || s.Checks[2].Found != "" || s.Checks[3].Found != "/sbin/lvm" {
			t.Fatal(s)
		}
	}
	bad := fixture(t, t.TempDir(), "bad", buf.String()+"garbage")
	if err := (&StorageReview{}).checkImage(bad); err == nil {
		t.Fatal("accepted broken image")
	}
}

func TestStorageRejectsUnmountedRoot(t *testing.T) {
	dir := t.TempDir()
	fixture(t, dir, "boot/config-6.9", "CONFIG_XFS_FS=y\n")
	if r, err := Load(t.Context(), Options{Root: dir, Storage: true}); err == nil || r != nil {
		t.Fatal("fell back to host root", r, err)
	}
	if r, err := Load(t.Context(), Options{Root: dir}); err != nil || r.Storage != nil {
		t.Fatal(r, err)
	}
}
