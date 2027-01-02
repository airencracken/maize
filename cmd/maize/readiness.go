// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/airencracken/gentooling/readiness"
)

func reviewTarget(ctx context.Context, mode string, args []string, out, stderr io.Writer) int {
	fs := flag.NewFlagSet("maize "+mode, flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("target", "", "absolute path to the mounted installation")
	running := fs.Bool("running", false, "compare this machine's bound devices with target drivers (required)")
	release := fs.String("module-release", "", "target kernel release for --running (required for multiple trees)")
	js := fs.Bool("json", false, "write structured checks")
	ui := fs.Bool("tui", false, "browse checks interactively")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *target == "" || *js && *ui || !*running {
		fs.Usage()
		return 2
	}
	root, err := readiness.OpenTarget(*target)
	if err != nil {
		fmt.Fprintln(stderr, mode, err)
		return 1
	}
	defer root.Close()
	var sys *os.Root
	if *running {
		sys, err = os.OpenRoot("/sys")
		if err != nil {
			fmt.Fprintln(stderr, mode, err)
			return 1
		}
		defer sys.Close()
	}
	report, err := readiness.Compare(ctx, root, sys, *release)
	if err == nil {
		switch {
		case *js:
			err = json.NewEncoder(out).Encode(report)
		case *ui:
			_, err = imageUI("Running hardware and target drivers", report.Text(), false, out)
		default:
			_, err = io.WriteString(out, report.Text())
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, mode, err)
		return 1
	}
	if report.Blocked {
		return 1
	}
	return 0
}
