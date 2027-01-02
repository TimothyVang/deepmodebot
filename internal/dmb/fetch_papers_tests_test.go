package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_FetchPapersTests_PaperRequestsPreserveExistingQueryPairsRemoveFragmentsAndBatchIDsBeforeSearch(t *testing.T) {
	url := fpURL("https://export.arxiv.org/api/query?sortBy=submittedDate#section", "2106.06981", "", 5)
	if url != "https://export.arxiv.org/api/query?sortBy=submittedDate&id_list=2106.06981&max_results=5" {
		t.Fatal("assert failed: url != \"https://export.arxiv.org/api/query?sortBy=submittedDate&id_list=2106.06981&max_results=5\"")
	}
	urls, err := fpUrls(defaultArxivAPI, "1, 2,3,4, 5,6,7,8,9,10,11, ", "  title:one & two  ", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != 3 {
		t.Fatal("assert failed: len(urls) != 3")
	}
	if urls[0] != defaultArxivAPI+"?id_list=1%2C2%2C3%2C4%2C5%2C6%2C7%2C8%2C9%2C10&max_results=10" {
		t.Fatalf("%s", "assert failed: urls[0] != defaultArxivAPI + \"?id_list=1%2C2%2C3%2C4%2C5%2C6%2C7%2C8%2C9%2C10&max_results=10\"")
	}
	if urls[1] != defaultArxivAPI+"?id_list=11&max_results=10" {
		t.Fatal("assert failed: urls[1] != defaultArxivAPI + \"?id_list=11&max_results=10\"")
	}
	if urls[2] != defaultArxivAPI+"?search_query=title%3Aone+%26+two&max_results=10" {
		t.Fatalf("%s", "assert failed: urls[2] != defaultArxivAPI + \"?search_query=title%3Aone+%26+two&max_results=10\"")
	}
	if rt.Try(fpUrls(defaultArxivAPI, " , ", "  ", 1)).Err == nil {
		t.Fatal("assert failed: rt.Try(fpUrls(defaultArxivAPI, \" , \", \"  \", 1)).Err == nil")
	}
}

func Test_FetchPapersTests_PaperParserExtractsNamespacedAtomFieldsCategoriesAndRepositoryLinks(t *testing.T) {
	feed := `<?xml version="1.0"?>
    <a:feed xmlns:a="urn:atom" xmlns:arxiv="urn:arxiv">
      <a:entry>
        <id>http://arxiv.org/abs/2106.06981v3</id><published> 2024-09-02T17:00:00Z </published>
        <title>  One &amp;
             Two &#x2605; </title>
        <author><name> Alice </name></author><author><name>  </name></author>
        <author><name>Bob</name></author><author><name>Chris</name></author><author><name>Dan</name></author>
        <summary>Models <!-- hidden --> <![CDATA[A < B]]> https://github.com/team/project.git.</summary>
        <arxiv:comment>code: https://github.com/team/project/tree/main https://github.com/lab/demo)</arxiv:comment>
        <category term="Math"/><category term='Math'/><category term="CS"/>
        <category term="AI"/><category term="ML"/><category term="Stats"/>
        <link type="APPLICATION/PDF" href="https://example.org/paper?a=1&amp;b=2"/>
      </a:entry>
      <entry><id>v1</id><arxiv:primary_category term="Fallback"/></entry>
    </a:feed>`
	papers, err := fpParse(feed)
	if err != nil {
		t.Fatal(err)
	}
	if len(papers) != 2 {
		t.Fatal("assert failed: len(papers) != 2")
	}
	paper := papers[0]
	if !(paper.ID == "2106.06981" && paper.Date == "2024-09-02" && paper.Title == "One & Two ★") {
		t.Fatal("assert failed: !(paper.ID == \"2106.06981\" && paper.Date == \"2024-09-02\" && paper.Title == \"One & Two ★\")")
	}
	if !rt.Equal(paper.Authors, []string{"Alice", "Bob", "Chris"}) {
		t.Fatal("assert failed: !rt.Equal(paper.Authors, []string{\"Alice\", \"Bob\", \"Chris\"})")
	}
	if !rt.Equal(paper.Categories, []string{"Math", "CS", "AI", "ML"}) {
		t.Fatal("assert failed: !rt.Equal(paper.Categories, []string{\"Math\", \"CS\", \"AI\", \"ML\"})")
	}
	if paper.PdfURL != "https://example.org/paper?a=1&b=2" {
		t.Fatal("assert failed: paper.PdfURL != \"https://example.org/paper?a=1&b=2\"")
	}
	if paper.Summary != "Models A < B https://github.com/team/project.git." {
		t.Fatal("assert failed: paper.Summary != \"Models A < B https://github.com/team/project.git.\"")
	}
	if !rt.Equal(paper.CodeUrls, []string{"https://github.com/team/project", "https://github.com/lab/demo"}) {
		t.Fatal("assert failed: !rt.Equal(paper.CodeUrls, []string{\"https://github.com/team/project\", \"https://github.com/lab/demo\"})")
	}
	if !(rt.Equal(papers[1].Categories, []string{"Fallback"}) && papers[1].PdfURL == "https://arxiv.org/pdf/v1.pdf") {
		t.Fatal("assert failed: !(rt.Equal(papers[1].Categories, []string{\"Fallback\"}) && papers[1].PdfURL == \"https://arxiv.org/pdf/v1.pdf\")")
	}
	hit := fpHit(paper)
	if boardDisplay(hit, "id", "") != "arxiv:2106.06981" {
		t.Fatal("assert failed: boardDisplay(hit, \"id\", \"\") != \"arxiv:2106.06981\"")
	}
	v, ok := hit.Get("year")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, cockpitNum(2024)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(2024))")
	}
	v2, ok2 := hit.Get("peer_reviewed")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, jsonx.Bool(false)) {
		t.Fatal("assert failed: !rt.Equal(v2, jsonx.Bool(false))")
	}
	rendered, err := jsonx.Parse(fpRender(papers, true))
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(rendered, "engine", "") == runtimeName && len(rulesRows(rendered, "papers")) == 2) {
		t.Fatal("assert failed: !(boardDisplay(rendered, \"engine\", \"\") == runtimeName && len(rulesRows(rendered, \"papers\")) == 2)")
	}
	if !strings.Contains(fpRender(papers, false), "[2106.06981] (2024-09-02) One & Two ★ — Alice, Bob, Chris") {
		t.Fatal("assert failed: !strings.Contains(fpRender(papers, false), \"[2106.06981] (2024-09-02) One & Two ★ — Alice, Bob, Chris\")")
	}
}

