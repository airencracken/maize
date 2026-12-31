package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/modalias"
)

func TestWatchLifecycle(t *testing.T) {
	root, dir, ref, tree := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, base := range []string{dir, ref} {
		for _, name := range []string{"modules.dep", "modules.alias", "modules.builtin.modinfo"} {
			fixture(t, base, name, "")
		}
	}
	fixture(t, ref, "modules.alias", "alias usb:v1234p5678* my-cam\n")
	fixture(t, ref, "modules.dep", "kernel/my-cam.ko.xz:\n")
	fixture(t, ref, "kernel/my-cam.ko.xz", "file")
	fixture(t, tree, "drivers/Makefile", "obj-$(CONFIG_CAMERA) += my-cam.o\n")
	const usb = "bus/usb/devices/"
	fixture(t, root, usb+"2-3/product", "Webcam\n")
	fixture(t, root, "bus/pci/devices/.keep", "")
	m, err := NewMonitor(t.Context(), WatchOptions{Sys: root, Modules: dir, Reference: ref, Tree: tree})
	if err != nil {
		t.Fatal(err)
	}
	poll := func(want string) DeviceReport {
		t.Helper()
		r, err := m.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(r.Events) != 0 || want != "" && (len(r.Events) != 1 || r.Events[0].Action != want) {
			t.Fatalf("wanted %q got %+v", want, r)
		}
		return r
	}
	poll("")
	const iface = usb + "2-3:1.0"
	const alias = "usb:v1234p5678d0100ic0Eisc01ip00in00"
	fixture(t, root, iface+"/modalias", alias)
	e := poll("connected").Events[0]
	if e.ID != "1234:5678" || e.Label != "Webcam" || len(e.Candidates) != 1 || e.Candidates[0] != (Candidate{"my_cam", "reference", "present", "CONFIG_CAMERA", "", "drivers/Makefile:1"}) || !strings.Contains(e.Advice(), "reference") {
		t.Fatal(e)
	}
	poll("")
	// Incomplete sysfs must not discard the last good snapshot.
	pci := filepath.Join(root, "bus/pci")
	if err := os.Rename(pci, pci+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Poll(t.Context()); err == nil {
		t.Fatal("missing bus")
	}
	if err := os.Rename(pci+".away", pci); err != nil {
		t.Fatal(err)
	}
	poll("")
	fixture(t, root, "drivers/camera/name", "driver")
	fixture(t, root, "modules/my_cam/name", "module")
	if err := os.Symlink(filepath.Join(root, "modules/my_cam"), filepath.Join(root, "drivers/camera/module")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, iface, "driver")
	if err := os.Symlink(filepath.Join(root, "drivers/camera"), link); err != nil {
		t.Fatal(err)
	}
	e = poll("bound").Events[0]
	if e.Driver != "camera" || e.Candidates[0].Source != "bound" || e.Advice() != "" {
		t.Fatal(e)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	poll("unbound")
	fixture(t, root, iface+"/modalias", "usb:v1234p5679d0100ic03isc01ip00in00")
	e = poll("replaced").Events[0]
	if len(e.Candidates) != 1 || e.Candidates[0].Module != "usbhid" || e.Candidates[0].Source != "usb_class" {
		t.Fatal(e)
	}
	if err := os.Rename(filepath.Join(root, iface), filepath.Join(root, "away")); err != nil {
		t.Fatal(err)
	}
	report := poll("removed")
	poll("")
	report.Events = append(report.Events, DeviceEvent{Action: "removed", Bus: "usb", Address: "2-3:1.0", Driver: "camera", Alias: alias})
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	log := fixture(t, root, "log", string(data)+"\n"+string(data)+"\n")
	aliases, names, err := watchHistory(t.Context(), log)
	if err != nil || len(aliases) != 2 || !slices.Contains(names, "camera") || !slices.Contains(names, "usbhid") {
		t.Fatal(aliases, names, err)
	}
	idx, err := modalias.Load(t.Context(), ref)
	if err != nil || len(idx.Leaves(nil, nil)) != 1 || len(idx.Leaves(aliases, names)) != 0 {
		t.Fatal("a previously seen camera must stay protected", err)
	}
	report.UnboundOnly = true
	filtered, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "{}", string(filtered), string(data) + "\n{", strings.Replace(string(data), "watch/v1", "watch/v2", 1)} {
		if _, _, err := watchHistory(t.Context(), fixture(t, root, "log", bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestUnobservedExclusions(t *testing.T) {
	r := &Report{}
	objects := map[string]binding{}
	var ds []modalias.Driver
	for _, name := range []string{"CAMERA", "DISK", "NETWORK", "AUDIO", "HUB", "AMBIGUOUS", "BUILTIN", "DISABLED"} {
		symbol, err := kernel.ParseSymbol(name)
		if err != nil {
			t.Fatal(err)
		}
		objects[name] = binding{symbol, "Kbuild:1"}
		ds = append(ds, modalias.Driver{Name: name, Path: name + ".ko"})
		r.Rows = append(r.Rows, Row{Symbol: symbol.String(), kind: kernel.TypeTristate, Running: "m", Values: map[string]string{"target": "m"}})
	}
	r.Rows[1].Evidence = []Evidence{{Kind: "storage"}}
	r.Rows[2].Evidence = []Evidence{{Kind: "device"}}
	r.Rows[3].Evidence = []Evidence{{Kind: "package"}}
	r.Rows[4].Selectors = []string{"CONFIG_PARENT"}
	objects["OTHER"] = objects["AMBIGUOUS"]
	r.Rows[6].Running = "y"
	r.Rows[7].Values["target"] = "n"
	r.markCandidates(objects, ds)
	for i, row := range r.Rows {
		if (row.Unobserved != nil) != (i == 0) {
			t.Fatal(row)
		}
	}
	if !r.Rows[0].Matches("camera.ko") {
		t.Fatal("module path search")
	}
}

func TestSingleBusAndClassFallback(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "bus/usb/devices/1-2:1.0/modalias", "usb:v1234p4567ic08isc06ip62in00")
	m, err := NewMonitor(t.Context(), WatchOptions{Sys: root, Modules: filepath.Join(root, "missing")})
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.Poll(t.Context())
	if err != nil || len(r.Warnings) != 2 || len(r.Events) != 1 || r.Events[0].Candidates[0].Module != "uas" {
		t.Fatal(r, err)
	}
}
