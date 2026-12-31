"""Boot a Maize image without network access, with throwaway disks."""
import argparse
import hashlib
import json
import re
import os
from pathlib import Path
import select
import subprocess
import tempfile
import time


def fixture(work):
	# Broken target, trusted same-offset donor, and an unrelated native binary.
	target = work / "broken"
	backup = work / "backup"
	for root in (target, backup):
		(root / "opt/gentoo/usr/bin").mkdir(parents=True)
	(target / "usr/bin").mkdir(parents=True)
	(target / "usr/bin/python3").write_text("decoy")
	for cpv, name in (("dev-lang/python-exec-2", "python-exec2c"), ("sys-apps/coreutils-9", "cat")):
		program = backup / "opt/gentoo/usr/bin" / name
		program.write_text("#!/bin/sh\necho ran > /unexpected\nexit 3\n")
		program.chmod(0o755)
		digest = hashlib.md5(program.read_bytes(), usedforsecurity=False).hexdigest()
		contents = f"obj /opt/gentoo/usr/bin/{name} {digest} 1\n"
		if name == "python-exec2c":
			contents += "sym /opt/gentoo/usr/bin/python3 -> python-exec2c 2\n"
		record = target / "opt/gentoo/var/db/pkg" / cpv
		record.mkdir(parents=True)
		for key, data in dict(SLOT="0", EAPI="8", repository="gentoo", EPREFIX="/opt/gentoo", CONTENTS=contents).items():
			(record / key).write_text(data)
	for name, source in (("target.img", target), ("backup.img", backup)):
		image = work / name
		with image.open("xb") as f:
			f.truncate(64 << 20)
		subprocess.run(["mke2fs", "-q", "-t", "ext4", "-d", source, image], check=True)


def firecracker(args, work):
	config = {
		"boot-source": {"kernel_image_path": "/vmlinux", "initrd_path": "/initramfs",
						"boot_args": "console=ttyS0 rdinit=/init reboot=k panic=1 pci=off loglevel=4"},
		"machine-config": {"vcpu_count": 1, "mem_size_mib": 512, "smt": False},
		"drives": [{"drive_id": "target", "path_on_host": "/target.img",
					"is_root_device": False, "is_read_only": False},
			{"drive_id": "backup", "path_on_host": "/backup.img", "is_root_device": False, "is_read_only": True}],
	}
	(work / "guest.json").write_text(json.dumps(config))
	disk = work / "target.img"
	cmd = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv", "--dev", "/dev",
		"--dev-bind", "/dev/kvm", "/dev/kvm", "--proc", "/proc",
		"--ro-bind", args.vmm.resolve(), "/firecracker", "--ro-bind", args.kernel.resolve(), "/vmlinux",
		"--ro-bind", work / "guest.json", "/guest.json", "--ro-bind", args.image.resolve(), "/initramfs",
		"--ro-bind", work / "backup.img", "/backup.img", "--bind", disk, "/target.img", "/firecracker", "--no-api", "--config-file", "/guest.json"]
	return cmd


def qemu(args, work):
	# Only generated disk images are visible to the guest. Keep user paths
	# out of the QEMU drive option parser.
	cmd = [args.vmm.resolve(), "-nodefaults", "-no-user-config", "-no-reboot",
		"-display", "none", "-serial", "stdio", "-monitor", "none", "-nic", "none",
		"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny",
		"-machine", "pc", "-cpu", "max", "-accel", "tcg", "-m", "768",
		"-kernel", args.kernel.resolve(), "-initrd", args.image.resolve(),
		"-append", "console=ttyS0,115200 rdinit=/init reboot=k panic=1 loglevel=4"]
	if args.bios:
		cmd.extend(["-bios", args.bios.resolve()])
	drives = ["target.img", "backup.img"]
	if args.luks_lvm:
		(work / "target.img").rename(work / "seed.img")
		with (work / "target.img").open("xb") as disk:
			disk.truncate(160 << 20)
		drives.append("seed.img")
	for i, name in enumerate(drives):
		access = "readonly=on" if i else "readonly=off"
		cmd.extend(["-drive", f"file={name},format=raw,if=virtio,{access}"])
	return cmd


def encrypted_target(run):
	# Disposable fixture key. Create the stack entirely in the guest, then
	# tear it down so recovery starts with a locked volume.
	run("test -b /dev/vdc && test ! -e /dev/mapper/outer")
	run("echo -n disposable-test | cryptsetup luksFormat --type luks2 --pbkdf pbkdf2 --iter-time 50 -q /dev/vda -")
	unlock = "echo -n disposable-test | cryptsetup open --key-file - /dev/vda outer"
	run(unlock)
	run("""cfg='devices { filter = [ "a|^/dev/mapper/outer$|", "r|.*|" ] } activation { udev_sync = 0 udev_rules = 0 }'""")
	run('lvm vgcreate --config "$cfg" vg /dev/mapper/outer')
	run('lvm lvcreate --config "$cfg" -L 80M -n root vg')
	run("dd if=/dev/vdc of=/dev/mapper/vg-root bs=1M")
	close_target(run)
	run("test ! -e /dev/mapper/vg-root && test ! -e /dev/mapper/outer")
	run(unlock.replace("disposable-test", "wrong-key"), 2)
	run("test ! -e /dev/mapper/outer")
	# Use only the image's LVM defaults for recovery. Prove a read-only
	# diagnosis works before opening the disposable stack for repair.
	run(unlock.replace("open ", "open --readonly "))
	run("lvm lvs")
	run("lvm lvchange -ay vg/root")
	run("mount -t ext4 -o ro,noload /dev/mapper/vg-root /mnt")
	run("ROOT=/mnt EPREFIX=/opt/gentoo /arise doctor rescue", 1)
	run("umount /mnt")
	close_target(run)
	run(unlock)
	run("lvm lvchange -ay vg/root")
	return "/dev/mapper/vg-root"


