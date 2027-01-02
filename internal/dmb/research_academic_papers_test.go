package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchAcademicPapers_PubMedSummaryFollowsSearchOrderAndEuropePMCDistinguishesPreprints(t *testing.T) {
	data, err := jsonx.Parse(`{"esearchresult":{"idlist":["2",0,"1"]},"result":{"1":{"title":"One"},"2":{"title":"Two","articleids":[{"idtype":"doi","value":"doi:abc"}]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	ids := rhParsePubmedEsearch(data)
	hits := rhParsePubmedEsummary(data, ids)
	if !(rt.Equal(ids, []string{"2", "1"}) && len(hits) == 2) {
		t.Fatal("assert failed: !(rt.Equal(ids, []string{\"2\", \"1\"}) && len(hits) == 2)")
	}
	if !(boardDisplay(hits[0], "id", "") == "pmid:2" && boardDisplay(hits[0], "doi", "") == "abc") {
		t.Fatal("assert failed: !(boardDisplay(hits[0], \"id\", \"\") == \"pmid:2\" && boardDisplay(hits[0], \"doi\", \"\") == \"abc\")")
	}
	v, err := jsonx.Parse(`{"resultList":{"result":[{"title":"Study","source":"PPR","authorString":"Li., Jones..."}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	pmc := rhParseEuropepmc(v)
	if boardDisplay(pmc[0], "evidence_hint", "") != "preprint" {
		t.Fatal("assert failed: boardDisplay(pmc[0], \"evidence_hint\", \"\") != \"preprint\"")
	}
	v2, ok := pmc[0].Get("authors")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, modelList([]string{"Li", "Jones"})) {
		t.Fatal("assert failed: !rt.Equal(v2, modelList([]string{\"Li\", \"Jones\"}))")
	}
}

func Test_ResearchAcademicPapers_OpenReviewHandlesOldAndNestedFieldsWhileERICAndSemanticScholarRetainSourceSpecificLabels(t *testing.T) {
	notes, err := jsonx.Parse(`{"notes":[{"id":"N","content":{"title":"Study","venue":{"value":"Submitted"},"pdf":{"value":"/doc"},"TLDR":{"value":"See https://github.com/org/project."}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseOpenreview(notes)
	if !(len(hits) == 1 && boardDisplay(hits[0], "pdf_url", "") == "https://openreview.net/doc") {
		t.Fatal("assert failed: !(len(hits) == 1 && boardDisplay(hits[0], \"pdf_url\", \"\") == \"https://openreview.net/doc\")")
	}
	v, ok := hits[0].Get("code_urls")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, modelList([]string{"https://github.com/org/project"})) {
		t.Fatal("assert failed: !rt.Equal(v, modelList([]string{\"https://github.com/org/project\"}))")
	}
	if boardDisplay(hits[0], "evidence_hint", "") != "preprint" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"evidence_hint\", \"\") != \"preprint\"")
	}
	v2, err := jsonx.Parse(`{"response":{"docs":[{"id":"X","title":"Study"}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	eric := rhParseEric(v2)
	if boardDisplay(eric[0], "evidence_hint", "") != "docs-only" {
		t.Fatal("assert failed: boardDisplay(eric[0], \"evidence_hint\", \"\") != \"docs-only\"")
	}
	v3, err := jsonx.Parse(`{"data":[{"title":"Study","venue":"ArXiv"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	scholar := rhParseSemanticscholar(v3)
	if boardDisplay(scholar[0], "evidence_hint", "") != "preprint" {
		t.Fatal("assert failed: boardDisplay(scholar[0], \"evidence_hint\", \"\") != \"preprint\"")
	}
}
