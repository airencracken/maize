package rescue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/airencracken/maize/internal/kernel"
)

func baseKernelRequirements() []string {
	return []string{"BLK_DEV_INITRD", "BINFMT_ELF", "BINFMT_SCRIPT", "DEVTMPFS", "PROC_FS", "SYSFS", "TTY"}
}

// Check only explicitly supplied configuration. A rescue host may have a
// different architecture, disk controller, and filesystem from the target.
type KernelCheck struct {
	Path     string   `json:"path"`
	Required []string `json:"required"`
	Missing  []string `json:"missing"`
}

func CheckKernel(ctx context.Context, path string, extra []string) (*KernelCheck, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular kernel config file")
	}
	cfg, _, err := kernel.ReadConfig(ctx, path, f)
	if err != nil {
		return nil, err
	}
	result := &KernelCheck{Path: path, Missing: []string{}}
	seen := map[kernel.Symbol]bool{}
	required := baseKernelRequirements()
	for _, raw := range append(required, extra...) {
		name, err := kernel.ParseSymbol(raw)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		result.Required = append(result.Required, name.String())
		setting, ok := cfg.Get(name)
		if ok && setting.State.Kind == kernel.StateYes {
			continue
		}
		value := "absent"
		if ok {
			switch setting.State.Kind {
			case kernel.StateNo:
				value = "n"
			case kernel.StateModule:
				value = "m"
			default:
				value = "non-boolean"
			}
		}
		result.Missing = append(result.Missing, fmt.Sprintf("%s=%s", name, value))
	}
	return result, nil
}

func (p *Plan) Blocked() bool {
	return p.Kernel != nil && len(p.Kernel.Missing) > 0
}