func Test_FetchPapersTests_PaperParserRejectsMalformedXMLAndClipsOnlyAfterCollectingFullCodeLinks(t *testing.T) {
	for _, bad := range []string{"<html/>", "<feed><entry>", "<feed><!--", "<feed><![CDATA[", "<feed><entry name='oops>", "<feed><entry / bad/>"} {
		if rt.Try(fpParse(bad)).Err == nil {
			t.Fatal("assert failed: rt.Try(fpParse(bad)).Err == nil")
		}
	}
	text := strings.Repeat("界", 220)
	rows, err := fpParse("<feed><entry><summary>" + text + " more https://github.com/lab/tool</summary></entry></feed>")
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Summary != text+"..." {
		t.Fatal("assert failed: rows[0].Summary != text + \"...\"")
	}
	if !rt.Equal(rows[0].CodeUrls, []string{"https://github.com/lab/tool"}) {
		t.Fatal("assert failed: !rt.Equal(rows[0].CodeUrls, []string{\"https://github.com/lab/tool\"})")
	}
	if !rt.Equal(ompKeys(fpJSON(ArxivPaper{})), []string{"authors", "date", "id", "summary", "title"}) {
		t.Fatal("assert failed: !rt.Equal(ompKeys(fpJSON(ArxivPaper{})), []string{\"authors\", \"date\", \"id\", \"summary\", \"title\"})")
	}
}
