package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/airencracken/maize/internal/fileutil"
	"github.com/airencracken/maize/internal/review"
)

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
}

func runReview(args []string, out, errOut io.Writer) int {
	var opts review.Options
	f := flag.NewFlagSet("maize review", flag.ContinueOnError)
	f.SetOutput(errOut)
	f.StringVar(&opts.Root, "root", "/", "installation root for automatic discovery")
	f.StringVar(&opts.Baseline, "baseline", "", "original config (default current when --config supplied, otherwise prior boot config)")
	f.StringVar(&opts.Config, "config", "", "proposed config (default current)")
	f.StringVar(&opts.Reference, "reference", "", "distribution kernel config (default newest other /boot/config-*-dist-bin)")
	f.StringVar(&opts.Tree, "kernel-tree", "", "read Kconfig help and dependencies from this tree")
	f.Func("module-release", "check recorded external modules for this exact kernel release", func(v string) error {
		if v == "" || opts.ModuleRelease != "" {
			return errors.New("specify one nonempty kernel release")
		}
		opts.ModuleRelease = v
		return nil
	})
	var history, takes, sets reviewArgs
	f.StringVar(&opts.WatchLog, "watch-log", "", "protect previously seen drivers using maize watch --json output with --unobserved")
	f.BoolVar(&opts.Unobserved, "unobserved", false, "review unobserved PCI and USB driver modules on this machine (requires --kernel-tree)")
	f.BoolVar(&opts.Storage, "storage", false, "trace the exact --root mount through the current system's sysfs and focus on storage options")
	f.StringVar(&opts.Initramfs, "initramfs", "", "inspect a raw or whole-gzip newc image for input config storage files (implies --storage)")
	f.BoolVar(&opts.Evidence, "evidence", false, "focus on devices, loaded modules, and installed packages (requires --kernel-tree)")
	f.BoolVar(&opts.Live, "live", false, "execute trusted --kernel-tree Kconfig to preview staged changes")
	f.Var(&sets, "set", "stage SYMBOL=y|m|n for --live (repeatable)")
	f.Var(&history, "history", "additional saved configuration, repeatable in h1, h2 order")
	f.Var(&takes, "take", "stage SYMBOL=base|ref|h1|... from a recorded value (repeatable)")
	output := f.String("output", "", "create a new fragment from staged changes only")
	all := f.Bool("all", false, "include unchanged symbols")
	query := f.String("symbol", "", "find a symbol, prompt, device, module, or package")
	ui := f.Bool("tui", false, "review interactively (requires a tui build)")
	format := f.String("format", "text", "text or json")
	asJSON := f.Bool("json", false, "emit JSON (maize.review/v2 with --live)")
	verbose := f.Bool("verbose", false, "show every matching row and its explanation")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *asJSON {
		*format = "json"
	}
	if f.NArg() != 0 || (*format != "text" && *format != "json") || (*ui && *format != "text") {
		fmt.Fprintln(errOut, "Use maize review --help. Choose one of text, JSON, or --tui.")
		return 2
	}
	if opts.Live && opts.Tree == "" || !opts.Live && len(sets) > 0 {
		fmt.Fprintln(errOut, "Use --live --kernel-tree TRUSTED_TREE to evaluate edits. This executes kernel build tools.")
		return 2
	}
	if opts.WatchLog != "" && !opts.Unobserved {
		fmt.Fprintln(errOut, "Use --watch-log FILE with --unobserved.")
		return 2
	}
	if opts.Unobserved {
		if opts.Root != "/" || opts.Storage || opts.Initramfs != "" || *all || opts.Tree == "" {
			fmt.Fprintln(errOut, "Use --unobserved --kernel-tree DIR on the live root without --storage, --initramfs, or --all.")
			return 2
		}
		opts.Evidence = true
	}
	if opts.Evidence && opts.Tree == "" {
		fmt.Fprintln(errOut, "Use --evidence with --kernel-tree DIR to match drivers and package rules.")
		return 2
	}
	opts.Storage = opts.Storage || opts.Initramfs != ""
	opts.History = history
	r, err := review.Load(context.Background(), opts)
	if err != nil {
		fmt.Fprintln(errOut, safe(err.Error()))
		return 1
	}
	for _, item := range takes {
		symbol, id, ok := strings.Cut(item, "=")
		if !ok {
			fmt.Fprintln(errOut, "Expected --take SYMBOL=SOURCE")
			return 2
		}
		if err = r.Take(symbol, id); err != nil {
			fmt.Fprintln(errOut, safe(err.Error()))
			return 2
		}
	}
	for _, item := range sets {
		symbol, v, ok := strings.Cut(item, "=")
		if !ok {
			fmt.Fprintln(errOut, "Expected --set SYMBOL=y|m|n")
			return 2
		}
		if err = r.Set(symbol, v); err != nil {
			fmt.Fprintln(errOut, safe(err.Error()))
			return 2
		}
	}
	var sim *review.Simulator
	if opts.Live && !*ui {
		ctx := context.Background()
		sim, err = review.NewSimulator(ctx, r, opts)
		if err != nil {
			fmt.Fprintln(errOut, safe(err.Error()))
			return 1
		}
		defer sim.Close()
		requests, e := r.Requests()
		if e != nil {
			fmt.Fprintln(errOut, safe(e.Error()))
			return 1
		}
		r.Preview, err = sim.Run(ctx, requests)
		if err != nil {
			fmt.Fprintln(errOut, safe(err.Error()))
			return 1
		}
	}
	if *ui {
		err = reviewUI(opts, r, *query, *all, *output, out)
	} else {
		var exportErr error
		created := ""
		if *output != "" {
			exportErr = writeFragment(r, *output)
			if exportErr == nil {
				created = *output
			} else if r.Preview == nil || r.Preview.Rejected == 0 {
				fmt.Fprintln(errOut, safe(exportErr.Error()))
				return 1
			}
		}
		var rows = []review.Row{}
		for _, row := range r.Rows {
			include := row.Change != "same"
			if opts.Storage {
				include = row.SupportsRoot()
			} else if opts.Evidence {
				include = len(row.Evidence) > 0
			}
			match := row.Matches(*query) && (*all || *query != "" || include)
			if opts.Unobserved {
				match = row.Unobserved != nil && row.Matches(*query)
			}
			if r.Pending[row.Symbol] != "" || match {
				rows = append(rows, row)
			}
		}
		r.Rows = rows
		if *format == "json" {
			err = json.NewEncoder(out).Encode(r)
		} else if opts.Unobserved && !*verbose && r.Preview == nil && len(r.Pending) == 0 && created == "" && r.Modules == nil {
			err = printDrivers(out, r)
		} else {
			err = printReview(out, r, *verbose || *query != "", created)
		}
		err = errors.Join(err, exportErr)
	}
	if err != nil {
		fmt.Fprintln(errOut, safe(err.Error()))
		return 1
	}
	return 0
}

