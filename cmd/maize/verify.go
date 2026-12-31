package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/airencracken/maize/internal/rehearsal"
)

func verificationFlags(f *flag.FlagSet, o *rehearsal.Options) *bool {
	verify := f.Bool("verify", false, "boot trusted test media in QEMU with disposable writes")
	f.StringVar(&o.Disk, "boot-disk", "", "raw bootable disk file for --verify")
	f.StringVar(&o.ISO, "boot-iso", "", "bootable ISO file for --verify")
	f.StringVar(&o.Root, "root-disk", "", "optional separate raw root file on /dev/vda")
	f.StringVar(&o.Firmware, "firmware", "", "SeaBIOS or combined OVMF ROM file for --verify")
	f.StringVar(&o.Expect, "expect", "ROOT-PASS", "exact serial line from guest init after Maize handoff")
	f.DurationVar(&o.Timeout, "timeout", 60*time.Second, "time limit for --verify")
	f.BoolVar(&o.TCG, "tcg", false, "use QEMU software emulation instead of KVM")
	return verify
}

func checkMode(f *flag.FlagSet, verify bool) error {
	var err error
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "verify", "json", "tui":
		case "boot-disk", "boot-iso", "root-disk", "firmware", "expect", "timeout", "tcg":
			if !verify {
				err = fmt.Errorf("--%s requires --verify", v.Name)
			}
		default:
			if verify {
				err = fmt.Errorf("--verify boots prepared media. Omit --%s", v.Name)
			}
		}
	})
	return err
}

func runVerify(o rehearsal.Options, js, ui bool, out, stderr io.Writer) int {
	if err := o.Validate(); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if ui {
		if err := checkImageUI(out); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if !js {
		fmt.Fprintln(stderr, "Booting test media in QEMU. Waiting for guest confirmation on ttyS0.")
	}
	r, err := rehearsal.Verify(ctx, o)
	if err != nil {
		fmt.Fprintln(stderr, safe(err.Error()))
		return 1
	}
	if js {
		err = json.NewEncoder(out).Encode(r)
	} else {
		stage := map[string]string{
			"startup": "Waiting for Linux", "loader": "Loader started", "kernel": "Linux started",
			"initramfs": "Early userspace", "handoff": "Maize attempted switch_root", "guest": "Guest init confirmed",
		}[r.Stage]
		result := map[string]string{
			"passed": "Passed", "stopped": "Early boot stopped", "panic": "Kernel panic", "locked": "Unlock required",
			"guest_failed": "Guest self-test failed", "timeout": "Timed out", "vm_error": "QEMU failed", "exited": "Guest exited early",
		}[r.Result]
		text := fmt.Sprintf("%s  |  %s  |  %d ms\nBoot media  %s\nFirmware  %s\n", result, r.Accelerator, r.Elapsed, safe(r.Boot), safe(r.Firmware))
		if r.Root != "" {
			text += "Root disk  " + safe(r.Root) + "\n"
		}
		if r.LoaderRisk != "" && r.Stage != "startup" {
			text += "Loader risk  EXTLINUX can misread small XFS v4 directories with ftype=1.\n"
		}
		text += "Last stage  " + stage + "\n" + r.Advice + "\n"
		if ui {
			_, err = imageUI("Boot rehearsal", text, false, out)
		} else {
			_, err = io.WriteString(out, text)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if r.Result != "passed" {
		return 1
	}
	return 0
}
