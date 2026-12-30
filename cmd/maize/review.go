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
	var history, takes reviewArgs
	f.Var(&history, "history", "additional saved configuration, repeatable in h1, h2 order")
	f.Var(&takes, "take", "stage SYMBOL=base|ref|h1|... from a recorded value (repeatable)")
	output := f.String("output", "", "create a new fragment from staged changes only")
	all := f.Bool("all", false, "include unchanged symbols")
	query := f.String("symbol", "", "filter by symbol or prompt")
	ui := f.Bool("tui", false, "review interactively (requires a tui build)")
	format := f.String("format", "text", "text or json")
	asJSON := f.Bool("json", false, "emit maize.review/v1")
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
	if *ui {
		err = reviewUI(r, *query, *all, *output, out)
	} else {
		if *output != "" {
			if err = writeFragment(r, *output); err != nil {
				fmt.Fprintln(errOut, safe(err.Error()))
				return 1
			}
		}
		var rows = []review.Row{}
		for _, row := range r.Rows {
			if r.Pending[row.Symbol] != "" || (row.Matches(*query) && (*all || *query != "" || row.Change != "same")) {
				rows = append(rows, row)
			}
		}
		r.Rows = rows
		if *format == "json" {
			err = json.NewEncoder(out).Encode(r)
		} else {
			err = printReview(out, r, *verbose || *query != "", *output)
		}
	}
	if err != nil {
		fmt.Fprintln(errOut, safe(err.Error()))
		return 1
	}
	return 0
}

func writeFragment(r *review.Report, path string) error {
	body, err := r.Fragment()
	if err != nil {
		return err
	}
	return fileutil.CreateAtomic(path, func(w io.Writer) error { _, err := io.WriteString(w, body); return err })
}

func contextLines(r *review.Report) []string {
	lines := []string{"Configuration sources"}
	for _, src := range r.Sources {
		lines = append(lines, fmt.Sprintf("  %-7s %s", src.ID, safe(src.Path)))
	}
	lines = append(lines, "", "Boot entries (literal paths only, active entry unknown)")
	if len(r.Boot) == 0 {
		lines = append(lines, "  No readable GRUB, Syslinux, Extlinux, or BLS entries found.")
	}
	for _, entry := range r.Boot {
		lines = append(lines, "  "+safe(entry.Title)+"  ["+safe(entry.File)+"]", "    Kernel  "+safe(entry.Kernel))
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

func printReview(w io.Writer, r *review.Report, verbose bool, output string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Kernel review   %d matching symbols   %d staged\n\n%s\n\n", len(r.Rows), len(r.Pending), strings.Join(contextLines(r), "\n"))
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
		if verbose && row.Location != "" {
			fmt.Fprintf(&b, "  %s  %s\n", safe(row.Prompt), safe(row.Location))
			if len(row.Depends) > 0 {
				fmt.Fprintln(&b, "  Requires", safe(strings.Join(row.Depends, " && ")))
			}
			fmt.Fprintln(&b, " ", safe(row.Help))
		}
	}
	if len(r.Pending) > 0 {
		fmt.Fprintln(&b, "\nStaged fragment (unvalidated)")
		for _, row := range r.Rows {
			if id := r.Pending[row.Symbol]; id != "" {
				fmt.Fprintf(&b, "  %s = %s   from %s\n", row.Symbol, safe(row.Values[id]), id)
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
