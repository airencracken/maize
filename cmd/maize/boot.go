package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/airencracken/maize/internal/rescue"
)

func runBoot(args []string, out, stderr io.Writer) int {
	var o rescue.BootOptions
	f := flag.NewFlagSet("maize boot", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {
		fmt.Fprintln(stderr, `Preview normal boot from a single device
  maize boot --busybox ./busybox --kernel-config ./target.config --device /dev/sda2 --fs ext4
  Add --loader grub --linux /vmlinuz --initrd /boot.cpio to preview an entry.
  For LUKS use --cryptsetup FILE with the outer device. Enter the passphrase only at boot.

Use trusted static tools and built-in drivers. Keep a separate working boot entry.
Only --output creates an image. Maize never installs the previewed entry.`)
		f.PrintDefaults()
	}
	f.StringVar(&o.Config, "kernel-config", "", "target kernel config (required)")
	f.StringVar(&o.BusyBox, "busybox", "", "trusted static BusyBox executable (required)")
	f.StringVar(&o.Device, "device", "", "outer disk partition /dev/DEVICE or UUID=... (required)")
	f.StringVar(&o.FS, "fs", "", "root filesystem ext4, btrfs, xfs, or f2fs (required)")
	f.StringVar(&o.Subvol, "subvol", "", "relative Btrfs subvolume path")
	f.StringVar(&o.Cryptsetup, "cryptsetup", "", "open LUKS with this trusted static cryptsetup")
	f.StringVar(&o.LVM, "lvm", "", "trusted static LVM executable")
	f.StringVar(&o.LV, "lv", "", "activate VG/LV on the selected device")
	f.StringVar(&o.Loader, "loader", "", "preview grub, extlinux, systemd-boot, or efi-stub entry")
	f.StringVar(&o.Linux, "linux", "", "absolute kernel path on the loader filesystem")
	f.StringVar(&o.Initrd, "initrd", "", "absolute image path on the loader filesystem")
	f.StringVar(&o.Microcode, "microcode", "", "optional early microcode image on that filesystem")
	f.StringVar(&o.Output, "output", "", "create a new initramfs here (default preview)")
	f.Func("require-built-in", "require another built-in kernel option (repeatable)", func(s string) error { o.Require = append(o.Require, s); return nil })
	js := f.Bool("json", false, "emit maize.boot/v1 JSON")
	ui := f.Bool("tui", false, "review interactively")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 || *js && *ui {
		fmt.Fprintln(stderr, "Try maize boot --help. Choose text, --json, or --tui.")
		return 2
	}
	ctx := context.Background()
	p, err := rescue.PrepareBoot(ctx, o)
	if err != nil {
		fmt.Fprintln(stderr, safe(err.Error()))
		return 1
	}
	blocked := len(p.Kernel.Missing) > 0
	if *ui {
		ok, err := imageUI("Normal boot", bootText(p), p.Output != "" && !blocked, out)
		if err != nil {
			fmt.Fprintln(stderr, safe(err.Error()))
			return 1
		}
		if blocked {
			return 1
		}
		if !ok {
			return 0
		}
	}
	if !blocked && p.Output != "" {
		if err = p.Build(ctx); err != nil {
			fmt.Fprintln(stderr, safe(err.Error()))
			return 1
		}
	}
	if *js {
		err = json.NewEncoder(out).Encode(p)
	} else {
		_, err = io.WriteString(out, bootText(p))
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if blocked {
		return 1
	}
	return 0
}

func bootText(p *rescue.BootPlan) string {
	var b strings.Builder
	if p.Created {
		fmt.Fprintf(&b, "Created %s (%d bytes)\n", safe(p.Output), p.Bytes)
	} else {
		fmt.Fprintln(&b, "Normal boot preview")
		if p.Output != "" {
			fmt.Fprintln(&b, "Requested file  "+safe(p.Output))
		}
	}
	fmt.Fprintln(&b, "Root device  "+p.Device)
	if p.Encrypted {
		fmt.Fprintln(&b, "  Unlock LUKS at the console")
	}
	if p.LV != "" {
		fmt.Fprintln(&b, "  Activate "+p.LV)
	}
	fmt.Fprint(&b, "  Mount "+p.FS+" read-only")
	if p.Subvol != "" {
		fmt.Fprint(&b, " at subvolume "+p.Subvol)
	}
	fmt.Fprintln(&b, " and start /sbin/init")
	fmt.Fprintln(&b, "Kernel  "+safe(p.Kernel.Path))
	fmt.Fprintln(&b, "  Required  "+strings.Join(p.Kernel.Required, ", "))
	for _, t := range p.Tools {
		fmt.Fprintf(&b, "%s  %s\n  SHA256  %s\n", t.Name, safe(t.Path), t.Digest)
	}
	fmt.Fprintln(&b, "Check built-in storage drivers. No firmware or modules are added. Keep your working boot entry.")
	if len(p.Kernel.Missing) > 0 {
		fmt.Fprintln(&b, "Image withheld. Build these kernel options in (=y) and check again.")
		for _, s := range p.Kernel.Missing {
			fmt.Fprintln(&b, "  "+s)
		}
	} else {
		if p.LoaderAdvice != "" {
			fmt.Fprintln(&b, p.LoaderAdvice)
		}
		if p.Entry != "" {
			fmt.Fprintf(&b, "\n%s preview only. No boot settings changed.\n%s\n", p.Loader, p.Entry)
		}
		if p.Output == "" {
			fmt.Fprintln(&b, "Use --output FILE.cpio to build.")
		}
	}
	return b.String()
}
