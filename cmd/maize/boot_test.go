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
