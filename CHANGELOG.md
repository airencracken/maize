# Changelog

## v0.3.1

Run `maize compare --running --target /mnt/gentoo` on the intended hardware to check bound PCI and USB drivers against an installed kernel. Choose a kernel with `--module-release` and review findings in text, JSON, or the TUI. This read-only comparison uses Gentooling 0.14.0. Driver matches alone cannot establish that the system will boot.

## v0.3.0

- Use gentooling v0.13.0 for block device tracing and module alias matching.

- Preview a move from dracut or genkernel with `maize boot migrate`. Review
  the root stack, required built-ins, and suggested preview commands in text,
  JSON, or the TUI. Existing boot files stay untouched.

- Watch PCI and USB devices with `maize watch`. Find possible drivers using
  another kernel's module aliases and check the running Kconfig value.
- Review unobserved driver modules with `review --unobserved`. Supply a saved
  watch stream to protect devices that are currently unplugged.

- Trace the mounted root through its storage layers with `review --storage`.
  Inspect an initramfs for drivers and tools, and see live edits that
  could prevent mounting root.

- Search kernel options by device, driver, or package with `review --evidence`.
  Live editing flags changes to potential drivers, including indirect changes.

## v0.2.0

- Include a static Btrfs tool and check built-in classic and thin LVM
  snapshot drivers with [native rescue](README.md). The [snapshot rehearsal](docs/rehearsal.md#snapshot-recovery)
  boots a trial copy after Arise restores a missing program. Nested home
  data gets its own snapshot.

- Include static cryptsetup and LVM tools in a native rescue image on
  request. Review the exact inputs and built-in driver checks in text,
  the terminal UI, or `maize.rescue/v3` JSON. Unlocking remains manual.

- Rehearse prepared BIOS and UEFI media with `maize boot --verify`.
  Distinguish a guest-confirmed boot from a handoff, unlock prompt,
  mount failure, or timeout. Flag the EXTLINUX and XFS v4 combination
  on supported MBR images even when serial output never starts.

- Check XFS root and boot volumes separately with `maize boot --check`.
  Catch missing v4 and ASCII case folding support before image creation.
  Warn about EXTLINUX lookup on v4 filesystems with file types enabled.

- Recommend the XFS driver when xfsprogs is installed. Preserve built-in
  support. Test XFS boot by device and UUID, on LVM, on LUKS2, and on LVM
  inside LUKS2. Verify a writable remount after the read-only handoff.
- Build a normal-boot image with `maize boot`. Preview GRUB, EXTLINUX,
  systemd-boot, or EFI stub entries. Test the handoff to init on ext4 or
  a Btrfs subvolume inside LVM on LUKS2.
- Inspect live EFI file entries and unified kernel candidates during review.
  Mounted targets ignore the host's firmware variables.
- Build a standalone rescue initramfs directly from trusted static BusyBox
  and Arise binaries with `maize rescue --native`. Preview both digests, use
  the terminal confirmation screen, or inspect `maize.rescue/v3` JSON.
  Existing image sources keep their v1 report.
- Check a target kernel config and required built-in drivers before creation.
- Rehearse mounted Prefix recovery in an isolated Firecracker guest.

- Compare boot configs and historical settings in the terminal, CLI, or JSON.
  Stage changes and preview their effects with the target Kconfig tools.
- Check external module ownership for a target release, including mounted roots.
- Preview or build a private rescue initramfs with a static Arise binary.
- Keep generated Kconfig files inside a private build directory.

## v0.1.0

This first tagged release makes generation preserve a working configuration and
shows the effective changes against that input. It includes the four previously
local commits for Gentooling 0.10.2 adoption, verbose generation summaries,
progress reporting, and quiet mode, then updates the library to 0.11.1.

- Keeps satisfying built-in drivers rather than downgrading them to modules.
- Blocks generation when an installed linux-info package's kernel policy cannot
  be recovered from the matching repository version.
- Enables boolean package requirements correctly and accepts a module result
  when the requirement permits either enabled state.
- Accepts absent symbols for disabled requirements while rejecting absent
  symbols that must be enabled.
- Rejects output paths that alias the input configuration.
- Prints a concise, explained input-to-result diff; verbose mode shows all
  changes and target Kconfig adjustments.
- Adds release version reporting and corrects documentation of implemented
  functionality and remaining build/boot integration work.
