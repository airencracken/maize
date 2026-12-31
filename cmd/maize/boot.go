package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/airencracken/maize/internal/rehearsal"
	"github.com/airencracken/maize/internal/rescue"
)

func runBoot(args []string, out, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "migrate" {
		return runBootMigration(args[1:], out, stderr)
	}
	var o rescue.BootOptions
	f := flag.NewFlagSet("maize boot", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {
		fmt.Fprintln(stderr, `Preview normal boot from a single device
  maize boot migrate --from dracut --cmdline /proc/cmdline --config ./dracut.conf
  maize boot --busybox ./busybox --kernel-config ./target.config --device /dev/sda2 --fs ext4
  maize boot --check --kernel-config ./target.config --device /dev/vda --fs xfs --root-xfs ./root.img
  maize boot --verify --firmware ./bios.bin --boot-iso ./boot.iso --root-disk ./root.img
  Add --loader grub --linux /vmlinuz --initrd /boot.cpio to preview an entry.
  For LUKS use --cryptsetup FILE with the outer device. Enter the passphrase only at boot.

Use trusted static tools and built-in drivers. Keep a separate working boot entry.
Only --output creates an image. Maize never installs the previewed entry.`)
		f.PrintDefaults()
	}
	f.BoolVar(&o.CheckOnly, "check", false, "check the target kernel and filesystems only, without tools or image creation")
	f.StringVar(&o.RootXFS, "root-xfs", "", "inspect the inner XFS root device or image read-only")
	f.StringVar(&o.BootXFS, "boot-xfs", "", "inspect the XFS volume containing loader files (use with --loader)")
	f.StringVar(&o.Config, "kernel-config", "", "target kernel config (required)")
	f.StringVar(&o.BusyBox, "busybox", "", "trusted static BusyBox executable (except with --check)")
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
	var vm rehearsal.Options
	verify := verificationFlags(f, &vm)
	js := f.Bool("json", false, "emit maize.boot/v1 or maize.verify/v1 JSON")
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
	if err := checkMode(f, *verify); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if *verify {
		return runVerify(vm, *js, *ui, out, stderr)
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
	if p.CheckOnly {
		fmt.Fprintln(&b, "Boot compatibility check")
	} else if p.Created {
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
	if p.CheckOnly {
		fmt.Fprintln(&b, "  Target filesystem  "+p.FS)
	} else {
		fmt.Fprint(&b, "  Mount "+p.FS+" read-only")
		if p.Subvol != "" {
			fmt.Fprint(&b, " at subvolume "+p.Subvol)
		}
		fmt.Fprintln(&b, " and start /sbin/init")
	}
	if p.FS == "xfs" && p.RootXFS == nil {
		fmt.Fprintln(&b, "Root XFS format unchecked. Use --root-xfs DEVICE or IMAGE to check it.")
	}
	writeXFS(&b, "Root", p.RootXFS)
	writeXFS(&b, "Boot files", p.BootXFS)
	if p.LoaderAdvice != "" {
		fmt.Fprintln(&b, p.LoaderAdvice)
	}
	fmt.Fprintln(&b, "Kernel  "+safe(p.Kernel.Path))
	fmt.Fprintln(&b, "  Required  "+strings.Join(p.Kernel.Required, ", "))
	for _, t := range p.Tools {
		fmt.Fprintf(&b, "%s  %s\n  SHA256  %s\n", t.Name, safe(t.Path), t.Digest)
	}
	fmt.Fprintln(&b, "Check built-in storage drivers. No firmware or modules are added. Keep your working boot entry.")
	if len(p.Kernel.Missing) > 0 {
		if p.CheckOnly {
			fmt.Fprintln(&b, "Kernel requirements unmet.")
		} else {
			fmt.Fprintln(&b, "Image withheld. Build these kernel options in (=y) and check again.")
		}
		for _, s := range p.Kernel.Missing {
			fmt.Fprintln(&b, "  "+s)
			switch {
			case strings.HasPrefix(s, "CONFIG_XFS_SUPPORT_V4=") && p.RootXFS != nil && p.RootXFS.Version == 4:
				fmt.Fprintln(&b, "    XFS v4 (crc=0) needs legacy support. Check for CONFIG_XFS_SUPPORT_V4=y or use a kernel known to mount this root.")
			case strings.HasPrefix(s, "CONFIG_XFS_SUPPORT_ASCII_CI=") && p.RootXFS != nil && p.RootXFS.CaseInsensitive:
				fmt.Fprintln(&b, "    This root uses deprecated ASCII case folding. Check the target kernel's XFS compatibility options.")
			}
		}
	} else if p.CheckOnly {
		fmt.Fprintln(&b, "Required kernel settings found. Loader access and boot remain untested.")
	} else {
		if p.Entry != "" {
			fmt.Fprintf(&b, "\n%s preview only. No boot settings changed.\n%s\n", p.Loader, p.Entry)
		}
		if p.Output == "" {
			fmt.Fprintln(&b, "Use --output FILE.cpio to build.")
		}
	}
	return b.String()
}

func writeXFS(b *strings.Builder, role string, x *rescue.XFSFormat) {
	if x == nil {
		return
	}
	bit := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	fmt.Fprintf(b, "%s  XFS v%d  %s\n", role, x.Version, safe(x.Path))
	fmt.Fprintf(b, "  crc=%d ftype=%d ascii-ci=%d reflink=%d bigtime=%d block=%d sector=%d\n",
		bit(x.Version == 5), bit(x.FType), bit(x.CaseInsensitive), bit(x.Reflink), bit(x.Bigtime), x.BlockSize, x.SectorSize)
}
