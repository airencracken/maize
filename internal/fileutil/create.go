package fileutil

import (
	"io"
	"os"
	"path/filepath"
)

// CreateAtomic publishes a private file without replacing an existing path,
// including a dangling symlink or a file created concurrently.
func CreateAtomic(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".maize-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}
