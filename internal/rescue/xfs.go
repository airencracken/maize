package rescue

import (
	endian "encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"strings"
	"syscall"
)

// XFSFormat describes one primary superblock, not a filesystem health check.
type XFSFormat struct {
	Path            string `json:"path"`
	Version         int    `json:"version"`
	BlockSize       uint32 `json:"block_size"`
	SectorSize      uint16 `json:"sector_size"`
	FType           bool   `json:"ftype"`
	CaseInsensitive bool   `json:"ascii_ci"`
	Reflink         bool   `json:"reflink"`
	Bigtime         bool   `json:"bigtime"`
	uuid            string
}

// Never infer a host path from the target device. Read at most one sector
// from a filesystem image or the already unlocked data device.
func readXFS(path string) (*XFSFormat, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() && fi.Mode()&(os.ModeDevice|os.ModeCharDevice) != os.ModeDevice {
		return nil, errors.New("expected an XFS image or block device")
	}
	x, err := decodeXFS(f)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", path, err)
	}
	x.Path = path
	return x, nil
}

// Offsets and feature bits follow struct xfs_dsb in Linux xfs_format.h.
// All of these fields except sb_crc are big endian.
func decodeXFS(r io.Reader) (*XFSFormat, error) {
	sb := make([]byte, 512)
	if _, err := io.ReadFull(r, sb); err != nil {
		return nil, fmt.Errorf("read primary XFS superblock: %w", err)
	}
	if string(sb[:4]) != "XFSB" {
		return nil, errors.New("expected XFS at offset zero. Supply the filesystem partition or unlocked volume")
	}
	be := endian.BigEndian
	flags := be.Uint16(sb[100:])
	version := int(flags & 15)
	if version != 4 && version != 5 {
		return nil, fmt.Errorf("unsupported XFS version %d", version)
	}
	block, sector, inode := be.Uint32(sb[4:]), be.Uint16(sb[102:]), be.Uint16(sb[104:])
	if block < 512 || block > 65536 || block != 1<<sb[120] ||
		sector < 512 || sector > 32768 || uint32(sector) > block || sector != 1<<sb[121] ||
		inode < 256 || (version == 5 && inode < 512) || inode > 2048 || uint32(inode) > block || inode != 1<<sb[122] || be.Uint64(sb[8:]) == 0 {
		return nil, errors.New("invalid XFS block, sector, or inode geometry")
	}
	if sector > 512 {
		sb = append(sb, make([]byte, sector-512)...)
		if _, err := io.ReadFull(r, sb[512:]); err != nil {
			return nil, fmt.Errorf("read XFS sector: %w", err)
		}
	}
	x := &XFSFormat{Version: version, BlockSize: block, SectorSize: sector, CaseInsensitive: flags&0x4000 != 0,
		uuid: fmt.Sprintf("%x-%x-%x-%x-%x", sb[32:36], sb[36:38], sb[38:40], sb[40:42], sb[42:48])}
	if version == 5 {
		want := endian.LittleEndian.Uint32(sb[224:])
		clear(sb[224:228])
		if crc32.Checksum(sb, crc32.MakeTable(crc32.Castagnoli)) != want {
			return nil, errors.New("XFS v5 primary superblock checksum mismatch")
		}
		incompat := be.Uint32(sb[216:])
		if incompat&0x10 != 0 {
			return nil, errors.New("XFS needs repair. Inspect offline before booting")
		}
		x.FType = incompat&1 != 0
		x.Bigtime = incompat&8 != 0
		x.Reflink = be.Uint32(sb[212:])&4 != 0
	} else {
		x.FType = flags&0x8000 != 0 && be.Uint32(sb[200:])&0x200 != 0
	}
	if sb[126] != 0 {
		return nil, errors.New("XFS filesystem creation is incomplete")
	}
	if be.Uint64(sb[48:]) == 0 || be.Uint64(sb[16:]) != 0 {
		return nil, errors.New("Maize does not support XFS with an external log or realtime volume")
	}
	return x, nil
}

