// Package rescue stages a separate initramfs with a static Arise executable.
// It never executes the supplied binary or extracts the base onto disk.
package rescue

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
)

const maxBase = 1 << 30

func binary(name string) ([]byte, error) {
	data, err := staticELF(name)
	if err != nil {
		return nil, err
	}
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil || info.Path != "github.com/airencracken/arise/cmd/arise" {
		return nil, errors.New("expected Go build information for the Arise command")
	}
	return data, nil
}

func staticELF(name string) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 128<<20 {
		return nil, errors.New("expected a regular binary up to 128 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, 128<<20+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != st.Size() {
		return nil, errors.New("binary size changed while reading")
	}
	reader := bytes.NewReader(data)
	e, err := elf.NewFile(reader)
	if err != nil {
		return nil, err
	}
	if e.Type != elf.ET_EXEC && e.Type != elf.ET_DYN {
		return nil, errors.New("expected an ELF executable")
	}
	for _, p := range e.Progs {
		if p.Type == elf.PT_INTERP {
			return nil, errors.New("executable needs a dynamic loader. Supply a static build")
		}
	}
	if libs, err := e.ImportedLibraries(); err != nil || len(libs) > 0 {
		return nil, errors.New("executable needs shared libraries. Supply a static build")
	}
	return data, nil
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// copyBase preserves raw newc records, including early archives, and expands
// a whole gzip stream. Unsupported formats fail before publication.
func copyBase(w io.Writer, filename string) (int64, error) {
	return walkImage(w, filename, nil)
}

// InspectInitramfs visits nonempty regular files in a raw or whole-gzip
// newc image. Do not use observations if validation subsequently fails.
func InspectInitramfs(filename string, visit func(name string, executable bool)) error {
	_, err := walkImage(io.Discard, filename, visit)
	return err
}

func walkImage(w io.Writer, filename string, visit func(string, bool)) (int64, error) {
	f, err := os.OpenFile(filename, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxBase {
		return 0, errors.New("expected a regular initramfs up to 1 GiB")
	}
	br := bufio.NewReader(f)
	var input io.Reader = br
	if magic, _ := br.Peek(2); string(magic) == "\x1f\x8b" {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return 0, err
		}
		defer gz.Close()
		input = gz
	}
	limit := &io.LimitedReader{R: input, N: maxBase + 1}
	if err := scanMembers(bufio.NewReader(io.TeeReader(limit, w)), visit); err != nil {
		return 0, err
	}
	if limit.N == 0 {
		return 0, errors.New("expanded initramfs exceeds 1 GiB")
	}
	return maxBase + 1 - limit.N, nil
}

func scan(r *bufio.Reader) error { return scanMembers(r, nil) }

func scanMembers(r *bufio.Reader, visit func(string, bool)) error {
	var header [110]byte
	var init, open bool
	for {
		peek, err := r.Peek(1)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if peek[0] == 0 {
			if _, err := io.ReadFull(r, header[:4]); err != nil || string(header[:4]) != "\x00\x00\x00\x00" {
				return errors.New("invalid initramfs padding")
			}
			continue
		}
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		if string(header[:6]) != "070701" {
			return errors.New("expected newc archives or a whole gzip image. Request uncompressed output from the builder")
		}
		var fields [13]int64
		for i := range fields {
			v, e := strconv.ParseUint(string(header[6+i*8:14+i*8]), 16, 32)
			if e != nil {
				return errors.New("invalid newc header")
			}
			fields[i] = int64(v)
		}
		mode, size, n := fields[1], fields[6], fields[11]
		if n < 2 || n > 4096 {
			return errors.New("invalid newc path length")
		}
		raw := make([]byte, n)
		if _, err = io.ReadFull(r, raw); err != nil {
			return err
		}
		if raw[n-1] != 0 {
			return errors.New("unterminated newc path")
		}
		name := strings.TrimRight(string(raw), "\x00")
		if strings.ContainsRune(name, 0) || strings.Contains("/"+name+"/", "/../") {
			return errors.New("invalid newc path")
		}
		open = name != "TRAILER!!!"
		if !open && size != 0 {
			return errors.New("invalid newc trailer")
		}
		clean := path.Clean("/" + name)
		if visit != nil && mode&0170000 == 0100000 && size > 0 {
			visit(clean, mode&0111 != 0)
		}
		switch clean {
		case "/arise":
			if visit == nil {
				return errors.New("base already contains /arise")
			}
		case "/init":
			init = mode&0170000 == 0120000 || mode&0170000 == 0100000 && mode&0111 != 0 && size > 0
		}
		if _, err = io.CopyN(io.Discard, r, (-(110+n)&3)+size+(-size&3)); err != nil {
			return err
		}
	}
	if open {
		return errors.New("missing newc trailer")
	}
	if !init {
		return errors.New("no executable or symlink at /init")
	}
	return nil
}

func appendArise(w io.Writer, data []byte) error {
	c := newc{w: w}
	c.entry("arise", 0100755, data)
	return c.finish()
}

// The archive contains only fixed names. No input path is used as a member.
type newc struct {
	w   io.Writer
	ino int
	err error
}

func (c *newc) entry(name string, mode int, data []byte) {
	if c.err != nil {
		return
	}
	c.ino++
	major, minor := 0, 0
	if name == "dev/console" {
		major, minor = 5, 1
	}
	_, c.err = fmt.Fprintf(c.w, "070701%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%s\x00", c.ino, mode, 0, 0, 1, 0, len(data), 0, 0, major, minor, len(name)+1, 0, name)
	for _, part := range [][]byte{make([]byte, -(111+len(name))&3), data, make([]byte, -len(data)&3)} {
		if c.err != nil {
			return
		}
		if len(part) > 0 {
			var n int
			n, c.err = c.w.Write(part)
			if c.err == nil && n != len(part) {
				c.err = io.ErrShortWrite
			}
		}
	}
}

func (c *newc) finish() error {
	c.entry("TRAILER!!!", 0, nil)
	return c.err
}
