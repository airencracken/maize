"""Make a private, boot-test-only stage4 fixture from a trusted Gentoo OpenRC stage3."""
import argparse
import hashlib
import io
import os
from pathlib import Path
import tarfile

files = {
	"etc/inittab": b"id:3:initdefault:\nsi::sysinit:/bin/sh /etc/rehearse\n",
	"etc/hostname": b"maize-lab\n",
	"var/lib/portage/world": b"sys-apps/coreutils\n",
	"etc/rehearse": b"""#!/bin/sh
exec >/dev/ttyS0 2>&1
echo "Checking restored Gentoo system"
test "$(cat /etc/hostname)" = maize-lab || exit 1
test "$(cat /var/lib/portage/world)" = sys-apps/coreutils || exit 1
test -f /trial-marker && test ! -f /home/separate-volume || exit 1
test -e /var/db/pkg/sys-apps/coreutils-*/CONTENTS || exit 1
/usr/bin/python3 -c 'print("Python works")' && echo ROOT-PASS
""",
}


def generate(args):
	if not args.stage3.is_file():
		raise ValueError("expected a regular stage3 archive")
	with args.stage3.open("rb") as source:
		if hashlib.file_digest(source, "sha512").hexdigest() != args.sha512.lower():
			raise ValueError("stage3 SHA-512 mismatch")
		source.seek(0)
		with tarfile.open(fileobj=source, mode="r|xz") as orig, tarfile.open(args.output, "x") as dst:
			for entry in orig:
				if entry.name.removeprefix("./") in files:
					continue
				dst.addfile(entry, orig.extractfile(entry) if entry.isfile() else None)
			for path, data in files.items():
				header = tarfile.TarInfo(path)
				header.size = len(data)
				dst.addfile(header, io.BytesIO(data))
	with args.output.open("rb") as archive:
		print(hashlib.file_digest(archive, "sha512").hexdigest())


if __name__ == "__main__":
	os.umask(0o077)
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("stage3", type=Path)
	parser.add_argument("--sha512", required=True)
	parser.add_argument("output", type=Path)
	generate(parser.parse_args())
