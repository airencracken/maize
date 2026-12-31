package review

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/maize/internal/app"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
)

type Preview struct {
	StorageChanges int             `json:"storage_changes,omitempty"`
	Release        string          `json:"release"`
	Evidence       PackageEvidence `json:"package_evidence"`
	Changes        []Effect        `json:"changes"`
	Rejected       int             `json:"rejected"`
}

type PackageEvidence struct {
	Available        bool   `json:"available"`
	Installed        int    `json:"installed"`
	UnresolvedRules  int    `json:"unresolved_rules"`
	RepositoryIssues int    `json:"repository_issues"`
	Error            string `json:"error,omitempty"`
}

type Effect struct {
	Hints        []string      `json:"hints,omitempty"`
	Symbol       string        `json:"symbol"`
	Before       string        `json:"before,omitempty"`
	Requested    string        `json:"requested,omitempty"`
	After        string        `json:"after,omitempty"`
	Rejected     bool          `json:"rejected"`
	Boot         string        `json:"boot,omitempty"`
	Requirements []Requirement `json:"requirements,omitempty"`
}

type Requirement struct {
	Reason       string   `json:"reason"`
	Sources      []string `json:"sources,omitempty"`
	WasSatisfied bool     `json:"was_satisfied"`
	Satisfied    bool     `json:"satisfied"`
}

type selector struct {
	from   kernel.Symbol
	clause string
}

// Preserve the full clause. The source may be enabled while its "if"
// condition is false, and only Kconfig can resolve the final value.
func selectRules(selectors []selector, config kernel.Config) []string {
	var rules []string
	for _, sel := range selectors {
		if v := value(config, sel.from); v == "y" || v == "m" {
			rules = append(rules, fmt.Sprintf("%s=%s has select %s", sel.from, v, sel.clause))
		}
	}
	return rules
}

type Simulator struct {
	storage        map[kernel.Symbol][]Evidence
	drivers        map[kernel.Symbol][]Evidence
	selectors      map[kernel.Symbol][]selector
	depends        map[kernel.Symbol][]string
	session        *kernel.ValidationSession
	target, before kernel.Config
	release        string
	evidence       PackageEvidence
	requirements   map[kernel.Symbol][]recommend.Recommendation
}

// NewSimulator normalizes the unedited input once. Otherwise every edit would
// be charged for all the unrelated differences between kernel releases.
func NewSimulator(ctx context.Context, r *Report, o Options) (*Simulator, error) {
	session, err := kernel.NewValidationSession(o.Tree)
	if err != nil {
		return nil, err
	}
	s := &Simulator{storage: r.Storage.evidence(), selectors: r.selectors, depends: r.depends, session: session, target: r.Sources[1].config}
	s.release, err = kernel.InstalledSourceRelease(o.Tree)
	if err != nil {
		session.Close()
		return nil, err
	}
	base, err := session.Validate(ctx, s.target)
	if err != nil {
		session.Close()
		return nil, err
	}
	s.before = base.Config
	data := r.snapshot
	if data == nil || data.release != s.release {
		data = inspect(ctx, o.Root, s.release, s.before)
	}
	s.evidence, s.requirements, s.drivers = data.packages, data.requirements, data.drivers
	return s, nil
}

func (s *Simulator) Close() error { return s.session.Close() }

func (row Row) Value(id string) string {
	if v, ok := strings.CutPrefix(id, "set:"); ok {
		return v
	}
	return row.Values[id]
}

func (r *Report) Set(name, value string) error {
	if value != "y" && value != "m" && value != "n" {
		return errors.New("expected y, m, or n")
	}
	symbol, err := kernel.ParseSymbol(name)
	if err != nil {
		return err
	}
	for _, row := range r.Rows {
		if row.Symbol != symbol.String() {
			continue
		}
		if row.kind != kernel.TypeBool && row.kind != kernel.TypeTristate {
			return fmt.Errorf("%s is not a known boolean or tristate in the selected tree", row.Symbol)
		}
		if value == "m" && row.kind == kernel.TypeBool {
			return fmt.Errorf("%s is boolean. Choose y or n", row.Symbol)
		}
		if value == row.Values["target"] {
			delete(r.Pending, row.Symbol)
		} else {
			r.Pending[row.Symbol] = "set:" + value
		}
		return nil
	}
	return fmt.Errorf("unknown symbol %s", symbol.String())
}

// Requests copies the edit set before passing it to a background evaluator.
func (r *Report) Requests() (map[kernel.Symbol]kernel.State, error) {
	result := make(map[kernel.Symbol]kernel.State, len(r.Pending))
	for _, row := range r.Rows {
		id := r.Pending[row.Symbol]
		if id == "" {
			continue
		}
		sym, err := kernel.ParseSymbol(row.Symbol)
		if err != nil {
			return nil, err
		}
		state, err := kernel.ParseState(row.Value(id))
		if err != nil {
			return nil, err
		}
		result[sym] = state
	}
	if len(result) != len(r.Pending) {
		return nil, errors.New("missing staged symbol")
	}
	return result, nil
}

