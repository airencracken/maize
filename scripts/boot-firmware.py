"""Build temporary x86 boot media and rehearse a Maize handoff through real firmware."""
import argparse
import hashlib
import json
from pathlib import Path
import runpy
import shutil
import struct
import subprocess
import tempfile


fixtures = runpy.run_path(str(Path(__file__).with_name("boot-root.py")))
SERIAL = " console=ttyS0,115200 rdinit=/init reboot=k panic=1 loglevel=4"


def grub(a, wd, config, bios):
	(wd / "grub.cfg").write_text("serial --speed=115200\nterminal_output serial\nset timeout=0\n" + config + "\n")
	target = "i386-pc" if bios else "x86_64-efi"
	fmt = "i386-pc-eltorito" if bios else target
	args = ["grub-mkstandalone", "-O", fmt, "--locales=", "--themes=", "--fonts="]
	if bios:
		args.append("--modules=biosdisk iso9660")
		args.append("--install-modules=biosdisk iso9660 linux serial terminal normal search search_fs_file configfile")
	if a.grub_dir:
		args.extend(["-d", a.grub_dir / target])
	args.extend(["-o", "grub.bin", "boot/grub/grub.cfg=grub.cfg"])
	subprocess.run(args, cwd=wd, check=True)


def fat(wd, loader, files):
	disk = wd / "boot.raw"
	with disk.open("xb") as f:
		f.truncate(96 << 20)
	subprocess.run(["mkfs.fat", "-F", "32", disk], check=True)
	subprocess.run(["mmd", "-i", disk, "::EFI", "::EFI/BOOT", "::loader", "::loader/entries"], check=True)
	for src, dest in [(loader, "EFI/BOOT/BOOTX64.EFI"), *files]:
		subprocess.run(["mcopy", "-i", disk, src, "::" + dest], check=True)
	return disk


