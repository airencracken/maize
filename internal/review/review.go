// Package review compares saved configurations without running the kernel build.
package review

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/airencracken/maize/internal/kernel"
)

type Options struct {
	WatchLog                                string
	Unobserved                              bool
	Storage                                 bool
	Initramfs                               string
	ModuleRelease                           string
	Live, Evidence                          bool
	Root, Baseline, Config, Reference, Tree string
	History                                 []string
}

type Source struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Release string `json:"release,omitempty"`
	config  kernel.Config
}

type Row struct {
	Unobserved *Unobserved `json:"unobserved,omitempty"`
	Selectors  []string    `json:"target_select_rules,omitempty"`
	Running    string      `json:"running,omitempty"`
	Evidence   []Evidence  `json:"evidence,omitempty"`
	kind       kernel.SymbolType
	Symbol     string            `json:"symbol"`
	Change     string            `json:"change"`
	Values     map[string]string `json:"values"`
	Prompt     string            `json:"prompt,omitempty"`
	Help       string            `json:"help,omitempty"`
	Depends    []string          `json:"depends,omitempty"`
	Location   string            `json:"location,omitempty"`
}

type Report struct {
	Storage   *StorageReview `json:"storage,omitempty"`
	Coverage  *Coverage      `json:"coverage,omitempty"`
	snapshot  *snapshot
	Modules   *ModuleReport `json:"modules,omitempty"`
	selectors map[kernel.Symbol][]selector
	depends   map[kernel.Symbol][]string
	Preview   *Preview          `json:"preview,omitempty"`
	Schema    string            `json:"schema"`
	Sources   []Source          `json:"sources"`
	Boot      []BootEntry       `json:"boot"`
	Warnings  []string          `json:"warnings"`
	Rows      []Row             `json:"rows"`
	Pending   map[string]string `json:"pending"`
}

func openRegular(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	return f, nil
}

