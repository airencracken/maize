package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/review"
)

func TestWatchCommand(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"bus/pci/devices/0000:00:01.0", "bus/usb/devices/1-1", "bus/usb/devices/1-1:1.0", "driver"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for file, data := range map[string]string{
		"bus/usb/devices/1-1/product":      "Test\x1b[31mdevice",
		"bus/usb/devices/1-1:1.0/modalias": "usb:v1AB2p5678ic0Eisc01ip00",
		"modules.alias":                    "alias usb:v1AB2* uvcvideo\n",
		"modules.dep":                      "drivers/uvcvideo.ko:\n",
		"modules.builtin.modinfo":          "",
		"Makefile":                         "obj-$(CONFIG_USB_VIDEO_CLASS) += uvcvideo.o",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "driver"), filepath.Join(dir, "bus/pci/devices/0000:00:01.0/driver")); err != nil {
		t.Fatal(err)
	}
	args := []string{"watch", "--once", "--sysfs", dir, "--modules", dir, "--kernel-tree", dir}
	var out, diag bytes.Buffer
	if code := run(args, &out, &diag); code != 0 || strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "CONFIG_USB_VIDEO_CLASS") || !strings.Contains(out.String(), "file is missing") || !strings.Contains(out.String(), "0000:00:01.0") {
		t.Fatal(code, out.String(), diag.String())
	}
	out.Reset()
	if code := run(append(args, "--unbound", "--json"), &out, &diag); code != 0 {
		t.Fatal(code, diag.String())
	}
	var r review.DeviceReport
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.UnboundOnly || r.Schema != "maize.watch/v1" || len(r.Events) != 1 || r.Events[0].Action != "present" || r.Events[0].ID != "1ab2:5678" || r.Events[0].Candidates[0].State != "missing" {
		t.Fatal(err, out.String())
	}
	for _, bad := range [][]string{{"watch", "--tui", "--once"}, {"watch", "--json", "--tui"}, {"review", "--watch-log", "x"}, {"review", "--unobserved"}, {"review", "--unobserved", "--root", dir, "--kernel-tree", dir}} {
		if code := run(bad, &out, &diag); code != 2 {
			t.Fatal(bad, code)
		}
	}
}

func TestDriverSummary(t *testing.T) {
	r := &review.Report{Storage: &review.StorageReview{Warnings: []string{"check storage"}}, Warnings: []string{"partial policy"}, Rows: []review.Row{
		{Symbol: "CONFIG_CAMERA", Prompt: "Sample webcam", Unobserved: &review.Unobserved{Module: "camera"}},
	}}
	var out bytes.Buffer
	if err := printDrivers(&out, r); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"check storage", "partial policy", "camera", "CONFIG_CAMERA=m", "Sample webcam", "--verbose"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
	if strings.Contains(out.String(), "Boot entries") {
		t.Fatal(out.String())
	}
}
