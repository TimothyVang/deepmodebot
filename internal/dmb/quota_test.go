package dmb

import (
	"testing"
)

func Test_Quota_QuotaLimitsBySizeAndMergeGate(t *testing.T) {
	if computeQuotaPlan("S", "", 30, false, "", false, false).MaxSubagentsPerTask != 0 {
		t.Fatal("assert failed: computeQuotaPlan(\"S\", \"\", 30, false, \"\", false, false).MaxSubagentsPerTask != 0")
	}
	if computeQuotaPlan("S", "", 31, false, "", true, false).MaxParallelWorktrees != 1 {
		t.Fatal("assert failed: computeQuotaPlan(\"S\", \"\", 31, false, \"\", true, false).MaxParallelWorktrees != 1")
	}
	if computeQuotaPlan("M", "", 250, false, "", false, false).MaxSubagentsPerTask != 1 {
		t.Fatal("assert failed: computeQuotaPlan(\"M\", \"\", 250, false, \"\", false, false).MaxSubagentsPerTask != 1")
	}
	if computeQuotaPlan("M", "", 251, false, "", false, false).MaxSubagentsPerTask != 3 {
		t.Fatal("assert failed: computeQuotaPlan(\"M\", \"\", 251, false, \"\", false, false).MaxSubagentsPerTask != 3")
	}
	if computeQuotaPlan("L", "", 800, false, "", false, false).MaxReviewSubagents != 1 {
		t.Fatal("assert failed: computeQuotaPlan(\"L\", \"\", 800, false, \"\", false, false).MaxReviewSubagents != 1")
	}
	if computeQuotaPlan("L", "", 801, false, "", false, false).MaxReviewSubagents != 2 {
		t.Fatal("assert failed: computeQuotaPlan(\"L\", \"\", 801, false, \"\", false, false).MaxReviewSubagents != 2")
	}
	if computeQuotaPlan("S", "", 0, true, "", false, true).MaxSubagentsPerTask != 5 {
		t.Fatal("assert failed: computeQuotaPlan(\"S\", \"\", 0, true, \"\", false, true).MaxSubagentsPerTask != 5")
	}
	if computeQuotaPlan("S", "", 0, false, "", false, true).PanelSeats != 3 {
		t.Fatal("assert failed: computeQuotaPlan(\"S\", \"\", 0, false, \"\", false, true).PanelSeats != 3")
	}
	if computeQuotaPlan("L", "pr-review", 1000, true, "", false, false).MaxSubagentsPerTask != 0 {
		t.Fatal("assert failed: computeQuotaPlan(\"L\", \"pr-review\", 1000, true, \"\", false, false).MaxSubagentsPerTask != 0")
	}
	nested := computeQuotaPlan("L", "", 900, true, "swarm", false, true)
	if nested.PanelSeats != 3 {
		t.Fatal("assert failed: nested.PanelSeats != 3")
	}
	if quotaHint(nested) != "Task budget nested-single-pass: at most 0 subagents, 0 reviewers, 1 review rounds. delta-only-inline." {
		t.Fatal("assert failed: quotaHint(nested) != \"Task budget nested-single-pass: at most 0 subagents, 0 reviewers, 1 review rounds. delta-only-inline.\"")
	}
}

func Test_Quota_QuotaNumstatTracksBinaryTabNewlineAndUntrackedFilenames(t *testing.T) {
	rules := quotaRules()
	found := quotaNumstat(rules, "20\t10\ta\tb\nc\x00-\t-\tlogo.png\x00", "a.txt\x00", false)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.Lines == 30 && found.Files == 3 && found.UnknownSize) {
		t.Fatal("assert failed: !(found.Lines == 30 && found.Files == 3 && found.UnknownSize)")
	}
	if quotaSize(*found, "S") != "M" {
		t.Fatal("assert failed: quotaSize(*found, \"S\") != \"M\"")
	}
	found2 := quotaNumstat(rules, "0\t2\ta\ta/auth.rs\x00", "", false)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Sensitive && quotaSize(*found2, "S") == "L") {
		t.Fatal("assert failed: !(found2.Sensitive && quotaSize(*found2, \"S\") == \"L\")")
	}
	if quotaNumstat(rules, "broken", "", false) != nil {
		t.Fatal("assert failed: quotaNumstat(rules, \"broken\", \"\", false) != nil")
	}
	if quotaSize(ChangeSummary{Files: 9}, "") != "L" {
		t.Fatal("assert failed: quotaSize(ChangeSummary{Files: 9}, \"\") != \"L\"")
	}
	if quotaSize(ChangeSummary{Files: 1}, "") != "S" {
		t.Fatal("assert failed: quotaSize(ChangeSummary{Files: 1}, \"\") != \"S\"")
	}
	if quotaSize(ChangeSummary{}, "") != "M" {
		t.Fatal("assert failed: quotaSize(ChangeSummary{}, \"\") != \"M\"")
	}
}

func Test_Quota_QuotaPromptRulesDistinguishQuestionsLargeRequestsAndNegatedOptOuts(t *testing.T) {
	rules := quotaRules()
	for _, text := range []string{"what is auth?", "explain this", "review PR #12"} {
		if quotaRequested(rules, text, text, quotaClassify(rules, text)) != "none" {
			t.Fatal("assert failed: quotaRequested(rules, text, text, quotaClassify(rules, text)) != \"none\"")
		}
	}
	for _, text2 := range []string{"fix the typo in README.md", "minimal fix", "skip hardcore"} {
		if quotaRequested(rules, text2, text2, quotaClassify(rules, text2)) != "S" {
			t.Fatal("assert failed: quotaRequested(rules, text2, text2, quotaClassify(rules, text2)) != \"S\"")
		}
	}
	if quotaMinimal(rules, "do not make a minimal fix") {
		t.Fatal("assert failed: quotaMinimal(rules, \"do not make a minimal fix\")")
	}
	if !quotaMinimal(rules, "do not delay. minimal fix") {
		t.Fatal("assert failed: !quotaMinimal(rules, \"do not delay. minimal fix\")")
	}
	task := "implement a custom renderer"
	if quotaRequested(rules, task, task, quotaClassify(rules, task)) != "L" {
		t.Fatal("assert failed: quotaRequested(rules, task, task, quotaClassify(rules, task)) != \"L\"")
	}
	if !matches(rules, "sensitive", "update permissions") {
		t.Fatal("assert failed: !matches(rules, \"sensitive\", \"update permissions\")")
	}
	if quotaClassify(rules, "open a PR").Mode != "opening-a-pr" {
		t.Fatal("assert failed: quotaClassify(rules, \"open a PR\").Mode != \"opening-a-pr\"")
	}
	if quotaClassify(rules, "create a new app").Mode != "tournament" {
		t.Fatal("assert failed: quotaClassify(rules, \"create a new app\").Mode != \"tournament\"")
	}
	if quotaClassify(rules, "build a new app that computes totals").Mode != "prior-art" {
		t.Fatal("assert failed: quotaClassify(rules, \"build a new app that computes totals\").Mode != \"prior-art\"")
	}
}
