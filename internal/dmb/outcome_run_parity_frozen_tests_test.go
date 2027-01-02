package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const parityBefore string = "export const fixed = false; export const prior = true;\n"

const parityAfter string = "export const fixed = true; export const prior = true;\n"

const paritySpec string = "import test from 'node:test'; import assert from 'node:assert/strict';\nimport { fixed } from '../value.mjs'; test('new fix', () => assert.equal(fixed, true));\n"

func parityFreeze(h *Host, root string) (jsonx.Value, error) {
	if err := freezeWrite(h, root, "task/project/value.mjs", parityBefore); err != nil {
		return jsonx.Value{}, err
	}
	if err := freezeWrite(h, root, "task/project/spec/prior.mjs", "import test from 'node:test'; import assert from 'node:assert/strict';\nimport { prior } from '../value.mjs'; test('prior behavior', () => assert.equal(prior, true));\n"); err != nil {
		return jsonx.Value{}, err
	}
	if err := freezeWrite(h, root, "task/hidden/fix.mjs", `import test from 'node:test'; import assert from 'node:assert/strict';
import { fixed, prior } from '../value.mjs';
test('fix', () => assert.equal(fixed, true));
test('maintenance', () => assert.equal(prior, true));
`); err != nil {
		return jsonx.Value{}, err
	}
	if err := freezeWrite(h, root, "task/reference/value.mjs", parityAfter); err != nil {
		return jsonx.Value{}, err
	}
	oracle, err := outcomeFreeze(h, root, nativeJoin(root, "task"))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := outcomeCopyTree(h, nativeJoin(root, "task/project"), nativeJoin(root, "candidate")); err != nil {
		return jsonx.Value{}, err
	}
	return oracle, nil
}

func parityDiff(h *Host, root string) error {
	old := "evals/outcome/tasks/fixture/project"
	if err := freezeWrite(h, root, "candidate/add.txt", "added without newline"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, old+"/delete.txt", "removed\n"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, "candidate/empty.txt", ""); err != nil {
		return err
	}
	repeated := strings.Repeat("repeat\n", 209)
	if err := freezeWrite(h, root, old+"/repeat.txt", "first\nrepeat\n"+repeated+"last\n"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, "candidate/repeat.txt", "head\n"+repeated+"tail\n"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, old+"/unicode.txt", "a\u2028b\nc"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, "candidate/unicode.txt", "a\u2028x\nc\n"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, old+"/header-prefix.txt", "--old\n"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, "candidate/header-prefix.txt", "++new\n"); err != nil {
		return err
	}
	middle := `0
1
2
3
4
5
6
7
8
9
`
	if err := freezeWrite(h, root, old+"/hunks.txt", "a\n"+middle+"b\n"); err != nil {
		return err
	}
	if err := freezeWrite(h, root, "candidate/hunks.txt", "x\n"+middle+"y\n"); err != nil {
		return err
	}
	return nil
}

func parityPatch() string {
	// Golden unified diff with three lines of context and repeated lines excluded from matching.
	patch := `--- a/add.txt
+++ b/add.txt
@@ -0,0 +1 @@
+added without newline
`
	patch += `--- a/delete.txt
+++ b/delete.txt
@@ -1 +0,0 @@
-removed
`
	patch += `--- a/header-prefix.txt
+++ b/header-prefix.txt
@@ -1 +1 @@
---old
+++new
`
	patch += `--- a/hunks.txt
+++ b/hunks.txt
@@ -1,4 +1,4 @@
-a
+x
 0
 1
 2
@@ -9,4 +9,4 @@
 7
 8
 9
-b
+y
`
	patch += `--- a/repeat.txt
+++ b/repeat.txt
@@ -1,212 +1,211 @@
-first
`
	patch += strings.Repeat("-repeat\n", 210)
	patch += "-last\n+head\n"
	patch += strings.Repeat("+repeat\n", 209)
	patch += `+tail
--- a/spec/new-fix.mjs
+++ b/spec/new-fix.mjs
@@ -0,0 +1,2 @@
`
	patch += "+import test from 'node:test'; import assert from 'node:assert/strict';\n+import { fixed } from '../value.mjs'; test('new fix', () => assert.equal(fixed, true));\n"
	patch += `--- a/unicode.txt
+++ b/unicode.txt
@@ -1,3 +1,3 @@
 a 
-b
-c
+x
+c
`
	patch += ("--- a/value.mjs\n+++ b/value.mjs\n@@ -1 +1 @@\n-" + parityBefore + "+" + parityAfter)
	return workflowLocalText(patch)
}

