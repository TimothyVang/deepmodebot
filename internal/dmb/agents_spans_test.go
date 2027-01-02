package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_AgentsSpans_ManagedSpansRetainNonASCIIProseAndFencedMarkerExamples(t *testing.T) {
	prose := "é\r\n```md\r\n" + agentsBegin + "\r\n" + agentsEnd + "\r\n```\r\n~~~\n" + agentsEnd + "\n~~~\n"
	current := prose + agentsBegin + "\r\n@AGENTS.md\r\n" + agentsEnd + "\r\nKeep `" + agentsEnd + "`.\n"
	spans, nested, err := agentsScanManagedSpans(current)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(spans) == 1 && spans[0].Start == len(prose) && nested == 0) {
		t.Fatal("assert failed: !(len(spans) == 1 && spans[0].Start == len(prose) && nested == 0)")
	}
	v, err := agentsUpsert(current, "next\n")
	if err != nil {
		t.Fatal(err)
	}
	if v != prose+"next\nKeep `"+agentsEnd+"`.\n" {
		t.Fatal("assert failed: v != prose + \"next\\nKeep `\" + agentsEnd + \"`.\\n\"")
	}
	if agentsHasImport(agentsStripManagedSpans(current)) {
		t.Fatal("assert failed: agentsHasImport(agentsStripManagedSpans(current))")
	}
	if !agentsHasImport("heading\n@AGENTS.md \t\r\n") {
		t.Fatal("assert failed: !agentsHasImport(\"heading\\n@AGENTS.md \\t\\r\\n\")")
	}
	if agentsHasImport("  @AGENTS.md\n") {
		t.Fatal("assert failed: agentsHasImport(\"  @AGENTS.md\\n\")")
	}
}

func Test_AgentsSpans_ManagedSpansReplaceDuplicateAndNestedBlocksOnce(t *testing.T) {
	block := agentsBegin + "\n" + agentsBegin + "\nold\n" + agentsEnd + "\n" + agentsEnd + "\n"
	current := block + "\nuser\n" + block
	issue := rt.Or(agentsMarkerIssue("A", current), "")
	if !strings.Contains(issue, "2 block(s), 2 nested") {
		t.Fatal("assert failed: !strings.Contains(issue, \"2 block(s), 2 nested\")")
	}
	v, err := agentsUpsert(current, "new\n")
	if err != nil {
		t.Fatal(err)
	}
	if v != "new\n\nuser\n" {
		t.Fatal("assert failed: v != \"new\\n\\nuser\\n\"")
	}
	v2, err := agentsUpsert("notes\n\n\n", "new\n")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "notes\n\nnew\n" {
		t.Fatal("assert failed: v2 != \"notes\\n\\nnew\\n\"")
	}
	v3, err := agentsUpsert(" \t\n", "new\n")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "new\n" {
		t.Fatal("assert failed: v3 != \"new\\n\"")
	}
}

func Test_AgentsSpans_ManagedSpansRejectMalformedUpdatesWhileStrippingCompleteLegacyImports(t *testing.T) {
	malformed := agentsBegin + "\n@AGENTS.md\n" + agentsEnd + "\n" + agentsEnd
	if agentsStripManagedSpans(malformed) != agentsEnd {
		t.Fatal("assert failed: agentsStripManagedSpans(malformed) != agentsEnd")
	}
	if agentsMarkerIssue("A", malformed) == nil {
		t.Fatal("assert failed: agentsMarkerIssue(\"A\", malformed) == nil")
	}
	if agentsMarkerIssue("A", agentsBegin) == nil {
		t.Fatal("assert failed: agentsMarkerIssue(\"A\", agentsBegin) == nil")
	}
	if rt.Try(agentsUpsert(malformed, "new")).Err == nil {
		t.Fatal("assert failed: rt.Try(agentsUpsert(malformed, \"new\")).Err == nil")
	}
}
