package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LedgerVerdict_LedgerVerdictComparesLockedMapsAsObjectsAndPreservesRequiredArtifactOrder(t *testing.T) {
	ctx := LedgerContext{
		Root:      "/repo",
		Sdir:      "/state",
		Slug:      "task",
		Refs:      rt.Map[string, string]{},
		Producers: []string{"a"},
		Keys:      rt.Map[string, string]{},
	}
	state := LedgerSnapshot{
		Ctx:        ctx,
		Goal:       "goal",
		VerifyCmd:  "test",
		Gates:      rt.Map[string, string]{},
		Thresholds: rt.Map[string, float64]{},
		Artifacts:  []string{"file", "other"},
		Proofs:     rt.Map[string, LedgerProof]{},
		Judges:     rt.Map[string, LedgerJudge]{},
	}
	state.Gates.Insert("a", "one")
	state.Gates.Insert("b", "two")
	state.Thresholds.Insert("max", 5.0)
	raw := `{"goal":"goal","verify_cmd":"test","gates":{"b":"two","a":"one"},"references":{},"thresholds":{"max":5},"required_producers":["a"],"trusted_pubkeys":{},"required_artifacts":["file","other"]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !ledgerLockMatches(v, state) {
		t.Fatal("assert failed: !ledgerLockMatches(v, state)")
	}
	v2, err := jsonx.Parse(rt.Replace(raw, "one", "edited"))
	if err != nil {
		t.Fatal(err)
	}
	if ledgerLockMatches(v2, state) {
		t.Fatal("assert failed: ledgerLockMatches(v2, state)")
	}
	v3, err := jsonx.Parse(rt.Replace(raw, "trusted_pubkeys", "unused"))
	if err != nil {
		t.Fatal(err)
	}
	if ledgerLockMatches(v3, state) {
		t.Fatal("assert failed: ledgerLockMatches(v3, state)")
	}
	v4, err := jsonx.Parse(rt.Replace(raw, "5", "6"))
	if err != nil {
		t.Fatal(err)
	}
	if ledgerLockMatches(v4, state) {
		t.Fatal("assert failed: ledgerLockMatches(v4, state)")
	}
	state.Artifacts = []string{"other", "file"}
	v5, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ledgerLockMatches(v5, state) {
		t.Fatal("assert failed: ledgerLockMatches(v5, state)")
	}
}

func Test_LedgerVerdict_LedgerVerdictSelectsExplicitArtifactsThenFallsBackToSortedEvidenceWithoutCodeSentinel(t *testing.T) {
	ctx := LedgerContext{
		Root:      "/repo",
		Sdir:      "/state",
		Slug:      "task",
		Refs:      rt.Map[string, string]{},
		Producers: []string{},
		Keys:      rt.Map[string, string]{},
	}
	state := LedgerSnapshot{
		Ctx:        ctx,
		Goal:       "",
		VerifyCmd:  "",
		Gates:      rt.Map[string, string]{},
		Thresholds: rt.Map[string, float64]{},
		Artifacts:  []string{"explicit"},
		Proofs:     rt.Map[string, LedgerProof]{},
		Judges:     rt.Map[string, LedgerJudge]{},
	}
	state.Judges.Insert(codeDiffSentinel, LedgerJudge{})
	if !rt.Equal(ledgerTargets(state), []string{"explicit"}) {
		t.Fatal("assert failed: !rt.Equal(ledgerTargets(state), []string{\"explicit\"})")
	}
	state.Artifacts = []string{}
	if len(ledgerTargets(state)) != 0 {
		t.Fatal("assert failed: len(ledgerTargets(state)) != 0")
	}
	state.Proofs.Insert("z", LedgerProof{ArtifactSha256: "a", ReceiptPath: "r", ReceiptSha256: "b", SignatureScheme: "ed25519", InputsJSON: "{}"})
	state.Judges.Insert("z", LedgerJudge{})
	state.Judges.Insert("a", LedgerJudge{})
	if !rt.Equal(ledgerTargets(state), []string{"a", "z"}) {
		t.Fatal("assert failed: !rt.Equal(ledgerTargets(state), []string{\"a\", \"z\"})")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	targets := ledgerTargets(state)
	provenance, approved := ledgerCheckEvidence(h, state, &targets)
	if !(!provenance && !approved) {
		t.Fatal("assert failed: !(!provenance && !approved)")
	}
}

func Test_LedgerVerdict_LedgerVerdictReportsEachBlockingGateOnceWithStableMarkdownAndAbbreviatedDigests(t *testing.T) {
	issue := rewardLockIssue("test", "tampered", "restore")
	failures := ledgerStaticFailures(false, []SlopFinding{issue, issue})
	if !rt.Equal(failures, []string{"contract-locked-and-intact", "zero-static-reward-hacks"}) {
		t.Fatal("assert failed: !rt.Equal(failures, []string{\"contract-locked-and-intact\", \"zero-static-reward-hacks\"})")
	}
	if len(ledgerStaticFailures(true, []SlopFinding{})) != 0 {
		t.Fatal("assert failed: len(ledgerStaticFailures(true, []SlopFinding{})) != 0")
	}
	verdict, err := jsonx.Parse(`{"verdict":"REWARD_GUARD_BLOCKED","failed_gates":["contract-locked-and-intact","zero-static-reward-hacks"]}`)
	if err != nil {
		t.Fatal(err)
	}
	text := ledgerReportText("demo", verdict, `{"z":"001122334455","a":"1234"}`, "{}", "{\"min\":3}")
	if text != "# Anti-Reward-Hacking Ledger (`demo`)\n\n- **Verdict:** `REWARD_GUARD_BLOCKED`\n- **Locked gates (2):** `a` (`1234`), `z` (`0011223344`)\n- **Locked references (0):** (none)\n- **Locked thresholds:** `{\"min\":3}`\n- **Blocking gates:** contract-locked-and-intact, zero-static-reward-hacks\n\n" {
		t.Fatal("assert failed: text != \"# Anti-Reward-Hacking Ledger (`demo`)\\n\\n- **Verdict:** `REWARD_GUARD_BLOCKED`\\n- **Locked gates (2):** `a` (`1234`), `z` (`0011223344`)\\n- **Locked references (0):** (none)\\n- **Locked thresholds:** `{\\\"min\\\":3}`\\n- **Blocking gates:** contract-locked-and-intact, zero-static-reward-hacks\\n\\n\"")
	}
}

func Test_LedgerVerdict_LedgerVerdictReadsProvenanceAndJudgmentRowsForOneSlug(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE provenance_receipts(slug,artifact_path,artifact_sha256,receipt_path,receipt_sha256,signature_scheme,inputs_json); INSERT INTO provenance_receipts VALUES('a','one','digest','rec','rec-sha','ed25519','{}'),('b','other','x','y','z','','');"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "CREATE TABLE judge_verdicts(slug,artifact_path,artifact_sha256,judge_model,transcript_path,transcript_sha256,renders_json,compared_refs_json,verdict,open_p0_p1,is_shortcut,verdict_signer,verdict_sig); INSERT INTO judge_verdicts VALUES('a','one','digest','model','transcript','t-sha','{}','{}','reject',3,1,'signer','sig');"); err != nil {
		t.Fatal(err)
	}
	proofs, err := ledgerProofRows(db, "a")
	if err != nil {
		t.Fatal(err)
	}
	if proofs.Len() != 1 {
		t.Fatal("assert failed: proofs.Len() != 1")
	}
	v, ok := proofs.Get("one")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.ReceiptSha256 != "rec-sha" {
		t.Fatal("assert failed: v.ReceiptSha256 != \"rec-sha\"")
	}
	judges, err := ledgerJudgeRows(db, "a")
	if err != nil {
		t.Fatal(err)
	}
	row, ok2 := judges.Get("one")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !(row.OpenP0P1 == 3 && row.IsShortcut == 1 && row.VerdictSigner == "signer" && row.VerdictSig == "sig") {
		t.Fatal("assert failed: !(row.OpenP0P1 == 3 && row.IsShortcut == 1 && row.VerdictSigner == \"signer\" && row.VerdictSig == \"sig\")")
	}
	v2, err := ledgerJudgeRows(db, "b")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Len() != 0 {
		t.Fatal("assert failed: v2.Len() != 0")
	}
}