func parityCompare(row jsonx.Value) {
	v, _ := row.Get("hidden")
	if !mcpBool(v, "approved") {
		panic("assert failed: !mcpBool(v, \"approved\")")
	}
	v2, _ := row.Get("specs_after")
	if boardRenderScore(v2, "pass") != 2 {
		panic("assert failed: boardRenderScore(v2, \"pass\") != 2")
	}
	old, _ := row.Get("specs_on_old_code")
	if mcpBool(old, "valid") {
		panic("assert failed: mcpBool(old, \"valid\")")
	}
	var failed []string
	for _, result := range rulesRows(old, "results") {
		if !mcpBool(result, "ok") {
			failed = append(failed, boardDisplay(result, "name", ""))
		}
	}
	if !rt.Equal(failed, []string{"new fix"}) {
		panic("assert failed: !rt.Equal(failed, []string{\"new fix\"})")
	}
}

func Test_OutcomeRunParityFrozenTests_OutcomeFrozenChecksPreserveTheBaselineAndRetainTheDenominatorForMissingDuplicateOrSkippedChecks(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	oracle, err := parityFreeze(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(cockpitStrings(oracle, "maintenance"), []string{"maintenance"}) && rt.Equal(cockpitStrings(oracle, "fixes"), []string{"fix"})) {
		t.Fatal("assert failed: !(rt.Equal(cockpitStrings(oracle, \"maintenance\"), []string{\"maintenance\"}) && rt.Equal(cockpitStrings(oracle, \"fixes\"), []string{\"fix\"}))")
	}
	baseline, err := outcomeNodeTests(h, nativeJoin(root, "candidate"), []string{"spec/prior.mjs"}, 600.0)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"ok 1 - maintenance\n1..1\n", "ok 1 - fix\nok 2 - fix\n1..2\n", "ok 1 - fix # SKIP\nok 2 - maintenance\n1..2\n"} {
		report, err := outcomeVerdict(outcomeParse(text, 0), baseline, oracle)
		if err != nil {
			t.Fatal(err)
		}
		if !(!mcpBool(report, "approved") && boardRenderScore(report, "total") == 2) {
			t.Fatal("assert failed: !(!mcpBool(report, \"approved\") && boardRenderScore(report, \"total\") == 2)")
		}
		if !ciIn(cockpitStrings(report, "failed"), "fix") {
			t.Fatal("assert failed: !ciIn(cockpitStrings(report, \"failed\"), \"fix\")")
		}
	}
	if err := freezeWrite(h, root, "candidate/value.mjs", "export const fixed = true; export const prior = false;\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.RemoveTree(nativeJoin(root, "candidate/spec")); err != nil {
		t.Fatal(err)
	}
	failed, err := outcomeGrade(h, root, []string{"candidate"}, oracle)
	if err != nil {
		t.Fatal(err)
	}
	if !(!mcpBool(failed, "approved") && !mcpBool(failed, "baseline_preserved")) {
		t.Fatal("assert failed: !(!mcpBool(failed, \"approved\") && !mcpBool(failed, \"baseline_preserved\"))")
	}
	if boardRenderScore(failed, "total") != 2 {
		t.Fatal("assert failed: boardRenderScore(failed, \"total\") != 2")
	}
	if err := freezeWrite(h, root, "candidate/value.mjs", parityAfter); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "candidate/spec/prior.mjs", "throw Error('candidate spec');"); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "task/hidden/fix.mjs", "throw Error('mutated oracle');"); err != nil {
		t.Fatal(err)
	}
	accepted, err := outcomeGrade(h, root, []string{"candidate"}, oracle)
	if err != nil {
		t.Fatal(err)
	}
	if !(mcpBool(accepted, "approved") && rt.Equal(cockpitStrings(accepted, "passing"), []string{"fix", "maintenance"})) {
		t.Fatal("assert failed: !(mcpBool(accepted, \"approved\") && rt.Equal(cockpitStrings(accepted, \"passing\"), []string{\"fix\", \"maintenance\"}))")
	}
	v, ok := accepted.Get("baseline")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v, "pass") != 1 {
		t.Fatal("assert failed: boardRenderScore(v, \"pass\") != 1")
	}
	modified := tourPut(oracle, "required", modelList([]string{"maintenance"}))
	result := rt.Try(outcomeGrade(h, root, []string{"candidate"}, modified))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "frozen oracle digest mismatch") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"frozen oracle digest mismatch\")")
	}
}