func writeFragment(r *review.Report, path string) error {
	if r.Schema == "maize.review/v2" && (r.Preview == nil || r.Preview.Rejected > 0) {
		return errors.New("cannot export until Kconfig accepts all staged values")
	}
	body, err := r.Fragment()
	if err != nil {
		return err
	}
	return fileutil.CreateAtomic(path, func(w io.Writer) error { _, err := io.WriteString(w, body); return err })
}

func contextLines(r *review.Report) []string {
	lines := storageLines(r.Storage)
	if c := r.Coverage; c != nil {
		lines = append(lines, fmt.Sprintf("Target %s   %d installed packages", safe(c.TargetRelease), c.Installed))
		if c.RunningConfig != "" {
			lines = append(lines, "Running "+safe(c.RunningRelease)+"   "+safe(c.RunningConfig))
		}
		if c.Observed > 0 {
			lines = append(lines, fmt.Sprintf("Matched %d of %d observed driver names. Unmatched options may still be needed.", c.Matched, c.Observed))
			if len(c.Unmatched) > 0 {
				lines = append(lines, "No unique match   "+safe(strings.Join(c.Unmatched, ", ")))
			}
		}
		lines = append(lines, "")
	}
	if m := r.Modules; m != nil {
		lines = append(lines, fmt.Sprintf("External modules for %s   %d packages", safe(m.Release), len(m.Packages)))
		missing := false
		for _, pkg := range m.Packages {
			label := "No module files recorded. Check the package configuration."
			switch pkg.State {
			case "target_missing":
				label = "Rebuild candidate. Files recorded only for other releases."
				missing = true
			case "current":
				label = "Matching release recorded."
			}
			lines = append(lines, "  "+safe(pkg.CPV)+"   "+label)
			for _, path := range pkg.Files {
				lines = append(lines, "    "+safe(path))
			}
		}
		if missing {
			lines = append(lines, "  With the intended root and kernel selected, preview all external module packages with arise --pretend @module-rebuild.")
		}
		lines = append(lines, "  Ownership records cannot confirm loadability or initramfs contents.", "")
	}
	lines = append(lines, "Configuration sources")
	for _, src := range r.Sources {
		lines = append(lines, fmt.Sprintf("  %-7s %s", src.ID, safe(src.Path)))
	}
	lines = append(lines, "", "Boot entries (literal paths only, active entry unknown)")
	if len(r.Boot) == 0 {
		lines = append(lines, "  No readable GRUB, Syslinux, Extlinux, BLS, or EFI entries found.")
	}
	for _, entry := range r.Boot {
		label := "Kernel"
		if strings.HasPrefix(entry.File, "sys/firmware/efi/") || strings.HasSuffix(strings.ToLower(entry.Kernel), ".efi") {
			label = "EFI executable"
		}
		lines = append(lines, "  "+safe(entry.Title)+"  ["+safe(entry.File)+"]", "    "+label+"  "+safe(entry.Kernel))
		if len(entry.Configs) > 0 {
			lines = append(lines, "    Release matches  "+strings.Join(entry.Configs, ", "))
		}
		if len(entry.Initrds) == 0 {
			lines = append(lines, "    No external initrd listed")
		}
		for _, initrd := range entry.Initrds {
			lines = append(lines, "    Initrd  "+safe(initrd))
		}
	}
	for _, msg := range r.Warnings {
		lines = append(lines, "Warning  "+safe(msg))
	}
	return lines
}