func Load(ctx context.Context, o Options) (*Report, error) {
	root, err := os.OpenRoot(o.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	r := &Report{Schema: "maize.review/v1", Boot: []BootEntry{}, Warnings: []string{}, Rows: []Row{}, Pending: map[string]string{}}
	if o.ModuleRelease != "" {
		r.Modules, err = inspectModules(ctx, root, o.ModuleRelease)
		if err != nil {
			return nil, err
		}
	}
	r.bootEntries(root)
	r.unifiedKernels(root)
	// A mounted target may expose the rescue host's firmware through /sys.
	if filepath.Clean(o.Root) == "/" {
		r.firmwareEntries(root)
	}
	var saved []string
	entries, err := fs.ReadDir(root.FS(), "boot")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.warn(err)
	}
	for _, e := range entries {
		release, ok := strings.CutPrefix(e.Name(), "config-")
		if ok && len(release) > 0 && release[0] >= '0' && release[0] <= '9' && !strings.HasSuffix(release, ".old") && e.Type().IsRegular() {
			saved = append(saved, release)
		}
	}
	slices.SortStableFunc(saved, func(a, b string) int { return kernel.CompareReleases(b, a) })
	used := map[string]bool{}
	load := func(id, path, release string, explicit bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var config kernel.Config
		var err error
		if explicit {
			if filepath.Dir(filepath.Clean(path)) == filepath.Join(o.Root, "boot") {
				if v, ok := strings.CutPrefix(filepath.Base(path), "config-"); ok {
					release = v
				}
			}
			config, _, err = kernel.LoadConfig(ctx, kernel.ConfigPaths{Explicit: path})
		} else {
			f, e := openRegular(root, path)
			if e != nil {
				return e
			}
			defer f.Close()
			path = filepath.Join(o.Root, path)
			config, _, err = kernel.ReadConfig(ctx, path, f)
		}
		if err != nil {
			return err
		}
		if config.Len() == 0 {
			return fmt.Errorf("no kernel settings in %s", path)
		}
		r.Sources = append(r.Sources, Source{id, path, release, config})
		used[release] = true
		return nil
	}
	boot := func(id, release string) error { return load(id, "boot/config-"+release, release, false) }
	current := func(id string) error {
		// A mounted root can have the rescue host's /proc bind-mounted.
		// Only consult the running kernel when reviewing the live root.
		if filepath.Clean(o.Root) == "/" {
			var release string
			if data, e := readText(root, "proc/sys/kernel/osrelease", 4096); e == nil && !strings.Contains(data, "/") {
				release = strings.TrimSpace(data)
			}
			if e := load(id, "proc/config.gz", release, false); e == nil {
				return nil
			} else if !errors.Is(e, fs.ErrNotExist) {
				r.warn(e)
			}
			if release != "" {
				if e := boot(id, release); e == nil {
					return nil
				} else if !errors.Is(e, fs.ErrNotExist) {
					r.warn(e)
				}
			}
		}
		for _, release := range saved {
			if used[release] {
				continue
			}
			if e := boot(id, release); e == nil {
				r.Warnings = append(r.Warnings, "Using a saved boot config for "+id+". Verify the release before staging changes.")
				return nil
			} else {
				r.warn(e)
			}
		}
		if e := load(id, "usr/src/linux/.config", "", false); e != nil {
			return fmt.Errorf("no usable current config, supply --baseline and --config: %w", e)
		}
		r.Warnings = append(r.Warnings, "Using the selected source tree config. It may differ from the running kernel.")
		return nil
	}
	if o.Config != "" {
		err = load("target", o.Config, "", true)
	} else {
		err = current("target")
	}
	if err != nil {
		return nil, err
	}
	switch {
	case o.Baseline != "":
		err = load("base", o.Baseline, "", true)
	case o.Config != "":
		err = current("base")
	default:
		for _, release := range saved {
			if used[release] || kernel.CompareReleases(release, r.Sources[0].Release) >= 0 {
				continue
			}
			if e := boot("base", release); e == nil {
				break
			} else {
				r.warn(e)
			}
		}
		if len(r.Sources) == 1 {
			base := r.Sources[0]
			base.ID = "base"
			r.Sources = append(r.Sources, base)
			r.Warnings = append(r.Warnings, "No earlier boot config found. Comparing the target to itself. Use --baseline to choose one.")
		}
	}
	if err != nil {
		return nil, err
	}
	r.Sources[0], r.Sources[1] = r.Sources[1], r.Sources[0]
	if o.Reference != "" {
		if err := load("ref", o.Reference, "", true); err != nil {
			return nil, err
		}
	} else {
		for _, release := range saved {
			if strings.HasSuffix(release, "-dist-bin") && !used[release] {
				if e := boot("ref", release); e == nil {
					break
				} else {
					r.warn(e)
				}
			}
		}
	}
	if len(o.History) > 0 {
		for i, path := range o.History {
			if err := load(fmt.Sprintf("h%d", i+1), path, "", true); err != nil {
				return nil, err
			}
		}
	} else {
		n := 0
		for _, release := range saved {
			if used[release] {
				continue
			}
			if e := boot(fmt.Sprintf("h%d", n+1), release); e != nil {
				r.warn(e)
				continue
			}
			n++
			if n == 3 {
				break
			}
		}
	}
	var catalog kernel.Catalog
	if o.Tree != "" {
		catalog, err = kernel.LoadKconfigCatalog(ctx, o.Tree)
		if err != nil {
			return nil, err
		}
	}
	for i, entry := range r.Boot {
		for _, src := range r.Sources {
			if src.Release == "" {
				continue
			}
			name := filepath.Base(entry.Kernel)
			if strings.HasSuffix(strings.ToLower(name), ".efi") {
				name = name[:len(name)-4]
			}
			if name == "vmlinuz-"+src.Release || name == "kernel-"+src.Release || name == "bzImage-"+src.Release {
				r.Boot[i].Configs = append(r.Boot[i].Configs, src.ID)
			}
		}
	}
	if o.Live {
		r.Schema = "maize.review/v2"
	}
	if o.Live || o.Evidence {
		if err := r.collect(ctx, o, catalog); err != nil {
			return nil, err
		}
	}
	if err := r.trace(ctx, o); err != nil {
		return nil, err
	}
	r.compare(catalog)
	if o.Unobserved {
		if err := r.unobserved(ctx, o.WatchLog); err != nil {
			return nil, err
		}
	}
	return r, ctx.Err()
}

func (r *Report) warn(err error) { r.Warnings = append(r.Warnings, err.Error()) }

