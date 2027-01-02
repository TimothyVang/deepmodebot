package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_PromptDiff_PromptDiffSeparatesBloodCodeAndTestModulesAndReadsCommentsOutsideStrings(t *testing.T) {
	rules := promptDiffRules()
	var stats rt.Map[string, rt.Tuple2[int, int]]
	promptNumstat(rules, "4\t0\tnative/blood/latest.blood\n1\t0\tdb_test.blood\n1\t0\tdb_tests.blood\n", &stats)
	report := promptDiffSummary(rules, stats)
	if !rt.Equal(report.CodePaths, []string{"native/blood/latest.blood"}) {
		t.Fatal("assert failed: !rt.Equal(report.CodePaths, []string{\"native/blood/latest.blood\"})")
	}
	if !rt.Equal(report.TestPaths, []string{"db_test.blood", "db_tests.blood"}) {
		t.Fatal("assert failed: !rt.Equal(report.TestPaths, []string{\"db_test.blood\", \"db_tests.blood\"})")
	}
	if !rt.Equal(promptCommentBody(rules, "blood", "let value = \"// literal\" // context"), new("context")) {
		t.Fatal("assert failed: !rt.Equal(promptCommentBody(rules, \"blood\", \"let value = \\\"// literal\\\" // context\"), new(\"context\"))")
	}
}

func Test_PromptDiff_PromptDiffMeasuresRenamesAndSensitivePathsWhileIgnoringScratchMetadata(t *testing.T) {
	var stats rt.Map[string, rt.Tuple2[int, int]]
	rules := promptDiffRules()
	if promptDiffSummary(rules, stats).MeasuredSize != "none" {
		t.Fatal("assert failed: promptDiffSummary(rules, stats).MeasuredSize != \"none\"")
	}
	promptNumstat(rules, "20\t10\tsrc/{before => after}/lib.rs\n5\t0\t.scratch/test.ts\n", &stats)
	if stats.Lookup("src/after/lib.rs") == nil {
		t.Fatal("assert failed: stats.Lookup(\"src/after/lib.rs\") == nil")
	}
	if promptDiffSummary(rules, stats).MeasuredSize != "S" {
		t.Fatal("assert failed: promptDiffSummary(rules, stats).MeasuredSize != \"S\"")
	}
	promptNumstat(rules, "-\t-\told => src/auth.ts\n", &stats)
	if promptDiffSummary(rules, stats).MeasuredSize != "M" {
		t.Fatal("assert failed: promptDiffSummary(rules, stats).MeasuredSize != \"M\"")
	}
	promptNumstat(rules, "1\t0\tAGENTS.md\n3\t1\tsrc/after/lib.rs\n", &stats)
	report := promptDiffSummary(rules, stats)
	if !(report.FileCount == 3 && report.LinesAdded == 24 && report.LinesDeleted == 11) {
		t.Fatal("assert failed: !(report.FileCount == 3 && report.LinesAdded == 24 && report.LinesDeleted == 11)")
	}
	if !(rt.Equal(report.SensitivePaths, []string{"AGENTS.md", "src/auth.ts"}) && report.MeasuredSize == "L") {
		t.Fatal("assert failed: !(rt.Equal(report.SensitivePaths, []string{\"AGENTS.md\", \"src/auth.ts\"}) && report.MeasuredSize == \"L\")")
	}
}

func Test_PromptDiff_PromptDiffFiltersQuotedExamplesAndDeduplicatesStagedAndUnstagedAdditions(t *testing.T) {
	rules := promptDiffRules()
	targets := promptScanTargets([]string{"src/app.ts", "tests/app.ts", "docs/assets/app.js", "notes.md"}, rules)
	report := PromptDiff{MeasuredSize: "none"}
	seen := PromptDiffSeen{}
	patch := strings.Join([]string{"diff --git a/src/app.ts b/src/app.ts", "+++ b/src/app.ts", "@@ -0,0 +8,5 @@", "+const sample = 'setTimeout(';", "+// SPDX-License-Identifier: MIT", "+useEffect(fn, []) // TODO", "+const x = value as any", "-// old", "+// https://example.org", "+++ b/tests/app.ts", "@@ -1 +2 @@", "+setTimeout(run) // reason", "+++ b/docs/assets/app.js", "@@ -1 +2 @@", "+requestAnimationFrame(run)"}, "\n")
	promptScanPatch(rules, targets, patch, &seen, &report, 25)
	promptScanPatch(rules, targets, patch, &seen, &report, 25)
	if !(report.AddedCommentCount == 2 && report.WorkaroundSmellCount == 2) {
		t.Fatal("assert failed: !(report.AddedCommentCount == 2 && report.WorkaroundSmellCount == 2)")
	}
	if !(report.AddedComments[0].Line == 10 && report.AddedComments[0].HighScent) {
		t.Fatal("assert failed: !(report.AddedComments[0].Line == 10 && report.AddedComments[0].HighScent)")
	}
	if !(report.WorkaroundSmells[1].Kind == "unsafe-type-escape" && report.WorkaroundSmells[1].Line == 11) {
		t.Fatal("assert failed: !(report.WorkaroundSmells[1].Kind == \"unsafe-type-escape\" && report.WorkaroundSmells[1].Line == 11)")
	}
	if !rt.Equal(promptCommentBody(rules, "rs", "fn x<'a>() { let c = '\"'; } // text"), new("text")) {
		t.Fatal("assert failed: !rt.Equal(promptCommentBody(rules, \"rs\", \"fn x<'a>() { let c = '\\\"'; } // text\"), new(\"text\"))")
	}
	if promptCommentBody(rules, "py", "#!/bin/python") != nil {
		t.Fatal("assert failed: promptCommentBody(rules, \"py\", \"#!/bin/python\") != nil")
	}
	if promptCommentBody(rules, "luau", "--!strict") != nil {
		t.Fatal("assert failed: promptCommentBody(rules, \"luau\", \"--!strict\") != nil")
	}
	if !rt.Equal(promptCommentBody(rules, "sql", "SELECT '--' -- note"), new("note")) {
		t.Fatal("assert failed: !rt.Equal(promptCommentBody(rules, \"sql\", \"SELECT '--' -- note\"), new(\"note\"))")
	}
}