func evidenceLines(row review.Row) []string {
	var lines []string
	if u := row.Unobserved; u != nil {
		lines = append(lines, "No current device match or loaded module   "+safe(u.Module), "  "+safe(u.File)+"   "+safe(u.Rule), "  Check unplugged devices and other boot paths before disabling.")
	}
	if row.Running != "" {
		lines = append(lines, "Running kernel   "+safe(row.Running))
	}
	for _, rule := range row.Selectors {
		lines = append(lines, "Target rule   "+safe(rule))
	}
	for _, e := range row.Evidence {
		label := "Possible driver"
		if e.Kind == "storage" {
			label = "Root storage"
		} else if e.Kind == "package" {
			label = "Package policy"
		}
		lines = append(lines, label+"   "+safe(e.Detail))
		if e.Kind != "storage" && e.Source != "" && !strings.Contains(e.Detail, e.Source) {
			lines = append(lines, "  "+safe(e.Source))
		}
	}
	return lines
}

func printDrivers(w io.Writer, r *review.Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Unobserved PCI and USB modules   %d matches\n", len(r.Rows))
	if c := r.Coverage; c != nil {
		fmt.Fprintf(&b, "Running %s   Source tree %s   %d installed packages\n", safe(c.RunningRelease), safe(c.TargetRelease), c.Installed)
	}
	for _, msg := range r.Warnings {
		fmt.Fprintln(&b, safe(msg))
	}
	for _, msg := range r.Storage.Warnings {
		fmt.Fprintln(&b, safe(msg))
	}
	fmt.Fprintln(&b)
	for i, row := range r.Rows {
		if i == 30 {
			fmt.Fprintf(&b, "... %d more. Narrow the list with --symbol NAME.\n", len(r.Rows)-i)
			break
		}
		fmt.Fprintf(&b, "  %-20s %-36s %s\n", safe(row.Unobserved.Module), safe(row.Symbol)+"=m", safe(row.Prompt))
	}
	fmt.Fprintln(&b, "Use --verbose for module files, build rules, boot details, and Kconfig help.")
	_, err := io.WriteString(w, b.String())
	return err
}

