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

func TestLiveCLISeparateBaselineAndRefusal(t *testing.T) {
	root := t.TempDir()
	tree := filepath.Join(root, "linux-6.12")
	if err := os.MkdirAll(filepath.Join(tree, "scripts/kconfig"), 0755); err != nil {
		t.Fatal(err)
	}
	// Normalize OLD away in both runs. MODULES is selectable, and the
	// hidden feature disappears only when its parent is disabled.
	for name, body := range map[string]string{
		"Kconfig":  "config MODULES\n bool \"Module support\"\nconfig HIDDEN\n bool\n depends on MODULES\nconfig STATIC\n bool\n select MODULES\n",
		"Makefile": "all:\n",
		"scripts/kconfig/conf": `#!/bin/sh
if grep -q '^# CONFIG_MODULES is not set' "$KCONFIG_CONFIG"; then
	printf '# CONFIG_MODULES is not set\nCONFIG_STATIC=y\n' > "$KCONFIG_CONFIG" || exit 1
else
	printf 'CONFIG_MODULES=y\nCONFIG_STATIC=y\nCONFIG_HIDDEN=y\n' > "$KCONFIG_CONFIG" || exit 1
fi
`,
	} {
		if err := os.WriteFile(filepath.Join(tree, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	input := filepath.Join(root, "old")
	const body = "CONFIG_MODULES=y\nCONFIG_STATIC=y\nCONFIG_OLD=y\n"
	if err := os.WriteFile(input, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	call := func(args ...string) int {
		out.Reset()
		diag.Reset()
		return run(append([]string{"review", "--root", root, "--baseline", input, "--config", input, "--kernel-tree", tree}, args...), &out, &diag)
	}
	if call("--set", "MODULES=n") == 0 || call("--live", "--set", "MODULES=m") == 0 || call("--live", "--set", "BOGUS=y") == 0 {
		t.Fatal("accepted invalid live input")
	}
	if call("--live", "--set", "MODULES=n", "--json") != 0 {
		t.Fatal(diag.String())
	}
	var got review.Report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Preview == nil || got.Schema != "maize.review/v2" {
		t.Fatal(err, out.String())
	}
	if len(got.Preview.Changes) != 2 || got.Preview.Changes[0].Boot == "" || got.Preview.Changes[1].Symbol != "CONFIG_HIDDEN" || got.Preview.Changes[1].Requested != "" {
		t.Fatal(got.Preview)
	}
	dest := filepath.Join(root, "fragment")
	if call("--live", "--set", "STATIC=n", "--output", dest) == 0 {
		t.Fatal("exported rejected edit")
	}
	if !strings.Contains(out.String(), "CONFIG_STATIC   y -> y   rejected n") || strings.Contains(out.String(), "Created") {
		t.Fatal(out.String(), diag.String())
	}
	if call("--live", "--set", "STATIC=n", "--output", dest, "--json") == 0 || json.Unmarshal(out.Bytes(), &got) != nil || got.Preview.Rejected != 1 || !strings.Contains(diag.String(), "cannot export") {
		t.Fatal(out.String(), diag.String())
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("output created")
	}
	if call("--live", "--set", "MODULES=n", "--output", dest) != 0 || !strings.Contains(out.String(), "indirect") {
		t.Fatal(out.String(), diag.String())
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "# CONFIG_MODULES is not set\n" {
		t.Fatal(err, string(data))
	}
	if data, err := os.ReadFile(input); err != nil || string(data) != body {
		t.Fatal("input modified")
	}
}

func TestModuleReleaseReview(t *testing.T) {
	root := t.TempDir()
	write := func(path, body string) {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("boot/config-6.15", "CONFIG_MODULES=y\n")
	for pkg, body := range map[string]string{
		"driver-1": "obj /lib/modules/6.15/extra/a.ko.gz hash 0\n",
		"match-1":  "obj /usr/lib/modules/6.15-local/extra/b.ko.xz hash 0\n",
		"empty-1":  "dir /usr\n",
	} {
		for f, b := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "INHERITED": "linux-mod-r1", "CONTENTS": body} {
			write("var/db/pkg/cat/"+pkg+"/"+f, b)
		}
	}
	var out, diag bytes.Buffer
	call := func(args ...string) int {
		out.Reset()
		diag.Reset()
		return run(append([]string{"review", "--root", root, "--module-release"}, args...), &out, &diag)
	}
	if call("6.15-local") != 0 || !strings.Contains(out.String(), "cat/driver-1   Rebuild candidate") || !strings.Contains(out.String(), "arise --pretend @module-rebuild") {
		t.Fatal(out.String(), diag.String())
	}
	var r review.Report
	if call("6.15-local", "--json") != 0 || json.Unmarshal(out.Bytes(), &r) != nil || r.Modules == nil || r.Modules.Release != "6.15-local" || len(r.Modules.Packages) != 3 {
		t.Fatal(out.String(), diag.String())
	}
	for i, want := range []string{"target_missing", "no_module_artifacts", "current"} {
		if r.Modules.Packages[i].State != want {
			t.Fatal(r.Modules)
		}
	}
	for _, invalid := range []string{"", "../bad"} {
		if call(invalid) == 0 {
			t.Fatal("accepted", invalid)
		}
	}
	if err := os.Remove(filepath.Join(root, "var/db/pkg/cat/match-1/CONTENTS")); err != nil {
		t.Fatal(err)
	}
	if call("6.15-local", "--json") == 0 || out.Len() != 0 || !strings.Contains(diag.String(), "cat/match-1/CONTENTS") {
		t.Fatal("reported partial inventory", out.String())
	}
}

func TestEvidenceTextAndUsage(t *testing.T) {
	var out, diag bytes.Buffer
	if rc := runReview([]string{"--evidence"}, &out, &diag); rc != 2 || !strings.Contains(diag.String(), "--kernel-tree") {
		t.Fatal(rc, diag.String())
	}
	row := review.Row{Symbol: "CONFIG_GPU", Running: "m", Evidence: []review.Evidence{{Kind: "device", Detail: "Renoir\x1b[H", Source: "drivers/Makefile:1"}}}
	if err := printReview(&out, &review.Report{Rows: []review.Row{row}}, false, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "Renoir") || !strings.Contains(out.String(), "drivers/Makefile:1") {
		t.Fatal(out.String())
	}
}