func (p *BootPlan) inspectXFS(o BootOptions) ([]string, error) {
	var options []string
	if o.RootXFS != "" {
		if p.FS != "xfs" {
			return nil, errors.New("--root-xfs requires --fs xfs")
		}
		x, err := readXFS(o.RootXFS)
		if err != nil {
			return nil, fmt.Errorf("--root-xfs: %w", err)
		}
		if !p.Encrypted && p.LV == "" && deviceUUID.MatchString(p.Device) && !strings.EqualFold(p.Device, "UUID="+x.uuid) {
			return nil, errors.New("--root-xfs UUID differs from the requested --device UUID")
		}
		p.RootXFS = x
		if x.Version == 4 {
			options = append(options, "XFS_SUPPORT_V4")
		}
		if x.CaseInsensitive {
			options = append(options, "XFS_SUPPORT_ASCII_CI")
		}
	}
	if o.BootXFS != "" {
		if p.Loader == "" {
			return nil, errors.New("--boot-xfs requires --loader")
		}
		x, err := readXFS(o.BootXFS)
		if err != nil {
			return nil, fmt.Errorf("--boot-xfs: %w", err)
		}
		p.BootXFS = x
	}
	return options, nil
}

const SyslinuxXFSRisk = "syslinux_xfs_v4_ftype"

func (p *BootPlan) checkLoader() {
	x := p.BootXFS
	switch p.Loader {
	case "extlinux":
		msg := "Check that EXTLINUX can read the kernel and all images from its own filesystem. Paths start at the root of that filesystem."
		if p.Encrypted || p.LV != "" {
			msg += " Keep those files outside the LUKS or LVM layers that Maize opens later."
		}
		switch {
		case x == nil && p.FS == "xfs":
			msg += " If /boot is also on XFS, check it separately with --boot-xfs."
		case x != nil && x.Version == 4 && x.FType:
			p.LoaderRisk = SyslinuxXFSRisk
			msg = "Loader risk  Syslinux 6.04-pre1 and 6.04-pre3 can read the wrong inode in small (shortform) directories on XFS v4 with ftype=1.\nTest a separate entry with a working fallback. Check for a patch in your build.\n" + msg
		case x != nil && x.Version == 5:
			msg += " Verify that your installed Syslinux build supports XFS v5. Test this entry before switching defaults."
		}
		p.LoaderAdvice = msg
	case "grub":
		if x != nil {
			p.LoaderAdvice = "Verify the installed GRUB XFS module can read the kernel and initramfs on this volume."
		}
	case "efi-stub", "systemd-boot":
		if x != nil {
			p.LoaderAdvice = "Firmware must be able to read XFS before Linux starts. Prefer a FAT EFI System Partition for the kernel and images."
		}
	}
}

// SyslinuxDiskRisk recognizes the active Linux partition on a conventional
// 512-byte MBR disk. Inspect the EXTLINUX volume boot record as well as
// the XFS features. An unrelated XFS partition says nothing about the loader.
func SyslinuxDiskRisk(disk io.ReaderAt) string {
	var mbr, vbr [512]byte
	if _, err := disk.ReadAt(mbr[:], 0); err != nil || endian.LittleEndian.Uint16(mbr[510:]) != 0xaa55 {
		return ""
	}
	for off := 446; off < 510; off += 16 {
		entry := mbr[off : off+16]
		if entry[0] != 0x80 || entry[4] != 0x83 {
			continue
		}
		start := int64(endian.LittleEndian.Uint32(entry[8:])) * 512
		size := int64(endian.LittleEndian.Uint32(entry[12:])) * 512
		if start == 0 || size < 4096 {
			continue
		}
		if _, err := disk.ReadAt(vbr[:], start+2048); err != nil || string(vbr[3:11]) != "SYSLINUX" || endian.LittleEndian.Uint16(vbr[510:]) != 0xaa55 {
			continue
		}
		x, err := decodeXFS(io.NewSectionReader(disk, start, size))
		if err == nil && x.Version == 4 && x.FType {
			return SyslinuxXFSRisk
		}
	}
	return ""
}
