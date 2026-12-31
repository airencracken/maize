package rescue

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"strings"
)

func storageRequirements(crypt, lvm bool) []string {
	if crypt {
		return []string{"BLK_DEV_DM", "DM_CRYPT", "CRYPTO_AES", "CRYPTO_XTS"}
	}
	if lvm {
		return []string{"BLK_DEV_DM"}
	}
	return nil
}

// Pin the exact bytes reviewed for both normal boot and manual recovery.
// The markers check for accidental mixups, not provenance.
func storageTools(shell []byte, crypt, lvm, btrfs string) ([]BootTool, error) {
	if crypt == "" && lvm == "" && btrfs == "" {
		return nil, nil
	}
	arch, err := elf.NewFile(bytes.NewReader(shell))
	if err != nil {
		return nil, err
	}
	var tools []BootTool
	for _, spec := range []struct{ name, file, marker string }{
		{"cryptsetup", crypt, "luksOpen\x00"}, {"lvm", lvm, "lvchange\x00"},
		{"btrfs", btrfs, "btrfs subvolume snapshot "},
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
		if arch.Class != f.Class || arch.Data != f.Data || arch.Machine != f.Machine {
			return nil, fmt.Errorf("%s architecture differs from BusyBox", spec.name)
		}
		if !bytes.Contains(data, []byte(spec.marker)) {
			return nil, fmt.Errorf("cannot identify static %s with %s support", spec.name, strings.TrimRight(spec.marker, " \x00"))
		}
		tools = append(tools, BootTool{Name: spec.name, Path: spec.file, Digest: digest(data), data: data})
	}
	return tools, nil
}

type StorageOptions struct {
	Cryptsetup, LVM, Btrfs, LVMSnapshots string
}

// ConfigureNative adds optional storage utilities without selecting a target,
// accepting credentials, or activating anything at startup.
func (p *Plan) ConfigureNative(ctx context.Context, config string, extra []string, opts StorageOptions) error {
	if p.BusyBox == "" || p.Created || p.Kernel != nil {
		return errors.New("configure a new native rescue image")
	}
	required := storageRequirements(opts.Cryptsetup != "", opts.LVM != "")
	if opts.Btrfs != "" {
		required = append(required, "BTRFS_FS")
	}
	if opts.LVMSnapshots != "" && opts.LVM == "" {
		return errors.New("--lvm-snapshots requires --lvm FILE")
	}
	switch opts.LVMSnapshots {
	case "":
	case "classic":
		required = append(required, "DM_SNAPSHOT")
	case "thin":
		required = append(required, "DM_THIN_PROVISIONING")
	case "both":
		required = append(required, "DM_SNAPSHOT", "DM_THIN_PROVISIONING")
	default:
		return errors.New("choose classic, thin, or both for --lvm-snapshots")
	}
	tools, err := storageTools(p.shell, opts.Cryptsetup, opts.LVM, opts.Btrfs)
	if err != nil {
		return err
	}
	required = append(required, extra...)
	check, err := CheckKernel(ctx, config, required)
	if err != nil {
		return err
	}
	if len(tools) > 0 {
		p.Schema = "maize.rescue/v3"
		p.StorageTools = tools
	}
	p.Kernel = check
	return nil
}
