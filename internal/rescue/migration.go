// SPDX-License-Identifier: GPL-3.0-only
package rescue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode"
)

// MigrationOptions names evidence explicitly. An installer's live cmdline
// need not describe the system being migrated.
type MigrationOptions struct {
	From, Cmdline, KernelConfig     string
	Configs                         []string
	Device, FS, LV, Subvol, Storage string
}

type Migration struct {
	Schema    string       `json:"schema"`
	From      string       `json:"from"`
	ReadOnly  bool         `json:"read_only"`
	Root      string       `json:"root,omitempty"`
	Device    string       `json:"outer_device,omitempty"`
	FS        string       `json:"filesystem,omitempty"`
	Encrypted bool         `json:"luks"`
	LV        string       `json:"logical_volume,omitempty"`
	Subvol    string       `json:"subvolume,omitempty"`
	Drivers   []string     `json:"drivers_to_review,omitempty"`
	Required  []string     `json:"required_builtins,omitempty"`
	Suggested []string     `json:"suggested_kconfig,omitempty"`
	Kernel    *KernelCheck `json:"kernel_check,omitempty"`
	Review    []string     `json:"review"`
	Blockers  []string     `json:"blockers"`
	Boot      []string     `json:"boot_template_argv,omitempty"`
	Stage     []string     `json:"stage_template_argv,omitempty"`
}

type evidence struct {
	*Migration
	lvm, cryptHint, lvmHint bool
	cryptDevice, realRoot   string
}

func addUnique(dst *[]string, s string) {
	if !slices.Contains(*dst, s) {
		*dst = append(*dst, s)
	}
}
func (e *evidence) block(s string) { addUnique(&e.Blockers, s) }
func (e *evidence) note(s string)  { addUnique(&e.Review, s) }
func (e *evidence) set(dst *string, value, label string) {
	if value == "" || *dst != "" && *dst != value {
		e.block("Missing or conflicting " + label + ". Select one boot entry and verify its storage stack.")
		return
	}
	*dst = value
}

func readEvidence(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("migration inputs must be regular files")
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit || strings.IndexByte(string(data), 0) >= 0 {
		return "", errors.New("expected a text file of at most 1 MiB")
	}
	return string(data), nil
}

var (
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z_0-9]*)(\+?=)(.*)$`)
	driverWord = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}$`)
	rootLV     = regexp.MustCompile(`^/dev/[A-Za-z0-9_+][A-Za-z0-9_+.-]*/[A-Za-z0-9_+][A-Za-z0-9_+.-]*$`)
)

// Accept one literal shell assignment per line. Reject interpolation,
// concatenation, continuations, and commands. Never print unparsed values.
func literal(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	q := s[0]
	if q == '\'' || q == '"' {
		end := strings.IndexByte(s[1:], q)
		if end < 0 {
			return "", false
		}
		tail := strings.TrimSpace(s[end+2:])
		if tail != "" && !strings.HasPrefix(tail, "#") {
			return "", false
		}
		s = s[1 : end+1]
	} else {
		if i := strings.IndexAny(s, " \t"); i >= 0 {
			if !strings.HasPrefix(strings.TrimSpace(s[i:]), "#") {
				return "", false
			}
			s = s[:i]
		}
	}
	return s, !strings.ContainsAny(s, "$\x60\\;|&<>()\"'\r")
}

