package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionReportsReleaseAndRejectsExtraArguments(t *testing.T) {
	for _, command := range []string{"version", "--version"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{command}, &stdout, &stderr); code != 0 || stdout.String() != "maize "+version+"\n" || stderr.Len() != 0 {
			t.Fatalf("version command: %d %q %q", code, stdout.String(), stderr.String())
		}
		stdout.Reset()
		if code := run([]string{command, "extra"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "no arguments") {
			t.Fatalf("version arguments accepted: %d", code)
		}
	}
}
