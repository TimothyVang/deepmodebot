package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TournamentReport_TournamentRankingCreditsGraftSourcesExcludesForfeitsAndDeduplicatesTrustedReceipts(t *testing.T) {
	state, err := jsonx.Parse(`{"champion":"a","runner_up":"b","entrants":[{"id":"c","pitch":{}},{"id":"d","pitch":{}},{"id":"b","pitch":{}},{"id":"a","pitch":{"receipts":[{"kind":"cmd","raw":"unverified"},{"kind":"file","raw":"ref"},{"kind":"file","raw":"src:1"}]},"grafts":[{"from":"d","insight":"Reuse validation"}]},{"id":"e","status":"dropout","pitch":{}},{"id":"pending","status":"active","pitch":null}],"matches":[{"id":"sf-1","result":{"winner":"a","losers":["c","d"],"verified_receipt":{"raw":"ref"}}},{"id":"final","result":{"winner":"a","losers":["b"],"verified_receipt":{"raw":"ref"}}},{"id":"other","result":{"forfeit":true,"losers":["e"]}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	rows := tourPortfolio(state)
	if !(len(rows) == 5 && rows[0].Entrant == "a" && rows[0].Rank == 1) {
		t.Fatal("assert failed: !(len(rows) == 5 && rows[0].Entrant == \"a\" && rows[0].Rank == 1)")
	}
	if !(rt.Equal(rows[0].VerifiedReceipts, []string{"ref", "src:1"}) && rows[0].SubmittedReceiptCount == 3) {
		t.Fatal("assert failed: !(rt.Equal(rows[0].VerifiedReceipts, []string{\"ref\", \"src:1\"}) && rows[0].SubmittedReceiptCount == 3)")
	}
	if !(rows[1].Stage == "Runner-Up" && rows[2].Stage == "Semifinalist") {
		t.Fatal("assert failed: !(rows[1].Stage == \"Runner-Up\" && rows[2].Stage == \"Semifinalist\")")
	}
	if !(rows[2].Entrant == "d" && rt.Equal(rows[2].GraftedInsights, []string{"Reuse validation"})) {
		t.Fatal("assert failed: !(rows[2].Entrant == \"d\" && rt.Equal(rows[2].GraftedInsights, []string{\"Reuse validation\"}))")
	}
	if !(rows[3].Entrant == "c" && rows[4].Stage == "Dropout") {
		t.Fatal("assert failed: !(rows[3].Entrant == \"c\" && rows[4].Stage == \"Dropout\")")
	}
	summary, err := tourSummary(state)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(visualStrings(summary, "pending_pitches"), []string{"pending"}) {
		t.Fatal("assert failed: !rt.Equal(visualStrings(summary, \"pending_pitches\"), []string{\"pending\"})")
	}
	if cqAckNumber(summary, "ranked_portfolio_count") != 5 {
		t.Fatal("assert failed: cqAckNumber(summary, \"ranked_portfolio_count\") != 5")
	}
}

func Test_TournamentReport_TournamentReportDistinguishesUnopposedWinsForfeitsAndAJudgedFinal(t *testing.T) {
	state, err := jsonx.Parse(`{"champion":"a","runner_up":"b","prompt":"Choose one","entrants":[{"id":"a","pitch":{"title":"Alpha","gap_kind":"design","thesis":"Use A","counter_risk":"Timing"}},{"id":"b","pitch":{"title":"Beta","thesis":"Use B"}}],"matches":[{"id":"sf-1","label":"Semi","result":{"winner":"a","losers":[]}},{"id":"sf-2","label":"Other","result":{"forfeit":true}},{"id":"final","label":"Final","result":{"winner":"a","losers":["b"],"judge_model":"Judge","rationale":"Better outcome","verified_receipt":{"raw":"proof"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	md, err := tourMarkdown(state)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(md, "# Tournament proposal: Alpha\n\n**Prompt:** Choose one\n") {
		t.Fatal("assert failed: !strings.HasPrefix(md, \"# Tournament proposal: Alpha\\n\\n**Prompt:** Choose one\\n\")")
	}
	if !strings.Contains(md, "**Primary risk to watch:** Timing") {
		t.Fatal("assert failed: !strings.Contains(md, \"**Primary risk to watch:** Timing\")")
	}
	if !strings.Contains(md, "## Runner-up counter-thesis: Beta (`b`)\n\nUse B") {
		t.Fatal("assert failed: !strings.Contains(md, \"## Runner-up counter-thesis: Beta (`b`)\\n\\nUse B\")")
	}
	if !strings.Contains(md, "**Why Champion won the final:** Better outcome (judge `Judge`, checked `proof`).") {
		t.Fatal("assert failed: !strings.Contains(md, \"**Why Champion won the final:** Better outcome (judge `Judge`, checked `proof`).\")")
	}
	if !(strings.Contains(md, "advanced unopposed") && strings.Contains(md, "forfeited (all entrants dropped out).")) {
		t.Fatal("assert failed: !(strings.Contains(md, \"advanced unopposed\") && strings.Contains(md, \"forfeited (all entrants dropped out).\"))")
	}
	if !(strings.Contains(md, "**Champion**, **Runner-Up**, or") && strings.HasSuffix(md, "choose first.\n")) {
		t.Fatal("assert failed: !(strings.Contains(md, \"**Champion**, **Runner-Up**, or\") && strings.HasSuffix(md, \"choose first.\\n\"))")
	}
	solo, err := tourMarkdown(tourPut(state, "runner_up", jsonx.Value{}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(solo, "No opposing finalist survived upstream dropouts.") {
		t.Fatal("assert failed: !strings.Contains(solo, \"No opposing finalist survived upstream dropouts.\")")
	}
	if strings.Contains(solo, "**Runner-Up**") {
		t.Fatal("assert failed: strings.Contains(solo, \"**Runner-Up**\")")
	}
	if rt.Try(tourMarkdown(tourPut(state, "champion", jsonx.Value{}))).Err == nil {
		t.Fatal("assert failed: rt.Try(tourMarkdown(tourPut(state, \"champion\", jsonx.Value{}))).Err == nil")
	}
	if rt.Try(tourMarkdown(tourPut(state, "champion", cockpitStr("absent")))).Err == nil {
		t.Fatal("assert failed: rt.Try(tourMarkdown(tourPut(state, \"champion\", cockpitStr(\"absent\")))).Err == nil")
	}
}

func Test_TournamentReport_TournamentStatusListsPendingEntrantsAndReportPathsStayWithinTheProject(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	v, err := tourInit(h, "/repo", "review", "Check work", 4, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := boardDisplay(v, "dir", "")
	summary, err := tourStatus(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(visualStrings(summary, "pending_pitches")) != 4 {
		t.Fatal("assert failed: len(visualStrings(summary, \"pending_pitches\")) != 4")
	}
	if len(visualStrings(summary, "ready_matches")) != 0 {
		t.Fatal("assert failed: len(visualStrings(summary, \"ready_matches\")) != 0")
	}
	if rt.Try2(tourRender(h, dir, nil)).Err == nil {
		t.Fatal("assert failed: rt.Try2(tourRender(h, dir, nil)).Err == nil")
	}
	root, path, _, err := tourLoad(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := tourSaveReport(h, root, path, nil, "first")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(dest, "proposal.md") {
		t.Fatal("assert failed: !strings.HasSuffix(dest, \"proposal.md\")")
	}
	v2, err := h.Fs.ReadText(dest)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "first" {
		t.Fatal("assert failed: v2 != \"first\"")
	}
	other, err := tourSaveReport(h, root, path, new("docs/winner.md"), "nested")
	if err != nil {
		t.Fatal(err)
	}
	v3, err := h.Fs.ReadText(other)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "nested" {
		t.Fatal("assert failed: v3 != \"nested\"")
	}
	if rt.Try(tourSaveReport(h, root, path, new("../escape.md"), "outside")).Err == nil {
		t.Fatal("assert failed: rt.Try(tourSaveReport(h, root, path, new(\"../escape.md\"), \"outside\")).Err == nil")
	}
	if err := h.Fs.Symlink(other, nativeJoin(root, "alias.md")); err != nil {
		t.Fatal(err)
	}
	if rt.Try(tourSaveReport(h, root, path, new("alias.md"), "changed")).Err == nil {
		t.Fatal("assert failed: rt.Try(tourSaveReport(h, root, path, new(\"alias.md\"), \"changed\")).Err == nil")
	}
	v4, err := h.Fs.ReadText(other)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "nested" {
		t.Fatal("assert failed: v4 != \"nested\"")
	}
}
