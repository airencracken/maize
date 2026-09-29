package fileutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRequireDistinctPathsProtectsAliases(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "working.config")
	if err := os.WriteFile(input, []byte("CONFIG_BOOT=y\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"same", "symlink", "hardlink", "directory-symlink"} {
		t.Run(kind, func(t *testing.T) {
			output := input
			switch kind {
			case "symlink":
				output = filepath.Join(dir, "symlink.config")
				if err := os.Symlink(input, output); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				output = filepath.Join(dir, "hardlink.config")
				if err := os.Link(input, output); err != nil {
					t.Fatal(err)
				}
			case "directory-symlink":
				alias := filepath.Join(dir, "alias")
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				output = filepath.Join(alias, "working.config")
			}
			if err := RequireDistinctPaths(input, output); err == nil {
				t.Fatal("input alias accepted")
			}
		})
	}
	if err := RequireDistinctPaths(input, filepath.Join(dir, "new.config")); err != nil {
		t.Fatal(err)
	}
	if err := RequireDistinctPaths(filepath.Join(dir, "missing"), filepath.Join(dir, "new.config")); err == nil {
		t.Fatal("unreadable input accepted")
	}
}
