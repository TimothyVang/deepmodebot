package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeSetup_OutcomeSetupShufflesWithTheOriginalSignedAndMultiwordSeeds(t *testing.T) {
	cases := []rt.Tuple2[int64, string]{rt.Tuple2[int64, string]{A: 7, B: "405312"}, rt.Tuple2[int64, string]{A: -42, B: "312405"}, rt.Tuple2[int64, string]{A: 4294967297, B: "250341"}}
	for _, item := range cases {
		variants := []string{"0", "1", "2", "3", "4", "5"}
		if err := outcomeSetupShuffle(&variants, item.A); err != nil {
			t.Fatal(err)
		}
		if strings.Join(variants, "") != item.B {
			t.Fatal("assert failed: strings.Join(variants, \"\") != item.B")
		}
	}
}

func Test_OutcomeSetup_OutcomeSetupRejectsRepeatedOptionsCollisionsAndExcessiveCandidateCountsBeforeCreatingRuns(t *testing.T) {
	result := rt.Try(outcomeSetupOptions([]string{"--seed", "1", "--seed", "2"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "unexpected or repeated setup option: --seed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"unexpected or repeated setup option: --seed\")")
	}
	result2 := rt.Try(outcomeSetupOptions([]string{"--task"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "missing value for --task") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"missing value for --task\")")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/evals/outcome/tasks/demo/project"); err != nil {
		t.Fatal(err)
	}
	opts, err := outcomeSetupOptions([]string{"--task", "demo", "--run-id", "check", "--per-variant", "1", "--seed", "-42"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Seed == -42 && opts.Reference == "HEAD") {
		t.Fatal("assert failed: !(opts.Seed == -42 && opts.Reference == \"HEAD\")")
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch/demo-check-3"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(outcomeSetupPaths(h, "/repo", opts, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeSetupPaths(h, \"/repo\", opts, true)).Err == nil")
	}
	paths, err := outcomeSetupPaths(h, "/repo", opts, false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.Exists(paths.Runs)
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	opts.PerVariant = 2147483648
	result3 := rt.Try(outcomeSetupPaths(h, "/repo", opts, false))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "too many candidates") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"too many candidates\")")
	}
}

func Test_OutcomeSetup_OutcomeSetupRecordsOnlyTopLevelSkillsAndWritesEachPlainPromptOnce(t *testing.T) {
	var hashes rt.Map[string, string]
	for _, name := range []string{"b/SKILL.md", "a/other.md", "a/SKILL.md", "a/nested/SKILL.md"} {
		hashes.Insert(name, "hash")
	}
	if strings.Join(outcomeSetupNames(hashes), ",") != "a,b" {
		t.Fatal("assert failed: strings.Join(outcomeSetupNames(hashes), \",\") != \"a,b\"")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/runs"); err != nil {
		t.Fatal(err)
	}
	candidate := OutcomeSetupCandidate{Folder: "/candidate", Run: "/runs/1", Variant: "plain", Base: "abc"}
	var snapshots rt.Map[string, OutcomeSkills]
	row, err := outcomeSetupCandidate(h, candidate, snapshots, "request")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := row.Get("ref")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	v2, ok2 := row.Get("skills")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != "[]" {
		t.Fatal("assert failed: v2.Encode() != \"[]\"")
	}
	v3, err := h.Fs.ReadText("/runs/1/prompt.txt")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != workflowLocalText("request\n") {
		t.Fatal("assert failed: v3 != workflowLocalText(\"request\\n\")")
	}
	if rt.Try(outcomeSetupCandidate(h, candidate, snapshots, "replacement")).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeSetupCandidate(h, candidate, snapshots, \"replacement\")).Err == nil")
	}
}

func Test_OutcomeSetup_OutcomeSetupSubstitutesTheRequestIntoTheSelectedSnapshotCommand(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/runs"); err != nil {
		t.Fatal(err)
	}
	var archive []byte
	if _, err := rt.AppendHex(&archive, "504b0506000000000000000000000000000000000000"); err != nil {
		t.Fatal(err)
	}
	var snapshots rt.Map[string, OutcomeSkills]
	snapshots.Insert("previous", OutcomeSkills{Archive: archive, Prefix: "", Commit: "earlier", Command: "run $ARGUMENTS now"})
	candidate := OutcomeSetupCandidate{Folder: "/candidate", Run: "/runs/2", Variant: "previous", Base: "abc"}
	row, err := outcomeSetupCandidate(h, candidate, snapshots, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(row, "ref", "") != "earlier" {
		t.Fatal("assert failed: boardDisplay(row, \"ref\", \"\") != \"earlier\"")
	}
	v, err := h.Fs.ReadText("/runs/2/prompt.txt")
	if err != nil {
		t.Fatal(err)
	}
	if v != workflowLocalText("run hello now\n") {
		t.Fatal("assert failed: v != workflowLocalText(\"run hello now\\n\")")
	}
}
