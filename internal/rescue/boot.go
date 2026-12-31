package rescue

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/airencracken/maize/internal/fileutil"
)

// BootOptions describes the disk path from the outside in. Device always
// identifies the outermost device, even when an encrypted PV contains the LV.
type BootOptions struct {
	CheckOnly                        bool
	RootXFS, BootXFS                 string
	Device, FS, Subvol, LV           string
	BusyBox, Cryptsetup, LVM         string
	Config, Output                   string
	Require                          []string
	Loader, Linux, Initrd, Microcode string
}

type BootTool struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Digest string `json:"sha256"`
	data   []byte
}

type BootPlan struct {
	CheckOnly    bool         `json:"check_only,omitempty"`
	RootXFS      *XFSFormat   `json:"root_xfs,omitempty"`
	BootXFS      *XFSFormat   `json:"boot_xfs,omitempty"`
	Schema       string       `json:"schema"`
	Device       string       `json:"device"`
	FS           string       `json:"filesystem"`
	Subvol       string       `json:"subvolume,omitempty"`
	Encrypted    bool         `json:"luks"`
	LV           string       `json:"logical_volume,omitempty"`
	Tools        []BootTool   `json:"tools"`
	Kernel       *KernelCheck `json:"kernel_check"`
	Loader       string       `json:"loader,omitempty"`
	Entry        string       `json:"entry,omitempty"`
	LoaderRisk   string       `json:"loader_risk,omitempty"`
	LoaderAdvice string       `json:"loader_advice,omitempty"`
	Output       string       `json:"output,omitempty"`
	Created      bool         `json:"created"`
	Bytes        int64        `json:"image_bytes,omitempty"`
}

