package dmb

import (
	"testing"
)

func Test_ImpactWorkflowRun_InterruptedAppJournalRetainsTheDispatchedPrefixWithoutClaimingSuccess(t *testing.T) {
	v, err := appGenerate(cockpitNum(7), 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := AppRun{Root: ".", Target: "desktop", Plan: v, Timeout: 1, ActionMs: 1}
	exit := AppExit{Code: 1, TimedOut: true, Diagnostic: ""}
	journal := "{\"event\":\"dispatch\",\"index\":0}\n{\"event\":"
	report := appReport(run, exit, journal, 0.1)
	if boardDisplay(report, "status", "") != "timeout" {
		t.Fatal("assert failed: boardDisplay(report, \"status\", \"\") != \"timeout\"")
	}
	v2, _ := report.Get("replay")
	if len(rulesRows(v2, "actions")) != 1 {
		t.Fatal("assert failed: len(rulesRows(v2, \"actions\")) != 1")
	}
	v3, _ := report.Get("plan")
	if len(rulesRows(v3, "actions")) != 3 {
		t.Fatal("assert failed: len(rulesRows(v3, \"actions\")) != 3")
	}
}