func (e *evidence) config(data string, index int, vars map[string]string) {
	for n, line := range strings.Split(data, "\n") {
		if n >= 4096 {
			e.block("Limit each generator file to 4096 lines.")
			return
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := assignment.FindStringSubmatch(line)
		if m != nil && e.From == "genkernel" && slices.Contains([]string{"GK_SHARE", "CACHE_DIR", "DISTDIR", "LOGFILE", "LOGLEVEL", "NOCOLOR", "DEFAULT_KERNEL_SOURCE"}, m[1]) {
			continue
		}
		if m != nil {
			value, ok := literal(m[3])
			if ok {
				if len(value) > 65536 || m[2] == "+=" && len(vars[m[1]])+len(value) > 65536 {
					e.block("A generator setting exceeds 64 KiB.")
					return
				}
				if m[2] == "+=" {
					value = vars[m[1]] + value
				}
				vars[m[1]] = value
				continue
			}
		}
		e.block(fmt.Sprintf("Config %d line %d needs manual review. Supply only literal settings.", index, n+1))
		if len(e.Blockers) > 24 {
			return
		}
	}
}

func enabled(value string) bool {
	switch strings.ToLower(value) {
	case "yes", "y", "true", "1", "on":
		return true
	}
	return false
}

func (e *evidence) settings(vars map[string]string) {
	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		v := vars[key]
		if v == "" {
			continue
		}
		switch {
		case e.From == "dracut" && key == "kernel_cmdline":
			e.cmdline(v)
		case e.From == "genkernel" && key == "REAL_ROOT":
			e.set(&e.realRoot, v, "real root")
		case e.From == "genkernel" && key == "LUKS":
			e.cryptHint = enabled(v)
		case e.From == "genkernel" && key == "LVM":
			e.lvmHint = enabled(v)
		case e.From == "dracut" && (key == "add_dracutmodules" || key == "force_add_dracutmodules" || key == "dracutmodules"):
			for _, mod := range strings.Fields(v) {
				switch mod {
				case "crypt":
					e.cryptHint = true
				case "lvm":
					e.lvmHint = true
				case "mdraid", "dmraid", "multipath", "iscsi", "nfs", "zfs", "clevis", "tpm2-tss":
					e.block("Review additional storage and unlock modules before migrating.")
				default:
					e.note("Review additional dracut modules and their early boot tasks.")
				}
			}
		case e.From == "dracut" && slices.Contains([]string{"add_drivers", "force_drivers", "drivers"}, key) ||
			e.From == "genkernel" && (strings.HasPrefix(key, "MODULES_") || strings.HasPrefix(key, "AMODULES_")):
			for _, name := range strings.Fields(v) {
				if !driverWord.MatchString(name) || len(e.Drivers) >= 256 {
					e.note("Review additional driver settings manually.")
					continue
				}
				addUnique(&e.Drivers, name)
			}
		case key == "hostonly" && enabled(v):
			e.note("Host-only images may include drivers and firmware discovered at build time. Compare the installed image.")
		case slices.Contains([]string{"MDADM", "DMRAID", "ISCSI", "MULTIPATH", "ZFS"}, key) && enabled(v):
			e.block("An additional storage layer is enabled. Verify the root chain separately.")
		default:
			e.note("Other configuration settings were left out. Check hooks, firmware, keymaps, and extra files separately.")
		}
	}
	slices.Sort(e.Drivers)
}

func (e *evidence) cmdline(s string) {
	// Quoting can make an apparent root= argument part of another value.
	// A double dash sends the remaining words to init.
	if strings.ContainsAny(s, "\"'\\") {
		e.block("Quoted or escaped command line. Supply the verified literal storage arguments separately.")
		return
	}
	for _, word := range strings.Fields(s) {
		if word == "--" {
			e.note("Review arguments passed directly to init. They are omitted from the preview.")
			break
		}
		key, v, _ := strings.Cut(word, "=")
		switch key {
		case "root":
			e.set(&e.Root, v, "root")
		case "real_root":
			e.set(&e.realRoot, v, "real root")
		case "rootfstype", "rootfs":
			e.set(&e.FS, v, "filesystem type")
		case "rootflags", "real_rootflags":
			for _, arg := range strings.Split(v, ",") {
				k, value, _ := strings.Cut(arg, "=")
				switch k {
				case "subvol":
					e.set(&e.Subvol, strings.TrimPrefix(value, "/"), "Btrfs subvolume")
				case "subvolid":
					e.block("Resolve the Btrfs subvolume ID to a path and use subvol=PATH.")
				default:
					e.note("Review other root mount options. Only subvol is transferred.")
				}
			}
		case "crypt_root":
			e.set(&e.cryptDevice, v, "LUKS device")
		case "rd.luks.uuid":
			e.set(&e.cryptDevice, "UUID="+strings.TrimPrefix(v, "luks-"), "LUKS device")
		case "dolvm":
			e.lvm = true
		case "rd.lvm.lv":
			e.set(&e.LV, v, "logical volume")
		case "init", "real_init":
			if v != "/sbin/init" && !(e.From == "genkernel" && key == "init" && v == "/linuxrc") {
				e.block("Maize hands off to /sbin/init. Verify the custom init path before migrating.")
			}
		case "ro", "quiet", "splash", "BOOT_IMAGE", "initrd":
		case "rw":
			e.note("Maize mounts root read-only before handing off to init.")
		default:
			switch {
			case strings.HasPrefix(key, "rd.luks"), strings.HasPrefix(key, "rd.lvm"),
				strings.HasPrefix(key, "rd.md"), strings.HasPrefix(key, "rd.dm"),
				strings.HasPrefix(key, "rd.iscsi"), strings.HasPrefix(key, "rd.zfs"),
				strings.HasPrefix(key, "crypt"), strings.HasPrefix(key, "iscsi"),
				key == "netroot", key == "nfsroot", key == "domdadm", key == "dodmraid",
				key == "dozfs", key == "subdir":
				e.block("Unsupported storage or unlock arguments. Review them before migrating.")
			default:
				e.note("Additional command-line options were omitted. Review the original boot entry.")
			}
		}
	}
}

