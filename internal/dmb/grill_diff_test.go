package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GrillDiff_GrillCategoriesSeparateTestSurfacesAndMotionReferences(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/film.ts", "import {spring} from 'remotion'"); err != nil {
		t.Fatal(err)
	}
	data := GrillDetails{
		Root:       "/repo",
		InGit:      false,
		HeadSha:    nil,
		TreeDigest: "",
		Base:       nil,
		Staged:     false,
		TotalLines: 0,
		Files:      []string{"src/film.ts", "tests/compositions/a.tsx", "plugins/deepmodebot/remotion/x.tsx", "src/compositions/clip.jsx", "prompts/guide.md", "src/logic.lean", "tests/check.lean", "db.sql", "build.ps1"},
	}
	grillCategorize(h, &data, promptDiffRules())
	if !rt.Equal(data.MotionPaths, []string{"src/film.ts", "src/compositions/clip.jsx"}) {
		t.Fatal("assert failed: !rt.Equal(data.MotionPaths, []string{\"src/film.ts\", \"src/compositions/clip.jsx\"})")
	}
	if !rt.Equal(data.ProofPaths, []string{"src/logic.lean"}) {
		t.Fatal("assert failed: !rt.Equal(data.ProofPaths, []string{\"src/logic.lean\"})")
	}
	if !rt.Equal(data.ShellPaths, []string{"src/film.ts", "build.ps1"}) {
		t.Fatal("assert failed: !rt.Equal(data.ShellPaths, []string{\"src/film.ts\", \"build.ps1\"})")
	}
	if !(rt.Equal(data.SchemaPaths, []string{"db.sql"}) && rt.Equal(data.SkillPaths, []string{"prompts/guide.md"})) {
		t.Fatal("assert failed: !(rt.Equal(data.SchemaPaths, []string{\"db.sql\"}) && rt.Equal(data.SkillPaths, []string{\"prompts/guide.md\"}))")
	}
	if !rt.Equal(data.UIPaths, []string{"plugins/deepmodebot/remotion/x.tsx", "src/compositions/clip.jsx"}) {
		t.Fatal("assert failed: !rt.Equal(data.UIPaths, []string{\"plugins/deepmodebot/remotion/x.tsx\", \"src/compositions/clip.jsx\"})")
	}
}

func Test_GrillDiff_GrillExplicitFilesCountOnceAndStayInsideTheProject(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/main.rs", "first\nsecond"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/other.rs", "outside"); err != nil {
		t.Fatal(err)
	}
	root, err := boardReal(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	stats, err := grillExplicitStats(h, root, []string{"src/main.rs", "src/main.rs", "src"})
	if err != nil {
		t.Fatal(err)
	}
	pair, ok := stats.Get("src/main.rs")
	added, deleted := pair.A, pair.B
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(stats.Len() == 1 && added == 2 && deleted == 0) {
		t.Fatal("assert failed: !(stats.Len() == 1 && added == 2 && deleted == 0)")
	}
	if rt.Try(grillExplicitStats(h, root, []string{"../other.rs"})).Err == nil {
		t.Fatal("assert failed: rt.Try(grillExplicitStats(h, root, []string{\"../other.rs\"})).Err == nil")
	}
}

func Test_GrillDiff_GrillReportKeepsTotalsBeyondTheSampleAndIncludesMotionQuestions(t *testing.T) {
	data := GrillDetails{
		Root:        "/repo",
		InGit:       true,
		HeadSha:     new("abc"),
		TreeDigest:  "digest",
		Base:        nil,
		Staged:      true,
		TotalLines:  26,
		Files:       []string{"remotion/show.ts"},
		MotionPaths: []string{"remotion/show.ts"},
	}
	summary := PromptDiff{FileCount: 1, LinesAdded: 26, MeasuredSize: "S", AddedCommentCount: 26}
	for i := range 26 {
		summary.AddedComments = append(summary.AddedComments, PromptComment{Path: "remotion/show.ts", Line: i + 1, Text: "note", HighScent: i == 25})
	}
	report, err := grillCompleteReport(summary, data)
	if err != nil {
		t.Fatal(err)
	}
	if cqAckNumber(report, "added_comment_count") != 26 {
		t.Fatal("assert failed: cqAckNumber(report, \"added_comment_count\") != 26")
	}
	if len(rulesRows(report, "added_comments")) != 25 {
		t.Fatal("assert failed: len(rulesRows(report, \"added_comments\")) != 25")
	}
	v, ok := report.Get("base")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	v2, ok2 := report.Get("questions")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !strings.Contains(v2.Encode(), "motion-storyboard-contract") {
		t.Fatal("assert failed: !strings.Contains(v2.Encode(), \"motion-storyboard-contract\")")
	}
}

func Test_GrillDiff_GrillStagedInspectionNeverSubstitutesWorktreeContentsForAbsentPatchLines(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/demo.ts", "useEffect(run) // TODO\n"); err != nil {
		t.Fatal(err)
	}
	rules := promptDiffRules()
	targets := promptScanTargets([]string{"src/demo.ts"}, rules)
	summary := PromptDiff{MeasuredSize: "none"}
	promptScanAdded(h, "/repo", rules, targets, "", true, &summary, 25)
	if !(summary.AddedCommentCount == 0 && summary.WorkaroundSmellCount == 0) {
		t.Fatal("assert failed: !(summary.AddedCommentCount == 0 && summary.WorkaroundSmellCount == 0)")
	}
	promptScanAdded(h, "/repo", rules, targets, "", false, &summary, 25)
	if !(summary.AddedCommentCount == 1 && summary.WorkaroundSmellCount == 1) {
		t.Fatal("assert failed: !(summary.AddedCommentCount == 1 && summary.WorkaroundSmellCount == 1)")
	}
}
