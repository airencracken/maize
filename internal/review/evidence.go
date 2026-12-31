package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/maize/internal/app"
	"github.com/airencracken/maize/internal/hardware"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
)

type Evidence struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Source string `json:"source"`
}

type Coverage struct {
	Unmatched      []string `json:"unmatched,omitempty"`
	TargetRelease  string   `json:"target_release"`
	RunningRelease string   `json:"running_release,omitempty"`
	RunningConfig  string   `json:"running_config,omitempty"`
	Installed      int      `json:"installed"`
	Observed       int      `json:"observed_drivers"`
	Matched        int      `json:"matched_drivers"`
}

type snapshot struct {
	inventory    hardware.Inventory
	objects      map[string]binding
	running      kernel.Config
	release      string
	packages     PackageEvidence
	requirements map[kernel.Symbol][]recommend.Recommendation
	drivers      map[kernel.Symbol][]Evidence
}

func inspect(ctx context.Context, root, release string, c kernel.Config) *snapshot {
	s := &snapshot{release: release, requirements: map[kernel.Symbol][]recommend.Recommendation{}, drivers: map[kernel.Symbol][]Evidence{}}
	in, err := app.InspectPackages(ctx, root, release, c)
	if err != nil {
		s.packages.Error = err.Error()
		return s
	}
	s.packages = PackageEvidence{Available: true, Installed: in.InstalledCount, UnresolvedRules: len(in.DynamicKernelPolicy), RepositoryIssues: in.CandidateIssues}
	for _, item := range in.Recommendations {
		s.requirements[item.Symbol] = append(s.requirements[item.Symbol], item)
	}
	return s
}

func (r *Report) collect(ctx context.Context, o Options, catalog kernel.Catalog) error {
	release, err := kernel.InstalledSourceRelease(o.Tree)
	if err != nil {
		return err
	}
	s := inspect(ctx, o.Root, release, r.Sources[1].config)
	r.snapshot = s
	r.Coverage = &Coverage{TargetRelease: release, Installed: s.packages.Installed}
	if !s.packages.Available {
		r.warn(fmt.Errorf("package evidence unavailable: %s", s.packages.Error))
	} else if s.packages.UnresolvedRules+s.packages.RepositoryIssues > 0 {
		r.warn(fmt.Errorf("partial package evidence (%d unresolved rules, %d repository issues)", s.packages.UnresolvedRules, s.packages.RepositoryIssues))
	}
	if filepath.Clean(o.Root) != "/" {
		r.Warnings = append(r.Warnings, "Offline root. Skipped the host's devices and loaded modules.")
		return ctx.Err()
	}
	paths := kernel.DefaultConfigPaths("/")
	paths.KernelSource = "" // A source tree may belong to a different release.
	running, source, err := kernel.LoadConfig(ctx, paths)
	if err != nil {
		r.warn(fmt.Errorf("running kernel settings unavailable: %w", err))
	} else {
		s.running = running
		r.Coverage.RunningConfig, r.Coverage.RunningRelease = source.Path, source.RunningRelease
	}
	inv, err := hardware.Collect(ctx, hardware.DefaultSystemPaths("/"), hardware.CollectOptions{})
	if err != nil {
		r.warn(fmt.Errorf("hardware inventory unavailable: %w", err))
		return ctx.Err()
	}
	var observed map[string][]Evidence
	for _, path := range []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids"} {
		if f, err := os.Open(path); err == nil {
			observed = observations(inv, f)
			f.Close()
			break
		}
	}
	if observed == nil {
		observed = observations(inv, nil)
	}
	if o.Unobserved {
		s.inventory = inv
	}
	if err := s.match(ctx, o.Tree, observed, catalog, r.Coverage); err != nil {
		r.warn(fmt.Errorf("driver evidence unavailable: %w", err))
	}
	return ctx.Err()
}

func (s *snapshot) match(ctx context.Context, tree string, observed map[string][]Evidence, catalog kernel.Catalog, coverage *Coverage) error {
	coverage.Observed = len(observed)
	wanted := observed
	if s.inventory.Schema != 0 {
		wanted = nil
	}
	hits, err := bindings(ctx, tree, wanted)
	if err != nil {
		return err
	}
	if s.inventory.Schema != 0 {
		s.objects = hits
	}
	for name, records := range observed {
		hit := hits[name]
		if _, ok := catalog.Get(hit.symbol); !ok {
			coverage.Unmatched = append(coverage.Unmatched, name)
			continue
		}
		coverage.Matched++
		for _, e := range records {
			e.Source = hit.location
			s.drivers[hit.symbol] = append(s.drivers[hit.symbol], e)
		}
	}
	slices.Sort(coverage.Unmatched)
	for _, evidence := range s.drivers {
		slices.SortFunc(evidence, func(a, b Evidence) int { return strings.Compare(a.Detail, b.Detail) })
	}
	return nil
}

func (s *snapshot) explain(k kernel.Symbol, kind kernel.SymbolType) []Evidence {
	var result []Evidence
	for _, item := range s.requirements[k] {
		var sources []string
		for _, e := range item.Evidence {
			if e.Source != "" && !slices.Contains(sources, e.Source) {
				sources = append(sources, e.Source)
			}
		}
		want := item.Desired.ConfigValue()
		if item.AnyEnabled || want == "m" {
			want = "y or m"
			if kind == kernel.TypeBool {
				want = "y"
			}
		}
		result = append(result, Evidence{Kind: "package", Detail: fmt.Sprintf("%s (%s, %s)", item.Detail, item.Disposition, want), Source: strings.Join(sources, ", ")})
	}
	return append(result, s.drivers[k]...)
}