func printReview(w io.Writer, r *review.Report, verbose bool, output string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Kernel review   %d matching symbols   %d staged\n\n%s\n\n", len(r.Rows), len(r.Pending), strings.Join(contextLines(r), "\n"))
	if r.Preview != nil {
		for _, line := range previewLines(r.Preview) {
			fmt.Fprintln(&b, line)
		}
		fmt.Fprintln(&b)
	}
	fmt.Fprint(&b, "Missing values are shown as -. A module may need to be in the initramfs for early boot.\n")
	fmt.Fprintf(&b, "%-11s %-36s", "CHANGE", "SYMBOL")
	for _, s := range r.Sources {
		fmt.Fprintf(&b, "  %-8s", s.ID)
	}
	b.WriteByte('\n')
	for i, row := range r.Rows {
		if i >= 30 && !verbose {
			fmt.Fprintf(&b, "... %d more. Use --verbose or --symbol NAME.\n", len(r.Rows)-i)
			break
		}
		fmt.Fprintf(&b, "%-11s %-36s", row.Change, row.Symbol)
		for _, s := range r.Sources {
			v := row.Values[s.ID]
			if v == "" {
				v = "-"
			}
			fmt.Fprintf(&b, "  %-8s", safe(v))
		}
		b.WriteByte('\n')
		for _, line := range evidenceLines(row) {
			fmt.Fprintln(&b, " ", line)
		}
		if verbose && row.Location != "" {
			fmt.Fprintf(&b, "  %s  %s\n", safe(row.Prompt), safe(row.Location))
			if len(row.Depends) > 0 {
				fmt.Fprintln(&b, "  Requires", safe(strings.Join(row.Depends, " && ")))
			}
			fmt.Fprintln(&b, " ", safe(row.Help))
		}
	}
	if len(r.Pending) > 0 {
		if r.Preview != nil {
			fmt.Fprintln(&b, "\nStaged requests")
		} else {
			fmt.Fprintln(&b, "\nStaged fragment (unvalidated)")
		}
		for _, row := range r.Rows {
			if id := r.Pending[row.Symbol]; id != "" {
				fmt.Fprintf(&b, "  %s = %s   from %s\n", row.Symbol, safe(row.Value(id)), id)
			}
		}
		if output != "" {
			fmt.Fprintln(&b, "Created", safe(output))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

type reviewArgs []string

func (a *reviewArgs) String() string { return strings.Join(*a, ",") }
func (a *reviewArgs) Set(s string) error {
	if s == "" {
		return errors.New("expected a nonempty value")
	}
	*a = append(*a, s)
	return nil
}

func displayState(value string) string {
	if value == "" {
		return "absent"
	}
	return safe(value)
}

func effectLines(e review.Effect) []string {
	line := fmt.Sprintf("%s   %s -> %s", e.Symbol, displayState(e.Before), displayState(e.After))
	if e.Rejected {
		line += "   rejected " + displayState(e.Requested)
	} else if e.Requested != "" {
		line += "   requested"
	} else {
		line += "   indirect"
	}
	lines := []string{line}
	for _, hint := range e.Hints {
		if strings.HasPrefix(hint, "Possible driver impact.") {
			lines = append(lines, "  "+safe(hint))
		} else {
			lines = append(lines, "  Check rule   "+safe(hint))
		}
	}
	if e.Boot != "" {
		lines = append(lines, "  Early boot   "+safe(e.Boot))
	}
	for _, req := range e.Requirements {
		label := "satisfied"
		if !req.Satisfied {
			label = "already unmet"
			if req.WasSatisfied {
				label = "newly unmet"
			}
		} else if !req.WasSatisfied {
			label = "restored"
		}
		lines = append(lines, fmt.Sprintf("  %s   %s  %s", label, safe(req.Reason), safe(strings.Join(req.Sources, ", "))))
	}
	return lines
}

func previewLines(p *review.Preview) []string {
	if p == nil {
		return []string{"No current result."}
	}
	e := p.Evidence
	evidence := "Unavailable. " + safe(e.Error)
	if e.Available {
		evidence = fmt.Sprintf("%d installed packages, %d unresolved rules, %d repository issues", e.Installed, e.UnresolvedRules, e.RepositoryIssues)
	}
	lines := []string{fmt.Sprintf("Kconfig   %s   %d effects   %d rejected", safe(p.Release), len(p.Changes), p.Rejected),
		"Packages   " + evidence, "Early boot checks cover selected symbols only. Test the resulting image before switching.", ""}
	if p.StorageChanges > 0 {
		lines = append(lines, fmt.Sprintf("Check root storage before installing. Affected settings  %d", p.StorageChanges))
	}
	for _, e := range p.Changes {
		lines = append(lines, effectLines(e)...)
	}
	return lines
}
