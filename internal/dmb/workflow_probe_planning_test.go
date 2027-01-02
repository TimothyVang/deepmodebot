package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_WorkflowProbePlanning_WorkflowArtifactPatternsMatchNestedAndRootPathsWithComponentLocalWildcards(t *testing.T) {
	if !wfArtifactMatches("**/reservations_test.go", "reservations_test.go") {
		t.Fatal("assert failed: !wfArtifactMatches(\"**/reservations_test.go\", \"reservations_test.go\")")
	}
	if !wfArtifactMatches("a/**/b/**/[A-C]?.md", "a/x/y/b/Bz.md") {
		t.Fatal("assert failed: !wfArtifactMatches(\"a/**/b/**/[A-C]?.md\", \"a/x/y/b/Bz.md\")")
	}
	if wfArtifactMatches("docs/*.md", "docs/sub/one.md") {
		t.Fatal("assert failed: wfArtifactMatches(\"docs/*.md\", \"docs/sub/one.md\")")
	}
	if wfArtifactMatches("docs/[!a]*.md", "docs/apple.md") {
		t.Fatal("assert failed: wfArtifactMatches(\"docs/[!a]*.md\", \"docs/apple.md\")")
	}
}

func Test_WorkflowProbePlanning_PlanningProbeResolvesDuplicatedEdgesButRejectsUnknownBlockersAndCycles(t *testing.T) {
	var rows rt.Map[string, WfIssue]
	rows.Insert("0001", wfProbeIssue("Status: open\r\nLabels: spec\r\nParent: -\r\nBlocked by: -"))
	ticket := wfProbeIssue("Status: open\nLabels: frontend, ticket\nParent: 0001\nBlocked by: #0001, #0001")
	if !(ticket.Complete && ticket.Ticket && ticket.Parent == "0001" && ticket.Blockers.Len() == 1) {
		t.Fatal("assert failed: !(ticket.Complete && ticket.Ticket && ticket.Parent == \"0001\" && ticket.Blockers.Len() == 1)")
	}
	rows.Insert("0002", ticket)
	if !wfProbeGraph(rows) {
		t.Fatal("assert failed: !wfProbeGraph(rows)")
	}
	rows.Insert("0001", wfProbeIssue("Blocked by: 0002"))
	if wfProbeGraph(rows) {
		t.Fatal("assert failed: wfProbeGraph(rows)")
	}
	rows.Insert("0001", wfProbeIssue("Blocked by: 0999"))
	if wfProbeGraph(rows) {
		t.Fatal("assert failed: wfProbeGraph(rows)")
	}
}
