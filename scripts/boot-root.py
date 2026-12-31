"""Exercise maize boot in isolated Firecracker guests with temporary disks only."""
import argparse
import json
import os
from pathlib import Path
import select
import shutil
import subprocess
import tempfile
import time


TEST_UUID = "6d880951-1bad-412c-8da3-50e549ee5ca1"


def guest(a, wd, image, disk, source=None, unlock=False, reject=False, expected=b"ROOT-PASS"):
	drives = [{"drive_id": "root", "path_on_host": "/root.img",
		"is_root_device": False, "is_read_only": False}]
	if source:
		drives.append({"drive_id": "data", "path_on_host": "/data.img",
			"is_root_device": False, "is_read_only": True})
	config = {
		"boot-source": {"kernel_image_path": "/vmlinux", "initrd_path": "/image",
			"boot_args": "console=ttyS0 rdinit=/init reboot=k panic=1 pci=off loglevel=4"},
		"machine-config": {"vcpu_count": 2, "mem_size_mib": 768, "smt": False},
		"drives": drives,
	}
	(wd / "guest.json").write_text(json.dumps(config))
	cmd = ["bwrap", "--unshare-all", "--die-with-parent", "--new-session", "--clearenv",
		"--dev", "/dev", "--dev-bind", "/dev/kvm", "/dev/kvm", "--proc", "/proc",
		"--ro-bind", a.firecracker, "/fc", "--ro-bind", a.kernel, "/vmlinux",
		"--ro-bind", wd / "guest.json", "/guest.json", "--ro-bind", image, "/image",
		"--bind", disk, "/root.img"]
	if source:
		cmd += ["--ro-bind", source, "/data.img"]
	cmd += ["/fc", "--no-api", "--config-file", "/guest.json"]
	with subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as proc:
		log = bytearray()
		answers = 0
		end = time.monotonic() + 70
		try:
			while time.monotonic() < end and select.select([proc.stdout], [], [], 30)[0]:
				part = os.read(proc.stdout.fileno(), 4096)
				if not part:
					break
				log.extend(part)
				print(part.decode(errors="replace"), end="", flush=True)
				if b"disposable-test" in log or b"test-rejected" in log:
					raise RuntimeError("test passphrase was echoed")
				if unlock and log.count(b"assphrase for ") > answers:
					# Let the prompt finish setting terminal attributes.
					time.sleep(0.25)
					proc.stdin.write(b"test-rejected\n" if reject else b"disposable-test\n")
					proc.stdin.flush()
					answers += 1
				if reject and b"Maize boot stopped. LUKS unlock failed" in log:
					if b"ROOT-PASS" in log or b"handing off" in log or answers == 0:
						raise RuntimeError("unexpected handoff")
					print("REJECT-PASS")
					return
				if (not reject and b"Maize boot stopped" in log) or b"FIXTURE-FAIL" in log:
					break
			if reject or expected not in log or b"Firecracker exiting successfully" not in log or proc.wait(timeout=5):
				raise RuntimeError("guest failed to reach " + expected.decode())
		finally:
			if proc.poll() is None:
				proc.kill()


def xfs_root(mkfs, tree, v4):
	# Populate a regular file with mkfs.xfs's prototype syntax. Use only
	# fixed, relative filenames inside the prototype, even if TMPDIR has spaces.
	proto = tree.parent / "xfs.proto"
	proto.write_text("""maize
0 0
d--755 0 0
bin d--755 0 0
	busybox ---755 0 0 bin/busybox
$
sbin d--755 0 0
	init ---755 0 0 sbin/init
$
etc d--755 0 0
	mtab l--777 0 0 /proc/mounts
$
dev d--755 0 0 $
proc d--755 0 0 $
sys d--755 0 0 $
run d--755 0 0 $
$
""")
	features = ["-m", "crc=0,uuid=" + TEST_UUID, "-n", "ftype=1"] if v4 else ["-m", "uuid=" + TEST_UUID]
	subprocess.run([mkfs, "-q", *features, "-p", "../xfs.proto", "../data.img"],
		cwd=tree, check=True)