func validDevice(s string) bool { return deviceName.MatchString(s) || deviceUUID.MatchString(s) }

// Only use a mapper name after a separate signal has confirmed LVM.
// Hyphens inside VG and LV names are doubled by device-mapper.
func rootVolume(root string) string {
	if !rootLV.MatchString(root) {
		return ""
	}
	name, mapper := strings.CutPrefix(root, "/dev/mapper/")
	if !mapper {
		return strings.TrimPrefix(root, "/dev/")
	}
	encoded := strings.ReplaceAll(name, "--", "/")
	vg, lv, ok := strings.Cut(encoded, "-")
	if !ok || strings.Contains(lv, "-") {
		return ""
	}
	return strings.ReplaceAll(vg, "/", "-") + "/" + strings.ReplaceAll(lv, "/", "-")
}

func (e *evidence) resolve(o MigrationOptions) {
	if e.realRoot != "" && e.Root == "/dev/ram0" {
		e.Root = ""
	}
	if e.realRoot != "" {
		e.set(&e.Root, e.realRoot, "real root")
	}
	if o.FS != "" {
		e.set(&e.FS, o.FS, "filesystem type")
	}
	if o.LV != "" {
		e.set(&e.LV, o.LV, "logical volume")
	}
	if o.Subvol != "" {
		e.set(&e.Subvol, o.Subvol, "subvolume")
	}
	e.Encrypted = e.cryptDevice != ""
	e.lvm = e.lvm || e.LV != ""
	switch o.Storage {
	case "":
		if e.cryptHint && !e.Encrypted || e.lvmHint && !e.lvm {
			e.block("Included storage tools do not identify the root stack. Specify --storage plain, luks, lvm, or luks-lvm.")
		}
	case "plain", "luks", "lvm", "luks-lvm":
		crypt, lvm := strings.Contains(o.Storage, "luks"), strings.Contains(o.Storage, "lvm")
		if e.Encrypted && !crypt || e.lvm && !lvm {
			e.block("Selected storage conflicts with the boot entry.")
		}
		e.Encrypted, e.lvm = crypt, lvm
	default:
		e.block("Choose --storage plain, luks, lvm, or luks-lvm.")
	}
	if e.Root != "" && !validDevice(e.Root) {
		if !rootLV.MatchString(e.Root) {
			e.block("Unsupported root identifier. Check the device path or filesystem UUID.")
			e.Root = ""
		} else if !e.Encrypted && !e.lvm {
			e.block("Mapped root detected. Specify --storage and the outer --device.")
		}
	}
	if (e.Encrypted || e.lvm) && deviceName.MatchString(e.Root) {
		e.block("Root points directly to a disk or partition. Check which storage layers actually contain root.")
	}
	if e.lvm && e.LV == "" {
		e.LV = rootVolume(e.Root)
		if e.LV == "" {
			e.block("Specify --lv VG/LV for the root logical volume.")
		} else {
			e.note("Confirm the logical volume inferred from the mapped root.")
		}
	}
	if e.Encrypted {
		e.Device = e.cryptDevice
	} else if !e.lvm {
		e.Device = e.Root
	}
	if o.Device != "" {
		e.set(&e.Device, o.Device, "outer device")
	}
	if (e.Encrypted || e.lvm) && e.Device != "" && e.Device == e.Root {
		e.block("The outer device and inner root must be distinct.")
	}
	if !validDevice(e.Device) {
		e.Device = ""
		e.block("Supply --device /dev/PARTITION or UUID=... for the outer device. For plain LVM, identify the physical volume partition.")
	}
	if !slices.Contains([]string{"xfs", "ext4", "btrfs", "f2fs"}, e.FS) {
		e.FS = ""
		e.block("Supply --fs ext4, xfs, btrfs, or f2fs for the root filesystem.")
	}
	if e.Subvol != "" && (!subvolume.MatchString(e.Subvol) || e.FS != "btrfs") {
		e.Subvol = ""
		e.block("Check the Btrfs subvolume path and filesystem.")
	}
	if e.LV != "" {
		vg, lv, _ := strings.Cut(e.LV, "/")
		if !volumeName.MatchString(vg) || !volumeName.MatchString(lv) {
			e.LV = ""
			e.block("Invalid logical volume. Supply --lv VG/LV.")
		} else if rootLV.MatchString(e.Root) && rootVolume(e.Root) != e.LV {
			e.block("The mapped root disagrees with --lv. Verify the root logical volume.")
		}
	}
}

