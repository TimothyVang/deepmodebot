package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchDataTest_RegistryMetadataUsesOfficialTitleAndPreservesZeroEnrollment(t *testing.T) {
	input, err := jsonx.Parse(`{"studies":[{},{"protocolSection":{"identificationModule":{"nctId":"TEST","briefTitle":" ","officialTitle":"Sample  project","organization":{"fullName":"Group"}},"statusModule":{"overallStatus":"CLOSED","startDateStruct":{"date":"2024-03"}},"designModule":{"studyType":"TEST","enrollmentInfo":{"count":0}}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseClinicaltrials(input)
	if len(hits) != 1 {
		t.Fatal("assert failed: len(hits) != 1")
	}
	if boardDisplay(hits[0], "title", "") != "Sample project" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"title\", \"\") != \"Sample project\"")
	}
	if boardDisplay(hits[0], "extra", "") != "status=CLOSED type=TEST enrollment=0" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"extra\", \"\") != \"status=CLOSED type=TEST enrollment=0\"")
	}
	v, ok := hits[0].Get("year")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt(), new(2024)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(2024))")
	}
	if visualStrings(hits[0], "institutions")[0] != "Group" {
		t.Fatal("assert failed: visualStrings(hits[0], \"institutions\")[0] != \"Group\"")
	}
}

func Test_ResearchDataTest_PreprintMetadataFiltersBeforeLimitingAndTakesTheFirstEightAuthorSlots(t *testing.T) {
	input, err := jsonx.Parse(`{"collection":[{"title":"Other"},{"title":"Sorting","category":"math","authors":"A; ; B;C;D;E;F;G;H","doi":"DOI: 10/example"},{"title":"Sorting math"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseBiorxiv(input, "math SORTING", 1)
	if len(hits) != 1 {
		t.Fatal("assert failed: len(hits) != 1")
	}
	if boardDisplay(hits[0], "id", "") != "doi:10/example" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"id\", \"\") != \"doi:10/example\"")
	}
	if strings.Join(visualStrings(hits[0], "authors"), ",") != "A,B,C,D,E,F,G" {
		t.Fatal("assert failed: strings.Join(visualStrings(hits[0], \"authors\"), \",\") != \"A,B,C,D,E,F,G\"")
	}
}

func Test_ResearchDataTest_ZenodoMetadataStripsTagsDeduplicatesAffiliationsAndLinksToTheDOI(t *testing.T) {
	input, err := jsonx.Parse(`{"hits":{"hits":[{},{"doi":"10/example","metadata":{"title":"Example","description":"<p>Sample</p> https://github.com/demo/sample.git","creators":[{"name":"A","affiliation":"Lab"},{"name":"B","affiliation":"lab"}]}}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseZenodo(input)
	if len(hits) != 1 {
		t.Fatal("assert failed: len(hits) != 1")
	}
	if len(visualStrings(hits[0], "institutions")) != 1 {
		t.Fatal("assert failed: len(visualStrings(hits[0], \"institutions\")) != 1")
	}
	if visualStrings(hits[0], "code_urls")[0] != "https://github.com/demo/sample" {
		t.Fatal("assert failed: visualStrings(hits[0], \"code_urls\")[0] != \"https://github.com/demo/sample\"")
	}
	if boardDisplay(hits[0], "url", "") != "https://doi.org/10/example" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"url\", \"\") != \"https://doi.org/10/example\"")
	}
	if !strings.HasPrefix(boardDisplay(hits[0], "summary", ""), "Sample ") {
		t.Fatal("assert failed: !strings.HasPrefix(boardDisplay(hits[0], \"summary\", \"\"), \"Sample \")")
	}
}

func Test_ResearchDataTest_HALPreservesPeerReviewStatusAndDataCiteDistinguishesZeroCitations(t *testing.T) {
	v, err := jsonx.Parse(`{"response":{"docs":[{"title_s":[]},{"title_s":["First","Second"],"docType_s":"ART","authFullName_s":[0,"A  B"]},{"title_s":["Draft"]}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	hal := rhParseHal(v)
	if len(hal) != 2 {
		t.Fatal("assert failed: len(hal) != 2")
	}
	if boardDisplay(hal[0], "title", "") != "First" {
		t.Fatal("assert failed: boardDisplay(hal[0], \"title\", \"\") != \"First\"")
	}
	if visualStrings(hal[0], "authors")[0] != "A B" {
		t.Fatal("assert failed: visualStrings(hal[0], \"authors\")[0] != \"A B\"")
	}
	if !(mcpBool(hal[0], "peer_reviewed") && !mcpBool(hal[1], "peer_reviewed")) {
		t.Fatal("assert failed: !(mcpBool(hal[0], \"peer_reviewed\") && !mcpBool(hal[1], \"peer_reviewed\"))")
	}
	v2, err := jsonx.Parse(`{"data":[{},{"attributes":{"titles":[{"title":"Demo"}],"citationCount":0,"publicationYear":"2024","types":{"resourceTypeGeneral":"Dataset"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	data := rhParseDatacite(v2)
	if len(data) != 1 {
		t.Fatal("assert failed: len(data) != 1")
	}
	v3, ok := data[0].Get("citations")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsInt(), new(0)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsInt(), new(0))")
	}
	if decisionFields(data[0]).Has("year") {
		t.Fatal("assert failed: decisionFields(data[0]).Has(\"year\")")
	}
	if boardDisplay(data[0], "extra", "") != "Dataset" {
		t.Fatal("assert failed: boardDisplay(data[0], \"extra\", \"\") != \"Dataset\"")
	}
}

func Test_ResearchDataTest_HubDistinguishesNestedPapersAndDatasets(t *testing.T) {
	input, err := jsonx.Parse(`[{},{"title":"Demo","paper":{"id":"123","publishedAt":"2024-05-04T11:00","summary":"Search","upvotes":2}},{"title":"Search","id":"a/b"}]`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseHfPapers(input, "search", 1)
	if len(hits) != 1 {
		t.Fatal("assert failed: len(hits) != 1")
	}
	if boardDisplay(hits[0], "published", "") != "2024-05-04" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"published\", \"\") != \"2024-05-04\"")
	}
	if boardDisplay(hits[0], "pdf_url", "") != "https://arxiv.org/pdf/123.pdf" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"pdf_url\", \"\") != \"https://arxiv.org/pdf/123.pdf\"")
	}
	if boardDisplay(hits[0], "extra", "") != "upvotes=2" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"extra\", \"\") != \"upvotes=2\"")
	}
	datasets := rhParseHfHub(input, "hf-datasets")
	if len(datasets) != 1 {
		t.Fatal("assert failed: len(datasets) != 1")
	}
	if boardDisplay(datasets[0], "url", "") != "https://huggingface.co/datasets/a/b" {
		t.Fatal("assert failed: boardDisplay(datasets[0], \"url\", \"\") != \"https://huggingface.co/datasets/a/b\"")
	}
	if decisionFields(datasets[0]).Has("peer_reviewed") {
		t.Fatal("assert failed: decisionFields(datasets[0]).Has(\"peer_reviewed\")")
	}
}

func Test_ResearchDataTest_IetfDistinguishesDraftsAndRFCs(t *testing.T) {
	v, err := jsonx.Parse(`{"objects":[{"name":"draft-example","title":"Example"},{"name":"example","title":"Standard","rfc":"1234"},{"name":"empty"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	hits := rhParseIetf(v)
	if len(hits) != 2 {
		t.Fatal("assert failed: len(hits) != 2")
	}
	if boardDisplay(hits[0], "url", "") != "https://datatracker.ietf.org/doc/draft-example/" {
		t.Fatal("assert failed: boardDisplay(hits[0], \"url\", \"\") != \"https://datatracker.ietf.org/doc/draft-example/\"")
	}
	if boardDisplay(hits[1], "id", "") != "rfc:1234" {
		t.Fatal("assert failed: boardDisplay(hits[1], \"id\", \"\") != \"rfc:1234\"")
	}
	if boardDisplay(hits[1], "url", "") != "https://www.rfc-editor.org/rfc/rfc1234" {
		t.Fatal("assert failed: boardDisplay(hits[1], \"url\", \"\") != \"https://www.rfc-editor.org/rfc/rfc1234\"")
	}
}