func (s *Simulator) Run(ctx context.Context, requests map[kernel.Symbol]kernel.State) (*Preview, error) {
	after := s.before
	if len(requests) > 0 {
		candidate, err := s.target.WithStates(requests)
		if err != nil {
			return nil, err
		}
		resolved, err := s.session.Validate(ctx, candidate)
		if err != nil {
			return nil, err
		}
		after = resolved.Config
	}
	return s.compare(after, requests), nil
}

func value(c kernel.Config, k kernel.Symbol) string {
	if e, ok := c.Get(k); ok {
		return e.State.ConfigValue()
	}
	return ""
}

func (s *Simulator) compare(after kernel.Config, requests map[kernel.Symbol]kernel.State) *Preview {
	p := &Preview{Release: s.release, Evidence: s.evidence, Changes: []Effect{}}
	if len(requests) == 0 {
		return p
	}
	keys := map[kernel.Symbol]bool{}
	for _, c := range []kernel.Config{s.before, after} {
		for _, e := range c.Entries() {
			keys[e.Symbol] = true
		}
	}
	for k := range requests {
		keys[k] = true
	}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		want, explicit := requests[k]
		old, next := value(s.before, k), value(after, k)
		if !explicit && old == next {
			continue
		}
		e := Effect{Symbol: k.String(), Before: old, After: next}
		if explicit {
			e.Requested = want.ConfigValue()
			e.Rejected = e.Requested != next
			if e.Rejected {
				p.Rejected++
				for _, expr := range s.depends[k] {
					e.Hints = append(e.Hints, "depends on "+expr)
				}
				e.Hints = append(e.Hints, selectRules(s.selectors[k], after)...)
			}
		}
		if old != next && (old == "y" || old == "m") && next != "y" {
			for _, ev := range s.drivers[k] {
				e.Hints = append(e.Hints, "Possible driver impact. "+ev.Detail+" ("+ev.Source+")")
			}
		}
		for _, item := range s.requirements[k] {
			req := Requirement{Reason: item.Detail, WasSatisfied: app.Satisfies(s.before, item), Satisfied: app.Satisfies(after, item)}
			for _, evidence := range item.Evidence {
				if evidence.Source != "" && !slices.Contains(req.Sources, evidence.Source) {
					req.Sources = append(req.Sources, evidence.Source)
				}
			}
			e.Requirements = append(e.Requirements, req)
		}
		e.Boot = bootConcern(e)
		if old != next && (old == "y" || old == "m") && next != "y" && len(s.storage[k]) > 0 {
			p.StorageChanges++
			var reasons []string
			for _, ev := range s.storage[k] {
				reasons = append(reasons, ev.Detail)
			}
			if next == "m" {
				e.Boot = "Include the matching module and its dependencies in the new initramfs. "
			} else {
				e.Boot = "This change could prevent mounting root. "
			}
			e.Boot += "Required by " + strings.Join(reasons, ", ") + "."
		}
		p.Changes = append(p.Changes, e)
	}
	// Keep rejected requests and early boot concerns visible in long cascades.
	slices.SortStableFunc(p.Changes, func(a, b Effect) int { return priority(a) - priority(b) })
	return p
}

func priority(e Effect) int {
	if e.Rejected {
		return 0
	}
	if e.Boot != "" {
		return 1
	}
	if len(e.Requirements) > 0 || len(e.Hints) > 0 {
		return 2
	}
	if e.Requested != "" {
		return 3
	}
	return 4
}

// Symbol-level prompts only. No device path, firmware, or image coverage
// can be inferred solely from a Kconfig transition.
func bootConcern(e Effect) string {
	if e.Before == e.After {
		return ""
	}
	if e.Symbol == "CONFIG_INITRAMFS_SOURCE" {
		return "Embedded early userspace changed. Check the archive and its /init."
	}
	if e.Before != "y" && e.Before != "m" || e.After == "y" {
		return ""
	}
	switch e.Symbol {
	case "CONFIG_BLK_DEV_INITRD":
		return "External initramfs support lost. Check the boot entry before installing."
	case "CONFIG_MODULES":
		return "Loadable modules disabled. Check storage drivers and the root filesystem."
	case "CONFIG_RD_GZIP", "CONFIG_RD_XZ", "CONFIG_RD_ZSTD", "CONFIG_RD_BZIP2", "CONFIG_RD_LZ4", "CONFIG_RD_LZMA", "CONFIG_RD_LZO":
		return "Check whether the initramfs uses this compression format."
	case "CONFIG_BLK_DEV_NVME", "CONFIG_SATA_AHCI", "CONFIG_BLK_DEV_DM", "CONFIG_DM_CRYPT", "CONFIG_MD", "CONFIG_BLK_DEV_MD", "CONFIG_SCSI", "CONFIG_BLK_DEV_SD", "CONFIG_VIRTIO_BLK", "CONFIG_VIRTIO_PCI", "CONFIG_EXT4_FS", "CONFIG_XFS_FS", "CONFIG_BTRFS_FS", "CONFIG_F2FS_FS", "CONFIG_NFS_FS":
		if e.After == "m" {
			return "If needed for root, include the module and its dependencies in the initramfs."
		}
		return "Check whether the root device or filesystem needs this capability."
	}
	return ""
}
