package review

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/rescue"
	"github.com/airencracken/maize/internal/storage"
)

type StorageReview struct {
	Trace    storage.Trace  `json:"trace"`
	Release  string         `json:"release,omitempty"`
	Image    string         `json:"image,omitempty"`
	Checks   []StorageCheck `json:"checks"`
	Warnings []string       `json:"warnings,omitempty"`
}

type StorageCheck struct {
	Reason string `json:"reason"`
	Symbol string `json:"symbol,omitempty"`
	State  string `json:"state,omitempty"`
	File   string `json:"file,omitempty"`
	Found  string `json:"found,omitempty"`
}

func (r *Report) storageReview(ctx context.Context, o Options) error {
	m, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	defer m.Close()
	sys, err := os.OpenRoot("/sys")
	if err != nil {
		return err
	}
	defer sys.Close()
	tr, err := storage.Mount(ctx, sys, m, o.Root)
	if err != nil {
		return err
	}
	target := r.Sources[1]
	s := storageChecks(tr, target.config)
	s.Release = target.Release
	if o.Initramfs != "" {
		if o.Live {
			s.Warnings = append(s.Warnings, "The image check covers the input configuration only. Verify a new image after building the simulated kernel.")
		}
		if err := s.checkImage(o.Initramfs); err != nil {
			return err
		}
	}
	r.Storage = s
	return nil
}

// The input file and the live, normalized Kconfig preview are different
// baselines. Never credit a supplied image to a newly simulated kernel.
func storageChecks(tr storage.Trace, cfg kernel.Config) *StorageReview {
	s := &StorageReview{Trace: tr, Checks: []StorageCheck{}}
	add := func(symbol kernel.Symbol, module, reason string) {
		state := value(cfg, symbol)
		if state == "" {
			state = "absent"
		}
		check := StorageCheck{Symbol: symbol.String(), State: state, Reason: reason}
		if state == "m" && module != "" {
			check.File = module + ".ko"
		}
		for i, old := range s.Checks {
			if old.Symbol == check.Symbol {
				s.Checks[i].Reason += ", " + reason
				return
			}
		}
		s.Checks = append(s.Checks, check)
	}
	tool := func(name, reason string) {
		c := StorageCheck{File: name, Reason: reason}
		if !slices.Contains(s.Checks, c) {
			s.Checks = append(s.Checks, c)
		}
	}
	fs := tr.Filesystem
	switch fs {
	case "ext4", "xfs", "btrfs", "f2fs":
		add(kernel.Symbol(strings.ToUpper(fs)+"_FS"), fs, fs+" root filesystem")
	case "ext2", "ext3":
		s.Warnings = append(s.Warnings, "Check which driver serves "+fs+" on the selected kernel.")
	default:
		s.Warnings = append(s.Warnings, "Unmapped filesystem "+fs+". Check its early boot requirements.")
	}
	for _, n := range tr.Nodes {
		reason := n.Name
		if n.Mapping != "" {
			reason += " (" + n.Mapping + ")"
		}
		switch n.Kind {
		case "partition":
			continue
		case "luks1", "luks2", "dm-crypt":
			add("BLK_DEV_DM", "dm-mod", "Device mapper for "+reason)
			add("DM_CRYPT", "dm-crypt", "Encrypted volume "+reason)
			tool("cryptsetup", "Unlock "+reason+" or provide an equivalent unlock method")
		case "lvm":
			add("BLK_DEV_DM", "dm-mod", "Logical volume "+reason)
			tool("lvm", "Activate "+reason+" or provide equivalent early userspace")
		case "device-mapper":
			add("BLK_DEV_DM", "dm-mod", "Mapping "+reason)
			s.Warnings = append(s.Warnings, "Check the device-mapper target used by "+reason+".")
		case "disk":
			switch n.Driver {
			case "nvme":
				add("BLK_DEV_NVME", "nvme", "NVMe controller for "+reason)
				add("NVME_CORE", "nvme-core", "NVMe core for "+reason)
			case "virtio_blk":
				add("VIRTIO_BLK", "virtio_blk", "Virtio disk "+reason)
			case "sd":
				add("SCSI", "scsi_mod", "SCSI core for "+reason)
				add("BLK_DEV_SD", "sd_mod", "SCSI disk "+reason)
				s.Warnings = append(s.Warnings, "Verify the host controller and transport for "+reason+".")
			default:
				s.Warnings = append(s.Warnings, "Check the controller driver for "+reason+".")
			}
		default:
			s.Warnings = append(s.Warnings, "Check early assembly of "+n.Kind+" device "+reason+".")
		}
	}
	for _, check := range s.Checks {
		if check.File != "" {
			add("BLK_DEV_INITRD", "", "Early userspace for the storage stack")
			break
		}
	}
	return s
}

func (s *StorageReview) checkImage(filename string) error {
	s.Image = filename
	return rescue.InspectInitramfs(filename, func(name string, executable bool) {
		dir, base := path.Split(name)
		for i, c := range s.Checks {
			if c.File == "" || c.Found != "" {
				continue
			}
			if c.Symbol == "" {
				if executable && base == c.File && slices.Contains([]string{"/bin/", "/sbin/", "/usr/bin/", "/usr/sbin/"}, dir) {
					s.Checks[i].Found = name
				}
				continue
			}
			if s.Release == "" || (!strings.HasPrefix(dir, "/lib/modules/"+s.Release+"/") && !strings.HasPrefix(dir, "/usr/lib/modules/"+s.Release+"/")) {
				continue
			}
			mod := base
			switch ext := path.Ext(base); ext {
			case ".xz", ".zst", ".gz":
				mod = strings.TrimSuffix(base, ext)
			}
			if moduleName(mod) == moduleName(c.File) {
				s.Checks[i].Found = name
			}
		}
	})
}

func (s *StorageReview) evidence() map[kernel.Symbol][]Evidence {
	out := map[kernel.Symbol][]Evidence{}
	if s == nil {
		return out
	}
	for _, c := range s.Checks {
		if c.Symbol == "" {
			continue
		}
		k := kernel.Symbol(strings.TrimPrefix(c.Symbol, "CONFIG_"))
		out[k] = append(out[k], Evidence{Kind: "storage", Detail: c.Reason, Source: s.Trace.Mount})
	}
	return out
}

func (r *Report) trace(ctx context.Context, o Options) error {
	if o.Storage || o.Initramfs != "" || ((o.Evidence || o.Live) && filepath.Clean(o.Root) == "/") {
		if err := r.storageReview(ctx, o); err != nil {
			err = fmt.Errorf("root storage: %w", err)
			if o.Storage || o.Initramfs != "" {
				return err
			}
			r.warn(err)
		}
	}
	return ctx.Err()
}
