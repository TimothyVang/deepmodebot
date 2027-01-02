package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GapCLI_LedgerCLIKeepsAbsentAnnotationsDistinctFromFalseAndOptionalRenderPaths(t *testing.T) {
	a, err := gapOptions("record-claim", []string{"--specific-to-source", "no"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(a.Specific, new(false)) {
		t.Fatal("assert failed: !rt.Equal(a.Specific, new(false))")
	}
	b, err := gapOptions("verify-research", []string{"--render", "--strict", "--min-support", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(b.Render, new("")) && b.Flags.Has("--strict") && rt.Equal(b.Threshold, new(float64(1.0)))) {
		t.Fatal("assert failed: !(rt.Equal(b.Render, new(\"\")) && b.Flags.Has(\"--strict\") && rt.Equal(b.Threshold, new(float64(1.0))))")
	}
	if rt.Try(gapOptions("verify-research", []string{"--min-support", "1.1"})).Err == nil {
		t.Fatal("assert failed: rt.Try(gapOptions(\"verify-research\", []string{\"--min-support\", \"1.1\"})).Err == nil")
	}
}
