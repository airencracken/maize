"""Boot a Maize image without network access, with only a throwaway ext4 disk."""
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


def boot(args, work):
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
	fixture(work)
	cmd = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv", "--dev", "/dev",
		"--dev-bind", "/dev/kvm", "/dev/kvm", "--proc", "/proc",
		"--ro-bind", args.firecracker.resolve(), "/firecracker", "--ro-bind", args.kernel.resolve(), "/vmlinux",
		"--ro-bind", work / "guest.json", "/guest.json", "--ro-bind", args.image.resolve(), "/initramfs",
		"--ro-bind", work / "backup.img", "/backup.img", "--bind", disk, "/target.img", "/firecracker", "--no-api", "--config-file", "/guest.json"]
	with subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as proc:
		def until(mark):
			log = b""
			end = time.monotonic() + 30
			while not re.search(mark, log):
				if time.monotonic() >= end or not select.select([proc.stdout], [], [], 30)[0]:
					raise RuntimeError(f"timeout waiting for {mark!r}")
				part = os.read(proc.stdout.fileno(), 4096)
				if not part:
					raise RuntimeError(f"guest exited before {mark!r}")
				print(part.decode(errors="replace"), end="", flush=True)
				log += part
			return log
		def run(line, expected=0):
			proc.stdin.write((line + "; echo MAIZE:$?\n").encode())
			proc.stdin.flush()
			log = until(rb"MAIZE:[0-9]+[\r\n]")
			if f"MAIZE:{expected}".encode() not in log:
				raise RuntimeError(line)
			return log
		try:
			until(b"after unmounting")
			run("/arise --version")
			run("mount -t ext4 -o ro /dev/vda /mnt")
			run("mkdir /backup && mount -t ext4 -o ro /dev/vdb /backup")
			run("export ROOT=/mnt EPREFIX=/opt/gentoo")
			run("/arise doctor rescue", 1)
			plan = run("/arise --json rescue plan --from-root /backup")
			digest = re.search(rb'"plan_sha256":"([0-9a-f]{64})"', plan)[1].decode()
			run("mount -o remount,rw /mnt")
			run(f"/arise --approve-plan-sha256 {digest} rescue apply --from-root /backup")
			run("/arise doctor rescue")
			run("test ! -e /unexpected && test $(cat /mnt/usr/bin/python3) = decoy")
			run("cmp /mnt/opt/gentoo/usr/bin/python3 /backup/opt/gentoo/usr/bin/python-exec2c")
			run("cmp /mnt/opt/gentoo/usr/bin/cat /backup/opt/gentoo/usr/bin/cat")
			run("umount /backup")
			run("umount /mnt")
			proc.stdin.write(b"reboot -f\n")
			proc.stdin.flush()
			until(b"Firecracker exiting successfully")
			if proc.wait(timeout=10):
				raise RuntimeError("guest shutdown failed")
		finally:
			if proc.poll() is None:
				proc.kill()


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	for name in ("firecracker", "kernel", "image"):
		parser.add_argument(name, type=Path)
	with tempfile.TemporaryDirectory(prefix="maize-boot-") as folder:
		boot(parser.parse_args(), Path(folder))
