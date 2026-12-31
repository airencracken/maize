package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	shared "github.com/airencracken/gentooling"
	maizegentoo "github.com/airencracken/maize/internal/gentooling"
)

// ModuleReport describes VDB ownership only. Even a matching release does
// not establish that a file is present, loadable, or in the initramfs.
type ModuleReport struct {
	Release  string        `json:"release"`
	Packages []ModuleOwner `json:"packages"`
}

type ModuleOwner struct {
	CPV   string   `json:"cpv"`
	State string   `json:"state"`
	Files []string `json:"files,omitempty"`
}

func inspectModules(ctx context.Context, root *os.Root, release string) (*ModuleReport, error) {
	// Resolve intermediate symlinks inside the selected root. Pin the VDB
	// while Gentooling scans it by path, even if the mount changes.
	dir, err := root.OpenFile("var/db/pkg", os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, fmt.Errorf("open installed database under %q: %w", root.Name(), err)
	}
	defer dir.Close()
	paths := shared.DefaultSystemPaths(root.Name())
	display := paths.VDB
	fdPath := fmt.Sprintf("/proc/self/fd/%d", dir.Fd())
	paths.VDB = fdPath + "/."
	pkgs, err := maizegentoo.ReadInstalledModulePackages(ctx, paths, release)
	if err != nil {
		var problem *shared.IntegrityError
		if errors.As(err, &problem) && len(problem.Issues) > 0 {
			issue := problem.Issues[0]
			return nil, fmt.Errorf("cannot check external modules. %s at %q: %w", issue.Message, strings.Replace(issue.Path, fdPath, display, 1), err)
		}
		return nil, fmt.Errorf("cannot check external modules for %q under %q: %w", release, root.Name(), err)
	}
	report := &ModuleReport{Release: release, Packages: make([]ModuleOwner, 0, len(pkgs))}
	for _, pkg := range pkgs {
		report.Packages = append(report.Packages, ModuleOwner{CPV: pkg.Package.CPV(), State: pkg.RebuildState, Files: pkg.Modules})
	}
	return report, nil
}
