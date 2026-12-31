// Package rehearsal boots trusted, disposable test media through x86 firmware.
package rehearsal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/maize/internal/rescue"
)

type Options struct {
	Disk, ISO, Root, Firmware, Expect string
	Timeout                           time.Duration
	TCG                               bool
}

type Report struct {
	Schema      string `json:"schema"`
	Boot        string `json:"boot"`
	Firmware    string `json:"firmware"`
	Root        string `json:"root,omitempty"`
	Accelerator string `json:"accelerator"`
	Stage       string `json:"stage"`
	Result      string `json:"result"`
	Advice      string `json:"advice"`
	LoaderRisk  string `json:"loader_risk,omitempty"`
	Elapsed     int64  `json:"elapsed_ms"`
}

func (o Options) Validate() error {
	if (o.Disk == "") == (o.ISO == "") || o.Firmware == "" {
		return errors.New("supply --firmware FILE and exactly one of --boot-disk RAW or --boot-iso ISO")
	}
	if o.Timeout < time.Second || o.Timeout > 10*time.Minute {
		return errors.New("choose --timeout between 1s and 10m")
	}
	if len(o.Expect) < 4 || len(o.Expect) > 128 || strings.TrimSpace(o.Expect) != o.Expect || strings.HasPrefix(o.Expect, "Maize ") {
		return errors.New("use a distinct --expect line of 4 to 128 printable ASCII characters")
	}
	for _, c := range o.Expect {
		if c < 32 || c > 126 {
			return errors.New("--expect must be printable ASCII")
		}
	}
	return nil
}

// Only recognize complete lines. Bound storage even if a broken guest never
// prints a newline. No arbitrary guest console text goes into a report.
type console struct {
	report   *Report
	expect   string
	line     []byte
	overflow bool
	stop     context.CancelFunc
}

func (c *console) Write(p []byte) (int, error) {
	for _, b := range p {
		if c.report.Result != "" {
			break
		}
		if b == '\n' {
			if !c.overflow {
				c.observe(strings.Trim(string(c.line), "\r"))
			}
			c.line = c.line[:0]
			c.overflow = false
		} else if len(c.line) < 2048 {
			c.line = append(c.line, b)
		} else {
			c.overflow = true
		}
	}
	return len(p), nil
}

func (c *console) observe(s string) {
	r := c.report
	switch {
	case strings.Contains(s, "Kernel panic - not syncing"):
		r.Result = "panic"
		r.Advice = "The guest kernel panicked. Check its storage drivers, root device, and initramfs."
	case strings.HasPrefix(s, "Maize boot stopped."):
		r.Result = "stopped"
		r.Stage = "initramfs"
		r.Advice = "Early boot stopped. Check the root layout and the drivers built into the guest kernel."
		if strings.Contains(s, "Cannot mount root") {
			r.Advice = "Linux could not mount root. Check its filesystem format, subvolume, and built-in drivers."
		}
		if strings.Contains(s, "Cannot find ") {
			r.Advice = "The root device was absent. A separate --root-disk appears as /dev/vda. Check the UUID and VirtIO drivers."
		}
	case s == "Maize unlocking the root device":
		r.Stage = "initramfs"
		r.Result = "locked"
		r.Advice = "The guest needs a LUKS passphrase. This unattended check never supplies secrets."
	case s == "FIXTURE-FAIL":
		r.Result = "guest_failed"
		r.Advice = "The guest reported a failed self-test. Check the root mount and writable remount."
	case s == "Maize handing off to /sbin/init":
		r.Stage = "handoff"
	case s == c.expect && r.Stage == "handoff":
		r.Stage = "guest"
		r.Result = "passed"
		r.Advice = "Guest confirmation received after handoff. Keep a working entry for the physical machine."
	case strings.Contains(s, "Run /init as init process") && r.Stage != "handoff":
		r.Stage = "initramfs"
	case r.Stage == "startup" && (strings.Contains(s, "SYSLINUX ") || strings.Contains(s, "Booting `Gentoo (Maize)'")):
		r.Stage = "loader"
	case (r.Stage == "startup" || r.Stage == "loader") && strings.Contains(s, "Linux version "):
		r.Stage = "kernel"
	}
	if r.Result != "" {
		c.stop()
	}
}

