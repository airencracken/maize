# Boot a Gentoo root with Maize

`maize boot` builds an experimental normal-boot initramfs. It mounts a
specific root read-only, moves the early mounts into it, and runs
`/sbin/init`. The root must provide real directories for `/dev`, `/proc`,
`/sys`, and `/run`, and a working init with its dependencies available.
The installed system handles remounting root and starting services.

Keep the previous kernel and boot entry. Test from a console with a fallback.
A failed unlock, activation, or mount stops boot. For an interactive root
shell, make a separate, **private** [rescue image](../README.md#build-a-rescue-image).
Maize does not install images or modify the bootloader, EFI variables, or disks.

Use [boot rehearsals](rehearsal.md) to test prepared media through
firmware before trying the entry on the physical machine.

## Choose the storage layers

Start with trusted static executables for the target architecture and the
exact generated kernel config. The builder checks ELF properties and
applet names without executing the inputs. Check their origin and version.
BusyBox needs sh, sleep, mount with move support, and switch_root. UUID
lookup needs findfs with support for your on-disk format. LUKS needs stty.

For a plain ext4 root on NVMe, preview with

```sh
maize boot --busybox ./busybox --kernel-config ./target.config \
  --device /dev/nvme0n1p2 --fs ext4
```

For a LUKS partition containing a single LVM physical volume and a Btrfs
root subvolume, supply all three layers. Use your own paths and names.

```sh
maize boot --busybox ./busybox --kernel-config ./target.config \
  --device /dev/nvme0n1p2 --cryptsetup ./cryptsetup.static \
  --lvm ./lvm.static --lv vg0/root --fs btrfs --subvol @root \
  --loader systemd-boot --linux /gentoo/vmlinuz --initrd /gentoo/boot.cpio
```

- Give the **outer** device. For a unique filesystem or LUKS UUID, replace
  the device with `--device UUID=xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx`.
  Avoid duplicate UUIDs, including attached clones. UUID selection cannot
  infer the underlying controller. Allow up to 20 seconds for discovery.
- Omit `--cryptsetup` for an unencrypted device. LUKS uses an interactive
  passphrase at boot. Supply no passwords or keys to Maize. The mapper
  name is `maize-root`. Check AES-XTS support and your actual volume settings.
- Omit both `--lvm` and `--lv` for a filesystem directly on the disk or
  unlocked device. Activation targets one LV on one PV. There is no scan
  for missing members of a volume group. Use a simple linear LV.
- Choose ext4, btrfs, xfs, or f2fs. For Btrfs, omit `--subvol` for the
  default subvolume or use a relative path such as `@root` or `snapshots/42`.
  The device and subvolume are built into the image. Changing only the
  kernel command line does not change which root Maize mounts.
- Check the controller, partition parser, filesystem, and any crypto
  requirements. Maize checks core options and infers some block drivers
  from literal device names. Repeat `--require-built-in SYMBOL` for additional
  dependencies. For example, a SATA disk might require `SATA_AHCI`.
  Missing or modular requirements block creation. Maize does not yet stage
  modules or firmware. A passing config check cannot guarantee a boot.

Use `--json` for [maize.boot/v1](../schemas/maize.boot.v1.schema.json).
Inspect `kernel_check.missing` on exit 1. Use `--tui` in a TUI build to
scroll through the same plan. Add `--output ./boot.cpio` to create a
private file. The TUI asks for confirmation. The plain and JSON commands
write when given an output path. Stage it on a filesystem supporting hard
links and copy the verified image to a **new** location before testing.

## Check XFS before rebooting

Check the target kernel and filesystems without building an image. For
example, the target boots from an XFS partition on /dev/sda1 and mounts
/dev/sda2 as root. You have images of both partitions on your rescue host.

```sh
maize boot --check --kernel-config ./target.config --device /dev/sda2 \
  --fs xfs --root-xfs ./root.img --loader extlinux --boot-xfs ./boot.img
```

- `--device` names the **target**. Maize never opens this argument to
  inspect the host. Only the two explicit XFS paths are probed. Each can
  be a block device or a filesystem image starting at byte zero.
- `--root-xfs` checks what Linux must mount. A v4 root (`crc=0`) requires
  `CONFIG_XFS_SUPPORT_V4=y`. ASCII case folding (`ascii-ci=1`) requires
  `CONFIG_XFS_SUPPORT_ASCII_CI=y`. Maize withholds the image if a required
  option is disabled or absent. Older kernels can predate these switches.
  An absent symbol means support is unverified. Check the exact target tree.
- `--boot-xfs` checks the volume holding the kernel and initramfs. Omit
  it when those files live on another filesystem type. If both roles share
  an XFS partition, supply its path twice. A loader warning alone leaves
  the plan available. Keep a working entry and test from a console.
- Use the same probes when building. Replace `--check` with
  `--busybox ./busybox` and supply the entry paths. For LUKS or LVM use
  the full plan below and pass the **already unlocked** filesystem or LV to
  `--root-xfs`. An outer LUKS UUID identifies a different layer.
- The check reads the primary superblock and verifies the v5 checksum.
  It cannot verify all features, filesystem health, firmware access, or the
  loader installed on disk. External logs and realtime devices are unsupported.

Use `--json` for `root_xfs`, `boot_xfs`, and any `loader_risk`. Use
`--tui` for the same findings in an interactive build. Exit 1 with
`kernel_check.missing` means the target config needs attention. Invalid
inputs produce a diagnostic on stderr.

### EXTLINUX and small XFS directories

For `syslinux_xfs_v4_ftype`, test that your loader can read a trial kernel
and initramfs before changing defaults. Consider a separate, tested boot
partition if lookup fails. Changing the Linux XFS driver cannot fix a
failure that happens before the kernel loads.

In the 6.04-pre1 and 6.04-pre3 sources, `xfs_dir2_local_find_entry` uses
the inode version to skip a file type byte. XFS v4 can store that byte
with a version 2 inode. On a small directory stored inside the inode
(shortform), both readers decoded inode 16777216 for a file at inode 131.
Both read 131 on the v4 `ftype=0` and v5 `ftype=1` controls. This tests
lookup in those sources. A different layout or a downstream patch can
change the result.

To retest, run as an unprivileged user with a trusted extracted Syslinux
source tree, a C compiler, and a mkfs.xfs supporting v4. The script
compiles the lookup through inode extraction, creates temporary filesystem
images, and exits 1 on a mismatch. It never boots firmware.

```sh
python3 scripts/check-syslinux-xfs.py ./syslinux-6.04-pre3 /sbin/mkfs.xfs
```

## Boot an XFS root

Use `--fs xfs` for the root filesystem. For example, preview an EXTLINUX
entry for XFS on a logical volume inside a LUKS partition with

```sh
maize boot --busybox ./busybox --kernel-config ./target.config \
  --device /dev/nvme0n1p2 --cryptsetup ./cryptsetup.static \
  --lvm ./lvm.static --lv vg0/root --fs xfs \
  --loader extlinux --linux /vmlinuz --initrd /boot.cpio
```

EXTLINUX must read the kernel, microcode, and initramfs before Maize
can unlock the root. Keep them on the filesystem accessible to EXTLINUX.
With a separate /boot partition, the host path `/boot/vmlinuz` is
`/vmlinuz` in the entry. If /boot lives on XFS too, test your loader
against that filesystem. The guest tests load the kernel directly and
cannot establish EXTLINUX compatibility. Keep the current default until
you have tested the new entry.

For plain XFS omit the encryption and LVM arguments. Use the UUID of
the XFS filesystem for a plain partition or the outer LUKS UUID for
the encrypted example. The boot image needs `CONFIG_XFS_FS=y`. If it
is modular, rebuild the kernel with XFS built in before creating the image.
No xfsprogs tools are required in the initramfs. Maize performs a normal
mount and does not run xfs_repair.

For other mounts, `maize inspect` uses an installed `sys-fs/xfsprogs` as
a reason to recommend XFS support. That check accepts a module and preserves
a built-in driver. Package presence alone cannot identify the root filesystem.

## Add a trial entry

`--linux`, `--initrd`, and optional `--microcode` take absolute paths
relative to the boot filesystem. The output filename on the build host
is independent. The early microcode image comes first.

| Loader | How to use the preview |
| --- | --- |
| `grub` | Review the menuentry alongside your existing custom entries. Confirm GRUB's root points at the filesystem with both files. |
| `extlinux` | Add a separate labeled stanza to the correct configuration. Choose a unique label and check the filesystem paths. |
| `systemd-boot` | Stage a new Type 1 entry under `loader/entries/`. Place the kernel and images on that same ESP or XBOOTLDR partition. |
| `efi-stub` | Supply a stub-enabled kernel with a .efi filename. Review the EFI shell invocation with ESP-relative backslash paths. |

Verify trusted boot and signing requirements separately. No UKI assembly,
Secure Boot signing, firmware edits, or automatic boot menu installation
is performed. Use `maize review` to inspect existing paths before and after
staging. The boot view also lists EFI file targets on the live host and
unified kernel candidates with a .linux section under EFI/Linux. Neither
establishes the currently selected entry. A mounted root skips firmware
variables even when the host's /sys is bound into it.

## Reproduce the boot test

Use Linux with KVM, Bubblewrap, Firecracker, cpio, mke2fs, and a guest
kernel with built-in VirtIO block and the desired storage stack. For Btrfs
also supply mkfs.btrfs and a compiler with static libc and Btrfs headers.
Use trusted test executables. The script creates disposable disks, checks
that a rejected LUKS passphrase stops boot, and verifies the real-root
test program runs as PID 1 with the requested filesystem mounted read-only
and the early mounts transferred. It then remounts root writable, writes,
reads, and removes a test file, and remounts read-only.

```sh
python3 scripts/boot-root.py bin/maize ./firecracker ./vmlinux ./target.config \
  ./busybox --uuid --cryptsetup ./cryptsetup.static --lvm ./lvm.static \
  --mkfs-btrfs ./mkfs.btrfs
```

For XFS on LVM inside LUKS2 use

```sh
python3 scripts/boot-root.py bin/maize ./firecracker ./vmlinux ./target.config \
  ./busybox --uuid --cryptsetup ./cryptsetup.static --lvm ./lvm.static \
  --mkfs-xfs /sbin/mkfs.xfs
```

The test uses mkfs.xfs on a new temporary file. Add `--xfs-v4` to
exercise a legacy root with `ftype=1` and a v4-capable kernel. Use only `--mkfs-xfs`
with its path for plain XFS. Leave off all optional arguments for a plain
ext4 test. Firecracker loads the kernel and initramfs directly. Firmware
and bootloader execution require separate tests. F2FS still needs a guest run.
Multi-device Btrfs, MD RAID, LUKS on top of LVM, separate early /usr mounts,
hardware tokens, and network roots are outside this first implementation.

See the [EFI stub guide](https://docs.kernel.org/admin-guide/efi-stub.html)
and [Boot Loader Specification](https://uapi-group.org/specifications/specs/boot_loader_specification/).
