package review

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func optionBytes() []byte {
	wide := func(s string) []byte {
		var b []byte
		for _, c := range utf16.Encode([]rune(s + "\x00")) {
			b = binary.LittleEndian.AppendUint16(b, c)
		}
		return b
	}
	name := wide(`\EFI\Linux\vmlinuz-6.11.efi`)
	nodes := append([]byte{4, 4, byte(len(name) + 4), 0}, name...)
	nodes = append(nodes, 0x7f, 0xff, 4, 0)
	data := append([]byte{7, 0, 0, 0, 1, 0, 0, 0, byte(len(nodes)), 0}, wide("Gentoo α")...)
	return append(append(data, nodes...), wide(`root=hidden initrd=\early.img password=secret initrd=\image.cpio`)...)
}

func TestEFIInventory(t *testing.T) {
	root := t.TempDir()
	name := efiDir + "/Boot0001-8be4df61-93ca-11d2-aa0d-00e098032b8c"
	data := optionBytes()
	fixture(t, root, name, string(data))
	fixture(t, root, efiDir+"/BootOrder-8be4df61-93ca-11d2-aa0d-00e098032b8c", string(data))
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var got Report
	got.firmwareEntries(r)
	if len(got.Boot) != 1 || got.Boot[0].Kernel != "/EFI/Linux/vmlinuz-6.11.efi" || got.Boot[0].Title != "Gentoo α" || !slices.Equal(got.Boot[0].Initrds, []string{"/early.img", "/image.cpio"}) {
		t.Fatal(got.Boot)
	}
	b, err := json.Marshal(got.Boot)
	if err != nil || strings.Contains(string(b), "secret") || strings.Contains(string(b), "hidden") {
		t.Fatal("leaked optional data", err)
	}
	// Malformed or truncated device paths must not produce an entry.
	for i := 0; i < 10+int(data[8]); i++ {
		if _, ok := efiOption(name, data[:i]); ok {
			t.Fatalf("accepted %d bytes", i)
		}
	}
	data[8] = 0
	if _, ok := efiOption(name, data); ok {
		t.Fatal("accepted zero size")
	}
	pe := make([]byte, 160)
	copy(pe, "MZ")
	pe[60] = 64
	copy(pe[64:], "PE\x00\x00")
	pe[70] = 1
	copy(pe[88:], ".linux")
	pe[104] = 1
	fixture(t, root, "efi/EFI/Linux/vmlinuz-6.11.efi", string(pe))
	fixture(t, root, "boot/efi/EFI/Linux/other.efi", "MZ")
	cfg := fixture(t, root, "boot/config-6.11", "CONFIG_EXT4_FS=y\n")
	fixture(t, root, "boot/extlinux/extlinux.cfg", "LABEL old\nLINUX /old\nINITRD /early,/old.cpio\n")
	report, err := Load(t.Context(), Options{Root: root, Config: cfg, Baseline: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Boot) != 2 || report.Boot[0].Kernel != "/old" || len(report.Boot[0].Initrds) != 2 || report.Boot[1].Title != "Unified kernel candidate" || !slices.Contains(report.Boot[1].Configs, "target") {
		t.Fatalf("mounted root should ignore host EFI variables and identify kernel candidates: %#v", report.Boot)
	}
}

func FuzzEFIOption(f *testing.F) {
	f.Add(optionBytes())
	f.Add([]byte("incomplete"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if e, ok := efiOption("test", data); ok && e.Kernel == "" {
			t.Error("empty executable path")
		}
	})
}
