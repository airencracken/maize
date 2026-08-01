package report

import (
	"fmt"
	"io"

	"github.com/airencracken/maize/internal/kernel"
)

// WriteGenerationValidation explains every candidate value changed by target
// Kconfig and closes with stable aggregate counts for the generated file.
func WriteGenerationValidation(
	writer io.Writer,
	candidate kernel.Config,
	validation kernel.TargetValidation,
) error {
	if _, err := fmt.Fprintln(writer, "\nTarget Kconfig resolution details:"); err != nil {
		return err
	}
	if len(validation.Changes) == 0 {
		if _, err := fmt.Fprintln(writer, "  no requested symbol values were adjusted"); err != nil {
			return err
		}
	} else {
		for _, change := range validation.Changes {
			if _, err := fmt.Fprintf(
				writer, "  %s: requested %s, resolved %s\n",
				change.Symbol.String(), change.Requested.ConfigValue(), change.Resolved.ConfigValue(),
			); err != nil {
				return err
			}
		}
	}
	requested := len(candidate.Entries())
	adjusted := len(validation.Changes)
	kept := requested - adjusted
	if kept < 0 {
		kept = 0
	}
	_, err := fmt.Fprintf(
		writer,
		"Generation summary: %d requested values kept, %d adjusted by target Kconfig, %d entries in final configuration\n",
		kept, adjusted, len(validation.Config.Entries()),
	)
	return err
}
