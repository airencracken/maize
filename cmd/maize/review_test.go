package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/review"
)

func TestReviewCLI(t *testing.T) {
	dir := t.TempDir()
	base, target := filepath.Join(dir, "old"), filepath.Join(dir, "new")
	if err := os.WriteFile(base, []byte("CONFIG_EXT4_FS=y\nCONFIG_PCI=y\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("CONFIG_EXT4_FS=m\nCONFIG_PCI=y\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	call := func(args ...string) int {
		out.Reset()
		diagnostics.Reset()
		return run(append([]string{"review", "--root", dir, "--baseline", base, "--config", target}, args...), &out, &diagnostics)
	}
	if call() != 0 || !strings.Contains(out.String(), "modular") || strings.Contains(out.String(), "CONFIG_PCI") {
		t.Fatal(out.String(), diagnostics.String())
	}
	newPath := filepath.Join(dir, "rescue.fragment")
	if call("--json", "--take", "EXT4_FS=base", "--output", newPath) != 0 {
		t.Fatal(diagnostics.String())
	}
	var got review.Report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Schema != "maize.review/v1" || got.Pending["CONFIG_EXT4_FS"] != "base" {
		t.Fatal(err, out.String())
	}
	body, err := os.ReadFile(newPath)
	if err != nil || string(body) != "CONFIG_EXT4_FS=y\n" {
		t.Fatal(err, string(body))
	}
	if call("--take", "EXT4_FS=base", "--output", target) == 0 {
		t.Fatal("overwrote target")
	}
	if data, err := os.ReadFile(target); err != nil || !strings.Contains(string(data), "EXT4_FS=m") {
		t.Fatal("changed target")
	}
	if call("--take", "EXT4_FS=ref") == 0 || call("--tui", "--json") == 0 {
		t.Fatal("invalid options succeeded")
	}
}