func Test_PromptDiff_PromptDiffIncludesUntrackedSourceLinesAndSkipsGeneratedDirectories(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var stats rt.Map[string, rt.Tuple2[int, int]]
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "new.py"), "# note\nprint(1)"); err != nil {
		t.Fatal(err)
	}
	promptUntracked(h, root, "new.py\nnode_modules/lib.js\n.scratch/check.rs\n", &stats)
	report := promptDiffSummary(promptDiffRules(), stats)
	if !(report.FileCount == 1 && report.LinesAdded == 2) {
		t.Fatal("assert failed: !(report.FileCount == 1 && report.LinesAdded == 2)")
	}
}

func Test_PromptDiff_GrillDiffValidatesBaseReferencesAndRecognizesShortcutCategories(t *testing.T) {
	if rt.TryUnit(grillValidateBase("  ")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(grillValidateBase(\"  \")).Err == nil")
	}
	if rt.TryUnit(grillValidateBase(" --stat")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(grillValidateBase(\" --stat\")).Err == nil")
	}
	if err := grillValidateBase("origin/main"); err != nil {
		t.Fatal(err)
	}
	rules := promptDiffRules()
	if grillShortcut(rules, "todo!() // placeholder", "placeholder") != "comment-placeholder-shortcut" {
		t.Fatal("assert failed: grillShortcut(rules, \"todo!() // placeholder\", \"placeholder\") != \"comment-placeholder-shortcut\"")
	}
	if grillShortcut(rules, "raise NotImplementedError", "") != "not-implemented-stub" {
		t.Fatal("assert failed: grillShortcut(rules, \"raise NotImplementedError\", \"\") != \"not-implemented-stub\"")
	}
	if grillShortcut(rules, "return mock_data", "") != "placeholder-shortcut" {
		t.Fatal("assert failed: grillShortcut(rules, \"return mock_data\", \"\") != \"placeholder-shortcut\"")
	}
	if grillShortcut(rules, "// TODO address later", "TODO address later") != "deferred-real-impl" {
		t.Fatal("assert failed: grillShortcut(rules, \"// TODO address later\", \"TODO address later\") != \"deferred-real-impl\"")
	}
	if grillShortcut(rules, "/deep stub for now", "") != "" {
		t.Fatal("assert failed: grillShortcut(rules, \"/deep stub for now\", \"\") != \"\"")
	}
}

func Test_PromptDiff_GrillDiffCapsDisplayedShortcutsWhilePreservingTotalsAndIgnoringTests(t *testing.T) {
	rules := promptDiffRules()
	targets := promptScanTargets([]string{"src/a.ts", "tests/t.ts"}, rules)
	report := PromptDiff{MeasuredSize: "none"}
	seen := PromptDiffSeen{}
	var patch strings.Builder
	patch.WriteString(`+++ b/tests/t.ts
@@ -0,0 +1 @@
+return mock_data
+++ b/src/a.ts
@@ -0,0 +5,28 @@
`)
	for range 28 {
		patch.WriteString("+useEffect(run) // placeholder\n")
	}
	promptScanPatch(rules, targets, patch.String(), &seen, &report, 25)
	if !(report.ToyShortcutCount == 28 && len(report.ToyShortcuts) == 25) {
		t.Fatal("assert failed: !(report.ToyShortcutCount == 28 && len(report.ToyShortcuts) == 25)")
	}
	if !(report.WorkaroundSmellCount == 28 && len(report.WorkaroundSmells) == 25) {
		t.Fatal("assert failed: !(report.WorkaroundSmellCount == 28 && len(report.WorkaroundSmells) == 25)")
	}
	if !(report.AddedCommentCount == 28 && len(report.AddedComments) == 25) {
		t.Fatal("assert failed: !(report.AddedCommentCount == 28 && len(report.AddedComments) == 25)")
	}
	if !(report.ToyShortcuts[0].Critical && report.ToyShortcuts[0].Line == 5) {
		t.Fatal("assert failed: !(report.ToyShortcuts[0].Critical && report.ToyShortcuts[0].Line == 5)")
	}
	if !(report.ToyShortcuts[24].Path == "src/a.ts" && report.ToyShortcuts[24].Line == 29) {
		t.Fatal("assert failed: !(report.ToyShortcuts[24].Path == \"src/a.ts\" && report.ToyShortcuts[24].Line == 29)")
	}
}
