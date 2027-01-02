package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DiffPlan_DiffPlanGroupsSortedChangesAndPreservesMeaningfulCountsForOversizedFiles(t *testing.T) {
	patch := strings.Join([]string{"diff --git a/src/app.py b/src/app.py", "--- a/src/app.py", "+++ b/src/app.py", "@@ -1 +1 @@", "-old", "+new", "diff --git a/src/auth.py b/src/auth.py", "new file mode 100644", "+one", "+two", "diff --git a/tests/test_app.py b/tests/test_app.py", "new file mode 100644", "+test", "diff --git a/package-lock.json b/package-lock.json", "+{}", "diff --git a/src/old.py b/src/old.py", "deleted file mode 100644", "-old", "diff --git a/src/big.py b/src/big.py", "+a", "+b", "+c", "diff --git a/gen/code.rs b/gen/code.rs", "+generated", "diff --git a/bundle.min.mjs b/bundle.min.mjs", "+min"}, "\n")
	opts, err := diffPlanArgs([]string{"--max-file-lines", "2", "--max-batch-lines", "2", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	plan := diffPlan("/repo", diffPatch(patch), opts)
	if !(plan.ReviewableCount == 4 && plan.ExcludedCount == 4) {
		t.Fatal("assert failed: !(plan.ReviewableCount == 4 && plan.ExcludedCount == 4)")
	}
	if !(len(plan.Batches) == 4 && plan.Batches[0].RuleGroup == "auth_security") {
		t.Fatal("assert failed: !(len(plan.Batches) == 4 && plan.Batches[0].RuleGroup == \"auth_security\")")
	}
	if !(plan.Batches[0].GuideStep == "1 of 4" && plan.Batches[0].Indices[0] == 3) {
		t.Fatal("assert failed: !(plan.Batches[0].GuideStep == \"1 of 4\" && plan.Batches[0].Indices[0] == 3)")
	}
	if !(plan.Batches[3].RuleGroup == "tests" && !plan.Reviewable[0].MeaningfulCode) {
		t.Fatal("assert failed: !(plan.Batches[3].RuleGroup == \"tests\" && !plan.Reviewable[0].MeaningfulCode)")
	}
	if plan.LocSummary.Badge != "Meaningful code +6 -1 · Total +10 -2" {
		t.Fatal("assert failed: plan.LocSummary.Badge != \"Meaningful code +6 -1 · Total +10 -2\"")
	}
	if !strings.Contains(diffPlanText(plan), "excluded: src/big.py (oversized (3 > 2 changed lines))") {
		t.Fatal("assert failed: !strings.Contains(diffPlanText(plan), \"excluded: src/big.py (oversized (3 > 2 changed lines))\")")
	}
	restored, err := jsonx.Decode[DiffPlan](jsonx.Encode(plan))
	if err != nil {
		t.Fatal(err)
	}
	if !(restored.ReviewableCount == 4 && restored.Excluded[0].Reason == "minified") {
		t.Fatal("assert failed: !(restored.ReviewableCount == 4 && restored.Excluded[0].Reason == \"minified\")")
	}
}

func Test_DiffPlan_DiffPlanHandlesNULDelimitedRenamesBinaryChangesAndLiteralTabs(t *testing.T) {
	records := diffStatus("R080\x00old\x00new\x00A\x00im\tge\x00")
	diffNumstat(&records, "4\t2\t\x00old\x00new\x00-\t-\tim\tge\x00")
	v, ok := records.Get("new")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Status != "R" {
		t.Fatal("assert failed: v.Status != \"R\"")
	}
	v2, ok2 := records.Get("new")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Added != 4 {
		t.Fatal("assert failed: v2.Added != 4")
	}
	v3, ok3 := records.Get("new")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Deleted != 2 {
		t.Fatal("assert failed: v3.Deleted != 2")
	}
	v4, ok4 := records.Get("im\tge")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !v4.Binary {
		t.Fatal("assert failed: !v4.Binary")
	}
	plan := diffPlan("/repo", records, DiffOptions{MaxFiles: 10, MaxLines: 400, MaxFile: 1500})
	if !(plan.Excluded[0].Reason == "binary" && plan.Batches[0].ChangedLines == 6) {
		t.Fatal("assert failed: !(plan.Excluded[0].Reason == \"binary\" && plan.Batches[0].ChangedLines == 6)")
	}
}

func Test_DiffPlan_DiffVerifyCountsReviewedPathsOnceValidatesReasonsAndTracksMissingFiles(t *testing.T) {
	plan := diffPlan("/repo", diffPatch("diff --git a/a b/a\ndiff --git a/b b/b\ndiff --git a/c b/c"), DiffOptions{MaxFiles: 10, MaxLines: 400, MaxFile: 1500})
	opts, err := diffVerifyArgs([]string{"plan", "--reviewed", "b", "b", "unknown", "--skipped", "b=overridden", "c=generated=local"})
	if err != nil {
		t.Fatal(err)
	}
	report := diffVerify(opts, plan, []string{})
	if !(!report.OK && rt.Equal(report.MissingFiles, []string{"a"}) && report.ReviewedFiles == 1 && report.SkippedFiles == 1) {
		t.Fatal("assert failed: !(!report.OK && rt.Equal(report.MissingFiles, []string{\"a\"}) && report.ReviewedFiles == 1 && report.SkippedFiles == 1)")
	}
	if report.CoverageRate != 0.3333 {
		t.Fatal("assert failed: report.CoverageRate != 0.3333")
	}
	v, ok := report.Skipped.Get("c")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "generated=local" {
		t.Fatal("assert failed: v != \"generated=local\"")
	}
	opts.All = true
	full := diffVerify(opts, plan, []string{})
	if !(full.OK && full.CoverageRate == 0.6667) {
		t.Fatal("assert failed: !(full.OK && full.CoverageRate == 0.6667)")
	}
	if diffVerifyText(full) != "coverage: 2/3 reviewable files (0 excluded, 1 skipped, rate=67%)" {
		t.Fatalf("%s", "assert failed: diffVerifyText(full) != \"coverage: 2/3 reviewable files (0 excluded, 1 skipped, rate=67%)\"")
	}
	if rt.Try(diffVerifyArgs([]string{"p", "--skipped", "x= "})).Err == nil {
		t.Fatal("assert failed: rt.Try(diffVerifyArgs([]string{\"p\", \"--skipped\", \"x= \"})).Err == nil")
	}
	if rt.Try(diffVerifyArgs([]string{"p", "--skipped", "x"})).Err == nil {
		t.Fatal("assert failed: rt.Try(diffVerifyArgs([]string{\"p\", \"--skipped\", \"x\"})).Err == nil")
	}
}

func Test_DiffPlan_DiffVerifyChecksFindingsAgainstRepositoryPathsAndActualLineCounts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.rs", "one\ntwo\n"); err != nil {
		t.Fatal(err)
	}
	plan := diffPlan("/repo", diffPatch("diff --git a/a.rs b/a.rs\n+one\n+two"), DiffOptions{MaxFiles: 10, MaxLines: 400, MaxFile: 1500})
	if err := diffSave(h, "/repo/plans/change.json", prettyJSON(jsonx.Encode(plan))); err != nil {
		t.Fatal(err)
	}
	opts, err := diffVerifyArgs([]string{"/repo/plans/change.json", "--all-reviewed", "--findings", "/repo/findings.json"})
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"findings":[{"path":"a.rs","line":0,"start_line":null},{"path":"a.rs","line":3,"start_line":2,"end_line":1},{"path":"../outside"},{"path":"missing"},{}]}`
	if err := h.Fs.WriteText("/repo/findings.json", raw); err != nil {
		t.Fatal(err)
	}
	report, err := diffCheck(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !(!report.OK && len(report.PositionErrors) == 5) {
		t.Fatal("assert failed: !(!report.OK && len(report.PositionErrors) == 5)")
	}
	if report.PositionErrors[0] != "finding #2: a.rs:3 out of range (1..2)" {
		t.Fatal("assert failed: report.PositionErrors[0] != \"finding #2: a.rs:3 out of range (1..2)\"")
	}
	if report.PositionErrors[1] != "finding #2: a.rs:2-1 has end_line < start_line" {
		t.Fatal("assert failed: report.PositionErrors[1] != \"finding #2: a.rs:2-1 has end_line < start_line\"")
	}
	if report.PositionErrors[2] != "finding #3: path outside repo rejected: ../outside" {
		t.Fatal("assert failed: report.PositionErrors[2] != \"finding #3: path outside repo rejected: ../outside\"")
	}
	if report.PositionErrors[3] != "finding #4: file does not exist in repo: missing" {
		t.Fatal("assert failed: report.PositionErrors[3] != \"finding #4: file does not exist in repo: missing\"")
	}
	if report.PositionErrors[4] != "finding #5: missing path" {
		t.Fatal("assert failed: report.PositionErrors[4] != \"finding #5: missing path\"")
	}
	if err := h.Fs.WriteText("/repo/findings.json", `[{"path":"a.rs","line":2}]`); err != nil {
		t.Fatal(err)
	}
	v, err := diffCheck(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !v.OK {
		t.Fatal("assert failed: !v.OK")
	}
}