func openInput(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%q must be a nonempty regular file", name)
	}
	return f, nil
}

func Verify(ctx context.Context, o Options) (*Report, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	boot, drive := o.Disk, "if=ide,snapshot=on"
	order := "c"
	if o.ISO != "" {
		boot, drive, order = o.ISO, "if=ide,media=cdrom,readonly=on", "d"
	}
	r := &Report{Schema: "maize.verify/v1", Stage: "startup", Boot: boot, Root: o.Root, Firmware: o.Firmware, Accelerator: "kvm"}
	cpu := "host"
	if o.TCG {
		r.Accelerator = "tcg"
		cpu = "max"
	}
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "maize-verify-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// Use a private, read-only ROM. QEMU's -bios option can otherwise
	// resolve a bare filename from its system firmware search path.
	fw, err := openInput(o.Firmware)
	if err != nil {
		return nil, err
	}
	defer fw.Close()
	const maxROM = 32 << 20
	data, err := io.ReadAll(io.LimitReader(fw, maxROM+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxROM {
		return nil, errors.New("firmware exceeds 32 MiB")
	}
	rom := filepath.Join(dir, "firmware.bin")
	if err = os.WriteFile(rom, data, 0400); err != nil {
		return nil, err
	}
	args := []string{"-nodefaults", "-no-user-config", "-no-reboot", "-display", "none", "-serial", "stdio", "-monitor", "none", "-nic", "none",
		"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny",
		"-m", "768", "-machine", "pc", "-accel", r.Accelerator, "-cpu", cpu, "-bios", rom, "-boot", "order=" + order + ",strict=on"}
	var files []*os.File
	// Never pass user paths through the comma-delimited QEMU drive parser.
	// Raw format prevents backing-file resolution. All writes go to throwaway overlays.
	for i, item := range []struct{ path, mode string }{{boot, drive}, {o.Root, "if=virtio,snapshot=on"}} {
		if item.path == "" {
			continue
		}
		f, err := openInput(item.path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if i == 0 && o.Disk != "" {
			r.LoaderRisk = rescue.SyslinuxDiskRisk(f)
		}
		files = append(files, f)
		args = append(args, "-add-fd", fmt.Sprintf("fd=%d,set=%d", i+3, i+1), "-drive", fmt.Sprintf("file=/dev/fdset/%d,format=raw,%s", i+1, item.mode))
	}
	vm, stop := context.WithTimeout(ctx, o.Timeout)
	defer stop()
	cmd := exec.CommandContext(vm, "qemu-system-x86_64", args...)
	cmd.ExtraFiles = files
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	cmd.Stdout = &console{report: r, expect: o.Expect, stop: stop}
	cmd.WaitDelay = 2 * time.Second
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start qemu-system-x86_64: %w", err)
	}
	err = cmd.Wait()
	r.Elapsed = time.Since(start).Milliseconds()
	if r.Result != "" {
		return r, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch {
	case vm.Err() == context.DeadlineExceeded:
		r.Result = "timeout"
	case err != nil:
		r.Result = "vm_error"
		r.Advice = "QEMU exited with an error. Check sandbox support, firmware, and KVM access or use --tcg."
		return r, nil
	default:
		r.Result = "exited"
	}
	switch r.Stage {
	case "handoff":
		r.Advice = "Maize attempted switch_root. Check /sbin/init and the exact --expect line on ttyS0."
	case "loader":
		r.Advice = "The loader ran. Check access to the kernel and initramfs on the boot volume and the serial console settings."
	case "kernel", "initramfs":
		r.Advice = "Check the guest initramfs, root device, and built-in storage drivers."
	default:
		r.Advice = "No Linux startup observed. Check the firmware, boot entry, and console=ttyS0."
		if r.LoaderRisk == rescue.SyslinuxXFSRisk {
			r.Advice = "This disk uses EXTLINUX on XFS v4 with ftype=1. Check the VGA console for a failure to load ldlinux.c32. Test a separate boot filesystem before changing the root."
		}
	}
	return r, nil
}
