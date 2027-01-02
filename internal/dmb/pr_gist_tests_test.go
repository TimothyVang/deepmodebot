package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrGistTests_PRThreadAuthorRepliesRetainOrderedListTableAndInlineDecisions(t *testing.T) {
	body := "**deepmodebot author** · head `ed506edb`\n\nAnswers to round 1:\n\n1. **P1 clipped text: fixed.** Show more toggles.\n| security P2: install source | **fixed**: the URL comes from the identity. |\n| build P2: shared checkout | **fixed in `47d46cf1`**. Only fresh installs get the fork. |\nThe one new P2 is **dismissed**: it is intended. Done.\n"
	if !rt.Equal(ptGist(body, "author", new(140), []jsonx.Value{}), []string{"Answers to round 1:", "fixed P1 clipped text — Show more toggles.", "fixed security P2: install source — the URL comes from the identity.", "fixed build P2: shared checkout — Only fresh installs get the fork.", "dismissed — The one new P2 is dismissed: it is intended."}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(body, \"author\", new(140), []jsonx.Value{}), []string{\"Answers to round 1:\", \"fixed P1 clipped text — Show more toggles.\", \"fixed security P2: install source — the URL comes from the identity.\", \"fixed build P2: shared checkout — Only fresh installs get the fork.\", \"dismissed — The one new P2 is dismissed: it is intended.\"})")
	}
	if !rt.Equal(ptGist("head\nIntro. **fixed** here. End.", "author", nil, []jsonx.Value{}), []string{"Intro.", "fixed — fixed here."}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(\"head\\nIntro. **fixed** here. End.\", \"author\", nil, []jsonx.Value{}), []string{\"Intro.\", \"fixed — fixed here.\"})")
	}
}

func Test_PrGistTests_PRGistFiltersJSONFencesAndIndexesFindingsBeforeSeverityFiltering(t *testing.T) {
	body := "```json\n[]\n```\n```text\n{\"vote\":false}\n```\n```JSON\n{\"findings\":[null,{\"severity\":\"P3\"},{\"severity\":\"p1\",\"file\":\"x\",\"line\":3,\"claim\":\"detail\"}],\"responses\":[{\"action\":\"fixed\",\"id\":\"F2\",\"sha\":\"abcdef1234\",\"reason\":\"updated\"}]}\n```\n```\n{\"findings\":[{\"id\":\"F2\",\"severity\":\"p1\",\"file\":\"x\",\"line\":\"3\",\"claim\":\"details\"}],\"vote\":true,\"evidence\":\"ok\"}\n```\n```json\n{\"vote\":0}"
	objects := ptJSONObjects(body)
	if len(objects) != 2 {
		t.Fatal("assert failed: len(objects) != 2")
	}
	if !rt.Equal(ptGist(body, "reviewer", new(3), objects), []string{"P3: : — ", "p1: x:3 — det", "fixed F2 in abcdef12 — upd", "vote: true — ok"}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(body, \"reviewer\", new(3), objects), []string{\"P3: : — \", \"p1: x:3 — det\", \"fixed F2 in abcdef12 — upd\", \"vote: true — ok\"})")
	}
	texts := ptFindingTexts(objects)
	if !rt.Equal(ompKeys(texts), []string{"F2"}) {
		t.Fatal("assert failed: !rt.Equal(ompKeys(texts), []string{\"F2\"})")
	}
	if boardDisplay(texts, "F2", "") != "x detail" {
		t.Fatal("assert failed: boardDisplay(texts, \"F2\", \"\") != \"x detail\"")
	}
	v, err := jsonx.Parse("{\"findings\":[]}")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(ptJSONGist([]jsonx.Value{v}, nil), []string{"no findings"}) {
		t.Fatal("assert failed: !rt.Equal(ptJSONGist([]jsonx.Value{v}, nil), []string{\"no findings\"})")
	}
}

func Test_PrGistTests_PRGistPrioritizesVerdictsAndPreservesEscapedTablePipes(t *testing.T) {
	if !rt.Equal(ptGist("head\n- **P2** issue — **update** docs\nVERDICT: NOT DONE", "reviewer", nil, []jsonx.Value{}), []string{"VERDICT: NOT DONE", "P2: update docs"}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(\"head\\n- **P2** issue — **update** docs\\nVERDICT: NOT DONE\", \"reviewer\", nil, []jsonx.Value{}), []string{\"VERDICT: NOT DONE\", \"P2: update docs\"})")
	}
	if !rt.Equal(ptGist("head\n| file | note |\n| --- | :---: |\n| abc | x\\|y |", "reviewer", nil, []jsonx.Value{}), []string{"abc · x|y"}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(\"head\\n| file | note |\\n| --- | :---: |\\n| abc | x\\\\|y |\", \"reviewer\", nil, []jsonx.Value{}), []string{\"abc · x|y\"})")
	}
	guide := "PR Reviewer Guide Recommended focus areas<strong>Build</strong><strong>Build</strong><strong>Docs</strong></table><strong>Tail</strong>"
	if !rt.Equal(ptGist(guide, "pr-agent", nil, []jsonx.Value{}), []string{"focus: Build; Docs"}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(guide, \"pr-agent\", nil, []jsonx.Value{}), []string{\"focus: Build; Docs\"})")
	}
	if !rt.Equal(ptGist("PR Reviewer Guide No major issues detected here<br>", "pr-agent", nil, []jsonx.Value{}), []string{"No major issues detected here"}) {
		t.Fatal("assert failed: !rt.Equal(ptGist(\"PR Reviewer Guide No major issues detected here<br>\", \"pr-agent\", nil, []jsonx.Value{}), []string{\"No major issues detected here\"})")
	}
}
