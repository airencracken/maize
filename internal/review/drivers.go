package review

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"github.com/airencracken/maize/internal/hardware"
	"github.com/airencracken/maize/internal/kernel"
)

// A literal Kbuild match suggests a symbol to investigate. It cannot establish
// which branches of a Makefile are active or whether a driver is indispensable.
var objectRule = regexp.MustCompile(`^obj-\$\(CONFIG_([A-Za-z0-9_]+)\)\s*[+:]?=\s*(.*)$`)

func moduleName(name string) string { return strings.ReplaceAll(name, "-", "_") }

type binding struct {
	symbol   kernel.Symbol
	location string
}

func bindings(ctx context.Context, tree string, observed map[string][]Evidence) (map[string]binding, error) {
	root, err := os.OpenRoot(tree)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	result := map[string]binding{}
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") || path == "Documentation" || path == "tools" || path == "samples" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || d.Name() != "Makefile" && d.Name() != "Kbuild" {
			return nil
		}
		if d.Name() == "Makefile" {
			if _, err := root.Lstat(strings.TrimSuffix(path, "Makefile") + "Kbuild"); err == nil {
				return nil
			}
		}
		f, err := openRegular(root, path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(io.LimitReader(f, 2<<20))
		for n := 1; sc.Scan(); n++ {
			line, _, _ := strings.Cut(sc.Text(), "#")
			match := objectRule.FindStringSubmatch(strings.TrimLeft(line, " "))
			if match == nil || strings.ContainsAny(match[2], "$;\\") {
				continue
			}
			symbol, err := kernel.ParseSymbol(match[1])
			if err != nil {
				continue
			}
			for _, obj := range strings.Fields(match[2]) {
				base, ok := strings.CutSuffix(obj, ".o")
				name := moduleName(base)
				if !ok || observed != nil && len(observed[name]) == 0 {
					continue
				}
				if old, seen := result[name]; seen {
					// Never pick a winner among conflicting object names.
					if old.symbol != symbol {
						result[name] = binding{}
					}
					continue
				}
				result[name] = binding{symbol, fmt.Sprintf("%s:%d", path, n)}
			}
		}
		return sc.Err()
	})
	return result, err
}

func pciNames(reader io.Reader, wanted map[string]string) {
	all := len(wanted) == 0
	sc := bufio.NewScanner(reader)
	vendor, name := "", ""
	for sc.Scan() {
		s := sc.Text()
		if s == "" || s[0] == '#' || strings.HasPrefix(s, "\t\t") {
			continue
		}
		if s[0] != '\t' {
			vendor, name, _ = strings.Cut(s, "  ")
			continue
		}
		product, desc, ok := strings.Cut(s[1:], "  ")
		key := vendor + ":" + product
		if _, found := wanted[key]; (all || found) && ok && len(vendor) == 4 && len(product) == 4 {
			wanted[key] = name + " " + desc
		}
	}
}

func observations(inv hardware.Inventory, ids io.Reader) map[string][]Evidence {
	names := map[string]string{}
	for _, d := range inv.Devices {
		if d.Bus == hardware.BusPCI {
			names[d.ID.Vendor+":"+d.ID.Product] = ""
		}
	}
	if ids != nil {
		pciNames(ids, names)
	}
	m := map[string][]Evidence{}
	for _, d := range inv.Devices {
		drivers := d.Modules
		if len(drivers) == 0 && d.Driver != "" {
			drivers = []string{d.Driver}
		}
		label := d.Name
		if d.Bus == hardware.BusPCI {
			id := d.ID.Vendor + ":" + d.ID.Product
			label = strings.TrimSpace(names[id] + " [" + id + "]")
		} else if strings.Contains(label, ":") && len(label) > 64 {
			label = ""
		}
		for _, driver := range drivers {
			key := moduleName(driver)
			m[key] = append(m[key], Evidence{Kind: "device", Detail: strings.TrimSpace(fmt.Sprintf("%s on %s %s %s", driver, d.Bus, d.ID.Address, label))})
		}
	}
	for _, mod := range inv.LoadedModules {
		key := moduleName(mod)
		m[key] = append(m[key], Evidence{Kind: "module", Detail: mod + " loaded in the running kernel"})
	}
	return m
}
