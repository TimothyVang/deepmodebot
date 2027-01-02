package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GapLedger_GapLedgerPreservesAnnotationsAndDefaultEvidenceCaveats(t *testing.T) {
	tags := gapNormalizeCsv(" DB,db, IO , ,io ")
	if !(len(tags) == 2 && tags[0] == "DB" && tags[1] == "IO") {
		t.Fatal("assert failed: !(len(tags) == 2 && tags[0] == \"DB\" && tags[1] == \"IO\")")
	}
	claim := ClaimInput{
		ID:                    "C1",
		Claim:                 "Replicas persist pending jobs",
		EvidenceTier:          "docs-only",
		DisconfirmationProbe:  "Inspect failover after the journal write",
		DisconfirmationResult: "qualified",
	}
	v, err := gapValidateClaimInputs(claim, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v, "docs-claimed only") {
		t.Fatal("assert failed: !strings.HasPrefix(v, \"docs-claimed only\")")
	}
	claim.DisconfirmationProbe = "checked"
	if rt.Try(gapValidateClaimInputs(claim, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(gapValidateClaimInputs(claim, \"\")).Err == nil")
	}
	prior := ResearchClaim{QuestionID: "Q5", Tags: tags, CurationStatus: "curated", SpecificToReference: new(false)}
	current := ResearchClaim{CurationStatus: "", CounterfactualCheck: "failover"}
	gapMergePrevious(&current, prior)
	if !(current.QuestionID == "Q5" && len(current.Tags) == 2 && current.CurationStatus == "curated") {
		t.Fatal("assert failed: !(current.QuestionID == \"Q5\" && len(current.Tags) == 2 && current.CurationStatus == \"curated\")")
	}
	if !(rt.Equal(current.SpecificToReference, new(false)) && current.CounterfactualCheck == "failover") {
		t.Fatal("assert failed: !(rt.Equal(current.SpecificToReference, new(false)) && current.CounterfactualCheck == \"failover\")")
	}
}

func Test_GapLedger_GapLedgerDuplicateWarningsAndQuestionIdentifiersRespectDiscardedQuestions(t *testing.T) {
	text := "QueueStore persists pending jobs through restart"
	ledger := ResearchLedger{
		Questions:       []ResearchQuestion{ResearchQuestion{ID: "Q6", Question: text, Status: "discarded"}},
		RepoGapBaseline: jsonx.Value{},
	}
	if gapNearQuestion(ledger, text) != nil {
		t.Fatal("assert failed: gapNearQuestion(ledger, text) != nil")
	}
	ledger.Questions = append(ledger.Questions, ResearchQuestion{ID: "Q7", Question: text, Status: "pending"})
	if !strings.Contains(rt.Or(gapNearQuestion(ledger, text), ""), "Q7 (jaccard 1.00 >= 0.55)") {
		t.Fatal("assert failed: !strings.Contains(rt.Or(gapNearQuestion(ledger, text), \"\"), \"Q7 (jaccard 1.00 >= 0.55)\")")
	}
	if gapNextID("Q", []string{"Q7", "Q001", "Q12x", "X9"}) != "Q8" {
		t.Fatal("assert failed: gapNextID(\"Q\", []string{\"Q7\", \"Q001\", \"Q12x\", \"X9\"}) != \"Q8\"")
	}
	ledger.Claims = append(ledger.Claims, ResearchClaim{ID: "C1", Claim: text, CurationStatus: "raw"})
	if gapDuplicateClaimWarning(ledger, ResearchClaim{ID: "C1", Claim: text, CurationStatus: "raw"}) != nil {
		t.Fatal("assert failed: gapDuplicateClaimWarning(ledger, ResearchClaim{ID: \"C1\", Claim: text, CurationStatus: \"raw\"}) != nil")
	}
	if !strings.Contains(rt.Or(gapDuplicateClaimWarning(ledger, ResearchClaim{ID: "C2", Claim: text, CurationStatus: "raw"}), ""), "near-duplicates C1") {
		t.Fatal("assert failed: !strings.Contains(rt.Or(gapDuplicateClaimWarning(ledger, ResearchClaim{ID: \"C2\", Claim: text, CurationStatus: \"raw\"}), \"\"), \"near-duplicates C1\")")
	}
}

func Test_GapLedger_GapLedgerWritesAuditEventsOnlyForSuccessfulQuestionAndContradictionUpdates(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	dir := nativeJoin("/repo", "research")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(dir, "ledger.json")
	target := LedgerTarget{Dir: dir}
	initial := ResearchLedger{
		SchemaVersion:   2,
		Slug:            "queue",
		Root:            "/repo",
		Question:        "Queue restart",
		AsOf:            "2026-01-01",
		Claims:          []ResearchClaim{ResearchClaim{ID: "C1", CurationStatus: "raw"}, ResearchClaim{ID: "C2", CurationStatus: "raw"}},
		RepoGapBaseline: jsonx.Value{},
	}
	if err := h.Fs.WriteText(path, gapEncode(initial)); err != nil {
		t.Fatal(err)
	}
	if _, err := gapAddQuestion(h, target, ResearchQuestion{Question: "QueueStore persists pending jobs through restart"}, false); err != nil {
		t.Fatal(err)
	}
	if rt.Try(gapAddQuestion(h, target, ResearchQuestion{Question: "QueueStore persists pending jobs through restart"}, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(gapAddQuestion(h, target, ResearchQuestion{Question: \"QueueStore persists pending jobs through restart\"}, false)).Err == nil")
	}
	if _, err := gapUpdateQuestion(h, target, "Q1", "failed", "high", new("  timeout  ")); err != nil {
		t.Fatal(err)
	}
	pair := ResearchContradiction{ClaimA: "C1", ClaimB: "C2", Summary: "Conflicting restart guarantees", ResolutionQuestion: "Q1"}
	if _, err := gapRecordContradiction(h, target, pair); err != nil {
		t.Fatal(err)
	}
	pair.ID = "X1"
	pair.Status = "resolved"
	if rt.Try(gapRecordContradiction(h, target, pair)).Err == nil {
		t.Fatal("assert failed: rt.Try(gapRecordContradiction(h, target, pair)).Err == nil")
	}
	pair.Resolution = "Restart requires a journal"
	if _, err := gapRecordContradiction(h, target, pair); err != nil {
		t.Fatal(err)
	}
	_, ledger, err := gapLoad(h, target)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(ledger.Questions) == 1 && ledger.Questions[0].LastError == "timeout") {
		t.Fatal("assert failed: !(len(ledger.Questions) == 1 && ledger.Questions[0].LastError == \"timeout\")")
	}
	if !(len(ledger.Contradictions) == 1 && ledger.Contradictions[0].Status == "resolved") {
		t.Fatal("assert failed: !(len(ledger.Contradictions) == 1 && ledger.Contradictions[0].Status == \"resolved\")")
	}
	audit, err := h.Fs.ReadText(nativeJoin(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.Split(rt.Trim(audit), "\n")) != 4 {
		t.Fatal("assert failed: len(rt.Split(rt.Trim(audit), \"\\n\")) != 4")
	}
}
