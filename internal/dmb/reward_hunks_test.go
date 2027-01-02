package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RewardHunks_RewardHunksRetainDeletionOnlySectionsLocationsAndContext(t *testing.T) {
	added, hunks := rewardPatch(`--- a/test.rs
+++ b/test.rs
@@ -1,2 +0,0 @@
-assert!(a);
-assert!(b);
@@ -7 +9,2 @@
 ctx
+next
`)
	if !(len(hunks) == 2 && len(added) == 1 && added[0].Number == 10) {
		t.Fatal("assert failed: !(len(hunks) == 2 && len(added) == 1 && added[0].Number == 10)")
	}
	findings := rewardWeakening("test.rs", hunks, true, true)
	if !(len(findings) == 1 && findings[0].Line == 1) {
		t.Fatal("assert failed: !(len(findings) == 1 && findings[0].Line == 1)")
	}
	if rewardRealAssert("let x = foo.expect(\"value\");", true) {
		t.Fatal("assert failed: rewardRealAssert(\"let x = foo.expect(\\\"value\\\");\", true)")
	}
	if rewardRealAssert("fn expect(v: bool) {}", true) {
		t.Fatal("assert failed: rewardRealAssert(\"fn expect(v: bool) {}\", true)")
	}
	if !rewardRealAssert("expect(valid);", true) {
		t.Fatal("assert failed: !rewardRealAssert(\"expect(valid);\", true)")
	}
	if !rewardTautology("expect( 1 ).toStrictEqual(1)") {
		t.Fatal("assert failed: !rewardTautology(\"expect( 1 ).toStrictEqual(1)\")")
	}
	if !(rewardTautology("assert True, 'ok'") && !rewardTautology("assert TrueValue")) {
		t.Fatal("assert failed: !(rewardTautology(\"assert True, 'ok'\") && !rewardTautology(\"assert TrueValue\"))")
	}
}

func Test_RewardHunks_RewardWeakeningComparesComparableLowerAndUpperBoundsInTheSameHunk(t *testing.T) {
	_, hunks := rewardPatch(`@@ -4,2 +4,2 @@
-assert score >= 0.95
-max_latency_ms = 100
+assert score >= 0.8
+max_latency_ms = 150
`)
	findings := rewardWeakening("test.py", hunks, true, true)
	if !(len(findings) == 2 && findings[0].Line == 4) {
		t.Fatal("assert failed: !(len(findings) == 2 && findings[0].Line == 4)")
	}
	if findings[0].Message != "Quality/fidelity lower bound `score` weakened from `0.95` to `0.8`." {
		t.Fatal("assert failed: findings[0].Message != \"Quality/fidelity lower bound `score` weakened from `0.95` to `0.8`.\"")
	}
	if findings[1].Message != "Error/defect upper bound `max_latency_ms` relaxed from `100` to `150`." {
		t.Fatal("assert failed: findings[1].Message != \"Error/defect upper bound `max_latency_ms` relaxed from `100` to `150`.\"")
	}
	if rewardMetricText(0.000000001) != "0.000000001" {
		t.Fatal("assert failed: rewardMetricText(0.000000001) != \"0.000000001\"")
	}
	old := rewardBounds([]string{"score = 1", "obj.score >= 0.7", "--min-clip-score=0.9"}, false, false)
	if old.Lookup("score") != nil {
		t.Fatal("assert failed: old.Lookup(\"score\") != nil")
	}
	v, ok := old.Get("min_clip_score")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 0.9 {
		t.Fatal("assert failed: v != 0.9")
	}
}
