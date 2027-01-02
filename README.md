# Maize

[Field guide](https://airencracken.github.io/maize/) · [Linux amd64 downloads and checksums](https://github.com/airencracken/maize/releases/tag/v0.3.1)

Maize proposes and explains Linux kernel configuration changes for Gentoo.
It starts with your existing configuration, reads installed-package and USE
requirements through Gentooling, and validates a separate proposal with the
selected kernel tree's Kconfig tools.

Maize is under active development. Its first executable pipeline is
`maize inspect`: it reads a consistent Gentoo system snapshot, walks current
sysfs hardware, and discovers or accepts an existing Linux `.config`. It
applies reviewed installed-package and USE rules and reports the kernel symbols
that are already satisfied or should change. Structured static kernel
requirements from installed packages' ebuild/eclass sources are included;
shell-dependent policy remains explicit and blocks generation. It also
provides normalized kernel and evidence models, an explanatory Kconfig parser,
semantic migration classification, and hardware inventory values. See
[docs/plan.md](docs/plan.md) for the product plan and
[docs/architecture.md](docs/architecture.md) for component boundaries.

For a minimal kernel running `systemd-resolved`, keep `CONFIG_NETDEVICES=y`
even on a loopback-only guest. Without it, binding the local DNS listener
to an interface can fail with `Protocol not available`. Maize shows this
as advice when `sys-apps/systemd` is installed. Check whether you actually
use the service before changing your kernel.

See [docs/prior-art.md](docs/prior-art.md) for acknowledgment of earlier work,
including nichoski/kergen.

## Commands

```text
maize review --tui
maize review --config ./maize.config --symbol EXT4_FS --json
maize boot --busybox ./busybox --kernel-config ./target.config --device /dev/sda2 --fs ext4
maize rescue --dracut 6.11.0-gentoo
maize inspect
maize inspect --config /usr/src/linux/.config
maize inspect --format json
maize generate
maize generate --kernel-tree /usr/src/linux --output ./best-guess.config --experimental-best-guess
maize generate --kernel-tree /usr/src/linux --output ./minimal.config --experimental-minimize
maize migrate
maize migrate --old-kconfig OLD --new-kconfig NEW --old-config OLD --new-config NEW
maize check --snapshot-consistency stabilized
maize impact --config ./proposed.config
maize observe --output ./hardware.json
```

All declared commands have an executable first implementation. `inspect`,
`check`, `impact`, and `migrate` are read-only. `generate` and `observe` write
atomically; `observe` requires an explicit output path.

Text reports use terminal-aware color inspired by Arise's semantic palette.
Use `--color auto|always|never`; automatic mode also honors `NO_COLOR`.
Unresolved package policy is summarized by default and expanded with
`--verbose`. JSON output is never colorized.

`generate` defaults to the newest versioned kernel source below `/usr/src` and
writes `./maize.config`; an output directory receives `maize.config`. It runs the selected tree's
`olddefconfig` in an isolated output directory, verifies that required Maize
decisions survived Kconfig dependency resolution, and atomically writes only
the validated result. Hardware-to-Kconfig translation and configuration
minimization are experimental. `--experimental-best-guess` retains fallback
families for removable devices, filesystems, networking, and audio while
pruning other unobserved module options. `--experimental-minimize` omits that
safety buffer and attempts the smallest result justified by present hardware,
loaded modules, and known package policy. Both preserve the existing config,
write a separate proposal, and refuse unresolved dynamic package policy. A
refusal names affected packages and reasons; `--verbose` includes every
expression and source location.

Generation preserves satisfying built-in drivers and rejects an output that
aliases the input, including symlinks and hard links. Missing installed-package
kernel policy blocks generation. Review the printed changes against your
working configuration; `--verbose` shows the full diff and Kconfig adjustments.
Target validation does not establish compilation or bootability. Boot storage and firmware coverage, operator profiles, and full kernel build automation remain planned work.

With no artifact overrides, `migrate` loads the running kernel configuration,
discovers versioned source trees below `/usr/src`, selects the newest release
using kernel-version ordering, and resolves the running configuration through
that target tree. The report always identifies the running release, config
source, target release, and selected source tree. Text output groups lost and
new capabilities, built-in/module transitions, changed values, and inactive
symbol churn. Large groups are capped by default; `--verbose` prints the full
audit. Contextual JSON uses `maize.migration/v4` and includes every change with
its impact classification, Kconfig purpose/help, source provenance, and known
current-system consumers.

Consistent snapshots observe Portage state locks by default. Run `inspect` as a
user that can read those lock files, or explicitly request two-pass lockless
stabilization with `--snapshot-consistency stabilized`. Gentooling discovers
root-aware repository configuration; repeatable `--repository NAME=PATH`
options remain available as explicit overrides.

Without `--config`, inspection prefers `/proc/config.gz`, then the running
release's `/boot/config-*`, then `/usr/src/linux/.config`. Alternate roots may
provide explicit virtual filesystem locations:

```text
maize inspect --root /mnt/gentoo --sysfs /mnt/gentoo/sys --procfs /mnt/gentoo/proc
```

## Compare a mounted kernel with this machine

```sh
maize compare --running --target /mnt/gentoo
maize compare --running --target /mnt/gentoo --module-release 6.12.1-gentoo --json
```

Run this from live media on the intended machine. Maize checks bound PCI
functions and USB interfaces against the selected kernel's module indexes.
Select a release if several trees exist. Use `--tui` for interactive review.
Missing aliases may reflect incomplete built-in metadata. Even an exact match
cannot establish firmware availability, early loading, or a successful boot.

## Find a missing driver

Run `maize watch`, then plug in the device. Each new PCI function or USB
interface gets its own line. The monitor polls once per second and can miss
short connections. Press Ctrl+C to stop. No modules are loaded or settings
changed. Use `maize watch --tui` for the last 200 events. Press `u` to filter
unbound events, `j/k` to move, and `g` to follow new arrivals.

```sh
maize watch --once --unbound
maize watch --reference-modules /lib/modules/OTHER_RELEASE --kernel-tree /usr/src/linux
maize watch --json > devices.jsonl
```

When your minimal kernel lacks the alias, point `--reference-modules` at a
broader kernel's installed module directory. A reference match identifies a
candidate to check in your own tree. USB class hints are less specific.
An unbound interface can be normal. If the module exists, check probe errors,
firmware, and binding policy. Maize looks up direct Kbuild rules in the running
release's source link when available. The running value, when shown, comes
from the running kernel configuration. Restart after changing module indexes.

`--json` writes an initial inventory and one [report](schemas/maize.watch.v1.schema.json)
per change batch. Save the full stream without `--unbound` to remember
occasional devices. It includes timestamps, addresses, IDs, and device labels.
Maize saves no history on its own.

## Review kernel changes

```sh
make tui
bin/maize-tui review --tui
bin/maize-tui review --tui --config ./maize.config --kernel-tree /usr/src/linux --output ./choices.fragment
```

Without arguments, `review` compares the running configuration to the nearest
earlier release in `/boot`. With `--config`, the running configuration becomes
the baseline and your file becomes the target. Supply `--baseline` to choose
a known-good original. Use `--root /mnt/gentoo` for discovery on a mounted
installation. Mounted roots use saved boot configs in descending release order
and ignore the rescue host’s proc filesystem. Explicit paths refer to files on the machine running Maize.

The table compares the baseline, target, newest other local
`/boot/config-*-dist-bin` if present, and up to three more saved releases.
Use `--reference FILE` for a trusted distribution config and repeat
`--history FILE` to replace the automatic history. The name of a file cannot
prove its origin. A missing value differs from an explicit `n`.

| Key | Action |
| --- | --- |
| `/`, Enter, Esc | Find a symbol or Kconfig prompt, finish typing, or clear the filter |
| `j/k`, `J/K`, `g/G` | Move by row or page, or jump to the ends |
| `a`, `b` | Show all symbols or inspect sources and boot entries |
| `h/l`, Space, `u` | Choose a source, stage its recorded value, or undo |
| `p`, `w` | Review pending choices or write a new fragment to the supplied output path |
| Ctrl+d/u, `q` | Scroll the explanation or quit |

For example, if EXT4 support changed from built-in to a module, check
whether your early userspace can load it before mounting root. To select
the previous setting from a script, review the result first.

```sh
maize review --config maize.config --symbol EXT4_FS --json
maize review --config maize.config --take EXT4_FS=base --output ./restore.fragment
```

Fragments contain only staged settings. Merge them into a separate working
config and resolve dependencies with the target kernel's Kconfig tools.
Maize displays literal GRUB, Syslinux, Extlinux, and Boot Loader Specification
entries. It matches versioned kernel filenames to saved releases. It cannot
infer the active boot choice or evaluate scripts.

### Check the storage path before changing kernels

```sh
maize review --storage
maize review --storage --initramfs "/boot/initramfs-$(uname -r).cpio" --json
maize review --root /mnt/gentoo --storage
maize review --storage --live --kernel-tree /usr/src/linux --tui
```

Use an actual image path for your system. Follow each device number to
its backing devices. For an encrypted logical volume, check both the
device-mapper modules and early userspace for unlocking and activation.
Press `s` to focus on storage options, `b` for the trace, and `v` for
the effects of live edits. Use a trusted kernel tree for `--live`.

Storage review uses the current system's mount table and sysfs. For
another root, request `--storage` explicitly on its exact mountpoint.
Anonymous device numbers, including some Btrfs mounts, cannot be traced.
A missing mount never falls back to the containing filesystem.

`--initramfs FILE` checks raw or whole-gzip newc archives against the
**input configuration**. A module must match its release directory.
This checks file presence. Verify the new image, drivers, firmware,
dependencies, unlock method, and boot entry before switching kernels.
JSON includes `storage.trace`, `storage.checks`, and, for affected live
changes, `preview.storage_changes` and `preview.changes[].boot`.

### Find the option behind a driver or package

```sh
maize review --evidence --kernel-tree /usr/src/linux --symbol bubblewrap
maize review --evidence --kernel-tree /usr/src/linux --symbol nvme --json
```

Search by package, driver, PCI name, or device ID. With no search,
`--evidence` focuses on options with a match, including unchanged options.
Use `--all` for the full list. In the editor, press `e` for matches,
`/` to search, and `b` for coverage and warnings. Scroll details with
Ctrl+d and Ctrl+u. Live reviews include evidence automatically.

Compare the running value with the proposed config. Check the package
policy and its severity. Target rules show which enabled options contain
a `select` for this symbol. Conditions may be inactive. Driver candidates link bound devices and loaded
modules to literal object rules in the target tree. Ambiguous and dynamic
rules may have no match. An empty result gives no assurance that disabling
a symbol is safe. A mounted `--root` skips host hardware and running values.
In JSON, inspect `coverage`, `warnings`, `rows[].running`, and `rows[].evidence`.

### Look for modules you may be able to leave out

```sh
maize review --unobserved --kernel-tree /usr/src/linux
maize review --unobserved --kernel-tree /usr/src/linux --watch-log devices.jsonl --json
maize review --unobserved --kernel-tree /usr/src/linux --live --tui
```

Use the live root and a matching kernel tree. The optional watch log (up to
32 MiB) protects previously seen aliases and driver names, including devices
since unplugged. In the TUI, press `i` to return to unobserved drivers, `e`
for evidence, or `s` for root storage. Only use `--live` with trusted sources.

Candidates are installed PCI or USB modules set to `m` in both running and
target configs with a unique literal object mapping. Maize excludes loaded
modules, observed matches, recorded hard dependencies, and options with
known device, package, storage, or select evidence. Check warnings for gaps.
Other machines, alternate boot paths, incomplete package rules, and hardware
you have yet to connect can all change the answer. Nothing is staged
automatically. Keep a working boot entry when testing a smaller kernel.

### Preview a driver change with Kconfig

Choose a **trusted** kernel tree. Adding `--live` runs the tree's Kconfig
tools and may run make. Without `--live`, review only reads the tree.

```sh
bin/maize-tui review --live --kernel-tree /usr/src/linux --tui --symbol BLK_DEV_NVME
maize review --live --kernel-tree /usr/src/linux --set BLK_DEV_NVME=m
maize review --live --kernel-tree /usr/src/linux --set BLK_DEV_INITRD=n --json
```

Press `y`, `m`, or `n` to request a built-in, module, or disabled setting.
Press `v` to see other symbols that moved, package requirements that became
unmet, and early boot checks. Press `v` again to return and `u` to undo.
For a rejected request, check the displayed dependency and selection rules.
Conditions on a rule may be inactive.

Maize resolves the original target and every edited copy in the same private
build directory. It only shows the effects of your edits. It takes one
installed-package snapshot and reuses the last eight successful previews.
Restart review after changing the tree, compiler, or installed packages.
Missing or incomplete package evidence is reported. Check the actual
storage path and initramfs contents before switching kernels.

Repeat `--set` for multiple edits. Explicit settings override `--take`.
In `maize.review/v2`, inspect `preview.changes` and `preview.rejected`.
Check `preview.package_evidence.available` before using the package counts.
A missing before or after value means absent. An effect without a request
was indirect. A preview can succeed with rejected requests. Fragment
export requires all requested values to survive Kconfig. Rejected exports
still print the preview and exit with status 1. The fragment includes only the
requests, so still resolve the fragment against the intended target.

## Check external kernel modules

Give the exact release you plan to boot, including any local suffix.
This check also works from a rescue environment without running Kconfig.
Mount procfs on the machine running Maize so it can hold the selected
package database open through `/proc/self/fd`.

```sh
maize review --module-release 6.15-gentoo --tui
maize review --root /mnt/gentoo --module-release 6.15-gentoo --json
```

The module check opens in the boot view. Press `b` to switch views or inspect `modules.packages` in JSON. A package with
files only for other releases is a rebuild candidate. A package with no
recorded module files needs a closer look at its build settings. A match
means at least one file was recorded for this release. Check the files,
module compatibility, and initramfs before switching. On the target system,
select the intended kernel and use `arise --pretend @module-rebuild` to
preview the full external module set.

## Move from dracut or genkernel

Review one working boot entry before trying Maize. On a rescue system,
supply a saved kernel command line from the target. The running
`/proc/cmdline` describes the rescue medium.

```sh
maize boot migrate --from dracut --cmdline ./saved-cmdline --config ./dracut.conf --json
maize boot migrate --from genkernel --config /etc/genkernel.conf --cmdline /proc/cmdline --fs xfs --kernel-config ./target.config --tui
```

Repeat `--config` in load order for literal assignments. Maize never sources
them. It reads only the evidence you name. Compare the actual initramfs
with `maize review --storage --initramfs FILE` for extra drivers and tools.
Confirm firmware, keymaps, key handling, and hooks separately.

For LUKS, supply the outer UUID. For plain LVM, supply the physical partition
with `--device /dev/nvme0n1p3`. Use `--lv vg0/root` to name the root volume.
If generator settings include unused storage tools, confirm the actual layout
with `--storage plain|luks|lvm|luks-lvm`. Conflicting evidence or a missing
built-in blocks the preview commands. Check the `suggested_kconfig` changes
against the target tree and run the preview again with the resulting
configuration. Exit status 1 indicates blockers or a
read failure. JSON reports use `maize.boot-migration/v1`.

Replace the uppercase paths in the suggested commands before previewing.
No boot files are changed. Keep a known-good boot entry and test separately.

## Build a normal boot image

Use `maize boot` to preview an initramfs for a specific root device. The
builder can unlock LUKS, activate a logical volume, mount XFS, ext4, or a Btrfs
subvolume, and hand off to the installed init.
Review the [boot guide](docs/boot.md) before adding a trial entry.
Keep a known-good fallback. No bootloader changes are made.

```sh
maize boot --busybox ./busybox --kernel-config ./target.config \
  --device /dev/nvme0n1p2 --fs btrfs --subvol @root \
  --loader grub --linux /vmlinuz --initrd /boot.cpio --json
```

Check an XFS root and the volume holding the kernel independently.
This [read-only check](docs/boot.md#check-xfs-before-rebooting) also
supports `--json` and `--tui`.

```sh
maize boot --check --kernel-config ./target.config --device /dev/sda2 \
  --fs xfs --root-xfs ./root.img --loader extlinux --boot-xfs ./boot.img
```

## Rehearse a boot

Boot trusted test media under QEMU with disposable disk writes. Verify
that the guest reaches its own health check after the Maize handoff.

```sh
maize boot --verify --firmware ./bios.bin --boot-iso ./boot.iso \
  --root-disk ./root.raw
```

See the [guest requirements and tested loader paths](docs/rehearsal.md).
Use `--json` or `--tui` for the same result. Add `--tcg` without KVM.

## Build a rescue image

### Standalone Maize shell

Use trusted static BusyBox and Arise executables for the same architecture.
The kernel needs initramfs, devtmpfs, procfs, sysfs, a console, and built-in
drivers for your storage and filesystem. BusyBox needs sh, mount, and sleep.
The setsid and cttyhack applets enable shell job control. Maize reads both
executables without running them. Verify their provenance yourself.

```sh
maize rescue --native ./busybox --arise ./arise --json
maize rescue --native ./busybox --arise ./arise --tui --output ./rescue.cpio
```

Omit `--tui` to create the same image directly. To check a target kernel,
supply its generated config explicitly. Add a requirement for each driver
needed before the disk can be mounted. For example, for an ext4 VirtIO disk:

```sh
maize rescue --native ./busybox --arise ./arise \
  --kernel-config ./target.config --require-built-in VIRTIO_BLK \
  --require-built-in EXT4_FS --output ./rescue.cpio
```

Maize checks the basic initramfs, executable, device, virtual filesystem,
and console settings plus your list. A module, disabled option, or absent
symbol blocks creation and returns status 1. Check `kernel_check.missing`
in JSON. Without `--kernel-config`, no kernel is checked. This cannot
discover the complete driver chain or prove the kernel will boot.

For manual recovery on encrypted disks, add either or both of the trusted
static tools below. Storage tools require the target kernel config. Maize
checks device mapper and, for LUKS, dm-crypt and AES-XTS. Check your actual
cipher, hardware, and filesystem separately. Review paths and hashes with
`--tui` or `--json` ([v3 schema](schemas/maize.rescue.v3.schema.json)).
With no storage tools the native report stays at v2.

```sh
maize rescue --native ./busybox --arise ./arise \
  --kernel-config ./target.config --cryptsetup ./cryptsetup --lvm ./lvm \
  --require-built-in VIRTIO_BLK --require-built-in EXT4_FS --json
```

Add `--btrfs ./btrfs` to bring a trusted static btrfs-progs executable
and require built-in Btrfs support. For LVM snapshots, use `--lvm ./lvm`
with `--lvm-snapshots classic`, `thin`, or `both`. These options check the
drivers. You still choose the devices and operations by hand. See the
[disposable snapshot rehearsal](docs/rehearsal.md#snapshot-recovery).

Native mode writes a new
uncompressed newc archive with a local **unauthenticated root shell**.
Anyone with console access can operate it. Use a private, temporary boot
entry. It does not run dracut, genkernel, or package hooks. It mounts kernel
filesystems only and leaves your disks alone. No network service, modules,
firmware, automatic disk discovery, automatic unlocking, or switch to a real root is
included. Keep a separate working normal boot entry.

After booting, inspect `/proc/partitions`. For a known ext4 device containing
a Prefix at `/opt/gentoo`, start with a read-only inspection. Substitute your
own device and omit EPREFIX on a conventional installation.

```sh
mount -t ext4 -o ro,noload /dev/vda /mnt
ROOT=/mnt EPREFIX=/opt/gentoo /arise doctor rescue
```

Use a cleanly unmounted filesystem. Skipping ext4 journal replay may show
stale data after a crash. Do not repair from an inconsistent view.

### Inspect LVM inside LUKS2

Here `/dev/vda` is the encrypted test disk and `vg/root` is its ext4
logical volume. Check the devices first and substitute your own names.
Run each step separately and stop if it fails. Keep the key at the console.
The image includes an LVM configuration for operation without udev.

```sh
cat /proc/partitions
cryptsetup open --readonly /dev/vda rescue
lvm lvs
lvm lvchange -ay vg/root
mount -t ext4 -o ro,noload /dev/mapper/vg-root /mnt
ROOT=/mnt EPREFIX=/opt/gentoo /arise doctor rescue
```

When finished, release the layers in reverse order. Only deactivate volumes
you activated yourself. If you later reopen the disk writable for a repair,
inspect the target again and generate a fresh plan before approving it.

```sh
umount /mnt
lvm lvchange -an vg/root
cryptsetup close rescue
```

### Rehearse a Prefix repair

To repeat the offline boot test on Linux with KVM, Bubblewrap, Firecracker,
mke2fs, and a compatible guest kernel, run the following as an ordinary user.
The test attaches two disposable ext4 images, restores missing Prefix
launchers and a tool with Arise 0.1.12, and verifies the results. It needs
BusyBox with cmp, cat, test, mkdir, umount, and reboot.

```sh
python3 scripts/boot-rescue.py ./firecracker ./vmlinux ./rescue.cpio
```

Without KVM, use a QEMU x86-64 build with seccomp, a bzImage with built-in
VirtIO PCI and block drivers, and the matching rescue image. Add
`--luks-lvm` to test the storage-enabled image with static cryptsetup, LVM,
and the BusyBox dd applet. The encrypted test formats a new disposable
guest disk, rejects a wrong key, checks a read-only mapping, and reopens
the disk for a repair. It also verifies that Arise rejects an approval after
a bind mount changes the destination. Use a kernel with mount ID support
and the matching Arise 0.1.12 candidate. No live disks are attached.

```sh
python3 scripts/boot-rescue.py --tcg --luks-lvm \
  /usr/bin/qemu-system-x86_64 ./bzImage ./rescue.cpio
```

### Extend an existing image or invoke a local builder

```sh
maize rescue --base ./working.cpio --json
maize rescue --base ./working.cpio --output ./rescue.cpio
maize rescue --dracut "$(uname -r)"
maize rescue --genkernel /usr/src/linux
```

Omit `--output` to preview. For either builder, add `--output ./rescue.cpio`
to run the local tool with a private staging directory. Builder configuration
and hooks must be trusted. Prefer an existing image when preserving the
working early userspace. Inputs may be raw newc archives or a gzip stream
containing them, up to 1 GiB expanded. Other formats are rejected.

The new, uncompressed image includes a static `/arise`. Select a trusted build
with `--arise FILE` (default `/usr/bin/arise`). Maize inspects ELF and Go build
metadata and reports the payload SHA-256. Verify its provenance separately.
No network service or credentials are added by Maize. The base may contain
secrets. Keep the output private.

Use the printed settings for a separate kernel build if you want an embedded
image. Review the result after Kconfig resolves dependencies. Test on a
disposable guest with the matching modules, firmware, and storage stack.
Keep a known-good boot entry. Maize does not install a kernel, alter a boot
entry, or guarantee a bootable result.

## Development

```text
make
```

The default target runs formatting and module consistency checks, `go vet`,
the normal and race-enabled test suites, and then builds `bin/maize`. Run
`make help` for focused targets such as `make test`, `make build`, and
`make install`. `make docs` builds the Info manual, while `make install-docs`
installs Bash completion, the `maize(1)` man page, and the Info manual beneath
`PREFIX` (default `/usr/local`).

## License

Maize is licensed under the GNU General Public License version 3 only
(`GPL-3.0-only`). See [LICENSE](LICENSE).
