package rehearsal

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSerialEvidence(t *testing.T) {
	const handoff = "Maize handing off to /sbin/init\r\n"
	for _, tc := range []struct{ name, input, stage, result string }{
		{"grub", "  Booting `Gentoo (Maize)'\n\r\n\r" + handoff + "ROOT-PASS\r\n", "guest", "passed"},
		{"loader", "SYSLINUX 6.04\r\nLoading /kernel.efi... failed: I/O error\r\n", "loader", ""},
		{"too early", "ROOT-PASS\n" + handoff, "handoff", ""},
		{"partial", handoff + "ROOT-PASS", "handoff", ""},
		{"mixed output", handoff + "ROOT-PASS[ 0.46] remount ro\n", "handoff", ""},
		{"oversized", handoff + strings.Repeat(" ", 100000) + "ROOT-PASS\n", "handoff", ""},
		{"linux", "[    0.0] Linux version 7.3.0\n", "kernel", ""},
		{"init", "[    0.2] Run /init as init process\n", "initramfs", ""},
		{"failed", "Maize boot stopped. Cannot mount root\n" + handoff + "ROOT-PASS\n", "initramfs", "stopped"},
		{"locked", "Maize unlocking the root device\n", "initramfs", "locked"},
		{"panic", handoff + "Kernel panic - not syncing: no init\nROOT-PASS\n", "handoff", "panic"},
		{"guest test", handoff + "FIXTURE-FAIL\nROOT-PASS\n", "handoff", "guest_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Report{Stage: "startup"}
			stops := 0
			c := console{report: r, expect: "ROOT-PASS", stop: func() { stops++ }}
			for i := 0; i < len(tc.input); i += 3 {
				chunk := []byte(tc.input[i:min(i+3, len(tc.input))])
				if n, err := c.Write(chunk); n != len(chunk) || err != nil {
					t.Fatal(n, err)
				}
			}
			if r.Stage != tc.stage || r.Result != tc.result || stops > 1 || (stops == 1) != (r.Result != "") {
				t.Fatal(r, stops)
			}
		})
	}
}

func TestRejectLiveOrAmbiguousInputs(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, dir, os.DevNull} {
		if f, err := openInput(path); err == nil {
			f.Close()
			t.Fatal(path)
		}
	}
	base := Options{Expect: "ROOT-PASS", Disk: "disk", Firmware: "bios", Timeout: time.Minute}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Options){
		func(o *Options) { o.ISO = "iso" }, func(o *Options) { o.Disk = "" }, func(o *Options) { o.Firmware = "" },
		func(o *Options) { o.Timeout = 0 }, func(o *Options) { o.Timeout = time.Hour },
		func(o *Options) { o.Expect = "Maize handing off to /sbin/init" }, func(o *Options) { o.Expect = "test\nbad" },
	} {
		o := base
		change(&o)
		if o.Validate() == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}

func TestRehearsalDisksStayPrivate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("PATH", dir)
	vm := filepath.Join(dir, "qemu-system-x86_64")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$TMPDIR/../args" || exit 2
printf 'MAIZE-TEST\nMaize handing off to /sbin/init\nMAIZE-TEST\n'
`
	if err := os.WriteFile(vm, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	o := Options{Expect: "MAIZE-TEST", TCG: true, Timeout: time.Minute,
		Firmware: filepath.Join(dir, "fw"), Disk: filepath.Join(dir, "disk,format=qcow2"), Root: filepath.Join(dir, "root with spaces")}
	for _, name := range []string{o.Firmware, o.Disk, o.Root} {
		if err := os.WriteFile(name, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, iso := range []bool{false, true} {
		if iso {
			o.ISO, o.Disk = o.Disk, ""
		}
		r, err := Verify(t.Context(), o)
		if err != nil || r.Result != "passed" || r.Stage != "guest" {
			t.Fatal(r, err)
		}
		args, err := os.ReadFile(filepath.Join(dir, "args"))
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"-nic\nnone", "-sandbox", "-no-user-config", "-accel\ntcg", "file=/dev/fdset/2,format=raw,if=virtio,snapshot=on"} {
			if !strings.Contains(string(args), word) {
				t.Error(word)
			}
		}
		if strings.Contains(string(args), "qcow2") || strings.Contains(string(args), o.Root) || strings.Contains(string(args), "-kernel") {
			t.Fatalf("unsafe arguments %s", args)
		}
		mode := "if=ide,snapshot=on"
		if iso {
			mode = "if=ide,media=cdrom,readonly=on"
		}
		if !strings.Contains(string(args), mode) {
			t.Fatal(mode)
		}
		if leftovers, err := filepath.Glob(filepath.Join(dir, "maize-verify-*")); err != nil || len(leftovers) != 0 {
			t.Fatal(leftovers, err)
		}
	}
}
