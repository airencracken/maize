//go:build tui

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/airencracken/maize/internal/review"
)

type desk struct {
	report                             *review.Report
	items                              []int
	width, height, pos, source, offset int
	query, message, output             string
	search, all, boot, pending, plain  bool
}

func reviewUI(r *review.Report, q string, all bool, path string, w io.Writer) error {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(f.Fd())) {
		return errors.New("interactive review needs a terminal. Try --json")
	}
	_, plain := os.LookupEnv("NO_COLOR")
	d := &desk{report: r, query: q, all: all, output: path, plain: plain}
	d.filter()
	_, err := tea.NewProgram(d, tea.WithOutput(w)).Run()
	return err
}
func (d *desk) Init() tea.Cmd { return nil }

func (d *desk) filter() {
	d.items = d.items[:0]
	for i, row := range d.report.Rows {
		if d.pending {
			if d.report.Pending[row.Symbol] == "" {
				continue
			}
		} else if !d.all && d.query == "" && row.Change == "same" {
			continue
		}
		if row.Matches(d.query) {
			d.items = append(d.items, i)
		}
	}
	d.pos = min(d.pos, max(0, len(d.items)-1))
}

func (d *desk) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		d.width, d.height = k.Width, k.Height
	case tea.KeyPressMsg:
		key := k.String()
		if key == "ctrl+c" {
			return d, tea.Quit
		}
		if d.search {
			switch key {
			case "enter":
				d.search = false
			case "esc":
				d.search = false
				d.query = ""
			case "backspace":
				if v := []rune(d.query); len(v) > 0 {
					d.query = string(v[:len(v)-1])
				}
			default:
				if len(d.query) < 128 {
					d.query += safe(k.Text)
				}
			}
			d.pos, d.offset = 0, 0
			d.filter()
			return d, nil
		}
		d.message = ""
		if key == "q" {
			return d, tea.Quit
		}
		if key == "b" || key == "esc" && d.boot {
			d.boot = !d.boot
			d.offset = 0
			return d, nil
		}
		if d.boot {
			switch key {
			case "j", "down":
				d.offset++
			case "k", "up":
				d.offset = max(0, d.offset-1)
			case "g":
				d.offset = 0
			}
			return d, nil
		}
		n := len(d.report.Sources)
		switch key {
		case "/":
			d.search = true
			d.query = ""
		case "esc":
			d.query = ""
			d.pending = false
			d.pos = 0
		case "a":
			d.all = !d.all
			d.pending = false
			d.pos = 0
		case "p":
			d.pending = !d.pending
			d.pos = 0
			d.query = ""
		case "j", "down":
			d.pos++
		case "k", "up":
			d.pos = max(0, d.pos-1)
		case "J", "pgdown":
			d.pos += max(1, d.height-7)
		case "K", "pgup":
			d.pos = max(0, d.pos-max(1, d.height-7))
		case "g", "home":
			d.pos = 0
		case "G", "end":
			d.pos = len(d.items)
		case "l", "right", "tab":
			d.source = (d.source + 1) % n
		case "h", "left":
			d.source = (d.source + n - 1) % n
		case "ctrl+d":
			d.offset++
			return d, nil
		case "ctrl+u":
			d.offset = max(0, d.offset-1)
			return d, nil
		case "space", " ", "u":
			if len(d.items) == 0 {
				return d, nil
			}
			row := d.report.Rows[d.items[d.pos]]
			id := d.report.Sources[d.source].ID
			switch {
			case key == "u" || d.report.Pending[row.Symbol] == id:
				delete(d.report.Pending, row.Symbol)
			case row.Values[id] == "":
				d.message = "No recorded value here. Missing does not mean disabled."
			case row.Values[id] == row.Values["target"]:
				d.message = "Already matches target. Press u to unstage."
			default:
				d.report.Pending[row.Symbol] = id
			}
		case "w":
			if d.output == "" {
				d.message = "Start with --output FILE to export a new fragment."
			} else if err := writeFragment(d.report, d.output); err != nil {
				d.message = safe(err.Error())
			} else {
				d.message = "Wrote unvalidated fragment  " + safe(d.output)
			}
		}
		d.offset = 0
		switch key {
		case "esc", "a", "p", "/", "space", " ", "u":
			d.filter()
		default:
			d.pos = min(d.pos, max(0, len(d.items)-1))
		}
	}
	return d, nil
}

