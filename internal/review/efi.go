package review

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf16"
)

const efiDir = "sys/firmware/efi/efivars"

var bootVariable = regexp.MustCompile(`^Boot[0-9a-fA-F]{4}-8be4df61-93ca-11d2-aa0d-00e098032b8c$`)

func (r *Report) firmwareEntries(root *os.Root) {
	list, err := fs.ReadDir(root.FS(), efiDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.warn(err)
	}
	for _, item := range list {
		if !bootVariable.MatchString(item.Name()) || !item.Type().IsRegular() {
			continue
		}
		filename := path.Join(efiDir, item.Name())
		data, err := readText(root, filename, 128<<10)
		if err != nil {
			r.warn(err)
			continue
		}
		if e, ok := efiOption(filename, []byte(data)); ok {
			r.Boot = append(r.Boot, e)
		}
	}
}

func ucsString(data []byte) (string, int) {
	var chars []uint16
	for len(data) >= 2 {
		v := binary.LittleEndian.Uint16(data)
		if v == 0 {
			return string(utf16.Decode(chars)), 2 * (1 + len(chars))
		}
		chars = append(chars, v)
		data = data[2:]
	}
	return "", 0
}

// efivarfs prepends four bytes of attributes to EFI_LOAD_OPTION. Keep
// literal media file paths only. Other options can be opaque or confidential.
func efiOption(filename string, data []byte) (BootEntry, bool) {
	var none BootEntry
	if len(data) < 12 {
		return none, false
	}
	size := int(binary.LittleEndian.Uint16(data[8:]))
	title, n := ucsString(data[10:])
	if n == 0 || size > len(data)-10-n {
		return none, false
	}
	nodes := data[10+n : 10+n+size]
	var file strings.Builder
	ended := false
	for len(nodes) >= 4 {
		length := int(binary.LittleEndian.Uint16(nodes[2:]))
		if length < 4 || length > len(nodes) {
			return none, false
		}
		if nodes[0] == 0x7f {
			ended = nodes[1] == 0xff && length == 4 && len(nodes) == 4
			break
		}
		if nodes[0] == 4 && nodes[1] == 4 {
			name, used := ucsString(nodes[4:length])
			if name == "" || used != length-4 {
				return none, false
			}
			file.WriteString(name)
		}
		nodes = nodes[length:]
	}
	if !ended || file.Len() == 0 {
		return none, false
	}
	e := BootEntry{File: filename, Title: title, Kernel: strings.ReplaceAll(file.String(), "\\", "/"), Initrds: []string{}}
	options := data[10+n+size:]
	// Linux load options are UTF-16. Ignore opaque binary records, quoted
	// commands, and paths with shell syntax instead of guessing how to split.
	if len(options)%2 == 0 {
		args, used := ucsString(append(options, 0, 0))
		if used >= len(options) && !strings.ContainsAny(args, "\"'\r\n") {
			for _, arg := range strings.Fields(args) {
				if v, ok := strings.CutPrefix(arg, `initrd=\`); ok && v != "" && !strings.ContainsAny(v, "=$;") {
					e.Initrds = append(e.Initrds, "/"+strings.ReplaceAll(v, "\\", "/"))
				}
			}
		}
	}
	return e, true
}

// Identify a UKI candidate by the embedded Linux kernel section. Bound all
// offsets and reads. No PE executable or embedded command line is loaded.
func hasLinuxSection(f *os.File) bool {
	var header [64]byte
	if _, err := f.ReadAt(header[:], 0); err != nil || string(header[:2]) != "MZ" {
		return false
	}
	pos := int64(binary.LittleEndian.Uint32(header[60:]))
	if pos < 64 || pos > 1<<20 {
		return false
	}
	if _, err := f.ReadAt(header[:24], pos); err != nil || string(header[:4]) != "PE\x00\x00" {
		return false
	}
	count := int(binary.LittleEndian.Uint16(header[6:]))
	if count == 0 || count > 96 {
		return false
	}
	pos += 24 + int64(binary.LittleEndian.Uint16(header[20:]))
	sections := make([]byte, 40*count)
	if _, err := f.ReadAt(sections, pos); err != nil {
		return false
	}
	for len(sections) > 0 {
		if string(sections[:8]) == ".linux\x00\x00" && binary.LittleEndian.Uint32(sections[16:]) > 0 {
			return true
		}
		sections = sections[40:]
	}
	return false
}

func (r *Report) unifiedKernels(root *os.Root) {
	for _, dir := range []string{"boot/EFI/Linux", "boot/efi/EFI/Linux", "efi/EFI/Linux"} {
		list, err := fs.ReadDir(root.FS(), dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.warn(err)
		}
		for _, item := range list {
			if !strings.HasSuffix(strings.ToLower(item.Name()), ".efi") || !item.Type().IsRegular() {
				continue
			}
			name := path.Join(dir, item.Name())
			f, err := openRegular(root, name)
			if err != nil {
				r.warn(err)
				continue
			}
			ok := hasLinuxSection(f)
			f.Close()
			if ok {
				r.Boot = append(r.Boot, BootEntry{File: name, Title: "Unified kernel candidate", Kernel: "/EFI/Linux/" + item.Name(), Initrds: []string{}})
			}
		}
	}
}
