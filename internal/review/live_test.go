package review

import (
	"strings"
	"testing"

	"github.com/airencracken/maize/internal/domain"
	"github.com/airencracken/maize/internal/kernel"
	"github.com/airencracken/maize/internal/recommend"
)

func TestLiveEffects(t *testing.T) {
	config := func(body string) kernel.Config {
		c, err := kernel.ParseConfig("fixture", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	s := Simulator{
		before: config("CONFIG_EXT4_FS=y\nCONFIG_A=y\nCONFIG_B=m\nCONFIG_DRIVER=y\nCONFIG_Z=n\n"),
		requirements: map[kernel.Symbol][]recommend.Recommendation{
			"B":       {{Symbol: "B", Desired: kernel.Yes(), AnyEnabled: true, Detail: "enabled", Evidence: []domain.Evidence{{Source: "cat/pkg-1"}}}},
			"EXT4_FS": {{Symbol: "EXT4_FS", Desired: kernel.Module()}},
		},
	}
	after := config("CONFIG_EXT4_FS=m\nCONFIG_A=n\nCONFIG_NEW=y\nCONFIG_DRIVER=y\nCONFIG_Z=n\n")
	p := s.compare(after, map[kernel.Symbol]kernel.State{"A": kernel.No(), "EXT4_FS": kernel.Module()})
	if len(p.Changes) != 4 || p.Rejected != 0 {
		t.Fatal(p)
	}
	bySymbol := map[string]Effect{}
	for _, e := range p.Changes {
		bySymbol[e.Symbol] = e
	}
	ext := bySymbol["CONFIG_EXT4_FS"]
	if ext.Boot == "" || !ext.Requirements[0].Satisfied {
		t.Fatal(ext)
	}
	b := bySymbol["CONFIG_B"]
	if b.Requested != "" || b.After != "" || !b.Requirements[0].WasSatisfied || b.Requirements[0].Satisfied || b.Requirements[0].Sources[0] != "cat/pkg-1" {
		t.Fatal(b)
	}
	if bySymbol["CONFIG_NEW"].After != "y" {
		t.Fatal(p)
	}
}

func TestSelectHintsAreConditional(t *testing.T) {
	cfg, err := kernel.ParseConfig("test", strings.NewReader("CONFIG_CPU=y\nCONFIG_HW=y\nCONFIG_OFF=n\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := Simulator{before: cfg, selectors: map[kernel.Symbol][]selector{"CPU": {{"HW", "CPU if !X"}, {"OFF", "CPU"}}}}
	p := s.compare(cfg, map[kernel.Symbol]kernel.State{"CPU": kernel.No()})
	if p.Rejected != 1 || len(p.Changes[0].Hints) != 1 || !strings.Contains(p.Changes[0].Hints[0], "CONFIG_HW=y has select CPU if !X") {
		t.Fatal(p)
	}
}
