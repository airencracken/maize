"""Rehearse snapshot recovery on generated QEMU disks. Use trusted lab fixtures only."""
import argparse
import json
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import tempfile

rescue = runpy.run_path(str(Path(__file__).with_name("boot-rescue.py")))
firmware = runpy.run_path(str(Path(__file__).with_name("boot-firmware.py")))


def btrfs(run):
	run("mount -t btrfs -o subvolid=5 /dev/vda /mnt")
	run("btrfs subvolume create /mnt/@live")
	run("tar -xf /dev/vdb -C /mnt/@live", timeout=600)
	run("rmdir /mnt/@live/home")
	run("btrfs subvolume create /mnt/@live/home")
	run("echo preserved > /mnt/@live/home/separate-volume")
	run("btrfs subvolume snapshot -r /mnt/@live /mnt/@saved")
	run("btrfs subvolume snapshot -r /mnt/@live/home /mnt/@home")
	run("test ! -e /mnt/@saved/home/separate-volume && test -f /mnt/@home/separate-volume")
	run("touch /mnt/@saved/no", 1)
	run("mv /mnt/@live/usr/bin/cat /mnt/@live/usr/bin/cat.broken")
	run("export ROOT=/mnt/@live PORTAGE_CONFIGROOT=/mnt/@live")
	plan = run("/arise --json rescue tools --from-root /mnt/@saved cat")
	doc = json.loads(next(line for line in plan.splitlines() if line.startswith(b'{"')))
	digest = doc.get("plan_sha256", "")
	if not re.fullmatch("[0-9a-f]{64}", digest) or [item["path"] for item in doc["actions"]] != ["/usr/bin/cat"]:
		raise RuntimeError("unexpected repair proposal")
	run(f"/arise --approve-plan-sha256 {digest} rescue tools --from-root /mnt/@saved --fix cat")
	run("cmp /mnt/@live/usr/bin/cat /mnt/@saved/usr/bin/cat")
	run("btrfs subvolume snapshot /mnt/@live /mnt/@trial")
	run("touch /mnt/@trial/trial-marker")
	run("test ! -e /mnt/@saved/trial-marker && test ! -e /mnt/@live/trial-marker")
	run("btrfs subvolume list -p -u -q /mnt")
	run("sync && umount /mnt")


def lvm(run, thin):
	run("lvm vgcreate vg /dev/vda")
	if thin:
		run("lvm lvcreate --type thin-pool -L 256M -n pool vg")
		run("lvm lvcreate -V 80M -T vg/pool -n root")
	else:
		run("lvm lvcreate -L 80M -n root vg")
	run("dd if=/dev/vdb of=/dev/mapper/vg-root bs=1M")
	if thin:
		run("lvm lvcreate -s -n saved vg/root")
		run("lvm lvchange -ay -K vg/saved")
	else:
		run("lvm lvcreate -s -L 32M -n saved vg/root")
	run("mount -t ext4 /dev/mapper/vg-root /mnt")
	run("echo changed > /mnt/opt/gentoo/usr/bin/cat && sync")
	run("mkdir /backup && mount -t ext4 -o ro,noload /dev/mapper/vg-saved /backup")
	run("cmp /mnt/opt/gentoo/usr/bin/cat /backup/opt/gentoo/usr/bin/cat", 1)
	run("grep -q unexpected /backup/opt/gentoo/usr/bin/cat")
	run("lvm lvs --reportformat json -o vg_name,lv_name,lv_attr,origin,pool_lv,data_percent,metadata_percent")
	run("umount /backup && umount /mnt")
	run("lvm vgchange -an vg")


def rehearse(a, wd):
	disk = wd / "target.img"
	if a.mode in ("lvm", "thin"):
		rescue["fixture"](wd)
		disk.rename(wd / "unused.img")
		with disk.open("xb") as f:
			f.truncate(512 << 20)
		rescue["run_guest"](a, wd, rescue["qemu"](a, wd), lambda run: lvm(run, a.mode == "thin"))
		return
	if not a.archive.is_file() or not re.fullmatch("[a-fA-F0-9]{128}", a.sha512):
		raise ValueError("expected a regular test archive and its SHA-512")
	backup = wd / "backup.img"
	shutil.copyfile(a.archive, backup)
	check = json.loads(subprocess.check_output([a.stageplan.resolve(), "--json", "--sha512", a.sha512, backup]))
	if check["blocked"] or not check["digest_matched"] or not check["inventory"]["package_records"]:
		raise RuntimeError("archive review failed")
	with disk.open("xb") as f:
		f.truncate(4 << 30)
	subprocess.run([a.mkfs_btrfs.resolve(), "-q", disk], check=True)
	rescue["run_guest"](a, wd, rescue["qemu"](a, wd), btrfs)
	image = wd / "init.cpio"
	plan = json.loads(subprocess.check_output([a.maize.resolve(), "boot", "--busybox", a.busybox,
		"--kernel-config", a.config, "--fs", "btrfs", "--subvol", "@trial", "--device", "/dev/vda",
		"--loader", "grub", "--linux", "/kernel.efi", "--initrd", "/init.cpio", "--output", image, "--json"]))
	entry = plan["entry"].replace(" rootfstype=", firmware["SERIAL"] + " rootfstype=", 1)
	iso = firmware["media"](a, wd, entry, image)
	subprocess.run([a.maize.resolve(), "boot", "--verify", "--boot-iso", iso, "--root-disk", disk,
		"--firmware", a.bios, "--tcg", "--timeout", "90s", "--json"], check=True)


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.set_defaults(tcg=True, luks_lvm=False, loader="grub-bios")
	for name in ("vmm", "kernel", "image", "bios"):
		parser.add_argument("--" + name, type=Path, required=True)
	modes = parser.add_subparsers(dest="mode", required=True)
	modes.add_parser("lvm")
	modes.add_parser("thin")
	stage = modes.add_parser("btrfs")
	for name in ("archive", "stageplan", "maize", "busybox", "config", "mkfs-btrfs"):
		stage.add_argument("--" + name, type=Path, required=True)
	stage.add_argument("--grub-dir", type=Path)
	stage.add_argument("--sha512", required=True)
	args = parser.parse_args()
	with tempfile.TemporaryDirectory(prefix="maize-snapshots-") as folder:
		rehearse(args, Path(folder))
