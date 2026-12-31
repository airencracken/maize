// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/airencracken/maize/internal/rescue"
)

func runBootMigration(args []string, out, stderr io.Writer) int {
	var o rescue.MigrationOptions
	f := flag.NewFlagSet("maize boot migrate", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {
		fmt.Fprintln(stderr, `Preview a migration to Maize without changing any boot files.
  maize boot migrate --from dracut --cmdline /proc/cmdline --config /etc/dracut.conf
  maize boot migrate --from genkernel --cmdline ./saved-entry --kernel-config ./target.config
Supply one or more config files in load order or a single saved kernel command line.
Use /proc/cmdline only for the running system.`)
		f.PrintDefaults()
	}
	f.StringVar(&o.From, "from", "", "source generator (dracut or genkernel)")
	f.Func("config", "literal generator settings (repeatable)", func(path string) error { o.Configs = append(o.Configs, path); return nil })
	f.StringVar(&o.Cmdline, "cmdline", "", "file containing one kernel command line")
	f.StringVar(&o.KernelConfig, "kernel-config", "", "check built-ins against this target kernel config")
	f.StringVar(&o.Device, "device", "", "outer partition /dev/DEVICE or UUID=...")
	f.StringVar(&o.Storage, "storage", "", "confirm plain, luks, lvm, or luks-lvm")
	f.StringVar(&o.LV, "lv", "", "root logical volume VG/LV")
	f.StringVar(&o.FS, "fs", "", "root filesystem ext4, btrfs, xfs, or f2fs")
	f.StringVar(&o.Subvol, "subvol", "", "relative Btrfs root subvolume")
	js := f.Bool("json", false, "emit maize.boot-migration/v1 JSON")
	ui := f.Bool("tui", false, "review interactively")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 || *js && *ui || o.From != "dracut" && o.From != "genkernel" || o.Cmdline == "" && len(o.Configs) == 0 {
		f.Usage()
		return 2
	}
	p, err := rescue.MigrateBoot(context.Background(), o)
	if err != nil {
		fmt.Fprintln(stderr, safe(err.Error()))
		return 1
	}
	if *js {
		err = json.NewEncoder(out).Encode(p)
	} else {
		report := migrationText(p)
		if *ui {
			_, err = imageUI("Boot migration", report, false, out)
		}
		if err == nil {
			_, err = fmt.Fprint(out, report)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, safe(err.Error()))
		return 1
	}
	if len(p.Blockers) > 0 {
		return 1
	}
	return 0
}

var simpleArg = regexp.MustCompile(`^[a-zA-Z0-9_./=:+,@-]+$`)

func migrationText(p *rescue.Migration) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s to Maize  |  Read-only boot review\n", p.From)
	for _, field := range [][2]string{
		{"Current root", p.Root},
		{"Outer device", p.Device},
		{"Logical volume", p.LV},
		{"Root filesystem", p.FS},
		{"Btrfs subvolume", p.Subvol},
		{"Drivers to review", strings.Join(p.Drivers, ", ")},
		{"Required built-ins", strings.Join(p.Required, " ")},
	} {
		if field[1] != "" {
			fmt.Fprintf(&b, "  %-19s %s\n", field[0], safe(field[1]))
		}
	}
	if p.Encrypted {
		fmt.Fprintln(&b, "  Unlock LUKS at the console before mounting root.")
	}
	if p.Kernel != nil {
		fmt.Fprintf(&b, "\nKernel config  %s\n", safe(p.Kernel.Path))
		if len(p.Kernel.Missing) > 0 {
			fmt.Fprintln(&b, "  Maize needs these settings built in before it can mount root.")
			for i, v := range p.Kernel.Missing {
				fmt.Fprintf(&b, "  %s  ->  %s\n", v, p.Suggested[i])
			}
		} else {
			fmt.Fprintln(&b, "  All listed requirements are built in.")
		}
	}
	for _, group := range []struct {
		title string
		items []string
	}{{"Resolve before migrating", p.Blockers}, {"Review before switching", p.Review}} {
		if len(group.items) == 0 {
			continue
		}
		fmt.Fprintln(&b, "\n"+group.title)
		for _, s := range group.items {
			fmt.Fprintln(&b, "  -", safe(s))
		}
	}
	if len(p.Boot) > 0 {
		fmt.Fprintln(&b, "\nPreview commands  |  Replace uppercase placeholders with trusted paths")
		for _, argv := range [][]string{p.Boot, p.Stage} {
			if len(argv) == 0 {
				continue
			}
			for i, a := range argv {
				if i > 0 {
					b.WriteByte(' ')
				}
				if simpleArg.MatchString(a) {
					b.WriteString(a)
				} else {
					b.WriteString("'" + strings.ReplaceAll(a, "'", "'\\''") + "'")
				}
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}
