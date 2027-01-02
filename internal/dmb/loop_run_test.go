package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopRun_LoopCommandCostRespectsTheRemainingBudgetAndRoundsToFourDecimals(t *testing.T) {
	var fields rt.Map[string, string]
	fields.Insert("max_cost_usd", "1.0")
	v, ok := loopCostFields(fields, new(float64(0.7)), 0.4).Get("max_cost_usd")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "0.3" {
		t.Fatal("assert failed: v != \"0.3\"")
	}
	v2, ok2 := loopCostFields(fields, new(float64(0.7)), 0.8).Get("max_cost_usd")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "0" {
		t.Fatal("assert failed: v2 != \"0\"")
	}
	if loopCostString(1.0003, false) != "1.0003" {
		t.Fatal("assert failed: loopCostString(1.0003, false) != \"1.0003\"")
	}
	v3, ok3 := fields.Get("max_cost_usd")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "1.0" {
		t.Fatal("assert failed: v3 != \"1.0\"")
	}
}