def extlinux(a, wd, entry, image):
	# The matching Syslinux MBR knows where to find the boot sector
	# after an XFS superblock. Only create new regular files in the lab.
	volume = wd / "partition.raw"
	with volume.open("xb") as f:
		f.truncate((352 if a.boot_xfs else 96) << 20)
	if a.boot_xfs:
		flags = ["-m", "crc=0", "-n", "ftype=" + a.boot_xfs[-1]] if a.boot_xfs.startswith("v4") else ["-m", "crc=1"]
		subprocess.run([a.boot_mkfs, "-q", "-b", "size=4096", *flags, volume], check=True)
	else:
		subprocess.run(["mke2fs", "-q", "-t", "ext4", "-b", "4096", "-O", "^64bit,^metadata_csum", volume], check=True)
	mbr = a.mbr.read_bytes()
	if not 0 < len(mbr) <= 440:
		raise ValueError("expected Syslinux mbr.bin")
	disk = wd / "boot.raw"
	with disk.open("xb") as f, volume.open("rb") as data:
		f.write(mbr)
		f.seek(446)
		f.write(struct.pack("<B3sB3sII", 0x80, bytes.fromhex("202100"), 0x83, bytes.fromhex("feffff"),
			2048, volume.stat().st_size // 512))
		f.seek(510)
		f.write(bytes.fromhex("55aa"))
		f.seek(1 << 20)
		shutil.copyfileobj(data, f)
	stage = wd / "stage"
	tree = stage / "boot-tree"
	tree.mkdir(parents=True)
	if a.large_boot_dir:
		# Force the directory out of the inode to exercise a different lookup path.
		for n in range(32):
			(tree / f"fixture-{n:02d}").touch()
	shutil.copyfile(a.kernel, tree / "kernel.efi")
	shutil.copyfile(image, tree / "init.cpio")
	(tree / "extlinux.conf").write_text("SERIAL 0 115200\nDEFAULT maize\nPROMPT 0\n" + entry + "\n")
	for folder in ["bin", "lib64", "proc", "dev", "sys", "mnt", "etc", "tmp"]:
		(stage / folder).mkdir(parents=True)
	for src, name in [(a.extlinux, "bin/extlinux"), (a.busybox, "bin/busybox"),
			(a.libc, "lib64/libc.so.6"), (a.ldso, "lib64/ld-linux-x86-64.so.2")]:
		shutil.copyfile(src, stage / name)
		(stage / name).chmod(0o755)
	(stage / "etc/mtab").symlink_to("/proc/mounts")
	(stage / "init").write_text("""#!/bin/busybox sh
export PATH=/bin LD_LIBRARY_PATH=/lib64
/bin/busybox --install -s /bin
bad() { echo FIXTURE-FAIL; reboot -f; }
mount -t devtmpfs devtmpfs /dev || bad
mount -t proc proc /proc || bad
mount -t sysfs sysfs /sys || bad
mount /dev/vda1 /mnt || bad
cp /boot-tree/* /mnt/ || bad
sync
extlinux --install /mnt || bad
[ -s /mnt/ldlinux.c32 ] || bad
umount /mnt || bad
sync
echo SETUP-PASS
reboot -f
""")
	(stage / "init").chmod(0o755)
	setup = wd / "install.cpio"
	with setup.open("xb") as f:
		names = [str(p.relative_to(stage)) for p in sorted(stage.rglob("*"))]
		subprocess.run(["cpio", "-o", "-H", "newc"], cwd=stage, stdout=f,
			input=("\n".join(names)+"\n").encode(), check=True)
	setup_args = argparse.Namespace(kernel=a.setup_kernel, firecracker=a.firecracker)
	fixtures["guest"](setup_args, wd, setup, disk, expected=b"SETUP-PASS")
	return disk


def media(a, wd, entry, image):
	if a.loader == "extlinux":
		return extlinux(a, wd, entry, image)
	if a.loader == "grub-bios":
		iso = wd / "boot.iso"
		grub(a, wd, "search --file --set=root /kernel.efi\n" + entry, True)
		subprocess.run(["xorriso", "-as", "mkisofs", "-quiet", "-R", "-o", iso,
			"-b", "grub.bin", "-no-emul-boot", "-boot-load-size", "4", "-boot-info-table",
			"--grub2-boot-info", "-graft-points", "grub.bin=grub.bin",
			"kernel.efi=" + str(a.kernel), "init.cpio=" + str(image)], cwd=wd, check=True)
		return iso
	files = [(a.kernel, "kernel.efi"), (image, "init.cpio")]
	if a.loader == "systemd-boot":
		(wd / "entry.conf").write_text(entry + "\n")
		files.append((wd / "entry.conf", "loader/entries/maize.conf"))
		return fat(wd, a.systemd_boot, files)
	if a.loader == "efi-stub":
		# Launch from a UEFI shell with the exact EFI path and initrd argument.
		(wd / "startup.nsh").write_bytes(("fs0:\r\n" + entry + "\r\n").encode("ascii"))
		files.append((wd / "startup.nsh", "startup.nsh"))
		return fat(wd, a.shell, files)
	grub(a, wd, "search --file --set=root /kernel.efi\n" + entry, False)
	return fat(wd, wd / "grub.bin", files)


def digest(path):
	with path.open("rb") as f:
		return hashlib.file_digest(f, "sha256").digest()


def test(a, wd):
	a.fs = "xfs" if a.mkfs_xfs else "btrfs" if a.mkfs_btrfs else "ext4"
	root = fixtures["rootfs"](a, wd)
	image = wd / "init.cpio"
	loader = "grub" if a.loader.startswith("grub-") else a.loader
	cmd = [a.maize, "boot", "--busybox", a.busybox, "--kernel-config", a.config,
		"--device", "/dev/vda", "--fs", a.fs, "--loader", loader, "--linux", "/kernel.efi",
		"--initrd", "/init.cpio", "--require-built-in", "VIRTIO_PCI",
		"--require-built-in", "SERIAL_8250_CONSOLE", "--output", image, "--json"]
	if a.mkfs_xfs:
		cmd.extend(["--root-xfs", root])
	if a.mkfs_btrfs:
		cmd.extend(["--subvol", "@root"])
	if a.lvm:
		cmd.extend(["--lvm", a.lvm, "--lv", "vg-test/lv-root"])
	if a.cryptsetup:
		cmd.extend(["--cryptsetup", a.cryptsetup])
	if a.mkfs_btrfs or a.lvm or a.cryptsetup:
		setup = wd / "setup"
		setup.mkdir()
		source = root
		root = wd / "root.raw"
		with root.open("xb") as f:
			f.truncate(source.stat().st_size + (64 << 20))
		opts = argparse.Namespace(**vars(a))
		opts.kernel = a.setup_kernel
		fixtures["prepare"](opts, setup, root, source)
	plan = json.loads(subprocess.check_output(cmd))
	# Only add the serial console and deterministic reboot settings. Use
	# Maize's actual entry, including its device, loader syntax and paths.
	entry = plan["entry"].replace(" rootfstype=", SERIAL + " rootfstype=", 1)
	boot = media(a, wd, entry, image)
	if a.broken_root:
		with root.open("wb") as f:
			f.truncate(160 << 20)
	files = [boot, root, a.firmware]
	before = list(map(digest, files))
	flag = "--boot-iso" if a.loader == "grub-bios" else "--boot-disk"
	cmd = [a.maize, "boot", "--verify", "--firmware", a.firmware, flag, boot, "--root-disk", root,
		"--timeout", "90s" if a.tcg else "25s", "--json"]
	if a.tcg:
		cmd.append("--tcg")
	result = subprocess.run(cmd, stdout=subprocess.PIPE)
	if list(map(digest, files)) != before:
		raise RuntimeError("original media changed")
	print(result.stdout.decode(), flush=True)
	report = json.loads(result.stdout)
	expected = ("stopped", "initramfs", 1) if a.broken_root else ("passed", "guest", 0)
	if a.cryptsetup:
		expected = ("locked", "initramfs", 1)
	if (report["result"], report["stage"], result.returncode) != expected:
		raise RuntimeError("unexpected boot outcome")


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("loader", choices=["grub-bios", "grub-uefi", "systemd-boot", "efi-stub", "extlinux"])
	for name in ["maize", "kernel", "config", "busybox", "firmware", "--grub-dir", "--systemd-boot",
			"--shell", "--mkfs-xfs", "--mkfs-btrfs", "--lvm", "--cryptsetup", "--firecracker", "--setup-kernel", "--extlinux", "--mbr", "--boot-mkfs", "--ldso", "--libc"]:
		parser.add_argument(name, type=lambda p: Path(p).resolve(strict=True))
	parser.add_argument("--boot-xfs", choices=["v4-0", "v4-1", "v5"])
	parser.add_argument("--large-boot-dir", action="store_true")
	parser.add_argument("--broken-root", action="store_true")
	parser.add_argument("--xfs-v4", action="store_true")
	parser.add_argument("--tcg", action="store_true")
	args = parser.parse_args()
	if args.large_boot_dir and not args.boot_xfs:
		parser.error("--large-boot-dir needs --boot-xfs")
	if args.boot_xfs and (args.loader != "extlinux" or not args.boot_mkfs):
		parser.error("--boot-xfs needs extlinux and --boot-mkfs PATH")
	if args.mkfs_btrfs and args.mkfs_xfs:
		parser.error("select only one root filesystem")
	if args.broken_root and args.cryptsetup:
		parser.error("a LUKS prompt precedes any root mount test")
	if (args.mkfs_btrfs or args.lvm or args.cryptsetup) and not (args.firecracker and args.setup_kernel):
		parser.error("storage setup needs --firecracker and --setup-kernel")
	if args.xfs_v4 and not args.mkfs_xfs:
		parser.error("--xfs-v4 requires --mkfs-xfs")
	if args.loader == "extlinux" and not all((args.firecracker, args.setup_kernel, args.extlinux,
			args.mbr, args.ldso, args.libc)):
		parser.error("EXTLINUX needs --firecracker --setup-kernel --extlinux --mbr --ldso --libc")
	if args.loader == "systemd-boot" and not args.systemd_boot:
		parser.error("supply --systemd-boot FILE")
	if args.loader == "efi-stub" and not args.shell:
		parser.error("supply --shell FILE")
	with tempfile.TemporaryDirectory(prefix="maize-firmware-") as folder:
		test(args, Path(folder))
