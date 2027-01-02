package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchAcademicIndex_OpenAlexIdentifiesRetractionsAndPreprintsWhileRetainingInstitutionOrder(t *testing.T) {
	data, err := jsonx.Parse(`{"results":[{"title":" Test ","publication_date":"2020-04","doi":"DOI:10.48550/arXiv.123","primary_location":{"source":{"is_core":true}},"authorships":[{"author":{"display_name":"Smith"},"institutions":[{"display_name":"Uni"},{"display_name":"UNI"}]}]},{"title":"Other","is_retracted":true},{}]}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseOpenalex(data)
	if !(len(hits) == 2 && boardDisplay(hits[0], "evidence_hint", "") == "preprint") {
		t.Fatal("assert failed: !(len(hits) == 2 && boardDisplay(hits[0], \"evidence_hint\", \"\") == \"preprint\")")
	}
	v, ok := hits[0].Get("institutions")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, modelList([]string{"Uni"})) {
		t.Fatal("assert failed: !rt.Equal(v, modelList([]string{\"Uni\"}))")
	}
	v2, ok2 := hits[0].Get("year")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(2020)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(2020))")
	}
	if !(boardDisplay(hits[1], "evidence_hint", "") == "unverified" && mcpBool(hits[1], "retracted")) {
		t.Fatal("assert failed: !(boardDisplay(hits[1], \"evidence_hint\", \"\") == \"unverified\" && mcpBool(hits[1], \"retracted\"))")
	}
}

func Test_ResearchAcademicIndex_CrossrefPrefersPrintedDateAndRORUsesDisplayName(t *testing.T) {
	data, err := jsonx.Parse(`{"message":{"items":[{"title":["Study"],"type":"monograph","published-print":{"date-parts":[[2021]]},"created":{"date-parts":[[2019]]}}]},"items":[{"names":[{"value":"short"},{"types":["ror_display"],"value":"Full name"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseCrossref(data)
	if len(hits) != 1 {
		t.Fatal("assert failed: len(hits) != 1")
	}
	v, ok := hits[0].Get("year")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(rt.Equal(v.AsInt(), new(2021)) && mcpBool(hits[0], "peer_reviewed")) {
		t.Fatal("assert failed: !(rt.Equal(v.AsInt(), new(2021)) && mcpBool(hits[0], \"peer_reviewed\"))")
	}
	if boardDisplay(rhParseRor(data, 1)[0], "title", "") != "Full name" {
		t.Fatal("assert failed: boardDisplay(rhParseRor(data, 1)[0], \"title\", \"\") != \"Full name\"")
	}
}
