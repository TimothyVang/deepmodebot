package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RulesDiff_RulesDiffKeepsLineEndingsAndCountsEqualBlocksWhenMerging(t *testing.T) {
	old := []byte(nil)
	updated := []byte(nil)
	old = append(old, []byte("head\r\nold\rkeep\nlast")...)
	updated = append(updated, []byte("head\r\nnew\rkeep\nend")...)
	var take rt.Set[int]
	take.Insert(1)
	approve := rulesMerge(old, updated, take, false)
	reject := rulesMerge(old, updated, take, true)
	if rt.Lossy(approve) != "head\r\nnew\rkeep\nlast" {
		t.Fatal("assert failed: rt.Lossy(approve) != \"head\\r\\nnew\\rkeep\\nlast\"")
	}
	if rt.Lossy(reject) != "head\r\nold\rkeep\nend" {
		t.Fatal("assert failed: rt.Lossy(reject) != \"head\\r\\nold\\rkeep\\nend\"")
	}
}

func Test_RulesDiff_RulesDiffSelectionPrefersExactIdsAndRejectsAmbiguousPrefixes(t *testing.T) {
	a, err := jsonx.Parse(`{"id":"abcde"}`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := jsonx.Parse(`{"id":"abcdef"}`)
	if err != nil {
		t.Fatal(err)
	}
	chosen, err := rulesSelect([]jsonx.Value{a, b}, []string{"abcde", "abcde"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(chosen) == 1 && boardDisplay(chosen[0], "id", "") == "abcde") {
		t.Fatal("assert failed: !(len(chosen) == 1 && boardDisplay(chosen[0], \"id\", \"\") == \"abcde\")")
	}
	bad, _ := rulesSelect([]jsonx.Value{a, b}, []string{"abcd"}, false)
	if len(bad) != 0 {
		t.Fatal("assert failed: len(bad) != 0")
	}
}

func Test_RulesDiff_RulesProposalDiffReportsOnlyChangedLinesAndUsesReason(t *testing.T) {
	old := []byte(nil)
	old = append(old, []byte("first\nbefore\nlast\n")...)
	prop, err := jsonx.Parse(`{"item":"AGENTS.md","reason":"edit","content":"first\nafter\nlast\n"}`)
	if err != nil {
		t.Fatal(err)
	}
	var seen rt.Map[string, int]
	change := rulesProposalDiff(prop, new(old), &seen)
	if boardDisplay(change, "summary", "") != "edit" {
		t.Fatal("assert failed: boardDisplay(change, \"summary\", \"\") != \"edit\"")
	}
	v, _ := change.Get("diff")
	if v.Encode() != `["- before","+ after"]` {
		t.Fatal("assert failed: v.Encode() != `[\"- before\",\"+ after\"]`")
	}
}
