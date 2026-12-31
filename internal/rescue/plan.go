package rescue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/airencracken/maize/internal/fileutil"
)

type Plan struct {
	Kernel        *KernelCheck `json:"kernel_check,omitempty"`
	Schema        string       `json:"schema"`
	Binary        string       `json:"binary"`
	Digest        string       `json:"arise_sha256"`
	Base          string       `json:"base,omitempty"`
	Command       []string     `json:"command,omitempty"`
	Output        string       `json:"output,omitempty"`
	Bytes         int64        `json:"image_bytes,omitempty"`
	Created       bool         `json:"created"`
	Embed         string       `json:"kernel_fragment,omitempty"`
	BusyBox       string       `json:"busybox,omitempty"`
	BusyBoxDigest string       `json:"busybox_sha256,omitempty"`
	StorageTools  []BootTool   `json:"storage_tools,omitempty"`
	shell         []byte
	payload       []byte
}

var simplePath = regexp.MustCompile(`^/[a-zA-Z0-9_+./-]+$`)
var releaseName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+-]*$`)

func Prepare(base, dracut, genkernel, arise, output string) (*Plan, error) {
	return PrepareImage(base, dracut, genkernel, "", arise, output)
}

func PrepareImage(base, dracut, genkernel, native, arise, output string) (*Plan, error) {
	p := &Plan{Schema: "maize.rescue/v1", Binary: arise, Base: base, Output: output}
	if output != "" {
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			return nil, fmt.Errorf("choose a new output path, cannot use %q", output)
		}
		abs, err := filepath.Abs(output)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(abs, ".cpio") && simplePath.MatchString(abs) {
			p.Embed = fmt.Sprintf("CONFIG_BLK_DEV_INITRD=y\nCONFIG_INITRAMFS_SOURCE=%q\n", abs)
		}
	}
	if native != "" && (base != "" || dracut != "" || genkernel != "") {
		return nil, errors.New("--native cannot be combined with another image source")
	}
	switch {
	case native != "":
		p.Schema = "maize.rescue/v2"
		p.BusyBox = native
	case base != "" && dracut == "" && genkernel == "":
	case dracut != "" && base == "" && genkernel == "":
		if !releaseName.MatchString(dracut) {
			return nil, errors.New("invalid kernel release")
		}
		p.Command = []string{"dracut", "--no-compress", "STAGE/base.cpio", dracut}
	case genkernel != "" && base == "" && dracut == "":
		if !simplePath.MatchString(genkernel) {
			return nil, errors.New("supply an absolute kernel tree path without spaces or shell syntax")
		}
		p.Command = []string{"genkernel", "--kerneldir=" + genkernel, "--no-mountboot", "--no-bootloader", "--no-symlink", "--no-save-config", "--no-module-rebuild", "--no-clean", "--no-mrproper", "--no-integrated-initramfs", "--no-compress-initramfs", "--bootdir=STAGE", "--initramfs-filename=base.cpio", "--install", "initramfs"}
	default:
		return nil, errors.New("choose exactly one of --native BUSYBOX, --base IMAGE, --dracut RELEASE, or --genkernel TREE")
	}
	data, err := binary(arise)
	if err != nil {
		return nil, err
	}
	p.payload, p.Digest = data, digest(data)
	if native != "" {
		p.shell, err = busyBox(native, data)
		if err != nil {
			return nil, fmt.Errorf("BusyBox: %w", err)
		}
		p.BusyBoxDigest = digest(p.shell)
	}
	if base != "" && output == "" {
		if _, err = copyBase(io.Discard, base); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *Plan) Build(ctx context.Context, logs io.Writer) error {
	if p.Blocked() {
		return errors.New("required kernel options must be built in")
	}
	if p.Output == "" {
		return errors.New("supply an output path")
	}
	base := p.Base
	if len(p.Command) > 0 {
		dir, err := os.MkdirTemp("", "maize-rescue-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if !simplePath.MatchString(dir) {
			return errors.New("unsafe temporary directory for builder")
		}
		args := append([]string(nil), p.Command[1:]...)
		for i, arg := range args {
			if arg == "STAGE/base.cpio" || arg == "--bootdir=STAGE" {
				args[i] = strings.Replace(arg, "STAGE", dir, 1)
			}
		}
		cmd := exec.CommandContext(ctx, p.Command[0], args...)
		cmd.Stdout, cmd.Stderr = logs, logs
		if err = cmd.Run(); err != nil {
			return fmt.Errorf("build base with %s: %w", p.Command[0], err)
		}
		base = filepath.Join(dir, "base.cpio")
	}
	err := fileutil.CreateAtomic(p.Output, func(w io.Writer) error {
		if p.BusyBox != "" {
			image := countingWriter{Writer: w}
			if err := p.nativeImage(&image); err != nil {
				return err
			}
			p.Bytes = image.size
			return ctx.Err()
		}
		n, err := copyBase(w, base)
		if err != nil {
			return err
		}
		overlay := countingWriter{Writer: w}
		if err = appendArise(&overlay, p.payload); err != nil {
			return err
		}
		p.Bytes = n + overlay.size
		return ctx.Err()
	})
	p.Created = err == nil
	return err
}

type countingWriter struct {
	io.Writer
	size int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.size += int64(n)
	return n, err
}
