package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeFreeze_OutcomeFreezePreservesMaintenanceAndDiscriminatesOriginalFromReference(t *testing.T) {
	var files rt.Map[string, string]
	base := outcomeParse("ok 1 - base\n1..1", 0)
	original := outcomeParse("ok 1 - keep\nnot ok 2 - repair\n1..2", 1)
	solved := outcomeParse("ok 1 - repair\nok 2 - keep\n1..2", 0)
	oracle, err := freezeOracle(files, files, original, solved, base, base)
	if err != nil {
		t.Fatal(err)
	}
	if cockpitStrings(oracle, "fixes")[0] != "repair" {
		t.Fatal("assert failed: cockpitStrings(oracle, \"fixes\")[0] != \"repair\"")
	}
	if cockpitStrings(oracle, "maintenance")[0] != "keep" {
		t.Fatal("assert failed: cockpitStrings(oracle, \"maintenance\")[0] != \"keep\"")
	}
	v, err := outcomeVerdict(solved, base, oracle)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v, "approved") {
		t.Fatal("assert failed: !mcpBool(v, \"approved\")")
	}
	result := rt.Try(freezeOracle(files, files, solved, solved, base, base))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "oracle must discriminate original from reference") {
		t.Fatal("assert failed: !(ok && failure.Message == \"oracle must discriminate original from reference\")")
	}
	if rt.Try(freezeOracle(files, files, original, base, base, base)).Err == nil {
		t.Fatal("assert failed: rt.Try(freezeOracle(files, files, original, base, base, base)).Err == nil")
	}
}