func (r *Report) compare(c kernel.Catalog) {
	rows := map[kernel.Symbol]*Row{}
	for _, s := range r.Sources {
		for _, e := range s.config.Entries() {
			row := rows[e.Symbol]
			if row == nil {
				row = &Row{Symbol: e.Symbol.String(), Values: map[string]string{}}
				rows[e.Symbol] = row
			}
			row.Values[s.ID] = e.State.ConfigValue()
		}
	}
	if r.Schema == "maize.review/v2" || r.snapshot != nil {
		r.selectors = map[kernel.Symbol][]selector{}
		r.depends = map[kernel.Symbol][]string{}
		for _, def := range c.Definitions() {
			r.depends[def.Symbol] = def.DependsOn
			for _, clause := range def.Selects {
				fields := strings.Fields(clause)
				if len(fields) == 0 {
					continue
				}
				if symbol, err := kernel.ParseSymbol(fields[0]); err == nil {
					r.selectors[symbol] = append(r.selectors[symbol], selector{def.Symbol, clause})
				}
			}
			if rows[def.Symbol] == nil && (def.Type == kernel.TypeBool || def.Type == kernel.TypeTristate) {
				rows[def.Symbol] = &Row{Symbol: def.Symbol.String(), Values: map[string]string{}}
			}
		}
	}
	if r.snapshot != nil {
		for k := range r.snapshot.requirements {
			if rows[k] == nil {
				rows[k] = &Row{Symbol: k.String(), Values: map[string]string{}}
			}
		}
	}
	storage := r.Storage.evidence()
	for k := range storage {
		if rows[k] == nil {
			rows[k] = &Row{Symbol: k.String(), Values: map[string]string{}}
		}
	}
	for symbol, row := range rows {
		old, next := row.Values["base"], row.Values["target"]
		switch {
		case old == next:
			row.Change = "same"
			for _, s := range r.Sources[2:] {
				if row.Values[s.ID] != next {
					row.Change = "history"
					break
				}
			}
		case next == "":
			row.Change = "missing"
		case old == "":
			row.Change = "new"
		case next == "n":
			row.Change = "disabled"
		case old == "y" && next == "m":
			row.Change = "modular"
		default:
			row.Change = "changed"
		}
		if d, ok := c.Get(symbol); ok {
			row.kind = d.Type
			row.Prompt, row.Help, row.Depends = d.Prompt, d.Help, d.DependsOn
			row.Location = fmt.Sprintf("%s:%d", d.Location.Path, d.Location.Line)
		}
		if r.snapshot != nil {
			row.Selectors = selectRules(r.selectors[symbol], r.Sources[1].config)
			row.Running = value(r.snapshot.running, symbol)
			row.Evidence = r.snapshot.explain(symbol, row.kind)
		}
		row.Evidence = append(row.Evidence, storage[symbol]...)
		r.Rows = append(r.Rows, *row)
	}
	order := []string{"disabled", "modular", "missing", "changed", "new", "history", "same"}
	slices.SortFunc(r.Rows, func(a, b Row) int {
		if a.Change == b.Change {
			return strings.Compare(a.Symbol, b.Symbol)
		}
		return slices.Index(order, a.Change) - slices.Index(order, b.Change)
	})
}

func (row Row) SupportsRoot() bool {
	for _, e := range row.Evidence {
		if e.Kind == "storage" {
			return true
		}
	}
	return false
}

func (row Row) Matches(query string) bool {
	q := strings.ToLower(query)
	if q == "" || strings.Contains(strings.ToLower(row.Symbol+" "+row.Prompt), q) {
		return true
	}
	if u := row.Unobserved; u != nil && strings.Contains(strings.ToLower(u.Module+" "+u.File), q) {
		return true
	}
	for _, e := range row.Evidence {
		if strings.Contains(strings.ToLower(e.Detail+" "+e.Source), q) {
			return true
		}
	}
	return false
}

func (r *Report) Take(symbol, id string) error {
	s, err := kernel.ParseSymbol(symbol)
	if err != nil {
		return err
	}
	for _, row := range r.Rows {
		if row.Symbol != s.String() {
			continue
		}
		value, ok := row.Values[id]
		if !ok {
			return fmt.Errorf("%s has no recorded value in %q", row.Symbol, id)
		}
		if value == row.Values["target"] {
			delete(r.Pending, row.Symbol)
		} else {
			r.Pending[row.Symbol] = id
		}
		return nil
	}
	return fmt.Errorf("unknown symbol %s", s.String())
}

// Fragment contains only explicitly selected differences. It has not been
// resolved by Kconfig and is never a replacement for a complete .config.
func (r *Report) Fragment() (string, error) {
	var b strings.Builder
	for _, row := range r.Rows {
		if id := r.Pending[row.Symbol]; id != "" {
			v := row.Value(id)
			if v == "n" {
				fmt.Fprintf(&b, "# %s is not set\n", row.Symbol)
			} else {
				fmt.Fprintf(&b, "%s=%s\n", row.Symbol, v)
			}
		}
	}
	if b.Len() == 0 {
		return "", errors.New("no changes selected")
	}
	return b.String(), nil
}