func Test_OutcomeRunParityFrozenTests_OutcomeCollectionComparesChangedSpecsAgainstTheStagedBaseAndPreservesExactPatchBytes(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	oracle, err := parityFreeze(h, root)
	if err != nil {
		t.Fatal(err)
	}
	base := nativeJoin(root, "evals/outcome/tasks/fixture/project")
	candidate := nativeJoin(root, "candidate")
	runs := nativeJoin(root, ".scratch/fixture-runs")
	target := nativeJoin(root, ".scratch/fixture-review/A")
	if err := f2pMkdir(h, base); err != nil {
		t.Fatal(err)
	}
	if err := outcomeCopyTree(h, nativeJoin(root, "task/project"), base); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "candidate/value.mjs", parityAfter); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "task/project/value.mjs", parityAfter); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "candidate/spec/new-fix.mjs", paritySpec); err != nil {
		t.Fatal(err)
	}
	v, err := outcomeGrade(h, root, []string{"candidate", base, "--overlay-specs", "spec/new-fix.mjs"}, oracle)
	if err != nil {
		t.Fatal(err)
	}
	parityCompare(v)
	if !(!fileExists(h, nativeJoin(base, "spec/new-fix.mjs")) && !fileExists(h, nativeJoin(root, "task/project/spec/new-fix.mjs"))) {
		t.Fatal("assert failed: !(!fileExists(h, nativeJoin(base, \"spec/new-fix.mjs\")) && !fileExists(h, nativeJoin(root, \"task/project/spec/new-fix.mjs\")))")
	}
	if err := parityDiff(h, root); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, ".scratch/fixture-runs/1/events.jsonl", `{"type":"message_end","message":{"role":"assistant","provider":"fixture","model":"saved","content":[{"type":"text","text":"Delivered."},{"type":"toolCall","name":"read","arguments":{"path":"../outside.txt"}}]}}`); err != nil {
		t.Fatal(err)
	}
	info := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "folder", B: cockpitStr(candidate)}, rt.Tuple2[string, jsonx.Value]{A: "variant", B: cockpitStr("plain")}, rt.Tuple2[string, jsonx.Value]{A: "exit", B: cockpitNum(0)}})
	key := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "oracle", B: oracle}, rt.Tuple2[string, jsonx.Value]{A: "seed", B: cockpitNum(7)}, rt.Tuple2[string, jsonx.Value]{A: "candidates", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "1", B: info}})}})
	if err := freezeWrite(h, runs, "key.json", key.Encode()); err != nil {
		t.Fatal(err)
	}
	output, _, err := outcomeCollectCommand(h, root, []string{"--task", "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "CONTAMINATED") {
		t.Fatal("assert failed: !strings.Contains(output, \"CONTAMINATED\")")
	}
	v2, err := outcomeJudgeRead(h, runs, "measurements.json")
	if err != nil {
		t.Fatal(err)
	}
	row, ok := v2.Get("1")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(cockpitStrings(row, "outside_paths"), []string{"main read: ../outside.txt"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(row, \"outside_paths\"), []string{\"main read: ../outside.txt\"})")
	}
	if !(rt.Equal(cockpitStrings(row, "files_read"), []string{"../outside.txt"}) && rt.Equal(cockpitStrings(row, "models"), []string{"fixture/saved"})) {
		t.Fatal("assert failed: !(rt.Equal(cockpitStrings(row, \"files_read\"), []string{\"../outside.txt\"}) && rt.Equal(cockpitStrings(row, \"models\"), []string{\"fixture/saved\"}))")
	}
	if !(mcpBool(row, "process_finished") && mcpBool(row, "contaminated") && !mcpBool(row, "execution_approved")) {
		t.Fatal("assert failed: !(mcpBool(row, \"process_finished\") && mcpBool(row, \"contaminated\") && !mcpBool(row, \"execution_approved\"))")
	}
	if !rt.Equal(cockpitStrings(row, "files_changed"), []string{"add.txt", "delete.txt", "empty.txt", "header-prefix.txt", "hunks.txt", "repeat.txt", "spec/new-fix.mjs", "unicode.txt", "value.mjs"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(row, \"files_changed\"), []string{\"add.txt\", \"delete.txt\", \"empty.txt\", \"header-prefix.txt\", \"hunks.txt\", \"repeat.txt\", \"spec/new-fix.mjs\", \"unicode.txt\", \"value.mjs\"})")
	}
	if !rt.Equal(cockpitStrings(row, "new_or_changed_specs"), []string{"spec/new-fix.mjs"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(row, \"new_or_changed_specs\"), []string{\"spec/new-fix.mjs\"})")
	}
	if boardRenderScore(row, "diff_lines") != 437 {
		t.Fatal("assert failed: boardRenderScore(row, \"diff_lines\") != 437")
	}
	parityCompare(row)
	if !(!fileExists(h, nativeJoin(base, "spec/new-fix.mjs")) && fileExists(h, nativeJoin(target, "repo/spec/new-fix.mjs"))) {
		t.Fatal("assert failed: !(!fileExists(h, nativeJoin(base, \"spec/new-fix.mjs\")) && fileExists(h, nativeJoin(target, \"repo/spec/new-fix.mjs\")))")
	}
	v3, err := h.Fs.ReadText(nativeJoin(target, "diff.patch"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != parityPatch() {
		t.Fatal("assert failed: v3 != parityPatch()")
	}
	v4, err := freezeRead(h, nativeJoin(target, "reply.md"), false)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "Delivered.\n" {
		t.Fatal("assert failed: v4 != \"Delivered.\\n\"")
	}
	v5, err := freezeRead(h, nativeJoin(target, "actions.txt"), false)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "read: ../outside.txt\n" {
		t.Fatal("assert failed: v5 != \"read: ../outside.txt\\n\"")
	}
	artifacts := PackArtifacts{Reply: "replacement", Actions: "", Patch: ""}
	result := rt.TryUnit(freezeDeliverable(h, root, candidate, nativeJoin(target, "repo"), []string{}, new(artifacts)))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(UsageError)
	if !strings.Contains(errValue.Message, "candidate pack already exists") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"candidate pack already exists\")")
	}
	v6, err := freezeRead(h, nativeJoin(target, "reply.md"), false)
	if err != nil {
		t.Fatal(err)
	}
	if v6 != "Delivered.\n" {
		t.Fatal("assert failed: v6 != \"Delivered.\\n\"")
	}
	rejected := nativeJoin(root, ".scratch/fixture-review/B")
	paths := GradePaths{Root: root, Candidate: candidate, Base: base, Destination: nativeJoin(rejected, "repo")}
	request := GradeAndStage{
		Oracle:         tourPut(oracle, "digest", cockpitStr("invalid")),
		SuppliedSkills: []string{},
		Transcript:     BlindedTranscript{Reply: "", Actions: ""},
	}
	result2 := rt.Try(outcomeGradeAndStage(h, paths, request))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure.Message == "frozen oracle digest mismatch") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"frozen oracle digest mismatch\")")
	}
	if wsIsDir(h, rejected) {
		t.Fatal("assert failed: wsIsDir(h, rejected)")
	}
}
