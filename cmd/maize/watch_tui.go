//go:build tui

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/airencracken/maize/internal/review"
)

type watchMsg struct {
	report review.DeviceReport
	err    error
}
type record struct {
	time  string
	event review.DeviceEvent
}
type watchDesk struct {
	ctx                        context.Context
	monitor                    *review.Monitor
	records                    []record
	report                     review.DeviceReport
	width, height, pos, offset int
	unbound, plain             bool
	failure                    string
}

func watchUI(ctx context.Context, m *review.Monitor, unbound bool, out io.Writer) error {
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) || !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("interactive watch needs a terminal. Try maize watch --json")
	}
	_, plain := os.LookupEnv("NO_COLOR")
	d := &watchDesk{ctx: ctx, monitor: m, unbound: unbound, plain: plain}
	_, err := tea.NewProgram(d, tea.WithOutput(out), tea.WithContext(ctx)).Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (d *watchDesk) scan() tea.Msg { r, err := d.monitor.Poll(d.ctx); return watchMsg{r, err} }
func (d *watchDesk) Init() tea.Cmd { return d.scan }

func (d *watchDesk) visible() []record {
	var result []record
	for _, v := range d.records {
		if !d.unbound || v.event.Driver == "" {
			result = append(result, v)
		}
	}
	return result
}
func (d *watchDesk) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case watchMsg:
		if k.err != nil {
			d.failure = safe(k.err.Error())
		} else {
			d.failure = ""
			d.report = k.report
			var newRows []record
			for _, e := range k.report.Events {
				newRows = append(newRows, record{k.report.Time.Local().Format("15:04:05"), e})
				if d.pos > 0 && (!d.unbound || e.Driver == "") {
					d.pos++
				}
			}
			if len(newRows) > 0 {
				d.records = append(newRows, d.records...)
				d.records = d.records[:min(200, len(d.records))]
				d.pos = min(d.pos, max(0, len(d.visible())-1))
				if d.pos == 0 {
					d.offset = 0
				}
			}
		}
		return d, tea.Tick(time.Second, func(time.Time) tea.Msg { return d.scan() })
	case tea.WindowSizeMsg:
		d.width, d.height = k.Width, k.Height
	case tea.KeyPressMsg:
		switch k.String() {
		case "q", "ctrl+c":
			return d, tea.Quit
		case "j", "down":
			d.pos = min(d.pos+1, max(0, len(d.visible())-1))
		case "k", "up":
			d.pos = max(0, d.pos-1)
		case "u":
			d.unbound = !d.unbound
			d.pos = 0
		case "g", "home":
			d.pos = 0
		case "ctrl+d":
			d.offset++
			return d, nil
		case "ctrl+u":
			d.offset = max(0, d.offset-1)
			return d, nil
		}
		d.offset = 0
	}
	return d, nil
}

func (d *watchDesk) View() tea.View {
	v := tea.NewView(d.render())
	v.AltScreen = true
	return v
}

func (d *watchDesk) render() string {
	w, h := d.width, d.height
	if w < 64 || h < 15 {
		return "Maize   Resize to at least 64 x 15   q quit"
	}
	style := desk{plain: d.plain}
	rows := d.visible()
	mode := "All events"
	if d.unbound {
		mode = "Unbound events"
	}
	status := "Scanning..."
	if !d.report.Time.IsZero() {
		status = "Last scan " + d.report.Time.Local().Format("15:04:05")
	}
	if d.failure != "" {
		status = "Retrying   " + d.failure
	}
	title := style.paint(gold, " MAIZE ") + fmt.Sprintf(" / PCI + USB   %s   %d   ", mode, len(rows)) + safe(status)
	lines := []string{fit(title, w), style.paint(muted, strings.Repeat("─", w))}
	list := (h - 6) / 2
	start := max(0, min(len(rows)-list, d.pos-list/2))
	for i := range list {
		line := ""
		if j := start + i; j < len(rows) {
			r := rows[j]
			line = r.time + "   " + eventTitle(r.event)
			if j == d.pos {
				line = style.paint(mint, "> "+line)
			} else {
				line = "  " + line
			}
		}
		lines = append(lines, fit(line, w))
	}
	lines = append(lines, style.paint(muted, strings.Repeat("─", w)))
	detail := []string{"Waiting for a matching device. Plug it in now."}
	if len(rows) > 0 {
		e := rows[d.pos].event
		detail = append([]string{eventTitle(e)}, eventDetails(e, d.report.Tree)...)
	}
	detail = append(detail, d.report.Warnings...)
	if d.report.Reference != "" {
		detail = append(detail, "Reference  "+d.report.Reference)
	}
	wrapped := strings.Split(ansi.Wrap(safeLines(detail), w-2, ""), "\n")
	body := h - len(lines) - 2
	at := min(d.offset, max(0, len(wrapped)-body))
	lines = append(lines, wrapped[at:min(at+body, len(wrapped))]...)
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	lines = append(lines, fit(style.paint(muted, " "+safe(d.report.Modules)+"   Last 200 events"), w), fit(" j/k move   g newest   u unbound   Ctrl+d/u details   q quit", w))
	return strings.Join(lines, "\n")
}

func safeLines(lines []string) string {
	clean := slices.Clone(lines)
	for i, s := range clean {
		clean[i] = safe(s)
	}
	return strings.Join(clean, "\n")
}
