package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RewardContext_RewardContextDistinguishesTestsEvalsAndMigrations(t *testing.T) {
	if !(rewardIsTestFile("SRC/Test/thing.ts") && rewardIsTestFile("src/thing.spec.ts")) {
		t.Fatal("assert failed: !(rewardIsTestFile(\"SRC/Test/thing.ts\") && rewardIsTestFile(\"src/thing.spec.ts\"))")
	}
	if rewardIsTestFile("src/contests/best.ts") {
		t.Fatal("assert failed: rewardIsTestFile(\"src/contests/best.ts\")")
	}
	if !(rewardIsGateOrEvalFile("src/quality-gate.py") && rewardIsGateOrEvalFile("benchmarks/x")) {
		t.Fatal("assert failed: !(rewardIsGateOrEvalFile(\"src/quality-gate.py\") && rewardIsGateOrEvalFile(\"benchmarks/x\"))")
	}
	if rewardIsGateOrEvalFile("src/gateway.py") {
		t.Fatal("assert failed: rewardIsGateOrEvalFile(\"src/gateway.py\")")
	}
	if !rewardIsMigrationFile("db/Drizzle/001.sql") {
		t.Fatal("assert failed: !rewardIsMigrationFile(\"db/Drizzle/001.sql\")")
	}
}

func Test_RewardContext_RewardContextSeparatesQuotedMarkersFromComments(t *testing.T) {
	line := "url = \"https://example.org/#info\" # tfsec:ignore:example"
	if rewardStripTrailingComment("py", line) != "url = \"https://example.org/#info\" " {
		t.Fatal("assert failed: rewardStripTrailingComment(\"py\", line) != \"url = \\\"https://example.org/#info\\\" \"")
	}
	if !rewardHasIacSecSuppression(rewardExtractUnquotedComment("tf", line)) {
		t.Fatal("assert failed: !rewardHasIacSecSuppression(rewardExtractUnquotedComment(\"tf\", line))")
	}
	if rewardHasIacSecSuppression(rewardExtractUnquotedComment("tf", "name = \"# nosemgrep\"")) {
		t.Fatal("assert failed: rewardHasIacSecSuppression(rewardExtractUnquotedComment(\"tf\", \"name = \\\"# nosemgrep\\\"\"))")
	}
	if !rewardIsScannerOrComment("bat", "  REM ignored") {
		t.Fatal("assert failed: !rewardIsScannerOrComment(\"bat\", \"  REM ignored\")")
	}
	if rewardIsScannerOrComment("rs", "#[ignore]") {
		t.Fatal("assert failed: rewardIsScannerOrComment(\"rs\", \"#[ignore]\")")
	}
	if rewardStripTrailingComment("sql", "SELECT '--' -- comment") != "SELECT '--' " {
		t.Fatal("assert failed: rewardStripTrailingComment(\"sql\", \"SELECT '--' -- comment\") != \"SELECT '--' \"")
	}
}

func Test_RewardContext_RewardContextScrubsNestedProofCommentsAndPreservesLineNumbers(t *testing.T) {
	lean := rewardScrubProofTextLines("lean", `/- σ /- sorry -/
admit -/ lemma x := "admit" -- sorry
by sorry
`)
	if lean.Len() != 3 {
		t.Fatal("assert failed: lean.Len() != 3")
	}
	v, ok := lean.Get(2)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if rewardHasProofEscapeScrubbed("lean", v) {
		t.Fatal("assert failed: rewardHasProofEscapeScrubbed(\"lean\", v)")
	}
	v2, ok2 := lean.Get(3)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rewardHasProofEscapeScrubbed("lean", v2) {
		t.Fatal("assert failed: !rewardHasProofEscapeScrubbed(\"lean\", v2)")
	}
	if rewardHasProofEscapeScrubbed("lean", "λsorry sorry_1") {
		t.Fatal("assert failed: rewardHasProofEscapeScrubbed(\"lean\", \"λsorry sorry_1\")")
	}
	if !rewardHasProofEscapeScrubbed("lean", "noncomputable axiom x") {
		t.Fatal("assert failed: !rewardHasProofEscapeScrubbed(\"lean\", \"noncomputable axiom x\")")
	}
	coq := rewardScrubProofTextLines("v", "(* Admitted. *)\nAdmitted .")
	v3, ok3 := coq.Get(1)
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if rewardHasAdmittedDot(v3) {
		t.Fatal("assert failed: rewardHasAdmittedDot(v3)")
	}
	v4, ok4 := coq.Get(2)
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rewardHasAdmittedDot(v4) {
		t.Fatal("assert failed: !rewardHasAdmittedDot(v4)")
	}
	if !rewardHasSmtAssertFalse(" ( ASSERT false )") {
		t.Fatal("assert failed: !rewardHasSmtAssertFalse(\" ( ASSERT false )\")")
	}
	if !rewardHasTlaCfgCommentedInvariant("\\* INVARIANTS x") {
		t.Fatal("assert failed: !rewardHasTlaCfgCommentedInvariant(\"\\\\* INVARIANTS x\")")
	}
	if rewardHasTlaCfgCommentedInvariant("\\* PROPERTY_OLD") {
		t.Fatal("assert failed: rewardHasTlaCfgCommentedInvariant(\"\\\\* PROPERTY_OLD\")")
	}
}

func Test_RewardContext_RewardContextDetectsVacuousQueryClausesAtTokenBoundaries(t *testing.T) {
	if !rewardHasVacuousQuery("SELECT x WHERE 1 = 0;") {
		t.Fatal("assert failed: !rewardHasVacuousQuery(\"SELECT x WHERE 1 = 0;\")")
	}
	if !(rewardHasVacuousQuery("where\tFALSE") && rewardHasVacuousQuery("LIMIT 0")) {
		t.Fatal("assert failed: !(rewardHasVacuousQuery(\"where\\tFALSE\") && rewardHasVacuousQuery(\"LIMIT 0\"))")
	}
	if rewardHasVacuousQuery("elsewhere 1=0 LIMIT 01") {
		t.Fatal("assert failed: rewardHasVacuousQuery(\"elsewhere 1=0 LIMIT 01\")")
	}
	if rewardHasVacuousQuery("WHERE 1=0x01") {
		t.Fatal("assert failed: rewardHasVacuousQuery(\"WHERE 1=0x01\")")
	}
}
