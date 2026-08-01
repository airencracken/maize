package report_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/report"
)

func TestWriteGenerationValidationListsChangesAndEndsWithSummary(t *testing.T) {
	t.Parallel()

	candidate := parseGenerationConfig(t, "candidate", "CONFIG_ALPHA=y\nCONFIG_BETA=m\nCONFIG_KEEP=y\n")
	validated := parseGenerationConfig(t, "validated", "# CONFIG_ALPHA is not set\nCONFIG_BETA=y\nCONFIG_KEEP=y\nCONFIG_NEW=y\n")
	validation := kernel.TargetValidation{
		Config: validated,
		Changes: []kernel.ValidationChange{
			{Symbol: "ALPHA", Requested: kernel.Yes(), Resolved: kernel.No()},
			{Symbol: "BETA", Requested: kernel.Module(), Resolved: kernel.Yes()},
		},
	}
	var output bytes.Buffer
	if err := report.WriteGenerationValidation(&output, candidate, validation); err != nil {
		t.Fatal(err)
	}
	want := "\nTarget Kconfig resolution details:\n" +
		"  CONFIG_ALPHA: requested y, resolved n\n" +
		"  CONFIG_BETA: requested m, resolved y\n" +
		"Generation summary: 1 requested values kept, 2 adjusted by target Kconfig, 4 entries in final configuration\n"
	if output.String() != want {
		t.Fatalf("generation report:\n%s\nwant:\n%s", output.String(), want)
	}
}

func TestWriteGenerationValidationReportsNoAdjustments(t *testing.T) {
	t.Parallel()

	config := parseGenerationConfig(t, "config", "CONFIG_KEEP=y\n")
	var output bytes.Buffer
	if err := report.WriteGenerationValidation(
		&output, config, kernel.TargetValidation{Config: config},
	); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "no requested symbol values were adjusted") ||
		!strings.HasSuffix(output.String(), "Generation summary: 1 requested values kept, 0 adjusted by target Kconfig, 1 entries in final configuration\n") {
		t.Fatalf("generation report:\n%s", output.String())
	}
}

func TestWriteGenerationValidationPropagatesWriterFailure(t *testing.T) {
	t.Parallel()

	config := parseGenerationConfig(t, "config", "CONFIG_KEEP=y\n")
	err := report.WriteGenerationValidation(
		generationFailingWriter{}, config, kernel.TargetValidation{Config: config},
	)
	if err == nil {
		t.Fatal("writer failure was ignored")
	}
}

func parseGenerationConfig(t *testing.T, name, value string) kernel.Config {
	t.Helper()
	config, err := kernel.ParseConfig(name, strings.NewReader(value))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

type generationFailingWriter struct{}

func (generationFailingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}