def close_target(run):
	run("lvm lvchange -an vg/root")
	run("cryptsetup close outer")


def boot(args, work):
	fixture(work)
	cmd = qemu(args, work) if args.tcg else firecracker(args, work)
	def repair(run):
		device = encrypted_target(run) if args.luks_lvm else "/dev/vda"
		run(f"mount -t ext4 -o ro {device} /mnt")
		run("mkdir /backup && mount -t ext4 -o ro /dev/vdb /backup")
		run("export ROOT=/mnt EPREFIX=/opt/gentoo")
		run("/arise doctor rescue", 1)
		if args.luks_lvm:
			diagnosis = run("/arise --json doctor rescue", 1)
			report = json.loads(next(line for line in diagnosis.splitlines() if line.startswith(b'{"schema":')))
			if len(report["findings"]) != 3 or any(f["next_check"] != "arise rescue plan" for f in report["findings"]):
				raise RuntimeError("expected three repairable paths")
		plan = run("/arise --json rescue plan --from-root /backup")
		proposal = json.loads(next(line for line in plan.splitlines() if line.startswith(b'{"schema":')))
		digest = proposal.get("plan_sha256", "")
		paths = {item["path"] for item in proposal["actions"]}
		if not re.fullmatch("[0-9a-f]{64}", digest) or paths != {"/usr/bin/python-exec2c", "/usr/bin/python3", "/usr/bin/cat"}:
			raise RuntimeError("unexpected Prefix repair plan")
		run("mount -o remount,rw /mnt")
		apply = f"/arise --approve-plan-sha256 {digest} rescue apply --from-root /backup"
		if args.luks_lvm:
			run("mount -o bind /mnt/opt/gentoo/usr/bin /mnt/opt/gentoo/usr/bin")
			rejected = run(apply, 1)
			if b"preview again" not in rejected:
				raise RuntimeError("unexpected failure after mount change")
			run("test ! -e /mnt/opt/gentoo/usr/bin/cat")
			run("umount /mnt/opt/gentoo/usr/bin")
		run(apply)
		run("/arise doctor rescue")
		run("test ! -e /unexpected && test $(cat /mnt/usr/bin/python3) = decoy")
		run("cmp /mnt/opt/gentoo/usr/bin/python3 /backup/opt/gentoo/usr/bin/python-exec2c")
		run("cmp /mnt/opt/gentoo/usr/bin/cat /backup/opt/gentoo/usr/bin/cat")
		run("umount /backup")
		run("umount /mnt")
		if args.luks_lvm:
			close_target(run)
	run_guest(args, work, cmd, repair)


def run_guest(args, work, cmd, exercise):
	with subprocess.Popen(cmd, cwd=work, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as proc:
		def until(mark, timeout=None):
			log = b""
			end = time.monotonic() + (timeout or (90 if args.tcg else 30))
			while not re.search(mark, log):
				if time.monotonic() >= end or not select.select([proc.stdout], [], [], max(0, end - time.monotonic()))[0]:
					raise RuntimeError(f"timeout waiting for {mark!r}")
				part = os.read(proc.stdout.fileno(), 4096)
				if not part:
					raise RuntimeError(f"guest exited before {mark!r}")
				print(part.decode(errors="replace"), end="", flush=True)
				log += part
			return log
		def run(line, expected=0, timeout=None):
			proc.stdin.write((line + "; echo MAIZE:$?\n").encode())
			proc.stdin.flush()
			log = until(rb"MAIZE:[0-9]+[\r\n]", timeout)
			if int(re.search(rb"MAIZE:([0-9]+)[\r\n]", log)[1]) != expected:
				raise RuntimeError(line)
			return log
		try:
			until(b"after unmounting")
			run("/arise --version")
			exercise(run)
			proc.stdin.write(b"reboot -f\n")
			proc.stdin.flush()
			if not args.tcg:
				until(b"Firecracker exiting successfully")
			if proc.wait(timeout=10):
				raise RuntimeError("guest shutdown failed")
		finally:
			if proc.poll() is None:
				proc.kill()


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--tcg", action="store_true", help="use QEMU software emulation instead of Firecracker")
	parser.add_argument("--bios", type=Path, help="optional SeaBIOS ROM for QEMU")
	parser.add_argument("--luks-lvm", action="store_true", help="test recovery from LVM inside LUKS2 with QEMU")
	for name in ("vmm", "kernel", "image"):
		parser.add_argument(name, type=Path)
	args = parser.parse_args()
	if (args.bios or args.luks_lvm) and not args.tcg:
		parser.error("--bios and --luks-lvm require --tcg")
	with tempfile.TemporaryDirectory(prefix="maize-boot-") as folder:
		boot(args, Path(folder))
