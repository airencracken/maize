package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAuditGeneratePreservesInputConfig(t *testing.T) {
	root := commandFixture(t)
	config := filepath.Join(root, "working.config")
	before := "CONFIG_CGROUPS=y\nCONFIG_NAMESPACES=y\nCONFIG_SECCOMP=y\n# CONFIG_SECCOMP_FILTER is not set\n"
	commandWrite(t, config, before)
	tree := commandKernelSourceFixture(t, root, "7.1.5-gentoo", "olddefconfig:\n\t@test -f \"$(KCONFIG_CONFIG)\"\n")
	var out, errs bytes.Buffer
	code := run([]string{"generate", "--root", root, "--config", config, "--kernel-tree", tree, "--output", config}, &out, &errs)
	after, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatalf("generation overwrote working input config (exit %d): %s", code, out.String())
	}
}
