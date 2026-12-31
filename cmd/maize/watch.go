package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/airencracken/maize/internal/review"
)

func runWatch(args []string, out, diag io.Writer) int {
	f := flag.NewFlagSet("maize watch", flag.ContinueOnError)
	f.SetOutput(diag)
	f.Usage = func() {
		fmt.Fprintln(diag, `Usage: maize watch [--once] [--unbound] [--reference-modules DIR] [--kernel-tree DIR] [--json | --tui]
Watch PCI functions and USB interfaces once per second. No drivers are loaded.
Use --once for current devices, or --json for a stream including the initial scan.
Save the full stream for maize review --unobserved --watch-log FILE.`)
		f.PrintDefaults()
	}
	var o review.WatchOptions
	f.StringVar(&o.Sys, "sysfs", "/sys", "sysfs tree with PCI and USB buses")
	f.StringVar(&o.Modules, "modules", "", "module directory (default running release)")
	f.StringVar(&o.Reference, "reference-modules", "", "additional release directory containing modules.alias")
	f.StringVar(&o.Tree, "kernel-tree", "", "look up driver options (defaults to the running kernel source link if available)")
	once := f.Bool("once", false, "print one inventory and exit")
	unbound := f.Bool("unbound", false, "only show functions without a bound driver")
	js := f.Bool("json", false, "one JSON report per line, starting with the inventory")
	ui := f.Bool("tui", false, "interactive event history")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 || *ui && (*once || *js) {
		fmt.Fprintln(diag, "Use maize watch [--once] [--json] or maize watch --tui")
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	m, err := review.NewMonitor(ctx, o)
	if err != nil {
		fmt.Fprintln(diag, safe(err.Error()))
		return 1
	}
	if *ui {
		err = watchUI(ctx, m, *unbound, out)
	} else {
		err = watchStream(ctx, m, *once, *unbound, *js, out, diag)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(diag, safe(err.Error()))
		return 1
	}
	return 0
}

func watchStream(ctx context.Context, m *review.Monitor, once, unbound, js bool, out, diag io.Writer) error {
	first := true
	var lastErr string
	for {
		r, err := m.Poll(ctx)
		if err != nil {
			if once || first {
				return err
			}
			if err.Error() != lastErr {
				fmt.Fprintln(diag, "Scan incomplete, retrying.", safe(err.Error()))
				lastErr = err.Error()
			}
		} else {
			lastErr = ""
			if unbound {
				r.UnboundOnly = true
				filter := r.Events[:0]
				for _, e := range r.Events {
					if e.Driver == "" {
						filter = append(filter, e)
					}
				}
				r.Events = filter
			}
			if first || len(r.Events) > 0 {
				if js {
					err = json.NewEncoder(out).Encode(r)
				} else {
					var b strings.Builder
					if first {
						fmt.Fprintln(&b, "PCI and USB   "+safe(r.Modules))
						for _, w := range r.Warnings {
							fmt.Fprintln(&b, "Warning  "+safe(w))
						}
						if !once {
							fmt.Fprintf(&b, "%d matching functions. Watching once a second. Press Ctrl+C to stop.\n", len(r.Events))
							r.Events = nil
						}
						if once && len(r.Events) == 0 {
							fmt.Fprintln(&b, "No matching devices.")
						}
					}
					for _, e := range r.Events {
						fmt.Fprintln(&b, r.Time.Local().Format("15:04:05"), eventTitle(e))
						for _, l := range eventDetails(e, r.Tree) {
							fmt.Fprintln(&b, "  "+l)
						}
					}
					_, err = io.WriteString(out, b.String())
				}
				if err != nil {
					return err
				}
			}
			first = false
		}
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func eventTitle(e review.DeviceEvent) string {
	driver := e.Driver
	if driver == "" {
		driver = "unbound"
	}
	return safe(fmt.Sprintf("%-9s %s %-13s %s  %s  %s", e.Action, e.Bus, e.Address, e.ID, driver, e.Label))
}

func eventDetails(e review.DeviceEvent, tree string) []string {
	if e.Action == "removed" {
		return nil
	}
	var lines []string
	for _, c := range e.Candidates {
		source := map[string]string{"usb_class": "USB class hint", "reference": "reference kernel", "current": "module index", "bound": "bound driver"}[c.Source]
		line := fmt.Sprintf("%s   %s (%s)", c.Module, source, c.State)
		if c.Symbol != "" {
			line += "   " + c.Symbol
			if c.Running != "" {
				line += "=" + c.Running + " (running)"
			}
			line += "   " + c.Location
		}
		lines = append(lines, safe(line))
	}
	if msg := e.Advice(); msg != "" {
		lines = append(lines, safe(msg))
	}
	if e.Driver == "" && tree == "" && len(e.Candidates) > 0 {
		lines = append(lines, "Add --kernel-tree DIR to look up Kconfig symbols.")
	}
	if e.Alias != "" && e.Driver == "" {
		lines = append(lines, safe(e.Alias))
	}
	return lines
}
