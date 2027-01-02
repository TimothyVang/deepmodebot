package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactContractGate_ContractGateIndependentlyChecksCountsExitStatusAndSurvivors(t *testing.T) {
	gate, err := jsonx.Parse(`{"ok":true,"mutants":[{"status":"killed"}],"killed":1,"invalid":0,"survived":[],"survived_boundary":[],"timeouts":[],"violations":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := contractCheckResult(gate, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	if rt.Try(contractCheckResult(gate, 1)).Err == nil {
		t.Fatal("assert failed: rt.Try(contractCheckResult(gate, 1)).Err == nil")
	}
	if rt.Try(contractCheckResult(tourPut(gate, "invalid", cockpitNum(1)), 0)).Err == nil {
		t.Fatal("assert failed: rt.Try(contractCheckResult(tourPut(gate, \"invalid\", cockpitNum(1)), 0)).Err == nil")
	}
	v2, err := contractCheckResult(tourPut(tourPut(gate, "mutants", tourRows([]jsonx.Value{})), "killed", cockpitNum(0)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
}