def rootfs(a, wd):
	tree = wd / "tree"
	for name in ["bin", "sbin", "etc", "run", "dev", "sys", "proc"]:
		(tree / name).mkdir(parents=True)
	(tree / "etc/mtab").symlink_to("/proc/mounts")
	shutil.copyfile(a.busybox, tree / "bin/busybox")
	(tree / "bin/busybox").chmod(0o755)
	init = tree / "sbin/init"
	init.write_text(f"""#!/bin/busybox sh
if [ "$$" = 1 ] && [ -c /dev/console ] && [ -d /sys/block ] && [ -f /proc/mounts ] &&
	/bin/busybox grep -q ' / {a.fs} ro,' /proc/mounts && /bin/busybox grep -q ' /run tmpfs ' /proc/mounts; then
	echo "Read-only {a.fs} root verified"
	if /bin/busybox mount -o remount,rw / && echo maize > /probe &&
		[ "$(/bin/busybox cat /probe)" = maize ] && /bin/busybox rm /probe &&
		/bin/busybox mount -o remount,ro /; then
		echo ROOT-PASS
	else
		echo FIXTURE-FAIL
	fi
else
	echo FIXTURE-FAIL
fi
/bin/busybox reboot -f
""")
	init.chmod(0o755)
	disk = wd / "data.img"
	with disk.open("xb") as f:
		# Modern mkfs.xfs requires a filesystem larger than 300 MiB.
		f.truncate((352 if a.mkfs_xfs else 160) << 20)
	if a.mkfs_xfs:
		xfs_root(a.mkfs_xfs, tree, a.xfs_v4)
	elif a.mkfs_btrfs:
		subprocess.run([a.mkfs_btrfs, "-q", "-U", TEST_UUID, "-r", tree, disk], check=True)
	else:
		subprocess.run(["mke2fs", "-q", "-U", TEST_UUID, "-t", "ext4", "-d", tree, disk], check=True)
	return disk


def prepare(a, wd, disk, source):
	# All block operations run inside the disposable VM. Never open a host
	# block device or pass a key through the production maize interface.
	tools = wd / "stage"
	for name in ["bin", "dev", "run", "etc", "proc", "sys", "mnt", "tmp"]:
		(tools / name).mkdir(parents=True)
	for name in ["busybox", "cryptsetup", "lvm"]:
		if getattr(a, name):
			target = tools / "bin" / name
			shutil.copyfile(getattr(a, name), target)
			target.chmod(0o755)
	setup = """#!/bin/busybox sh
export PATH=/bin
bad() { echo FIXTURE-FAIL; reboot -f; }
/bin/busybox --install -s /bin
mount -t devtmpfs devtmpfs /dev || bad
mount -t proc proc /proc || bad
mount -t sysfs sysfs /sys || bad
mount -t tmpfs tmpfs /run || bad
device=/dev/vda
"""
	if a.cryptsetup:
		setup += f"""echo -n disposable-test | cryptsetup luksFormat --uuid {TEST_UUID} --type luks2 --pbkdf pbkdf2 --iter-time 50 -q /dev/vda - || bad
echo -n disposable-test | cryptsetup open --key-file - /dev/vda outer || bad
device=/dev/mapper/outer
"""
	if a.lvm:
		lv_mib = (source.stat().st_size >> 20) + 16
		setup += """cfg='devices { filter = [ "a|^'"$device"'$|", "r|.*|" ] } activation { udev_sync = 0 udev_rules = 0 }'
lvm vgcreate --config "$cfg" vg-test "$device" || bad
"""
		setup += f"""lvm lvcreate --config "$cfg" -L {lv_mib}M -n lv-root vg-test || bad
device=/dev/mapper/vg--test-lv--root
"""
	setup += """dd if=/dev/vdb of="$device" bs=1M || bad
"""
	if a.mkfs_btrfs:
		# A real subvolume, not a directory named like one.
		subprocess.run(["cc", "-static", "-Os", "-x", "c", "-", "-o", tools / "bin/subvol"], check=True, input=b"""
#include <linux/btrfs.h>
#include <fcntl.h>
#include <sys/ioctl.h>
int main(void) {
	struct btrfs_ioctl_vol_args args = {.name="@root"};
	return ioctl(open("/mnt", O_DIRECTORY), BTRFS_IOC_SUBVOL_CREATE, &args);
}
""")
		setup += """mount -t btrfs "$device" /mnt || bad
subvol || bad
mv /mnt/bin /mnt/sbin /mnt/etc /mnt/run /mnt/dev /mnt/sys /mnt/proc /mnt/@root/ || bad
umount /mnt || bad
"""
	setup += """sync
echo SETUP-PASS
reboot -f
"""
	(tools / "init").write_text(setup)
	(tools / "init").chmod(0o755)
	image = wd / "fixture.cpio"
	names = [str(f.relative_to(tools)) for f in sorted(tools.rglob("*"))]
	with image.open("xb") as archive:
		subprocess.run(["cpio", "-o", "-H", "newc"], input=("\n".join(names)+"\n").encode(), cwd=tools, stdout=archive, check=True)
	guest(a, wd, image, disk, source, expected=b"SETUP-PASS")


