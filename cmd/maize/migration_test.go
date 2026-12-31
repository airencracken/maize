// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/rescue"
)

func TestBootMigrationCLI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry")
	if err := os.WriteFile(path, []byte("root=/dev/vda rootfstype=ext4 quiet"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"boot", "migrate", "--from", "genkernel", "--cmdline", path}
	var out, stderr bytes.Buffer
	if code := run(args, &out, &stderr); code != 0 || !strings.Contains(out.String(), "Outer device") || !strings.Contains(out.String(), "awaken kernel stage --initramfs maize") {
		t.Fatal(code, out.String(), stderr.String())
	}
	for _, tc := range []struct {
		args []string
		code int
	}{{[]string{"--json"}, 0}, {[]string{"--json", "--fs", "xfs"}, 1}, {[]string{"--json", "--tui"}, 2}, {[]string{"--apply"}, 2}} {
		out.Reset()
		if code := run(append(args, tc.args...), &out, &stderr); code != tc.code {
			t.Fatal(code, out.String(), stderr.String())
		}
		if tc.code == 2 {
			continue
		}
		var p rescue.Migration
		if err := json.Unmarshal(out.Bytes(), &p); err != nil || p.Schema != "maize.boot-migration/v1" || !p.ReadOnly || (len(p.Blockers) > 0) != (tc.code == 1) || (len(p.Boot) > 0) != (tc.code == 0) {
			t.Fatal(err, p)
		}
	}
}
