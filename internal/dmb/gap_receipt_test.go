package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GapReceipt_GapReceiptsAcceptExternalIdentifiersAndRejectInvalidLocalSpans(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/lib.rs", "one\ntwo\nthree\n"); err != nil {
		t.Fatal(err)
	}
	v, err := gapVerifyLocalOrExternalReceipt(h, "src/lib.rs:1-3", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v != "local-file" {
		t.Fatal("assert failed: v != \"local-file\"")
	}
	v2, err := gapVerifyLocalOrExternalReceipt(h, "src", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "local-file" {
		t.Fatal("assert failed: v2 != \"local-file\"")
	}
	v3, err := gapVerifyLocalOrExternalReceipt(h, "pmid:39500000", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "pubmed" {
		t.Fatal("assert failed: v3 != \"pubmed\"")
	}
	v4, err := gapVerifyLocalOrExternalReceipt(h, "owner/repo@v1.2.0:src/lib.rs:10", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "versioned-source" {
		t.Fatal("assert failed: v4 != \"versioned-source\"")
	}
	for _, raw := range []string{"src/lib.rs:0", "src/lib.rs:3-2", "src/lib.rs:2-4", "src:1", "owner/repo@:src/lib.rs", "http://bad", "../other"} {
		if rt.Try(gapVerifyLocalOrExternalReceipt(h, raw, "/repo")).Err == nil {
			t.Fatal("assert failed: rt.Try(gapVerifyLocalOrExternalReceipt(h, raw, \"/repo\")).Err == nil")
		}
	}
	v5, v6, v7 := gapSplitReceiptPathAndSpan("C:/src/a.rs:10-25")
	if (rt.Tuple3[string, string, string]{A: v5, B: v6, C: v7}) != (rt.Tuple3[string, string, string]{A: "C:/src/a.rs", B: "10", C: "25"}) {
		t.Fatal("assert failed: (rt.Tuple3[string, string, string]{A: v5, B: v6, C: v7}) != (rt.Tuple3[string, string, string]{A: \"C:/src/a.rs\", B: \"10\", C: \"25\"})")
	}
	v8, v9 := gapSplitReceiptPathAndLine("C:/src/a.rs:10:6")
	if (rt.Tuple2[string, string]{A: v8, B: v9}) != (rt.Tuple2[string, string]{A: "C:/src/a.rs", B: "10"}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v8, B: v9}) != (rt.Tuple2[string, string]{A: \"C:/src/a.rs\", B: \"10\"})")
	}
	if !rt.Equal(gapReceiptWindowText(h, "src/lib.rs:2", "/repo"), new("one\ntwo\nthree")) {
		t.Fatal("assert failed: !rt.Equal(gapReceiptWindowText(h, \"src/lib.rs:2\", \"/repo\"), new(\"one\\ntwo\\nthree\"))")
	}
}

func Test_GapReceipt_GapLexicalSupportCountsPhrasesCompoundNamesAndNumbersSeparately(t *testing.T) {
	exact := gapScoreClaimSupport("parse config loader", "fn parseConfigLoader() {}")
	if !(exact.Score == 1.0 && exact.NumericScore == nil && exact.Band == "high") {
		t.Fatal("assert failed: !(exact.Score == 1.0 && exact.NumericScore == nil && exact.Band == \"high\")")
	}
	missing := gapScoreClaimSupport("parse config loader 99", "parse config loader")
	if !(rt.Equal(missing.NumericScore, new(float64(0.0))) && missing.Score == 0.75) {
		t.Fatal("assert failed: !(rt.Equal(missing.NumericScore, new(float64(0.0))) && missing.Score == 0.75)")
	}
	snake := gapScoreClaimSupport("load_user_profile from s3", "fn load_user_profile() { s3.get() }")
	if !(snake.MatchedTerms == 5 && snake.TotalTerms == 5) {
		t.Fatal("assert failed: !(snake.MatchedTerms == 5 && snake.TotalTerms == 5)")
	}
	unrelated := gapScoreClaimSupport("queue depth 2", "timeout 2")
	if !(unrelated.Score == 0.0 && rt.Equal(unrelated.NumericScore, new(float64(1.0)))) {
		t.Fatal("assert failed: !(unrelated.Score == 0.0 && rt.Equal(unrelated.NumericScore, new(float64(1.0))))")
	}
}

func Test_GapReceipt_GapScopeRetainsSystemsAndRepositoriesAndDropsGenericTerms(t *testing.T) {
	query := "Compare LangGraph and CrewAI vs OpenAI Swarm for LLM agents in dmb-net (see langchain-ai/langgraph, CVE-2024-12345, RFC 8032) and the agentic_research module; Evaluate the API state-of-the-art, small-order checks, GPUs and Langgraph."
	if strings.Join(gapExtractScopeEntities(query), ",") != "LangGraph,CrewAI,OpenAI,Swarm,dmb-net,langchain-ai/langgraph,CVE-2024-12345,RFC 8032,agentic_research" {
		t.Fatal("assert failed: strings.Join(gapExtractScopeEntities(query), \",\") != \"LangGraph,CrewAI,OpenAI,Swarm,dmb-net,langchain-ai/langgraph,CVE-2024-12345,RFC 8032,agentic_research\"")
	}
	if strings.Join(gapExtractScopeEntities("Review https://github.com/tokio-rs/axum.git and ‘Tokio’s’ in v2"), ",") != "tokio-rs/axum,Tokio" {
		t.Fatal("assert failed: strings.Join(gapExtractScopeEntities(\"Review https://github.com/tokio-rs/axum.git and ‘Tokio’s’ in v2\"), \",\") != \"tokio-rs/axum,Tokio\"")
	}
	if len(gapExtractScopeEntities("Overview: and/or end-to-end real-time source-anchored JSON APIs")) != 0 {
		t.Fatal("assert failed: len(gapExtractScopeEntities(\"Overview: and/or end-to-end real-time source-anchored JSON APIs\")) != 0")
	}
	if !(gapSlug("repo-a") && !gapSlug("../repo")) {
		t.Fatal("assert failed: !(gapSlug(\"repo-a\") && !gapSlug(\"../repo\"))")
	}
	if !(gapTrivialProbe("Looks good.") && gapAdversarialSignal("Checked breaking issues")) {
		t.Fatal("assert failed: !(gapTrivialProbe(\"Looks good.\") && gapAdversarialSignal(\"Checked breaking issues\"))")
	}
	if !gapUniversalClaim("It always works.") {
		t.Fatal("assert failed: !gapUniversalClaim(\"It always works.\")")
	}
}
