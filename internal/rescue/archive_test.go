package rescue

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Small independent builder fixture. Include an early archive ahead of init.
func testBase() []byte {
	var b bytes.Buffer
	for i, name := range []string{"early_cpio", "TRAILER!!!", "./init", "TRAILER!!!"} {
		payload := ""
		if name == "./init" {
			payload = "#!/bin/sh\n"
		}
		fmt.Fprintf(&b, "070701%08x000081ED00000000000000000000000100000000%08x00000000000000000000000000000000%08x00000000%s%c", i+1, len(payload), len(name)+1, name, 0)
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
		b.WriteString(payload)
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
	}
	return b.Bytes()
}

func TestMalformedInputAndCollisions(t *testing.T) {
	data := testBase()
	if err := scan(bufio.NewReader(bytes.NewReader(data))); err != nil {
		t.Fatal(err)
	}
	var extra bytes.Buffer
	if err := appendArise(&extra, []byte("test")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, data[:110], data[:len(data)-1], bytes.ReplaceAll(data, []byte("./init"), []byte("noinit")), append(data, extra.Bytes()...), append(data, 1)} {
		if err := scan(bufio.NewReader(bytes.NewReader(bad))); err == nil {
			t.Fatalf("accepted %d invalid bytes", len(bad))
		}
	}
}

func write(t *testing.T, p string, body []byte) string {
	t.Helper()
	if err := os.WriteFile(p, body, 0700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBuildAndBackendStaging(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), []byte("module github.com/airencracken/arise/cmd/arise\n\ngo 1.26\n"))
	write(t, filepath.Join(dir, "main.go"), []byte("package main\nfunc main(){panic(\"do not execute\")}\n"))
	binary := filepath.Join(dir, "arise")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", binary, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOPROXY=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	if _, err := PrepareImage("", "", "", binary, binary, ""); err == nil {
		t.Fatal("accepted a static Go program as BusyBox")
	}
	// Model the BusyBox applet table without running the fixture. The init
	// loop needs sleep even when the interactive shell fails immediately.
	stub, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	stub = bytes.ReplaceAll(stub, []byte("\x00sleep\x00"), []byte("\x00other\x00"))
	stub = append(stub, "BusyBox v1.0\x00sh\x00mount\x00"...)
	shell := write(t, filepath.Join(dir, "busybox"), stub)
	if _, err := PrepareImage("", "", "", shell, binary, ""); err == nil || !strings.Contains(err.Error(), "sleep") {
		t.Fatalf("missing sleep applet: %v", err)
	}
	write(t, shell, append(stub, "sleep\x00"...))
	if _, err := PrepareImage("", "", "", shell, binary, ""); err != nil {
		t.Fatal(err)
	}
	base := testBase()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(base); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	file := write(t, filepath.Join(dir, "base.gz"), compressed.Bytes())
	t.Setenv("TEST_IMAGE", file)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	write(t, filepath.Join(dir, "dracut"), []byte(`#!/bin/sh
[ "$1" = --no-compress ] && [ "$3" = 6.11 ] || exit 12
cp "$TEST_IMAGE" "$2"
`))
	write(t, filepath.Join(dir, "genkernel"), []byte(`#!/bin/sh
for arg in "$@"; do
	case "$arg" in
	--bootdir=*) dest=${arg#--bootdir=} ;;
	--no-bootloader) safe=yes ;;
	esac
done
[ "$safe" = yes ] && [ -n "$dest" ] && [ "$dest" != /boot ] || exit 14
cp "$TEST_IMAGE" "$dest/base.cpio"
`))
	var previous []byte
	for i, arg := range [][3]string{{file, "", ""}, {"", "6.11", ""}, {"", "", "/usr/src/linux"}} {
		output := filepath.Join(dir, fmt.Sprintf("%d.cpio", i))
		p, err := Prepare(arg[0], arg[1], arg[2], binary, output)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Build(t.Context(), io.Discard); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(output)
		if err != nil || !bytes.HasPrefix(data, base) || !p.Created || int64(len(data)) != p.Bytes || !strings.Contains(p.Embed, output) {
			t.Fatalf("bad output: %v", err)
		}
		if previous != nil && !bytes.Equal(previous, data) {
			t.Fatal("non-reproducible image")
		}
		previous = data
		if err := p.Build(t.Context(), io.Discard); err == nil {
			t.Fatal("replaced existing file")
		}
		if st, err := os.Stat(output); err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("wrong permissions")
		}
	}
	bad := write(t, filepath.Join(dir, "bad.cpio"), base[:120])
	output := filepath.Join(dir, "failed.cpio")
	p, err := Prepare(bad, "", "", binary, output)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Build(t.Context(), io.Discard); err == nil {
		t.Fatal("accepted broken archive")
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatal("published partial file")
	}
	if _, err := Prepare(file, "", "", bad, output); err == nil {
		t.Fatal("accepted non-ELF payload")
	}
	if _, err := Prepare("", "--evil", "", binary, output); err == nil {
		t.Fatal("accepted option as release")
	}
}

func TestNativeImage(t *testing.T) {
	dir := t.TempDir()
	bin, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	// Test the writer independently of the input executable validation.
	p := Plan{BusyBox: "/bin/busybox", shell: []byte("static shell"), payload: []byte("static arise"), Output: filepath.Join(dir, "new.cpio")}
	if err := p.Build(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p.Output)
	if err != nil || !p.Created || int64(len(data)) != p.Bytes {
		t.Fatal(err, p.Bytes)
	}
	for _, text := range []string{"dev/console", "bin/busybox", "init\x00", "#!/bin/busybox sh", "arise\x00", "static arise", "static shell", "TRAILER!!!"} {
		if !bytes.Contains(data, []byte(text)) {
			t.Fatal("missing", text)
		}
	}
	if err := p.Build(t.Context(), io.Discard); err == nil {
		t.Fatal("clobbered rescue image")
	}
	var again bytes.Buffer
	if err := p.nativeImage(&again); err != nil || !bytes.Equal(again.Bytes(), data) {
		t.Fatal("non-reproducible image", err)
	}
	if err := p.nativeImage(io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareImage("other", "", "", "busybox", "arise", ""); err == nil || !strings.Contains(err.Error(), "combined") {
		t.Fatal("ambiguous source", err)
	}
	if _, err := busyBox(write(t, filepath.Join(dir, "invalid"), bin[:128]), bin); err == nil {
		t.Fatal("accepted invalid busybox")
	}
}