def test(a, wd):
	a.fs = "xfs" if a.mkfs_xfs else "btrfs" if a.mkfs_btrfs else "ext4"
	if a.xfs_v4 and not a.mkfs_xfs:
		raise ValueError("--xfs-v4 requires --mkfs-xfs")
	if a.uuid and a.lvm and not a.cryptsetup:
		raise ValueError("test UUID is only assigned to filesystems and LUKS")
	source = disk = rootfs(a, wd)
	image = wd / "boot.cpio"
	cmd = [a.maize, "boot", "--kernel-config", a.config, "--busybox", a.busybox,
		"--device", ("UUID="+TEST_UUID if a.uuid else "/dev/vda"), "--require-built-in", "VIRTIO_BLK", "--output", image,
		"--fs", a.fs]
	if a.mkfs_xfs:
		cmd += ["--root-xfs", source]
	if a.mkfs_btrfs:
		cmd += ["--subvol", "@root"]
	if a.cryptsetup:
		cmd += ["--cryptsetup", a.cryptsetup]
	if a.lvm:
		cmd += ["--lvm", a.lvm, "--lv", "vg-test/lv-root"]
	subprocess.run(cmd, check=True)
	if a.mkfs_btrfs or a.cryptsetup or a.lvm:
		disk = wd / "root.img"
		with disk.open("xb") as f:
			f.truncate(source.stat().st_size + (64 << 20))
		prepare(a, wd, disk, source)
	if a.cryptsetup:
		guest(a, wd, image, disk, unlock=True, reject=True)
	guest(a, wd, image, disk, unlock=bool(a.cryptsetup))


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--xfs-v4", action="store_true", help="create a legacy crc=0,ftype=1 XFS root")
	parser.add_argument("--uuid", action="store_true", help="select outer LUKS or filesystem by UUID")
	fs = parser.add_mutually_exclusive_group()
	for key in ("--mkfs-btrfs", "--mkfs-xfs"):
		fs.add_argument(key, type=lambda p: Path(p).resolve(strict=True))
	for key in ("maize", "firecracker", "kernel", "config", "busybox", "--cryptsetup", "--lvm"):
		parser.add_argument(key, type=lambda p: Path(p).resolve(strict=True))
	with tempfile.TemporaryDirectory(prefix="maize-root-") as folder:
		test(parser.parse_args(), Path(folder))
