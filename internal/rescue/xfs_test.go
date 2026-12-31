package rescue

import (
	"bytes"
	endian "encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func testXFSSector(version int, sectorLog byte) []byte {
	sb := make([]byte, 1<<sectorLog)
	copy(sb, "XFSB")
	be := endian.BigEndian
	be.PutUint32(sb[4:], 4096)
	be.PutUint64(sb[8:], 90112)
	be.PutUint64(sb[48:], 32768)
	be.PutUint16(sb[100:], 0xb4a0|uint16(version))
	be.PutUint16(sb[102:], 1<<sectorLog)
	be.PutUint16(sb[104:], 512)
	sb[120], sb[121], sb[122] = 12, sectorLog, 9
	if version == 5 {
		be.PutUint32(sb[212:], 0xd)
		be.PutUint32(sb[216:], 0xb)
		sealXFS(sb)
	}
	return sb
}

func sealXFS(sb []byte) {
	clear(sb[224:228])
	endian.LittleEndian.PutUint32(sb[224:], crc32.Checksum(sb, crc32.MakeTable(crc32.Castagnoli)))
}

func TestXFSReadOneSector(t *testing.T) {
	for _, log := range []byte{9, 12} {
		sb := testXFSSector(5, log)
		r := bytes.NewReader(append(sb, 42))
		x, err := decodeXFS(r)
		if err != nil || x.Version != 5 || !x.Bigtime || !x.Reflink || !x.FType || x.CaseInsensitive || r.Len() != 1 {
			t.Fatal(x, err, r.Len())
		}
		sb[len(sb)-1] ^= 1
		if _, err = decodeXFS(bytes.NewReader(sb)); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatal(err)
		}
	}
}

func TestXFSRejectsInvalidOrUnsupportedVolumes(t *testing.T) {
	for name, change := range map[string]func([]byte) []byte{
		"header":       func(b []byte) []byte { return b[:511] },
		"sector":       func(b []byte) []byte { return b[:512] },
		"magic":        func(b []byte) []byte { copy(b, "LUKS"); return b },
		"version":      func(b []byte) []byte { b[101] = 6; return b },
		"geometry":     func(b []byte) []byte { b[121] = 255; return b },
		"external log": func(b []byte) []byte { clear(b[48:56]); sealXFS(b); return b },
		"realtime":     func(b []byte) []byte { b[23] = 1; sealXFS(b); return b },
		"needs repair": func(b []byte) []byte { b[219] |= 0x10; sealXFS(b); return b },
		"in progress":  func(b []byte) []byte { b[126] = 1; sealXFS(b); return b },
	} {
		if _, err := decodeXFS(bytes.NewReader(change(testXFSSector(5, 12)))); err == nil {
			t.Error(name)
		}
	}
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, fifo, os.DevNull} {
		if _, err := readXFS(path); err == nil {
			t.Error(path)
		}
	}
}

func TestXFSRootAndLoaderAreIndependent(t *testing.T) {
	dir := t.TempDir()
	sb := testXFSSector(4, 9)
	sb[100] |= 0x40
	sb[202] = 2
	root := write(t, filepath.Join(dir, "root"), sb)
	boot := write(t, filepath.Join(dir, "boot"), testXFSSector(5, 9))
	o := BootOptions{Device: "/dev/vda", FS: "xfs", RootXFS: root, BootXFS: boot, Loader: "extlinux", Linux: "/kernel", Initrd: "/init", Config: filepath.Join(dir, "config"), BusyBox: staticBootFixture(t, dir), Output: filepath.Join(dir, "init.cpio")}
	const cfg = "CONFIG_TMPFS=y\nCONFIG_BLK_DEV_INITRD=y\nCONFIG_BINFMT_ELF=y\nCONFIG_BINFMT_SCRIPT=y\nCONFIG_DEVTMPFS=y\nCONFIG_PROC_FS=y\nCONFIG_SYSFS=y\nCONFIG_TTY=y\nCONFIG_VIRTIO_BLK=y\nCONFIG_XFS_FS=y\n"
	write(t, o.Config, []byte(cfg+"# CONFIG_XFS_SUPPORT_V4 is not set\n"))
	p, err := PrepareBoot(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Kernel.Missing, []string{"CONFIG_XFS_SUPPORT_V4=n", "CONFIG_XFS_SUPPORT_ASCII_CI=absent"}) || p.Entry != "" || p.LoaderRisk != "" || p.Build(t.Context()) == nil {
		t.Fatal(p.Kernel, p.Entry, p.LoaderRisk)
	}
	if _, err := os.Stat(o.Output); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	write(t, o.Config, []byte(cfg+"CONFIG_XFS_SUPPORT_V4=y\nCONFIG_XFS_SUPPORT_ASCII_CI=y\n"))
	p, err = PrepareBoot(t.Context(), o)
	if err != nil || p.Entry == "" || len(p.Kernel.Missing) != 0 {
		t.Fatal(p, err)
	}
	o.RootXFS, o.BootXFS = boot, root
	write(t, o.Config, []byte(cfg))
	p, err = PrepareBoot(t.Context(), o)
	if err != nil || p.LoaderRisk != "syslinux_xfs_v4_ftype" || p.Entry == "" || len(p.Kernel.Missing) != 0 {
		t.Fatal(p, err)
	}
	o.Loader = "grub"
	p, err = PrepareBoot(t.Context(), o)
	if err != nil || p.LoaderRisk != "" || !strings.Contains(p.LoaderAdvice, "GRUB") {
		t.Fatal(p, err)
	}
}

func TestXFSProbeIdentity(t *testing.T) {
	path := write(t, filepath.Join(t.TempDir(), "root"), testXFSSector(4, 9))
	o := BootOptions{RootXFS: path}
	p := BootPlan{FS: "xfs", Device: "UUID=11111111-2222-3333-4444-555555555555"}
	if _, err := p.inspectXFS(o); err == nil {
		t.Fatal("accepted mismatched UUID")
	}
	p.Encrypted = true
	if _, err := p.inspectXFS(o); err != nil || p.RootXFS.FType {
		t.Fatal("outer UUID is independent", err)
	}
	p.FS = "ext4"
	if _, err := p.inspectXFS(o); err == nil {
		t.Fatal("accepted --root-xfs for ext4")
	}
	if _, err := p.inspectXFS(BootOptions{BootXFS: path}); err == nil {
		t.Fatal("accepted --boot-xfs without loader")
	}
}

func TestSyslinuxDiskRisk(t *testing.T) {
	img := make([]byte, 8192)
	img[510], img[511] = 0x55, 0xaa
	img[446], img[450], img[454], img[458] = 0x80, 0x83, 8, 8
	sb := testXFSSector(4, 9)
	sb[202] = 2
	copy(img[4096:], sb)
	vbr := img[4096+2048:]
	copy(vbr[3:], "SYSLINUX")
	vbr[510], vbr[511] = 0x55, 0xaa
	if got := SyslinuxDiskRisk(bytes.NewReader(img)); got != "syslinux_xfs_v4_ftype" {
		t.Fatal(got)
	}
	for _, off := range []int{446, 450, 454, 458, 510, 4096 + 202, 4096 + 2048 + 3, 4096 + 2048 + 510} {
		test := bytes.Clone(img)
		test[off] = 0
		if got := SyslinuxDiskRisk(bytes.NewReader(test)); got != "" {
			t.Fatalf("wrong risk offset %d", off)
		}
	}
	if got := SyslinuxDiskRisk(bytes.NewReader(img[:5000])); got != "" {
		t.Fatal(got)
	}
}
