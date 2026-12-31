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
