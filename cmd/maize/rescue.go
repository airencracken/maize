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

func runRescue(args []string, out, stderr io.Writer) int {
	f := flag.NewFlagSet("maize rescue", flag.ContinueOnError)
	f.SetOutput(stderr)
	native := f.String("native", "", "build a standalone local rescue shell using a trusted static BusyBox file")
	crypt := f.String("cryptsetup", "", "include trusted static cryptsetup for manual LUKS recovery")
	lvm := f.String("lvm", "", "include trusted static lvm for manual volume activation")
	btrfs := f.String("btrfs", "", "include trusted static btrfs for manual subvolume recovery")
	snapshots := f.String("lvm-snapshots", "", "require classic, thin, or both snapshot drivers with --lvm")
	config := f.String("kernel-config", "", "check a target .config for native rescue support")
	var required []string
	f.Func("require-built-in", "also require SYMBOL=y in that config (repeatable)", func(s string) error { required = append(required, s); return nil })
	base := f.String("base", "", "existing raw newc or gzip initramfs")
	dracut := f.String("dracut", "", "ask dracut to build a staged base for RELEASE")
	genkernel := f.String("genkernel", "", "ask genkernel to build a staged base for absolute TREE")
	arise := f.String("arise", "/usr/bin/arise", "trusted static Arise executable")
	output := f.String("output", "", "create a new private .cpio file (default preview only)")
	format := f.String("format", "text", "text or json")
	js := f.Bool("json", false, "emit JSON (v2 for native images, v3 with storage tools)")
	ui := f.Bool("tui", false, "review and confirm interactively")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *js {
		*format = "json"
	}
	if f.NArg() != 0 || (*format != "text" && *format != "json") || (*ui && *format != "text") {
		fmt.Fprintln(stderr, "Try maize rescue --help. Choose text, JSON, or --tui.")
		return 2
	}
	if (*crypt != "" || *lvm != "" || *btrfs != "" || *snapshots != "") && (*native == "" || *config == "") {
		fmt.Fprintln(stderr, "Rescue storage tools require --native BUSYBOX and --kernel-config FILE.")
		return 2
	}
	if (*config != "" && *native == "") || (len(required) > 0 && *config == "") {
		fmt.Fprintln(stderr, "Use --native with --kernel-config FILE before requiring drivers.")
		return 2
	}
	p, err := rescue.PrepareImage(*base, *dracut, *genkernel, *native, *arise, *output)
	if err != nil {
		fmt.Fprintln(stderr, safe(err.Error()))
		return 1
	}
	if *config != "" {
		err = p.ConfigureNative(context.Background(), *config, required, rescue.StorageOptions{Cryptsetup: *crypt, LVM: *lvm, Btrfs: *btrfs, LVMSnapshots: *snapshots})
		if err != nil {
			fmt.Fprintln(stderr, safe(err.Error()))
			return 1
		}
	}
	if *ui {
		ok, err := imageUI("Rescue", rescueText(p), *output != "" && !p.Blocked(), out)
		if err != nil {
			fmt.Fprintln(stderr, safe(err.Error()))
			return 1
		}
		if p.Blocked() {
			return 1
		}
		if !ok {
			return 0
		}
	}
	if p.Output != "" && !p.Blocked() {
		if err = p.Build(context.Background(), stderr); err != nil {
			fmt.Fprintln(stderr, safe(err.Error()))
			return 1
		}
	}
	if *format == "json" {
		err = json.NewEncoder(out).Encode(p)
	} else {
		_, err = fmt.Fprint(out, rescueText(p))
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if p.Blocked() {
		return 1
	}
	return 0
}

func rescueText(p *rescue.Plan) string {
	var b strings.Builder
	if p.Created {
		fmt.Fprintf(&b, "Created %s  (%d bytes)\n", safe(p.Output), p.Bytes)
	} else {
		fmt.Fprintln(&b, "Rescue initramfs preview")
		if p.Output != "" {
			fmt.Fprintln(&b, "Requested file  "+safe(p.Output))
		} else if !p.Blocked() {
			fmt.Fprintln(&b, "Use --output FILE.cpio to build.")
		}
	}
	if p.BusyBox != "" {
		fmt.Fprintln(&b, "Builder   Maize local rescue shell")
		fmt.Fprintln(&b, "BusyBox   "+safe(p.BusyBox))
		fmt.Fprintln(&b, "SHA256    "+p.BusyBoxDigest)
		for _, tool := range p.StorageTools {
			fmt.Fprintf(&b, "Storage   %s as /bin/%s\nSHA256    %s\n", safe(tool.Path), tool.Name, tool.Digest)
		}
		if len(p.StorageTools) != 0 {
			fmt.Fprintln(&b, "Unlock and activate volumes manually. No passphrase or key file is included.")
		}
		fmt.Fprintln(&b, "Anyone at the console gets a root shell. No disks are mounted automatically.")
		fmt.Fprintln(&b, "Use a kernel with built-in storage and filesystem drivers. No modules or firmware are included.")
	} else if p.Base != "" {
		fmt.Fprintln(&b, "Base      "+safe(p.Base))
	} else {
		fmt.Fprintln(&b, "Builder   "+safe(strings.Join(p.Command, " ")))
		fmt.Fprintln(&b, "STAGE is a private temporary directory. Local builder hooks can run.")
	}
	fmt.Fprintln(&b, "Payload   "+safe(p.Binary)+" as /arise")
	fmt.Fprintln(&b, "SHA256    "+p.Digest)
	fmt.Fprintln(&b, "Use /arise --help from the rescue shell. Check modules, firmware, and storage support before booting.")
	if p.Kernel != nil {
		fmt.Fprintf(&b, "Kernel    %s  (%d settings checked)\n", safe(p.Kernel.Path), len(p.Kernel.Required))
		for _, symbol := range p.Kernel.Required {
			switch symbol {
			case "CONFIG_DM_SNAPSHOT":
				fmt.Fprintln(&b, "  Classic LVM snapshots require CONFIG_DM_SNAPSHOT=y.")
			case "CONFIG_DM_THIN_PROVISIONING":
				fmt.Fprintln(&b, "  Thin LVM snapshots require CONFIG_DM_THIN_PROVISIONING=y.")
			case "CONFIG_BTRFS_FS":
				fmt.Fprintln(&b, "  Btrfs requires CONFIG_BTRFS_FS=y. Check nested subvolumes separately.")
			}
		}
		if p.Blocked() {
			fmt.Fprintln(&b, "Image withheld. Build these options into the kernel (=y) and check again.")
			for _, item := range p.Kernel.Missing {
				fmt.Fprintf(&b, "  %s\n", item)
			}
		}
	}
	if p.Embed != "" && !p.Blocked() {
		fmt.Fprintln(&b, "\nOptional settings for a future kernel build (unvalidated)")
		fmt.Fprint(&b, p.Embed)
	}
	return b.String()
}
