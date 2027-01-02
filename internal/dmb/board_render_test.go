package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_BoardRender_BoardMarkdownEscapesTableSeparatorsAndShowsRawStaleScoresWithTamperingPrecedence(t *testing.T) {
	state, err := jsonx.Parse(`{"slug":"audit","title":"Audit","verdict":"FAIL","avg_score":50.0,"verified_fresh":1,"total":2,"current_tree_sha":"abcdef123456789","paused":true,"specs":[{"id":"A","title":"one|two","stale":true,"tampered":true,"score":90,"effective_score":0,"gap_to_100":"a|b","proof_cmd":"x|y"},{"id":"B","status":"verified","effective_score":100}],"reasons":["changed",1]}`)
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"# Spec-to-100 Scoreboard: Audit (`audit`)", "", "- Verdict: `FAIL` (1/2 specs at 100% fresh, avg 50/100)", "- Size: `M` | Tree: `abcdef123456`", "- Paused: `paused by operator` (resume with `dmb spec resume --root . --slug audit`)", "", "| Spec | Score | Status | Left to 100 | Proof |", "|---|---:|---|---|---|", "| **A**: one two | 90*/100 | TAMPERED | a\\|b | `cmd:x\\|y` |", "| **B**:  | 100/100 | verified | DONE (verified) | `cmd:` |", "", "## Blocking Gaps", "", "- changed", ""}
	if boardMarkdown(state) != strings.Join(expected, "\n") {
		t.Fatal("assert failed: boardMarkdown(state) != strings.Join(expected, \"\\n\")")
	}
}

func Test_BoardRender_BoardGapsPreferStaleRechecksAndIncludeBlockedSpecsOnlyWhenTampered(t *testing.T) {
	state, err := jsonx.Parse(`{"slug":"a","total":3,"stale_ids":["T"],"open_ids":["O"],"specs":[{"id":"B","status":"blocked"},{"id":"T","status":"blocked","tampered":true,"title":"Test","gap_to_100":"fix","next_action":"run"},{"id":"V","effective_score":100}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if boardGap(state) != "Spec-to-100 board `a` is NOT 100% done (0/3 fresh at 100):\n  - T (0/100, Test): left=fix | next=run\nRun: dmb spec reverify-all --root . --slug a --stale-only" {
		t.Fatalf("%s", "assert failed: boardGap(state) != \"Spec-to-100 board `a` is NOT 100% done (0/3 fresh at 100):\\n  - T (0/100, Test): left=fix | next=run\\nRun: dmb spec reverify-all --root . --slug a --stale-only\"")
	}
	if !strings.HasSuffix(boardBanner(state), "Next gap: none (all specs verified at 100%)") {
		t.Fatalf("%s", "assert failed: !strings.HasSuffix(boardBanner(state), \"Next gap: none (all specs verified at 100%)\")")
	}
	open, err := jsonx.Parse(`{"slug":"a","open_ids":["S1","S2"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(boardGap(open), "dmb spec verify --root . --slug a --id S1") {
		t.Fatal("assert failed: !strings.HasSuffix(boardGap(open), \"dmb spec verify --root . --slug a --id S1\")")
	}
}

func Test_BoardRender_BoardBannerSelectsTheFirstActionableGapAndLatestFiveNotes(t *testing.T) {
	state, err := jsonx.Parse(`{"slug":"a","title":"Demo","size":"S","avg_score":42.5,"specs":[{"id":"B","status":"blocked"},{"id":"X","effective_score":42,"gap_to_100":"review","next_action":"test"}],"notes":[{"body":"old"},{"kind":"probe","spec_id":"X","body":"one"},{"body":"two"},{"body":"three"},{"body":"four"},{"body":"five"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if boardBanner(state) != "Resumed Spec-to-100 board `a`: Demo\nProgress: verified 0/0 @100% (avg 42.5/100, size=S)\nNext gap: X (42/100) — review\nNext action: test\nActive notes:\n  - [probe X] one\n  - [note] two\n  - [note] three\n  - [note] four\n  - [note] five" {
		t.Fatalf("%s", "assert failed: boardBanner(state) != \"Resumed Spec-to-100 board `a`: Demo\\nProgress: verified 0/0 @100% (avg 42.5/100, size=S)\\nNext gap: X (42/100) — review\\nNext action: test\\nActive notes:\\n  - [probe X] one\\n  - [note] two\\n  - [note] three\\n  - [note] four\\n  - [note] five\"")
	}
}
