"""Compare Syslinux shortform directory lookup against real, temporary XFS images.

Run unprivileged. This compiles and executes code from a trusted Syslinux
source directory. It never installs a bootloader or mounts a filesystem.
"""
import argparse
from pathlib import Path
import subprocess
import tempfile


def part(text, start, stop):
	i = text.index(start)
	return text[i:text.index(stop, i)]


def compile_lookup(source, wd):
	# Keep the original lookup through inode number extraction. Replace
	# allocation and the subsequent disk read with reporting that number.
	src = source / "core/fs/xfs"
	h = (src / "xfs.h").read_text()
	code = """
#include <stdint.h>
#include <stdbool.h>
#include <string.h>
#include <stdio.h>
#include <endian.h>
typedef uint64_t block_t;
#define be64_to_cpu be64toh
#define be32_to_cpu be32toh
#define XFS_DATA_FORK 0
#include "xfs_types.h"
#include "xfs_ag.h"
#include "xfs_sb.h"
"""
	code += part(h, "#define XFS_GET_DIR_INO4", "#define XFS_FSB_TO_AGNO")
	code += part(h, "typedef struct xfs_timestamp {", "/*\n * DIR2 Data block structures.")
	code += part((src / "xfs_dir2.h").read_text(), "static inline int xfs_dir2_entry_name_cmp", "#endif")
	code += """
struct inode { struct fs_info *fs; };
#define xfs_debug(...)
#define xfs_new_inode(fs) NULL
"""
	code += part((src / "xfs_dir2.c").read_text(), "struct inode *xfs_dir2_local_find_entry",
		"    ncore = xfs_dinode_get_core(fs, ino);")
	code += """
	printf("%llu\\n", (unsigned long long)ino);
	return NULL;
}
int main(void) {
	uint8_t data[512] = {0};
	struct inode parent = {0};
	if (fread(data, 1, sizeof(data), stdin) < 256) return 1;
	xfs_dir2_local_find_entry("kernel", &parent, (xfs_dinode_t *)data);
	return 0;
}
"""
	(wd / "lookup.c").write_text(code)
	subprocess.run(["cc", "-I", src, "lookup.c", "-o", "lookup"], cwd=wd, check=True)


def number(data):
	return int.from_bytes(data, "big")


def check(mkfs, wd, version, ftype):
	image = wd / f"v{version}-{ftype}.img"
	with image.open("xb") as f:
		f.truncate(352 << 20)
	subprocess.run([mkfs, "-q", "-m", f"crc={version-4}", "-n", f"ftype={ftype}",
		"-p", "proto", image.name], cwd=wd, check=True)
	with image.open("rb") as f:
		sb = f.read(512)
		shift = sb[124] + sb[123]
		size = number(sb[104:106])

		def inode(ino):
			ag, local = divmod(ino, 1 << shift)
			f.seek(ag * number(sb[84:88]) * number(sb[4:8]) + local * size)
			return f.read(size)

		root = inode(number(sb[56:64]))
		if size not in (256, 512) or root[:2] != b"IN" or root[5] != 1:
			raise ValueError("expected a shortform directory")
		sf = root[176 if root[4] == 3 else 100:]
		if sf[:3] != bytes([1, 0, 0]) or sf[6] != 6 or sf[9:15] != b"kernel":
			raise ValueError("expected one short name with a 32-bit inode number")
		expected = number(sf[15+ftype:19+ftype])
		child = inode(expected)
		if child[:2] != b"IN" or number(child[56:64]) != (wd / "sample").stat().st_size:
			raise ValueError("expected inode does not contain the fixture file")
	got = int(subprocess.check_output([wd / "lookup"], input=root))
	print(f"XFS v{version} ftype={ftype}  expected inode {expected}  Syslinux read {got}")
	return expected == got


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("syslinux", type=Path)
	parser.add_argument("mkfs_xfs", type=Path)
	args = parser.parse_args()
	with tempfile.TemporaryDirectory(prefix="maize-lookup-") as folder:
		wd = Path(folder)
		compile_lookup(args.syslinux.resolve(strict=True), wd)
		(wd / "proto").write_text("maize\n0 0\nd--755 0 0\nkernel ---755 0 0 sample\n$\n")
		(wd / "sample").write_text("example\n")
		results = [check(args.mkfs_xfs.resolve(strict=True), wd, v, t) for v, t in [(4, 0), (4, 1), (5, 1)]]
		raise SystemExit(0 if all(results) else 1)
