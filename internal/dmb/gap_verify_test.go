package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GapVerify_ResearchVerificationSeparatesShortWindowWarningsFromHardSupportRequirements(t *testing.T) {
	c := ResearchClaim{ID: "C2", PrimaryReceipt: "src/demo.md:1", DisconfirmationResult: "survived", CurationStatus: "raw"}
	result := LedgerAssessment{Supports: rt.Map[string, ClaimSupport]{}}
	gapSupportResult(c, ClaimSupport{TotalTerms: 4}, 6, true, nil, &result)
	if !(len(result.Violations) == 1 && strings.Contains(result.Violations[0], "0.0000 (matched 0/4 terms)")) {
		t.Fatal("assert failed: !(len(result.Violations) == 1 && strings.Contains(result.Violations[0], \"0.0000 (matched 0/4 terms)\"))")
	}
	terse := ClaimSupport{Score: 0.075, MatchedTerms: 1, TotalTerms: 10}
	gapSupportResult(c, terse, 6, true, new(float64(0.8)), &result)
	if !(len(result.Warnings) == 1 && strings.Contains(result.Warnings[0], "too short to gate")) {
		t.Fatal("assert failed: !(len(result.Warnings) == 1 && strings.Contains(result.Warnings[0], \"too short to gate\"))")
	}
	if !(len(result.Violations) == 2 && strings.Contains(result.Violations[1], "below --min-support 0.8")) {
		t.Fatal("assert failed: !(len(result.Violations) == 2 && strings.Contains(result.Violations[1], \"below --min-support 0.8\"))")
	}
	v, ok := result.Supports.Get("C2")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.MatchedTerms != 1 {
		t.Fatal("assert failed: v.MatchedTerms != 1")
	}
	c.DisconfirmationResult = "qualified"
	gapSupportResult(c, terse, 500, true, nil, &result)
	if !(len(result.Violations) == 2 && len(result.Warnings) == 2) {
		t.Fatal("assert failed: !(len(result.Violations) == 2 && len(result.Warnings) == 2)")
	}
}

func Test_GapVerify_ResearchStatusDistinguishesAdvisoryScopeGapsAndPrioritizesHighOpenQuestions(t *testing.T) {
	ledger := ResearchLedger{
		Slug:            "queue",
		Question:        "How does QueueStore persist pending jobs?",
		Claims:          []ResearchClaim{ResearchClaim{ID: "C1", EvidenceTier: "code-verified", DisconfirmationResult: "survived", CurationStatus: "raw"}},
		Gaps:            []ResearchGap{ResearchGap{ID: "G1", Priority: "P1"}},
		Questions:       []ResearchQuestion{ResearchQuestion{ID: "Q1", Status: "pending", Priority: "low"}, ResearchQuestion{ID: "Q2", Status: "failed", Priority: "high"}, ResearchQuestion{ID: "Q3", Status: "resolved", Priority: "medium"}},
		RepoGapBaseline: jsonx.Value{},
	}
	result := LedgerAssessment{Supports: rt.Map[string, ClaimSupport]{}, Uncovered: []string{"QueueStore"}}
	result.Supports.Insert("C1", ClaimSupport{Score: 0.68})
	status := gapStatusSummary(ledger, result)
	if !(!status.Ready && len(status.Blockers) == 1 && len(result.Violations) == 0) {
		t.Fatal("assert failed: !(!status.Ready && len(status.Blockers) == 1 && len(result.Violations) == 0)")
	}
	if status.Blockers[0] != "uncovered scope entities: QueueStore" {
		t.Fatal("assert failed: status.Blockers[0] != \"uncovered scope entities: QueueStore\"")
	}
	if !(rt.Equal(status.Claims.LocalSupportAvg, new(float64(0.68))) && status.Gaps.P1 == 1) {
		t.Fatal("assert failed: !(rt.Equal(status.Claims.LocalSupportAvg, new(float64(0.68))) && status.Gaps.P1 == 1)")
	}
	v, _ := status.Claims.ByTier.Get("code-verified")
	if !rt.Equal(v.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(1))")
	}
	if !(status.Questions.ClosedRatio == 0.3333 && status.Questions.HighOpen == 1) {
		t.Fatal("assert failed: !(status.Questions.ClosedRatio == 0.3333 && status.Questions.HighOpen == 1)")
	}
	if status.Questions.CoverageFloorOK {
		t.Fatal("assert failed: status.Questions.CoverageFloorOK")
	}
	if status.Questions.NextQuestion == nil {
		t.Fatal(rt.NotFound{})
	}
	if status.Questions.NextQuestion.ID != "Q2" {
		t.Fatal("assert failed: status.Questions.NextQuestion.ID != \"Q2\"")
	}
	ledger.Questions[1].Status = "discarded"
	updated := gapQuestionStatus(ledger.Questions)
	if !(updated.CoverageFloorOK && updated.ClosedRatio == 0.6667) {
		t.Fatal("assert failed: !(updated.CoverageFloorOK && updated.ClosedRatio == 0.6667)")
	}
	if updated.NextQuestion == nil {
		t.Fatal(rt.NotFound{})
	}
	if updated.NextQuestion.ID != "Q1" {
		t.Fatal("assert failed: updated.NextQuestion.ID != \"Q1\"")
	}
}

