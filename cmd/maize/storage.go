package main

import (
	"fmt"
	"strings"

	"github.com/airencracken/maize/internal/review"
)

func storageLines(s *review.StorageReview) []string {
	if s == nil {
		return nil
	}
	t := s.Trace
	lines := []string{fmt.Sprintf("Root storage   %s   %s   %s", safe(t.Mount), safe(t.Filesystem), safe(t.Device))}
	for _, n := range t.Nodes {
		line := fmt.Sprintf("  %-8s %-11s %s", safe(n.Device), safe(n.Kind), safe(n.Name))
		for _, part := range []string{n.Mapping, n.Model, n.Driver, n.PCI} {
			if part != "" {
				line += "  " + safe(part)
			}
		}
		if len(n.Parents) != 0 {
			line += "  on " + safe(strings.Join(n.Parents, ", "))
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", "Input config   "+safe(s.Release))
	if s.Image != "" {
		lines = append(lines, "Image   "+safe(s.Image))
	}
	for _, c := range s.Checks {
		text := safe(c.Reason)
		if c.Symbol != "" {
			state := map[string]string{"m": "module", "y": "built in", "n": "disabled"}[c.State]
			if state == "" {
				state = "unknown"
			}
			text = fmt.Sprintf("%-10s %-24s %s", state, safe(c.Symbol), text)
		}
		lines = append(lines, "  "+text)
		if c.File != "" {
			status := "Check for " + c.File + " in early userspace"
			switch {
			case c.Found != "":
				status = "Found " + c.Found
			case s.Image == "":
			case s.Release != "" || c.Symbol == "":
				status = "No matching file found for " + c.File
			default:
				status = "Unknown release. Cannot match " + c.File
			}
			lines = append(lines, "    "+safe(status))
		}
	}
	for _, msg := range s.Warnings {
		lines = append(lines, "  "+safe(msg))
	}
	return append(lines, "File presence alone cannot confirm bootability. Check dependencies and startup scripts.", "")
}
