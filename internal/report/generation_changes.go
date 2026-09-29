package report

import (
	"fmt"
	"io"
	"sort"

	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
)

// WriteGenerationChanges compares the result with the working input, omitting
// absent-versus-disabled churn. A zero limit prints every effective change.
func WriteGenerationChanges(writer io.Writer, before, after kernel.Config, recommendations []recommend.Recommendation, limit int) error {
	symbols := make(map[kernel.Symbol]bool)
	for _, entry := range before.Entries() {
		symbols[entry.Symbol] = true
	}
	for _, entry := range after.Entries() {
		symbols[entry.Symbol] = true
	}
	ordered := make([]kernel.Symbol, 0, len(symbols))
	for symbol := range symbols {
		ordered = append(ordered, symbol)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	reasons := make(map[kernel.Symbol]recommend.Recommendation)
	for _, item := range recommendations {
		reasons[item.Symbol] = item
	}
	type change struct {
		symbol   kernel.Symbol
		old, new kernel.State
		reason   string
	}
	var changes []change
	for _, symbol := range ordered {
		old, new := kernel.No(), kernel.No()
		if entry, found := before.Get(symbol); found {
			old = entry.State
		}
		if entry, found := after.Get(symbol); found {
			new = entry.State
		}
		if old == new {
			continue
		}
		reason := "target Kconfig"
		if item, found := reasons[symbol]; found {
			reason = item.Detail
			if new != item.Desired {
				reason += "; adjusted by target Kconfig"
			}
		}
		changes = append(changes, change{symbol, old, new, reason})
	}
	if _, err := fmt.Fprintf(writer, "%d effective symbol changes from the input configuration\n", len(changes)); err != nil {
		return err
	}
	for index, item := range changes {
		if limit > 0 && index >= limit {
			_, err := fmt.Fprintf(writer, "  %d more changes; use --verbose to show all\n", len(changes)-index)
			return err
		}
		if _, err := fmt.Fprintf(writer, "  %s: %s -> %s (%s)\n", item.symbol.String(), item.old.ConfigValue(), item.new.ConfigValue(), item.reason); err != nil {
			return err
		}
	}
	return nil
}
