package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestBootCLIRejectsInvalidPlans(t *testing.T) {
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"--help", 0, "--loader"},
		{"--tui --json", 2, "Choose text"},
		{"--kernel-config target --busybox box --device /dev/sda --fs ext4 --subvol @", 1, "Btrfs"},
		{"--kernel-config target --busybox box --device /dev/sda --fs ext4 --loader extlinux", 1, "--linux"},
		{"--kernel-config target --busybox box --device /dev/sda --fs ext4 --lv vg/root", 1, "--lvm"},
		{"--kernel-config target --busybox box --device /dev/sda --fs f2fs --passphrase hidden", 2, "flag provided"},
	} {
		var out, errs bytes.Buffer
		code := run(append([]string{"boot"}, strings.Fields(tc.args)...), &out, &errs)
		if code != tc.code || out.Len() != 0 || !strings.Contains(errs.String(), tc.want) || strings.Contains(errs.String(), "hidden") {
			t.Fatalf("%s: exit %d, out %q, err %q", tc.args, code, out.String(), errs.String())
		}
	}
}

func TestVerifyModeFlags(t *testing.T) {
	for _, args := range []string{
		"--verify --boot-disk boot.raw --firmware bios --output no.cpio",
		"--check --verify --boot-iso abc --firmware bios",
		"--verify --boot-iso abc --boot-disk def --firmware bios",
		"--verify --boot-disk boot.raw",
		"--verify --boot-disk abc --firmware bios --timeout 0s",
		"--firmware bios",
		"--verify --json --tui",
	} {
		var out, err bytes.Buffer
		if rc := runBoot(strings.Fields(args), &out, &err); rc != 2 || out.Len() != 0 || err.Len() == 0 {
			t.Fatalf("%q rc=%d out=%s err=%s", args, rc, &out, &err)
		}
	}
}

func TestVerifyRequiresInteractiveTerminalBeforeBoot(t *testing.T) {
	var out, err bytes.Buffer
	rc := runBoot([]string{"--verify", "--tui", "--boot-disk", "missing", "--firmware", "missing"}, &out, &err)
	if rc != 1 || !strings.Contains(err.String(), "interactive") || strings.Contains(err.String(), "Booting") {
		t.Fatal(rc, err.String())
	}
}
