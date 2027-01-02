package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_CiCLI_WorkflowApprovalChangesTheCacheIdentityOnlyForDirectLocalSlopSteps(t *testing.T) {
	wf := ciParse(`jobs:
  guard:
    steps:
      - run: dmb gate slop --root . --no-linters
      - run: dmb gate slop --root ../other
      - run: dmb gate slop && dmb check`)
	before, ok := wf.Jobs.GetClone("guard")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	ciApproveWorkflow(&wf)
	after, ok2 := wf.Jobs.GetClone("guard")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if ciJobDebug(before) == ciJobDebug(after) {
		t.Fatal("assert failed: ciJobDebug(before) == ciJobDebug(after)")
	}
	if after.Steps[0].Run != "dmb gate slop --root . --no-linters --allow-workflow-change" {
		t.Fatal("assert failed: after.Steps[0].Run != \"dmb gate slop --root . --no-linters --allow-workflow-change\"")
	}
	if !(after.Steps[1].Run == before.Steps[1].Run && after.Steps[2].Run == before.Steps[2].Run) {
		t.Fatal("assert failed: !(after.Steps[1].Run == before.Steps[1].Run && after.Steps[2].Run == before.Steps[2].Run)")
	}
	if ciLocalSlop("dmb gate slop\ndmb gate slop --root .") {
		t.Fatal("assert failed: ciLocalSlop(\"dmb gate slop\\ndmb gate slop --root .\")")
	}
}

func Test_CiCLI_CISelectionPreservesPrerequisitesAndExcludesUnrelatedJobs(t *testing.T) {
	wf := ciParse(`jobs:
  a:
  b:
    needs: a
  c:
    needs: b
  d:`)
	var ids rt.Set[string]
	ids.Insert("c")
	selected, err := ciSubset(wf, ids)
	if err != nil {
		t.Fatal(err)
	}
	if !(selected.Jobs.Len() == 3 && selected.Jobs.Has("a") && !selected.Jobs.Has("d")) {
		t.Fatal("assert failed: !(selected.Jobs.Len() == 3 && selected.Jobs.Has(\"a\") && !selected.Jobs.Has(\"d\"))")
	}
	ids.Insert("absent")
	if rt.Try(ciSubset(wf, ids)).Err == nil {
		t.Fatal("assert failed: rt.Try(ciSubset(wf, ids)).Err == nil")
	}
	if ciDuration(1.007, true) != "1.007" {
		t.Fatal("assert failed: ciDuration(1.007, true) != \"1.007\"")
	}
	if ciDuration(1.999, false) != "2.00" {
		t.Fatal("assert failed: ciDuration(1.999, false) != \"2.00\"")
	}
}