func Test_GapVerify_ResearchVerificationChecksReferencesQuestionCoverageAndOpenContradictions(t *testing.T) {
	ledger := ResearchLedger{
		Claims:          []ResearchClaim{ResearchClaim{ID: "C1", CurationStatus: "raw"}},
		Questions:       []ResearchQuestion{ResearchQuestion{ID: "Q1", Status: "in_progress", Priority: "high"}},
		Contradictions:  []ResearchContradiction{ResearchContradiction{ID: "X1", Status: "open", ClaimA: "C1", ClaimB: "C2", Summary: "disagree"}},
		RepoGapBaseline: jsonx.Value{},
	}
	var problems []string
	gapQuestionCheck(ledger, true, &problems)
	gapContradictionCheck(ledger, true, &problems)
	if !(len(problems) == 4 && strings.HasSuffix(problems[0], "still open: Q1")) {
		t.Fatal("assert failed: !(len(problems) == 4 && strings.HasSuffix(problems[0], \"still open: Q1\"))")
	}
	if problems[2] != "contradiction X1: references unknown claim \"C2\"" {
		t.Fatal("assert failed: problems[2] != \"contradiction X1: references unknown claim \\\"C2\\\"\"")
	}
	if !strings.HasSuffix(problems[3], "is still open: disagree") {
		t.Fatal("assert failed: !strings.HasSuffix(problems[3], \"is still open: disagree\")")
	}
	var loose []string
	gapQuestionCheck(ledger, false, &loose)
	gapContradictionCheck(ledger, false, &loose)
	if !(len(loose) == 1 && loose[0] == problems[2]) {
		t.Fatal("assert failed: !(len(loose) == 1 && loose[0] == problems[2])")
	}
}

func Test_GapVerify_ResearchReportPathsStayInsideTheRecordedRoot(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.scratch/research/demo"); err != nil {
		t.Fatal(err)
	}
	path := "/repo/.scratch/research/demo/ledger.json"
	if err := h.Fs.WriteText(path, "{}"); err != nil {
		t.Fatal(err)
	}
	if !gapIsResearchLedgerReceipt(h, ".scratch/research/demo/ledger.json:1", "local-file", "/repo") {
		t.Fatal("assert failed: !gapIsResearchLedgerReceipt(h, \".scratch/research/demo/ledger.json:1\", \"local-file\", \"/repo\")")
	}
	if gapIsResearchLedgerReceipt(h, "https://example.org", "url", "/repo") {
		t.Fatal("assert failed: gapIsResearchLedgerReceipt(h, \"https://example.org\", \"url\", \"/repo\")")
	}
	if !fileExists(h, path) {
		t.Fatal("assert failed: !fileExists(h, path)")
	}
	report, err := gapReportPath(h, "/repo", path, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rt.Replace(report, "\\", "/"), "/demo/report.md") {
		t.Fatal("assert failed: !strings.HasSuffix(rt.Replace(report, \"\\\\\", \"/\"), \"/demo/report.md\")")
	}
	if rt.Try(gapReportPath(h, "/repo", path, "../escaped.md")).Err == nil {
		t.Fatal("assert failed: rt.Try(gapReportPath(h, \"/repo\", path, \"../escaped.md\")).Err == nil")
	}
}

func Test_GapVerify_ResearchVerificationAuditsFailedChecksAndRendersOnlyAfterASupportedClaim(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	dir := "/repo/.scratch/research/journal"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	ledger := ResearchLedger{Slug: "journal", Root: "/repo", Question: "Can the journal replay records?", RepoGapBaseline: jsonx.Value{}}
	path := dir + "/ledger.json"
	if err := gapWrite(h, path, gapEncode(ledger)); err != nil {
		t.Fatal(err)
	}
	target := LedgerTarget{Dir: dir}
	rejected, err := gapVerify(h, target, true, false, new(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(rejected, "status", "") == "NEEDS_WORK" && !fileExists(h, dir+"/report.md")) {
		t.Fatal("assert failed: !(boardDisplay(rejected, \"status\", \"\") == \"NEEDS_WORK\" && !fileExists(h, dir + \"/report.md\"))")
	}
	claim := "Journal replay restores pending jobs"
	if err := h.Fs.WriteText("/repo/replay.txt", claim+"\n"); err != nil {
		t.Fatal(err)
	}
	ledger.Claims = append(ledger.Claims, ResearchClaim{
		ID:                    "C1",
		Claim:                 claim,
		EvidenceTier:          "code-verified",
		PrimaryReceipt:        "replay.txt:1",
		ReceiptKind:           "local-file",
		DisconfirmationResult: "survived",
		DisconfirmationProbe:  "Checked source code for conflicting retry behavior",
		CurationStatus:        "raw",
	})
	if err := gapWrite(h, path, gapEncode(ledger)); err != nil {
		t.Fatal(err)
	}
	accepted, err := gapVerify(h, target, true, false, new(""), new(float64(0.5)))
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(accepted, "status", "") != "PASS" {
		t.Fatal("assert failed: boardDisplay(accepted, \"status\", \"\") != \"PASS\"")
	}
	v, err := h.Fs.ReadText(dir + "/report.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != boardDisplay(accepted, "markdown", "") {
		t.Fatal("assert failed: v != boardDisplay(accepted, \"markdown\", \"\")")
	}
	audit, err := h.Fs.ReadText(dir + "/audit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(audit, "NEEDS_WORK") && strings.Contains(audit, "PASS")) {
		t.Fatal("assert failed: !(strings.Contains(audit, \"NEEDS_WORK\") && strings.Contains(audit, \"PASS\"))")
	}
	status, err := gapResearchStatus(h, target)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(status, "slug", "") != "journal" {
		t.Fatal("assert failed: boardDisplay(status, \"slug\", \"\") != \"journal\"")
	}
}