func (d *desk) paint(color, txt string) string {
	if d.plain {
		return txt
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Bold(true).Render(txt)
}

const (
	gold  = "#F5C460"
	mint  = "#65DDB5"
	muted = "#95A4BD"
	rose  = "#FF927F"
)

func fit(s string, n int) string {
	t := ansi.Truncate(s, n, "…")
	return t + strings.Repeat(" ", max(0, n-ansi.StringWidth(t)))
}
func (d *desk) details(row review.Row) []string {
	lines := []string{d.paint(gold, row.Symbol), safe(row.Prompt)}
	for i, src := range d.report.Sources {
		v := row.Values[src.ID]
		if v == "" {
			v = "(absent)"
		}
		if d.report.Pending[row.Symbol] == src.ID {
			v += "   staged"
		}
		line := fmt.Sprintf("  %-7s %s", src.ID, safe(v))
		if src.Release != "" {
			line += "  " + safe(src.Release)
		}
		if i == d.source {
			line = d.paint(mint, ">"+line[1:])
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", safe(d.report.Sources[d.source].Path), "")
	switch row.Change {
	case "disabled", "modular":
		lines = append(lines, d.paint(rose, "Check early boot dependencies."), "A module needed before mounting", "root must be available early.")
	case "missing":
		lines = append(lines, "Absent from the target config.", "This does not imply disabled.")
	case "history":
		lines = append(lines, "Base and target agree.", "Other saved configs differ.")
	}
	if len(row.Depends) > 0 {
		lines = append(lines, "", "Depends on "+safe(strings.Join(row.Depends, " && ")))
	}
	if row.Location != "" {
		lines = append(lines, safe(row.Location), safe(row.Help))
	} else {
		lines = append(lines, "", "Use --kernel-tree for Kconfig help.")
	}
	return lines
}

func (d *desk) View() tea.View {
	v := tea.NewView(d.render())
	v.AltScreen = true
	return v
}

func (d *desk) render() string {
	w, h := d.width, d.height
	if w < 64 || h < 15 {
		return "Maize   Resize to at least 64 x 15   q quit"
	}
	mode := "Changes"
	if d.all {
		mode = "All symbols"
	}
	if d.pending {
		mode = "Pending"
	}
	if d.boot {
		mode = "Sources and boot"
	}
	header := d.paint(gold, " MAIZE ") + " / " + mode + fmt.Sprintf("    %d matches    ", len(d.items)) + d.paint(mint, fmt.Sprintf("%d staged", len(d.report.Pending)))
	rule := d.paint(muted, strings.Repeat("─", w))
	lines := []string{fit(header, w), rule}
	body := h - 6
	footer := " j/k move   J/K page   / find   a all   p pending   b boot   q quit"
	hint := " h/l source   space take   u undo   w write fragment   Ctrl+d/u help"
	left := w / 2
	extra := 0
	if w >= 96 {
		extra = 8
	}
	var detail []string
	if d.boot {
		detail = contextLines(d.report)
		left = 0
		footer = " j/k scroll   g top   b return   q quit"
		hint = " Boot entries do not establish bootability or the active default."
	} else if len(d.items) > 0 {
		detail = d.details(d.report.Rows[d.items[d.pos]])
	} else {
		detail = []string{"No matches.", "Esc clears filters. Try a for all."}
	}
	var wrapped []string
	for _, line := range detail {
		wrapped = append(wrapped, strings.Split(ansi.Hardwrap(line, w-left-3, true), "\n")...)
	}
	detailStart := min(d.offset, max(0, len(wrapped)-body))
	start := max(0, min(d.pos-(body-1)/2, len(d.items)-(body-1)))
	for i := 0; i < body; i++ {
		line := ""
		if !d.boot {
			if i == 0 {
				labels := ""
				if extra > 0 {
					labels = "B T +   "
				}
				line = d.paint(muted, fit("   SYMBOL", left-11-extra)+labels+"CHANGE")
			} else if j := start + i - 1; j < len(d.items) {
				row := d.report.Rows[d.items[j]]
				mark := " "
				if d.report.Pending[row.Symbol] != "" {
					mark = "+"
				}
				values := ""
				if extra > 0 {
					for _, id := range []string{"base", "target", d.report.Pending[row.Symbol]} {
						v := row.Values[id]
						if id == "" {
							v = " "
						} else if v == "" {
							v = "-"
						} else if v != "y" && v != "m" && v != "n" {
							v = "*"
						}
						values += v + " "
					}
					values += "  "
				}
				line = mark + " " + fit(strings.TrimPrefix(row.Symbol, "CONFIG_"), left-15-extra) + " " + values
				change := row.Change
				if row.Change == "disabled" || row.Change == "modular" {
					change = d.paint(rose, change)
				}
				if row.Change == "history" || row.Change == "same" {
					change = d.paint(muted, change)
				}
				line += change
				if j == d.pos {
					line = d.paint(mint, ">"+line)
				} else {
					line = " " + line
				}
			}
			line = fit(line, left) + d.paint(muted, "│ ")
		}
		if j := detailStart + i; j < len(wrapped) {
			line += wrapped[j]
		}
		lines = append(lines, ansi.Truncate(line, w, ""))
	}
	if d.query != "" {
		header = " /" + d.query
	} else {
		header = " y built-in   m module   n disabled   + staged   - absent"
		if extra > 0 {
			header += "   B base   T target   * value"
		}
	}
	if d.search {
		header = " Find /" + d.query + "_   Enter finish   Esc clear"
	}
	if d.message != "" {
		header = " " + d.message
	}
	lines = append(lines, rule, fit(d.paint(gold, header), w), fit(hint, w), fit(footer, w))
	return strings.Join(lines, "\n")
}

type rescueScreen struct {
	text                  string
	width, height, offset int
	build, confirmed      bool
}

func (s *rescueScreen) Init() tea.Cmd { return nil }
func (s *rescueScreen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = k.Width, k.Height
	case tea.KeyPressMsg:
		switch k.String() {
		case "q", "esc", "ctrl+c":
			return s, tea.Quit
		case "j", "down":
			s.offset++
		case "k", "up":
			s.offset = max(0, s.offset-1)
		case "y":
			if s.build {
				s.confirmed = true
				return s, tea.Quit
			}
		}
	}
	return s, nil
}
func (s *rescueScreen) View() tea.View {
	hint := "j/k scroll   q close"
	if s.build {
		hint = "y create new file   j/k scroll   q cancel"
	}
	lines := strings.Split(ansi.Hardwrap(s.text, max(1, s.width-2), true), "\n")
	n := max(1, s.height-4)
	start := min(s.offset, max(0, len(lines)-n))
	v := tea.NewView(" MAIZE  /  Rescue\n\n" + strings.Join(lines[start:min(len(lines), start+n)], "\n") + "\n" + hint)
	v.AltScreen = true
	return v
}
func rescueUI(text string, build bool, w io.Writer) (bool, error) {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(f.Fd())) {
		return false, errors.New("interactive rescue needs a terminal")
	}
	s := &rescueScreen{text: text, build: build}
	_, err := tea.NewProgram(s, tea.WithOutput(w)).Run()
	return s.confirmed, err
}