// MigrateBoot creates argument arrays for previews only. It never sources
// configuration, invokes tools, reads keys, or opens the named devices.
func MigrateBoot(ctx context.Context, o MigrationOptions) (*Migration, error) {
	r := &Migration{Schema: "maize.boot-migration/v1", ReadOnly: true, From: o.From, Review: []string{}, Blockers: []string{}}
	if o.From != "genkernel" && o.From != "dracut" || len(o.Configs) > 16 || len(o.Configs) == 0 && o.Cmdline == "" {
		return nil, errors.New("choose --from dracut or genkernel and supply --cmdline FILE or up to 16 --config files")
	}
	for _, c := range o.KernelConfig {
		if !unicode.IsPrint(c) {
			return nil, errors.New("use a printable kernel config path")
		}
	}
	e := evidence{Migration: r}
	vars := map[string]string{}
	for i, name := range o.Configs {
		data, err := readEvidence(name)
		if err != nil {
			return nil, err
		}
		e.config(data, i+1, vars)
	}
	e.settings(vars)
	if o.Cmdline != "" {
		data, err := readEvidence(o.Cmdline)
		if err != nil {
			return nil, err
		}
		data = strings.TrimSpace(data)
		if data == "" || strings.ContainsAny(data, "\n\r") {
			e.block("Supply one nonempty kernel command line.")
		} else {
			e.cmdline(data)
		}
	}
	e.resolve(o)
	if e.Encrypted {
		e.note("Verify the cipher and console keymap. Maize prompts for a passphrase and does not import unlock keys.")
	}
	e.note("Keep the working boot entry. Verify the controller, firmware, and a rescue path before switching.")
	if len(r.Blockers) > 0 {
		return r, nil
	}
	b := BootOptions{Device: r.Device, FS: r.FS, Subvol: r.Subvol, LV: r.LV, Config: o.KernelConfig, BusyBox: "STATIC_BUSYBOX"}
	if b.Config == "" {
		b.Config = "KERNEL_CONFIG"
		e.note("Add --kernel-config FILE to check required built-in drivers.")
	}
	if r.Encrypted {
		b.Cryptsetup = "STATIC_CRYPTSETUP"
	}
	if r.LV != "" {
		b.LVM = "STATIC_LVM"
	}
	if err := b.validate(); err != nil {
		e.block(err.Error())
		return r, nil
	}
	driver := strings.ToUpper(r.FS) + "_FS"
	extra := bootRequirements(b, driver, nil)
	for _, name := range append(baseKernelRequirements(), extra...) {
		addUnique(&r.Required, "CONFIG_"+strings.TrimPrefix(name, "CONFIG_"))
	}
	if o.KernelConfig != "" {
		check, err := CheckKernel(ctx, b.Config, extra)
		if err != nil {
			return nil, err
		}
		r.Kernel = check
		r.Required = check.Required
		if len(check.Missing) > 0 {
			for _, missing := range check.Missing {
				symbol, _, _ := strings.Cut(missing, "=")
				r.Suggested = append(r.Suggested, symbol+"=y")
			}
			e.block("Resolve the proposed settings against the target kernel tree and recheck the resulting config.")
			return r, nil
		}
	}
	common := []string{"--device", b.Device, "--fs", b.FS, "--busybox", b.BusyBox}
	for _, pair := range [][2]string{{"--cryptsetup", b.Cryptsetup}, {"--lvm", b.LVM}, {"--lv", b.LV}, {"--subvol", b.Subvol}} {
		if pair[1] != "" {
			common = append(common, pair[0], pair[1])
		}
	}
	r.Boot = append([]string{"maize", "boot", "--kernel-config", b.Config}, common...)
	if b.FS != "f2fs" {
		r.Stage = append([]string{"awaken", "kernel", "stage", "--initramfs", "maize", "--kernel-tree", "KERNEL_TREE", "--config", b.Config, "--output", "NEW_DIR"}, common...)
	}
	return r, nil
}
