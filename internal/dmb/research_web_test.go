package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchWeb_ResearchRepositoryRecordsKeepCountsDatesAndURLFallbacks(t *testing.T) {
	v, err := jsonx.Parse(`{"items":[{},{"full_name":"a/b","html_url":"https://github.com/a/b","stargazers_count":5,"license":{"spdx_id":"MIT"},"pushed_at":"2024-10-09T00:00:00Z"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	repos := rhParseGithubRepos(v)
	if !(len(repos) == 1 && boardDisplay(repos[0], "extra", "") == "stars=5 license=MIT") {
		t.Fatal("assert failed: !(len(repos) == 1 && boardDisplay(repos[0], \"extra\", \"\") == \"stars=5 license=MIT\")")
	}
	if !(boardDisplay(repos[0], "published", "") == "2024-10-09" && cqAckNumber(repos[0], "year") == 2024) {
		t.Fatal("assert failed: !(boardDisplay(repos[0], \"published\", \"\") == \"2024-10-09\" && cqAckNumber(repos[0], \"year\") == 2024)")
	}
	if !(cqAckNumber(repos[0], "citations") == 5 && rt.Equal(visualStrings(repos[0], "code_urls"), []string{"https://github.com/a/b"})) {
		t.Fatal("assert failed: !(cqAckNumber(repos[0], \"citations\") == 5 && rt.Equal(visualStrings(repos[0], \"code_urls\"), []string{\"https://github.com/a/b\"}))")
	}
	v2, err := jsonx.Parse(`{"items":[{"title":"skip"},{"title":"Release","html_url":"link","number":4,"comments":2,"state":"closed"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	issues := rhParseGithubIssues(v2)
	if !(len(issues) == 1 && boardDisplay(issues[0], "id", "") == "link") {
		t.Fatal("assert failed: !(len(issues) == 1 && boardDisplay(issues[0], \"id\", \"\") == \"link\")")
	}
	if boardDisplay(issues[0], "extra", "") != "state=closed comments=2" {
		t.Fatal("assert failed: boardDisplay(issues[0], \"extra\", \"\") != \"state=closed comments=2\"")
	}
}

func Test_ResearchWeb_ResearchPackageSourcesNormalizeRepositoryLinksAndSelectDefaultVersions(t *testing.T) {
	v, err := jsonx.Parse(`{"objects":[{},{"package":{"name":"demo","version":"0.2","links":{"repository":"git+https://github.com/example/demo.git"}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	npm := rhParseNpm(v)
	if !(len(npm) == 1 && boardDisplay(npm[0], "id", "") == "npm:demo@0.2") {
		t.Fatal("assert failed: !(len(npm) == 1 && boardDisplay(npm[0], \"id\", \"\") == \"npm:demo@0.2\")")
	}
	if !rt.Equal(visualStrings(npm[0], "code_urls"), []string{"https://github.com/example/demo"}) {
		t.Fatal("assert failed: !rt.Equal(visualStrings(npm[0], \"code_urls\"), []string{\"https://github.com/example/demo\"})")
	}
	v2, err := jsonx.Parse(`{"crates":[{"name":"demo","downloads":41,"newest_version":"2"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	crates := rhParseCrates(v2)
	if !(boardDisplay(crates[0], "title", "") == "demo@2" && cqAckNumber(crates[0], "citations") == 41) {
		t.Fatal("assert failed: !(boardDisplay(crates[0], \"title\", \"\") == \"demo@2\" && cqAckNumber(crates[0], \"citations\") == 41)")
	}
	v3, err := jsonx.Parse(`{"info":{"name":"demo","license":"MIT"}}`)
	if err != nil {
		t.Fatal(err)
	}
	pypi := rhParsePypi(v3)
	if boardDisplay(pypi[0], "url", "") != "https://pypi.org/project/demo/" {
		t.Fatal("assert failed: boardDisplay(pypi[0], \"url\", \"\") != \"https://pypi.org/project/demo/\"")
	}
	v4, err := jsonx.Parse(`{"packageKey":{"name":"demo","system":"NPM"},"versions":[{"isDefault":true,"versionKey":{"version":"1"}},{"versionKey":{"version":"2"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	deps := rhParseDepsDev(v4)
	if !(boardDisplay(deps[0], "id", "") == "deps:NPM:demo@1" && boardDisplay(deps[0], "extra", "") == "versions=2") {
		t.Fatal("assert failed: !(boardDisplay(deps[0], \"id\", \"\") == \"deps:NPM:demo@1\" && boardDisplay(deps[0], \"extra\", \"\") == \"versions=2\")")
	}
	if !(len(rhParsePypi(jsonx.Value{})) == 0 && len(rhParseDepsDev(jsonx.Value{})) == 0) {
		t.Fatal("assert failed: !(len(rhParsePypi(jsonx.Value{})) == 0 && len(rhParseDepsDev(jsonx.Value{})) == 0)")
	}
}

func Test_ResearchWeb_ResearchPublicDocumentMetadataExcludesFacetsAndCleansDOILinks(t *testing.T) {
	v, err := jsonx.Parse(`{"documents":{"facets":{"display_title":"skip"},"a":{"id":"7","display_title":"Data","doi":"https://doi.org/10.1234/doc","docdt":"2023-06-10T12:00:00"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	docs := rhParseWorldbank(v)
	if !(len(docs) == 1 && boardDisplay(docs[0], "doi", "") == "10.1234/doc") {
		t.Fatal("assert failed: !(len(docs) == 1 && boardDisplay(docs[0], \"doi\", \"\") == \"10.1234/doc\")")
	}
	if !(boardDisplay(docs[0], "id", "") == "wb:7" && boardDisplay(docs[0], "published", "") == "2023-06-10") {
		t.Fatal("assert failed: !(boardDisplay(docs[0], \"id\", \"\") == \"wb:7\" && boardDisplay(docs[0], \"published\", \"\") == \"2023-06-10\")")
	}
	v2, err := jsonx.Parse(`{"results":[{"title":"Notice","document_number":"A3","type":"Rule"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	notices := rhParseFederalregister(v2)
	if boardDisplay(notices[0], "venue", "") != "US Federal Register (Rule)" {
		t.Fatal("assert failed: boardDisplay(notices[0], \"venue\", \"\") != \"US Federal Register (Rule)\"")
	}
	if boardDisplay(notices[0], "evidence_hint", "") != "spec-rfc" {
		t.Fatal("assert failed: boardDisplay(notices[0], \"evidence_hint\", \"\") != \"spec-rfc\"")
	}
}

func Test_ResearchWeb_ResearchPublicWebQuestionsEntriesAndSnippets(t *testing.T) {
	v, err := jsonx.Parse(`{"hits":[{},{"objectID":"23","title":"Ask","points":7}]}`)
	if err != nil {
		t.Fatal(err)
	}
	news := rhParseHn(v)
	if !(len(news) == 1 && boardDisplay(news[0], "url", "") == "https://news.ycombinator.com/item?id=23") {
		t.Fatal("assert failed: !(len(news) == 1 && boardDisplay(news[0], \"url\", \"\") == \"https://news.ycombinator.com/item?id=23\")")
	}
	v2, err := jsonx.Parse(`{"items":[{"title":"<b>Title</b>","score":-1,"answer_count":2}]}`)
	if err != nil {
		t.Fatal(err)
	}
	stack := rhParseStackexchange(v2)
	if !(boardDisplay(stack[0], "title", "") == "Title" && boardDisplay(stack[0], "extra", "") == "score=-1 answers=2") {
		t.Fatal("assert failed: !(boardDisplay(stack[0], \"title\", \"\") == \"Title\" && boardDisplay(stack[0], \"extra\", \"\") == \"score=-1 answers=2\")")
	}
	v3, err := jsonx.Parse(`{"query":{"search":[{"title":"Some   page","snippet":"<b>Text</b>"}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	wiki := rhParseWikipedia(v3)
	if !(boardDisplay(wiki[0], "summary", "") == "Text" && boardDisplay(wiki[0], "id", "") == "wiki:Some_page") {
		t.Fatal("assert failed: !(boardDisplay(wiki[0], \"summary\", \"\") == \"Text\" && boardDisplay(wiki[0], \"id\", \"\") == \"wiki:Some_page\")")
	}
	v4, err := jsonx.Parse(`{"search":[{"label":"skip"},{"label":"Music","id":"Q1"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	data := rhParseWikidata(v4)
	if !(len(data) == 1 && boardDisplay(data[0], "title", "") == "Music (Q1)") {
		t.Fatal("assert failed: !(len(data) == 1 && boardDisplay(data[0], \"title\", \"\") == \"Music (Q1)\")")
	}
}
