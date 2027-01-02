package dmb

import (
	"strings"
	"testing"
)

func Test_ResearchEvidence_ResearchKeepsLateLimitationsDistinctFromGainsAndDoesNotInferProofFromVotes(t *testing.T) {
	found := rhDocument("https://arxiv.org/abs/2301.12345v2")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	doc := *found
	terms := rhQueryTerms(rhWords("queue throughput"))
	raw := "Batching improves queue throughput. Other text. An unrelated solution fails. Batching does not improve queue throughput for small inputs."
	found2 := rhPassages(doc, raw, terms)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	row := *found2
	if !(strings.Contains(row.Limitation, "does not improve") && row.Benefit == "Batching improves queue throughput.") {
		t.Fatal("assert failed: !(strings.Contains(row.Limitation, \"does not improve\") && row.Benefit == \"Batching improves queue throughput.\")")
	}
	if rhJudgment([]RhExcerpt{row}) != "test_both_conditions" {
		t.Fatal("assert failed: rhJudgment([]RhExcerpt{row}) != \"test_both_conditions\"")
	}
	if rhPassages(doc, "This benchmark fails on another platform", terms) != nil {
		t.Fatal("assert failed: rhPassages(doc, \"This benchmark fails on another platform\", terms) != nil")
	}
	if rhJudgment([]RhExcerpt{}) != "insufficient" {
		t.Fatal("assert failed: rhJudgment([]RhExcerpt{}) != \"insufficient\"")
	}
}

func Test_ResearchEvidence_ResearchIgnoresOutcomeWordsInURLsGenericInstructionsAndUnrelatedPartialMatches(t *testing.T) {
	found := rhDocument("https://github.com/team/tools")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	doc := *found
	raw := "Coding agent results are available at https://example.org/coding-agent-faster. Do not copy coding agent settings. A different agent is faster."
	found2 := rhPassages(doc, raw, []string{"coding", "agent"})
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	row := *found2
	if !(!strings.Contains(row.Context, "https") && rhJudgment([]RhExcerpt{row}) == "context_only") {
		t.Fatal("assert failed: !(!strings.Contains(row.Context, \"https\") && rhJudgment([]RhExcerpt{row}) == \"context_only\")")
	}
}
