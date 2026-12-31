package review

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/maize/internal/hardware"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/modalias"
)

type WatchOptions struct {
	Sys, Modules, Reference, Tree string
}

type Candidate struct {
	Module   string `json:"module"`
	Source   string `json:"source"`
	State    string `json:"state"`
	Symbol   string `json:"symbol,omitempty"`
	Running  string `json:"running,omitempty"`
	Location string `json:"location,omitempty"`
}

type DeviceEvent struct {
	Action     string      `json:"action"`
	Bus        string      `json:"bus"`
	Address    string      `json:"address"`
	ID         string      `json:"id,omitempty"`
	Label      string      `json:"label,omitempty"`
	Alias      string      `json:"alias,omitempty"`
	Driver     string      `json:"driver,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
}

type DeviceReport struct {
	UnboundOnly bool          `json:"unbound_only,omitempty"`
	Schema      string        `json:"schema"`
	Time        time.Time     `json:"time"`
	Modules     string        `json:"modules"`
	Reference   string        `json:"reference,omitempty"`
	Tree        string        `json:"tree,omitempty"`
	Warnings    []string      `json:"warnings,omitempty"`
	Events      []DeviceEvent `json:"events"`
}

type Monitor struct {
	buses              []hardware.Bus
	running            kernel.Config
	labels             map[string]string
	opts               WatchOptions
	warnings           []string
	current, reference *modalias.Index
	bindings           map[string]binding
	last               map[string]DeviceEvent
}

func runningModules() (string, error) {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return "", err
	}
	release := strings.TrimSpace(string(data))
	if !fs.ValidPath(release) || release == "." || strings.Contains(release, "/") {
		return "", errors.New("invalid running release")
	}
	return filepath.Join("/lib/modules", release), nil
}

func hasMakefile(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "Makefile"))
	return err == nil && info.Mode().IsRegular()
}

func NewMonitor(ctx context.Context, o WatchOptions) (*Monitor, error) {
	if o.Sys == "" {
		o.Sys = "/sys"
	}
	host := o.Modules == "" && o.Sys == "/sys"
	autoTree := false
	if o.Modules == "" {
		dir, err := runningModules()
		if err != nil {
			return nil, err
		}
		o.Modules = dir
		if host && o.Tree == "" {
			if src := filepath.Join(dir, "source"); hasMakefile(src) {
				o.Tree, autoTree = src, true
			}
		}
	}
	m := &Monitor{opts: o, labels: map[string]string{}}
	for _, bus := range []hardware.Bus{hardware.BusPCI, hardware.BusUSB} {
		dir := filepath.Join(o.Sys, "bus", string(bus), "devices")
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			m.warnings = append(m.warnings, "Cannot monitor "+string(bus)+". Missing "+dir)
		} else if err != nil {
			return nil, err
		} else {
			m.buses = append(m.buses, bus)
		}
	}
	if len(m.buses) == 0 {
		return nil, fmt.Errorf("no PCI or USB bus in %s", o.Sys)
	}
	for _, path := range []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids"} {
		if f, err := os.Open(path); err == nil {
			pciNames(f, m.labels)
			f.Close()
			break
		}
	}
	idx, err := modalias.Load(ctx, o.Modules)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		m.warnings = append(m.warnings, "No module directory at "+o.Modules)
	} else {
		m.current = idx
		if len(idx.Missing) > 0 {
			m.warnings = append(m.warnings, "Missing module metadata. "+strings.Join(idx.Missing, ", "))
		}
	}
	if o.Reference != "" {
		m.reference, err = modalias.Load(ctx, o.Reference)
		if err != nil {
			return nil, err
		}
		if len(m.reference.Missing) == 3 {
			return nil, errors.New("no reference module metadata")
		}
		if len(m.reference.Missing) > 0 {
			m.warnings = append(m.warnings, "Missing reference metadata. "+strings.Join(m.reference.Missing, ", "))
		}
	}
	if o.Tree != "" {
		m.bindings, err = bindings(ctx, o.Tree, nil)
		if err != nil {
			if !autoTree || ctx.Err() != nil {
				return nil, err
			}
			m.warnings = append(m.warnings, "Skipped kernel source lookup. "+err.Error())
			m.bindings, m.opts.Tree = nil, ""
		} else if host {
			paths := kernel.DefaultConfigPaths("/")
			paths.KernelSource = ""
			if cfg, source, err := kernel.LoadConfig(ctx, paths); err == nil && source.RunningRelease == filepath.Base(o.Modules) {
				m.running = cfg
			} else {
				m.warnings = append(m.warnings, "Running kernel settings unavailable.")
			}
		}
	}
	return m, nil
}

var usbID = regexp.MustCompile(`^usb:v([0-9A-Fa-f]{4})p([0-9A-Fa-f]{4})`)

// Class hints cover common peripherals even if neither kernel records
// an alias. They never establish an exact vendor or product match.
func usbHint(alias string) string {
	if !strings.HasPrefix(alias, "usb:") {
		return ""
	}
	_, iface, ok := strings.Cut(alias, "ic")
	if !ok {
		return ""
	}
	for _, rule := range []struct{ prefix, module string }{
		{"0Eisc01", "uvcvideo"}, {"01isc01", "snd_usb_audio"}, {"08isc06ip62", "uas"}, {"08isc06ip50", "usb_storage"}, {"E0isc01ip01", "btusb"}, {"03isc", "usbhid"},
	} {
		if strings.HasPrefix(iface, rule.prefix) {
			return rule.module
		}
	}
	return ""
}

func (m *Monitor) candidates(alias string, modules []string) []Candidate {
	var out []Candidate
	seen := map[string]bool{}
	add := func(name, source, state string) {
		name = moduleName(name)
		if seen[name] {
			return
		}
		seen[name] = true
		item := Candidate{Module: name, Source: source, State: state}
		if hit := m.bindings[name]; hit.symbol != "" {
			item.Symbol = hit.symbol.String()
			item.Location = hit.location
			item.Running = value(m.running, hit.symbol)
		}
		out = append(out, item)
	}
	for _, name := range modules {
		add(name, "bound", "active")
	}
	for _, index := range []*modalias.Index{m.current, m.reference} {
		if index == nil || alias == "" {
			continue
		}
		source := "current"
		if index == m.reference {
			source = "reference"
		}
		for _, driver := range index.Match(alias) {
			add(driver.Name, source, driver.State)
		}
	}
	if len(out) == 0 {
		if name := usbHint(alias); name != "" {
			add(name, "usb_class", "unknown")
		}
	}
	return out
}

func (m *Monitor) Poll(ctx context.Context) (DeviceReport, error) {
	devices, err := hardware.PeripheralDevices(ctx, m.opts.Sys, m.buses)
	if err != nil {
		return DeviceReport{}, err
	}
	return m.diff(devices), nil
}

func (m *Monitor) diff(devices []hardware.Device) DeviceReport {
	r := DeviceReport{Schema: "maize.watch/v1", Time: time.Now().UTC(), Tree: m.opts.Tree, Modules: m.opts.Modules, Reference: m.opts.Reference, Warnings: m.warnings, Events: []DeviceEvent{}}
	now := map[string]DeviceEvent{}
	labels := map[string]string{}
	for _, d := range devices {
		if d.Bus == hardware.BusUSB && !strings.Contains(d.ID.Address, ":") && d.Name != d.Modalias {
			labels[d.ID.Address] = d.Name
		}
	}
	for _, d := range devices {
		e := DeviceEvent{Bus: string(d.Bus), Address: d.ID.Address, Driver: d.Driver, Alias: d.Modalias}
		if d.Bus == hardware.BusUSB {
			parent, _, iface := strings.Cut(e.Address, ":")
			if !iface {
				continue
			}
			e.Label = labels[parent]
			if id := usbID.FindStringSubmatch(d.Modalias); id != nil {
				e.ID = strings.ToLower(id[1] + ":" + id[2])
			}
		} else if d.ID.Vendor != "" {
			e.ID = d.ID.Vendor + ":" + d.ID.Product
			e.Label = m.labels[e.ID]
		}
		k := e.Bus + "/" + e.Address
		prev, ok := m.last[k]
		if ok && prev.Driver == e.Driver && prev.Alias == e.Alias && prev.ID == e.ID && prev.Label == e.Label {
			now[k] = prev
			continue
		}
		e.Candidates = m.candidates(e.Alias, d.Modules)
		switch {
		case m.last == nil:
			e.Action = "present"
		case !ok:
			e.Action = "connected"
		case prev.Alias != e.Alias || prev.ID != e.ID:
			e.Action = "replaced"
		case e.Driver == "":
			e.Action = "unbound"
		default:
			e.Action = "bound"
		}
		r.Events = append(r.Events, e)
		now[k] = e
	}
	for key, prev := range m.last {
		if _, ok := now[key]; !ok {
			prev.Action = "removed"
			r.Events = append(r.Events, prev)
		}
	}
	slices.SortStableFunc(r.Events, func(a, b DeviceEvent) int {
		return strings.Compare(a.Bus+a.Address, b.Bus+b.Address)
	})
	m.last = now
	return r
}

func (e DeviceEvent) Advice() string {
	if e.Action == "removed" || e.Driver != "" {
		return ""
	}
	for _, c := range e.Candidates {
		if c.Source == "current" && (c.State == "present" || c.State == "builtin") {
			return "Driver candidate available. Check probe errors, firmware, and binding policy."
		}
	}
	for _, c := range e.Candidates {
		if c.State == "missing" && c.Source == "current" {
			return fmt.Sprintf("The module index names %s but its file is missing. Check the installed modules for this kernel.", c.Module)
		}
		if c.Running == "n" {
			return "A candidate driver is disabled in the running kernel. Review " + c.Symbol + " before rebuilding."
		}
		if c.Source == "reference" {
			return "A reference kernel lists a candidate. Check the driver option in your own kernel tree."
		}
	}
	if len(e.Candidates) > 0 {
		return "Unconfirmed candidate. Check the kernel option and module installation."
	}
	return "No driver match in these indexes. Try --reference-modules DIR from a broader kernel. Some functions need no driver."
}
