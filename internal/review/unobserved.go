package review

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/airencracken/maize/internal/hardware"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/modalias"
)

// Unobserved describes a review candidate, never an automatic disable request.
type Unobserved struct {
	Module string `json:"module"`
	File   string `json:"file"`
	Rule   string `json:"rule"`
}

func (r *Report) unobserved(ctx context.Context, log string) error {
	s := r.snapshot
	if s == nil || !s.packages.Available || s.running.Len() == 0 || r.Storage == nil || s.objects == nil {
		return errors.New("driver review needs running settings, package policy, a root storage trace, and kernel object rules")
	}
	for _, p := range []string{"/proc/modules", "/sys/bus/pci/devices", "/sys/bus/usb/devices"} {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	dir, err := runningModules()
	if err != nil {
		return err
	}
	if filepath.Base(dir) != r.Coverage.RunningRelease {
		return errors.New("cannot verify the running module release")
	}
	idx, err := modalias.Load(ctx, dir)
	if err != nil {
		return err
	}
	if len(idx.Missing) > 0 {
		return fmt.Errorf("incomplete module information in %s, missing %v", dir, idx.Missing)
	}
	var aliases []string
	loaded := s.inventory.LoadedModules
	for _, d := range s.inventory.Devices {
		if d.Bus != hardware.BusPCI && d.Bus != hardware.BusUSB {
			continue
		}
		if d.Modalias != "" {
			aliases = append(aliases, d.Modalias)
		}
		loaded = append(loaded, d.Driver)
		loaded = append(loaded, d.Modules...)
	}
	if len(aliases) == 0 {
		return errors.New("no device aliases observed")
	}
	if log != "" {
		seen, names, err := watchHistory(ctx, log)
		if err != nil {
			return fmt.Errorf("read watch log: %w", err)
		}
		aliases = append(aliases, seen...)
		loaded = append(loaded, names...)
		r.Warnings = append(r.Warnings, fmt.Sprintf("Watch log exclusions (aliases %d, driver names %d).", len(seen), len(names)))
	}
	r.markCandidates(s.objects, idx.Leaves(aliases, loaded))
	r.Warnings = append(r.Warnings, "No use observed in the supplied evidence. Check unplugged devices, other boot paths, and occasional workloads before staging edits.")
	return nil
}

func (r *Report) markCandidates(objects map[string]binding, drivers []modalias.Driver) {
	counts := map[kernel.Symbol]int{}
	for _, b := range objects {
		counts[b.symbol]++
	}
	one := map[string]*Unobserved{}
	for _, d := range drivers {
		b := objects[d.Name]
		if b.symbol == "" || counts[b.symbol] != 1 {
			continue
		}
		one[b.symbol.String()] = &Unobserved{Module: d.Name, File: d.Path, Rule: b.location}
	}
	for i, row := range r.Rows {
		if row.kind != kernel.TypeTristate || row.Running != "m" || row.Values["target"] != "m" || len(row.Evidence) != 0 || len(row.Selectors) != 0 {
			continue
		}
		r.Rows[i].Unobserved = one[row.Symbol]
	}
}

// watchHistory uses only positive evidence. Never open paths supplied by a log.
func watchHistory(ctx context.Context, path string) ([]string, []string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	const size = 32 << 20
	if !st.Mode().IsRegular() || st.Size() > size {
		return nil, nil, errors.New("expected a regular watch log up to 32 MiB")
	}
	input := &io.LimitedReader{R: f, N: size + 1}
	sc := bufio.NewScanner(input)
	sc.Buffer(nil, 8<<20)
	var aliases, names []string
	seen := map[string]bool{}
	add := func(dst *[]string, value string) {
		if value != "" && !seen[value] {
			seen[value] = true
			*dst = append(*dst, value)
		}
	}
	line := 0
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		line++
		var r DeviceReport
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil || r.Schema != "maize.watch/v1" || r.Events == nil || r.Time.IsZero() || r.Modules == "" {
			return nil, nil, fmt.Errorf("expected a maize.watch/v1 report on line %d", line)
		}
		if r.UnboundOnly {
			return nil, nil, fmt.Errorf("filtered log on line %d, record maize watch --json without --unbound", line)
		}
		for _, e := range r.Events {
			if e.Address == "" || (e.Bus != "pci" && e.Bus != "usb") || !slices.Contains([]string{"connected", "removed", "replaced", "present", "bound", "unbound"}, e.Action) {
				return nil, nil, fmt.Errorf("invalid watch event on line %d", line)
			}
			add(&aliases, e.Alias)
			add(&names, e.Driver)
			for _, c := range e.Candidates {
				if c.Module == "" {
					return nil, nil, fmt.Errorf("empty module on line %d", line)
				}
				add(&names, c.Module)
			}
			if len(seen) > 4096 {
				return nil, nil, errors.New("watch log exceeds 4096 distinct aliases and driver names")
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	if input.N == 0 || line == 0 {
		return nil, nil, errors.New("empty or oversized watch log")
	}
	return aliases, names, nil
}
