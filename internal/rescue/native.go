package rescue

import (
	"bytes"
	"debug/elf"
	"errors"
	"io"
)

// Check the input without invoking it. Applet names are a sanity check, not
// proof of provenance. The operator must trust both supplied executables.
func busyBox(name string, arise []byte) ([]byte, error) {
	data, err := staticELF(name)
	if err != nil {
		return nil, err
	}
	a, err := elf.NewFile(bytes.NewReader(arise))
	if err != nil {
		return nil, err
	}
	b, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if a.Machine != b.Machine || a.Class != b.Class || a.Data != b.Data {
		return nil, errors.New("architecture differs from Arise")
	}
	return data, checkApplets(data, "sh", "mount", "sleep")
}

func checkApplets(data []byte, applets ...string) error {
	if !bytes.Contains(data, []byte("BusyBox v")) {
		return errors.New("expected a static BusyBox executable")
	}
	for _, applet := range applets {
		if !bytes.Contains(data, []byte("\x00"+applet+"\x00")) {
			return errors.New("could not find required BusyBox applet " + applet)
		}
	}
	return nil
}

func (p *Plan) nativeImage(w io.Writer) error {
	c := newc{w: w}
	for _, dir := range []string{"bin", "dev", "proc", "sys", "run", "tmp", "mnt", "root", "etc"} {
		c.entry(dir, 0040755, nil)
	}
	c.entry("dev/console", 0020600, nil)
	c.entry("bin/busybox", 0100755, p.shell)
	for _, tool := range p.StorageTools {
		if len(tool.data) == 0 || (tool.Name != "cryptsetup" && tool.Name != "lvm" && tool.Name != "btrfs") {
			return errors.New("invalid rescue storage payload")
		}
		if tool.Name == "lvm" {
			// No udev daemon is running. Have LVM create its own nodes
			// instead of waiting for events that will never arrive.
			c.entry("etc/lvm", 0040755, nil)
			c.entry("etc/lvm/lvm.conf", 0100644, []byte("activation { udev_sync = 0 udev_rules = 0 }\n"))
		}
		c.entry("bin/"+tool.Name, 0100755, tool.data)
	}
	c.entry("init", 0100755, []byte(initScript))
	c.entry("arise", 0100755, p.payload)
	return c.finish()
}

// Use explicit BusyBox calls until the applet symlinks exist. Never fall
// through to a target init or interpret a command from the kernel arguments.
const initScript = `#!/bin/busybox sh
export PATH=/bin:/ HOME=/root TERM=linux
/bin/busybox mount -t devtmpfs devtmpfs /dev || echo "Cannot mount devtmpfs. Device nodes may be missing."
/bin/busybox mount -t proc proc /proc || echo "Cannot mount proc."
/bin/busybox mount -t sysfs sysfs /sys || echo "Cannot mount sysfs."
/bin/busybox --install -s /bin || echo "Call applets with /bin/busybox."
echo "Maize rescue shell. No target mounted."
if [ -x /bin/cryptsetup ]; then
	echo "LUKS available. Identify the device before using cryptsetup open --readonly DEVICE rescue."
fi
if [ -x /bin/btrfs ]; then
	echo "Btrfs available. Inspect the top level with mount -t btrfs -o ro,nologreplay,subvolid=5 DEVICE /mnt"
	echo "List subvolumes with btrfs subvolume list -p -u -q /mnt. Nested subvolumes need separate snapshots."
fi
if [ -x /bin/lvm ]; then
	echo "LVM available. Inspect volumes with lvm lvs before activating the intended LV."
fi
echo "Inspect /proc/partitions, mount the intended system read-only at /mnt, then run"
echo "  ROOT=/mnt /arise doctor rescue"
echo "For Gentoo Prefix also set EPREFIX to its path inside /mnt."
echo "Use reboot -f or poweroff -f after unmounting your filesystems."
while :; do
	if [ -x /bin/setsid ] && [ -x /bin/cttyhack ]; then
		setsid cttyhack sh -i || /bin/busybox sh -i
	else
		/bin/busybox sh -i
	fi
	/bin/busybox sleep 1
done
`