var (
	deviceName = regexp.MustCompile(`^/dev/(sd[a-z]+[0-9]*|vd[a-z]+[0-9]*|xvd[a-z]+[0-9]*|nvme[0-9]+n[0-9]+(p[0-9]+)?|mmcblk[0-9]+(p[0-9]+)?|dasd[a-z]+[0-9]*|pmem[0-9]+(p[0-9]+)?)$`)
	deviceUUID = regexp.MustCompile(`^UUID=[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)
	subvolume  = regexp.MustCompile(`^[a-zA-Z0-9_.+@/-]+$`)
	volumeName = regexp.MustCompile(`^[a-zA-Z0-9_+][a-zA-Z0-9_+.-]{0,126}$`)
)

func (o BootOptions) validate() error {
	if o.CheckOnly {
		if o.Config == "" {
			return errors.New("supply --kernel-config FILE")
		}
		if o.Output != "" || o.BusyBox != "" || o.Linux != "" || o.Initrd != "" || o.Microcode != "" || o.LVM != "" || o.LV != "" || o.Cryptsetup != "" {
			return errors.New("--check only checks the kernel and filesystems. Omit tool, volume mapping, boot entry, and output arguments")
		}
		switch o.Loader {
		case "", "grub", "extlinux", "efi-stub", "systemd-boot":
		default:
			return errors.New("choose --loader grub, extlinux, systemd-boot, or efi-stub")
		}
	} else if o.Config == "" || o.BusyBox == "" {
		return errors.New("supply --kernel-config FILE and --busybox FILE")
	}
	if !deviceName.MatchString(o.Device) && !deviceUUID.MatchString(o.Device) {
		return errors.New("supply --device /dev/DEVICE or UUID=... for the outer disk or partition")
	}
	if o.Subvol != "" && (o.FS != "btrfs" || !subvolume.MatchString(o.Subvol) || path.Clean("/"+o.Subvol) != "/"+o.Subvol) {
		return errors.New("--subvol requires a relative Btrfs subvolume path without traversal or mount options")
	}
	if o.LVM != "" || o.LV != "" {
		vg, lv, _ := strings.Cut(o.LV, "/")
		if o.Cryptsetup != "" && o.LV == "maize/root" {
			return errors.New("the logical volume and LUKS mapping would both use /dev/mapper/maize-root")
		}
		if o.LVM == "" || !volumeName.MatchString(vg) || !volumeName.MatchString(lv) || len(strings.ReplaceAll(o.LV, "-", "--")) > 127 {
			return errors.New("use --lvm FILE with --lv VG/LV")
		}
	}
	if o.Output != "" {
		if _, err := os.Lstat(o.Output); !os.IsNotExist(err) {
			return fmt.Errorf("choose a new output path, cannot use %q", o.Output)
		}
	}
	return nil
}

func PrepareBoot(ctx context.Context, o BootOptions) (*BootPlan, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	driver := map[string]string{"ext4": "EXT4_FS", "btrfs": "BTRFS_FS", "xfs": "XFS_FS", "f2fs": "F2FS_FS"}[o.FS]
	if driver == "" {
		return nil, errors.New("choose --fs ext4, btrfs, xfs, or f2fs")
	}
	p := &BootPlan{
		Schema: "maize.boot/v1", CheckOnly: o.CheckOnly, Tools: []BootTool{},
		Device: o.Device, FS: o.FS, Subvol: o.Subvol, Encrypted: o.Cryptsetup != "",
		LV: o.LV, Output: o.Output, Loader: o.Loader,
	}
	var entry string
	var err error
	if !o.CheckOnly {
		entry, err = p.loaderEntry(o)
		if err != nil {
			return nil, err
		}
	}
	xfs, err := p.inspectXFS(o)
	if err != nil {
		return nil, err
	}
	required := append([]string{driver, "TMPFS"}, xfs...)
	// Only infer drivers whose device names identify the block layer.
	// The transport, controller, and partition scheme still need review.
	switch {
	case strings.HasPrefix(o.Device, "/dev/vd"):
		required = append(required, "VIRTIO_BLK")
	case strings.HasPrefix(o.Device, "/dev/nvme"):
		required = append(required, "BLK_DEV_NVME")
	case strings.HasPrefix(o.Device, "/dev/sd"):
		required = append(required, "BLK_DEV_SD")
	case strings.HasPrefix(o.Device, "/dev/mmcblk"):
		required = append(required, "MMC_BLOCK")
	case strings.HasPrefix(o.Device, "/dev/xvd"):
		required = append(required, "XEN_BLKDEV_FRONTEND")
	}
	if p.Encrypted || p.LV != "" {
		required = append(required, "BLK_DEV_DM")
	}
	if p.Encrypted {
		required = append(required, "DM_CRYPT", "CRYPTO_AES", "CRYPTO_XTS")
	}
	if o.Loader == "efi-stub" || o.Loader == "systemd-boot" {
		required = append(required, "EFI_STUB")
	}
	p.Kernel, err = CheckKernel(ctx, o.Config, append(required, o.Require...))
	if err != nil {
		return nil, err
	}
	p.checkLoader()
	if o.CheckOnly {
		return p, nil
	}
	if len(p.Kernel.Missing) == 0 {
		p.Entry = entry
	}
	applets := []string{"sh", "mount", "sleep", "switch_root"}
	if p.Encrypted {
		applets = append(applets, "stty")
	}
	if deviceUUID.MatchString(o.Device) {
		applets = append(applets, "findfs")
	}
	var arch *elf.File
	for _, spec := range []struct {
		name, file string
		names      []string
	}{
		{"busybox", o.BusyBox, applets}, {"cryptsetup", o.Cryptsetup, []string{"luksOpen"}}, {"lvm", o.LVM, []string{"lvchange"}},
	} {
		if spec.file == "" {
			continue
		}
		data, err := staticELF(spec.file)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec.name, err)
		}
		f, err := elf.NewFile(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if arch != nil && (arch.Class != f.Class || arch.Data != f.Data || arch.Machine != f.Machine) {
			return nil, fmt.Errorf("%s architecture differs from BusyBox", spec.name)
		}
		arch = f
		if spec.name == "busybox" {
			if err := checkApplets(data, spec.names...); err != nil {
				return nil, err
			}
		} else if !bytes.Contains(data, []byte(spec.names[0]+"\x00")) {
			return nil, fmt.Errorf("cannot identify static %s with %s support", spec.name, spec.names[0])
		}
		p.Tools = append(p.Tools, BootTool{Name: spec.name, Path: spec.file, Digest: digest(data), data: data})
	}
	return p, nil
}

func (p *BootPlan) root() string {
	if p.LV != "" {
		return "/dev/mapper/" + strings.ReplaceAll(strings.ReplaceAll(p.LV, "-", "--"), "/", "-")
	}
	if p.Encrypted {
		return "/dev/mapper/maize-root"
	}
	return p.Device
}

// Only validated literal names reach a loader. Never copy a running kernel's
// command line (it may include secrets), or alter a default boot entry.
func (p *BootPlan) loaderEntry(o BootOptions) (string, error) {
	if o.Loader == "" && o.Linux == "" && o.Initrd == "" && o.Microcode == "" {
		return "", nil
	}
	images := []string{o.Initrd}
	if o.Microcode != "" {
		images = []string{o.Microcode, o.Initrd}
	}
	for _, s := range append(images, o.Linux) {
		if !simplePath.MatchString(s) || path.Clean(s) != s || s == "/" {
			return "", errors.New("use absolute loader-relative --linux and --initrd paths without spaces or traversal")
		}
	}
	if o.Linux == o.Initrd || o.Linux == o.Microcode || o.Microcode == o.Initrd {
		return "", errors.New("use different kernel, initrd, and microcode paths")
	}
	options := "root=" + p.root() + " rootfstype=" + p.FS + " ro"
	if p.Subvol != "" {
		options += " rootflags=subvol=" + p.Subvol
	}
	switch o.Loader {
	case "grub":
		return fmt.Sprintf("menuentry 'Gentoo (Maize)' {\n    linux %s %s\n    initrd %s\n}", o.Linux, options, strings.Join(images, " ")), nil
	case "extlinux":
		return fmt.Sprintf("LABEL maize\n    LINUX %s\n    INITRD %s\n    APPEND %s", o.Linux, strings.Join(images, ","), options), nil
	case "systemd-boot":
		return fmt.Sprintf("title Gentoo (Maize)\nlinux %s\ninitrd %s\noptions %s", o.Linux, strings.Join(images, "\ninitrd "), options), nil
	case "efi-stub":
		if !strings.HasSuffix(strings.ToLower(o.Linux), ".efi") {
			return "", errors.New("use a .efi kernel on the ESP for EFI stub boot")
		}
		return strings.ReplaceAll(o.Linux, "/", "\\") + " " + options + " initrd=" + strings.ReplaceAll(strings.Join(images, " initrd="), "/", "\\"), nil
	default:
		return "", errors.New("choose --loader grub, extlinux, systemd-boot, or efi-stub")
	}
}

// The image has no rescue shell. Bind the device and mount policy at build
// time. Do not evaluate arguments from /proc/cmdline as commands.
func (p *BootPlan) init() string {
	var s strings.Builder
	s.WriteString(`#!/bin/busybox sh
export PATH=/bin HOME=/ TERM=linux
fail() {
	echo "Maize boot stopped. $* Boot the previous entry or a rescue image."
	while :; do /bin/busybox sleep 60; done
}
bb=/bin/busybox
$bb mount -t devtmpfs devtmpfs /dev || fail devtmpfs
$bb mount -t proc proc /proc || fail proc
$bb mount -t sysfs sysfs /sys || fail sysfs
$bb mount -t tmpfs tmpfs /run || fail tmpfs
`)
	fmt.Fprintf(&s, "device='%s'\n", p.Device)
	s.WriteString(`tries=0
while [ ! -b "$device" ]; do
	[ "$tries" -lt 20 ] || fail "Cannot find $device"
	case "$device" in
		UUID=*) resolved=$($bb findfs "$device" 2>/dev/null) && [ -b "$resolved" ] && { device=$resolved; break; } ;;
	esac
	tries=$((tries+1))
	$bb sleep 1
done
`)
	if p.Encrypted {
		s.WriteString(`mode=$($bb stty -g) || fail "Cannot inspect console"
$bb stty -echo || fail "Cannot disable console echo"
echo "Maize unlocking the root device"
cryptsetup open --type luks "$device" maize-root
status=$?
$bb stty "$mode" || fail "Cannot restore console echo"
[ "$status" = 0 ] || fail "LUKS unlock failed"
device=/dev/mapper/maize-root
[ -b "$device" ] || fail "Missing LUKS mapping"
`)
	}
	if p.LV != "" {
		fmt.Fprintf(&s, `cfg='devices { filter = [ "a|^'"$device"'$|", "r|.*|" ] } activation { udev_sync = 0 udev_rules = 0 }'
lvm lvchange --config "$cfg" -ay '%s' || fail "Cannot activate root LV"
device='%s'
`, p.LV, p.root())
	}
	opts := "ro"
	if p.Subvol != "" {
		opts += ",subvol=" + p.Subvol
	}
	fmt.Fprintf(&s, "$bb mount -t %s -o '%s' \"$device\" /newroot || fail \"Cannot mount root\"\n", p.FS, opts)
	s.WriteString(`for dir in run sys proc dev; do
	[ -d "/newroot/$dir" ] && [ ! -L "/newroot/$dir" ] || fail "Missing real directory /$dir"
done
for dir in run sys proc dev; do
	$bb mount --move "/$dir" "/newroot/$dir" || fail "Cannot move /$dir"
done
echo "Maize handing off to /sbin/init"
exec /bin/busybox switch_root /newroot /sbin/init
`)
	return s.String()
}

func (p *BootPlan) Build(ctx context.Context) error {
	if p.CheckOnly || p.Created || p.Output == "" || p.Kernel == nil || len(p.Kernel.Missing) != 0 || len(p.Tools) == 0 {
		return errors.New("need a ready boot plan and a new output path")
	}
	err := fileutil.CreateAtomic(p.Output, func(w io.Writer) error {
		image := countingWriter{Writer: w}
		c := newc{w: &image}
		for _, dir := range []string{"bin", "dev", "proc", "sys", "run", "tmp", "etc", "newroot"} {
			c.entry(dir, 0040755, nil)
		}
		c.entry("dev/console", 0020600, nil)
		for _, tool := range p.Tools {
			if len(tool.data) == 0 {
				return errors.New("boot payload unavailable")
			}
			c.entry("bin/"+tool.Name, 0100755, tool.data)
		}
		c.entry("init", 0100755, []byte(p.init()))
		if err := c.finish(); err != nil {
			return err
		}
		p.Bytes = image.size
		return ctx.Err()
	})
	p.Created = err == nil
	return err
}
