package review

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// BootEntry records literal directives only. Never evaluate a bootloader
// script or retain its kernel command line (which can contain credentials).
type BootEntry struct {
	Configs []string `json:"matching_releases,omitempty"`
	File    string   `json:"file"`
	Title   string   `json:"title"`
	Kernel  string   `json:"kernel"`
	Initrds []string `json:"initrds"`
}

func readText(root *os.Root, name string, limit int64) (string, error) {
	f, err := openRegular(root, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit {
		return "", fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return string(data), nil
}

func (r *Report) bootEntries(root *os.Root) {
	files := []string{"boot/grub/grub.cfg", "boot/grub2/grub.cfg", "boot/syslinux/syslinux.cfg", "boot/syslinux.cfg", "boot/extlinux/extlinux.conf", "boot/extlinux/extlinux.cfg", "boot/extlinux/syslinux.cfg", "boot/syslinux/extlinux.conf", "boot/extlinux.conf"}
	for _, dir := range []string{"boot/loader/entries", "boot/efi/loader/entries", "efi/loader/entries"} {
		list, err := fs.ReadDir(root.FS(), dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.warn(err)
		}
		for _, e := range list {
			if strings.HasSuffix(e.Name(), ".conf") {
				files = append(files, path.Join(dir, e.Name()))
			}
		}
	}
	for _, file := range files {
		text, err := readText(root, file, 4<<20)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				r.warn(err)
			}
			continue
		}
		r.Boot = append(r.Boot, parseEntries(file, text)...)
	}
}

func parseEntries(file, text string) []BootEntry {
	var result []BootEntry
	entry := BootEntry{File: file, Initrds: []string{}}
	flush := func() {
		if entry.Kernel != "" {
			result = append(result, entry)
		}
		entry = BootEntry{File: file, Initrds: []string{}}
	}
	add := func(value string) {
		for _, v := range strings.Split(value, ",") {
			if v != "" {
				entry.Initrds = append(entry.Initrds, strings.Trim(v, "'\""))
			}
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		rest := strings.TrimSpace(line[len(f[0]):])
		switch strings.ToLower(f[0]) {
		case "menuentry", "title", "label":
			flush()
			entry.Title = rest
			if strings.EqualFold(f[0], "menuentry") {
				entry.Title = f[1]
				if rest[0] == '\'' || rest[0] == '"' {
					entry.Title, _, _ = strings.Cut(rest[1:], rest[:1])
				}
			}
		case "linux", "linuxefi", "linux16", "kernel", "efi":
			entry.Kernel = strings.Trim(f[1], "'\"")
		case "initrd", "initrdefi", "initrd16":
			for _, v := range f[1:] {
				if strings.HasPrefix(v, "#") {
					break
				}
				add(v)
			}
		case "append":
			for _, v := range f[1:] {
				if strings.HasPrefix(v, "#") {
					break
				}
				if value, ok := strings.CutPrefix(v, "initrd="); ok {
					add(value)
				}
			}
		}
	}
	flush()
	return result
}
