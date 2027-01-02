// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/readiness"
)

func TestReviewTarget(t *testing.T) {
	dir := t.TempDir()
	invoke := func(want int, args ...string) string {
		t.Helper()
		var out, err bytes.Buffer
		if got := run(args, &out, &err); got != want {
			t.Fatalf("got %d for %v: %s %s", got, args, out.String(), err.String())
		}
		return out.String()
	}
	for _, cmd := range []string{"compare"} {
		invoke(2, cmd)
		invoke(2, cmd, "--target", dir, "--module-release", "custom")
		invoke(2, cmd, "--target", dir, "--running", "--json", "--tui")
		invoke(1, cmd, "--target", "/", "--running")
		args := []string{cmd, "--target", dir, "--running"}
		human := invoke(1, args...)
		var report readiness.Report
		data := invoke(1, append(args, "--json")...)
		if err := json.Unmarshal([]byte(data), &report); err != nil || report.Target != dir || !report.Blocked || report.Next == "" || !strings.Contains(human, report.Next) || report.Schema != "gentooling.readiness/v1" {
			t.Fatal(err, human, data)
		}
	}
}
