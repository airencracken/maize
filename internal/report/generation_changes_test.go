package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
)

func TestGenerationChangesExplainInputDiffWithoutDisabledChurn(t *testing.T) {
	before, err := kernel.ParseConfig("before", strings.NewReader("CONFIG_BOOT=y\n# CONFIG_OLD is not set\n"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := kernel.ParseConfig("after", strings.NewReader("CONFIG_BOOT=y\nCONFIG_SECURITY=y\nCONFIG_ADDED=m\n# CONFIG_NEW is not set\n"))
	if err != nil {
		t.Fatal(err)
	}
	symbol, _ := kernel.ParseSymbol("SECURITY")
	var output bytes.Buffer
	recommendations := []recommend.Recommendation{{Symbol: symbol, Desired: kernel.Yes(), Detail: "installed application requires security"}}
	if err := WriteGenerationChanges(&output, before, after, recommendations, 1); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "2 effective symbol changes") || !strings.Contains(output.String(), "CONFIG_ADDED: n -> m (target Kconfig)") || !strings.Contains(output.String(), "1 more changes") || strings.Contains(output.String(), "CONFIG_OLD") || strings.Contains(output.String(), "CONFIG_NEW") {
		t.Fatal(output.String())
	}
	output.Reset()
	if err := WriteGenerationChanges(&output, before, after, recommendations, 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "CONFIG_SECURITY: n -> y (installed application requires security)") {
		t.Fatal(output.String())
	}
}
