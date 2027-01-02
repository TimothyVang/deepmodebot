package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopCLI_LoopOptionsEnforcePositiveLimitsAndScopeRatchetControlsToTheirActions(t *testing.T) {
	o, err := loopParseCLIOpts("improve", []string{"goal.md", "--cycles", "2", "--net-negative", "--max-cost", "0.07", "--fresh"})
	if err != nil {
		t.Fatal(err)
	}
	if !(o.RatchetFlag && o.NetNegativeFlag && o.Fresh && rt.Equal(o.CyclesOpt, new(2))) {
		t.Fatal("assert failed: !(o.RatchetFlag && o.NetNegativeFlag && o.Fresh && rt.Equal(o.CyclesOpt, new(2)))")
	}
	if rt.Try(loopParseCLIOpts("check", []string{"--ratchet"})).Err == nil {
		t.Fatal("assert failed: rt.Try(loopParseCLIOpts(\"check\", []string{\"--ratchet\"})).Err == nil")
	}
	if rt.Try(loopParseCLIOpts("audit", []string{"--sprint", "0"})).Err == nil {
		t.Fatal("assert failed: rt.Try(loopParseCLIOpts(\"audit\", []string{\"--sprint\", \"0\"})).Err == nil")
	}
	for _, cost := range []string{"nan", "1e9999", "-1", "0", ""} {
		if rt.Try(loopParsePositiveCostUsd(cost, "cap")).Err == nil {
			t.Fatal("assert failed: rt.Try(loopParsePositiveCostUsd(cost, \"cap\")).Err == nil")
		}
	}
}
