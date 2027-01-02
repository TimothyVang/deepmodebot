package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SearchRequest struct {
	Path   string
	Params []rt.Tuple2[string, string]
}

func searchRequest(req LocalRequest) (SearchRequest, error) {
	parts := rt.SplitN(req.Target, "?", 2)
	if err := require(req.Method == "GET" && localHeader(req, "authorization") == nil && strings.HasPrefix(parts[0], "/fixture"), "expected anonymous research GET"); err != nil {
		return SearchRequest{}, err
	}
	var params []rt.Tuple2[string, string]
	if len(parts) == 2 {
		for _, raw := range rt.Split(parts[1], "&") {
			pair := rt.SplitN(raw, "=", 2)
			var value string
			if len(pair) == 2 {
				v, err := queryText(pair[1])
				if err != nil {
					return SearchRequest{}, err
				}
				value = v
			} else {
				value = ""
			}
			v, err := queryText(pair[0])
			if err != nil {
				return SearchRequest{}, err
			}
			params = append(params, rt.Tuple2[string, string]{A: v, B: value})
		}
	}
	return SearchRequest{Path: parts[0], Params: params}, nil
}

func searchParam(req SearchRequest, key string) string {
	for _, item := range req.Params {
		if item.A == key {
			return item.B
		}
	}
	return ""
}

func searchKey(req SearchRequest) string {
	var entries []string
	for _, item := range req.Params {
		entries = append(entries, jsonx.Encode(item.A)+":"+jsonx.Encode(item.B))
	}
	rt.Sort(entries)
	return req.Path + "?" + strings.Join(entries, ",")
}

func paperFeed(list string) string {
	var ids string
	if list == "" {
		ids = "2501.00001,2501.00999"
	} else {
		ids = list
	}
	var out strings.Builder
	out.WriteString(`<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom" xmlns:arxiv="http://arxiv.org/schemas/atom">`)
	for _, id := range rt.Split(ids, ",") {
		out.WriteString("<entry><id>https://arxiv.org/abs/" + id + "v2</id><title> Learning  &amp;  notes " + id + "</title>")
		out.WriteString("<published>2025-02-03T00:00:00Z</published><summary>See https://github.com/local/notes.  A local study.</summary>")
		out.WriteString("<arxiv:comment>Companion: https://github.com/local/example</arxiv:comment>")
		for _, author := range []string{"Ada", "Ben", "Cam", "Dee"} {
			out.WriteString("<author><name>" + author + "</name></author>")
		}
		out.WriteString(`<category term="cs.DL"/><category term="cs.DL"/><category term="cs.HC"/>`)
		out.WriteString(`<link title="pdf" href="https://example.invalid/` + id + `.pdf" type="application/pdf"/></entry>`)
	}
	out.WriteString("</feed>")
	return out.String()
}

func researchReply(req LocalRequest, first bool) (LocalReply, error) {
	r, err := searchRequest(req)
	if err != nil {
		return LocalReply{}, err
	}
	term := searchParam(r, "query")
	search := searchParam(r, "search")
	var query string
	if !(term == "") {
		query = term
	} else if !(search == "") {
		query = search
	} else {
		query = searchParam(r, "search_query")
	}
	if query == "retry" && first || term == "busy" {
		return LocalReply{Status: "429 Too Many Requests", Headers: "Retry-After: 0\r\n", Body: "busy", Mime: "application/json"}, nil
	}
	if query == "absent" {
		return LocalReply{Status: "404 Not Found", Body: "no such paper", Mime: "application/json"}, nil
	}
	if r.Path == "/fixture" || r.Path == "/fixture/" {
		var body string
		if query == "malformed" {
			body = "<feed><entry>"
		} else {
			body = paperFeed(searchParam(r, "id_list"))
		}
		return LocalReply{Mime: "application/atom+xml", Body: body, Status: "200 OK"}, nil
	}
	body2 := researchJSON(r)
	if body2 == "" {
		return LocalReply{Status: "404 Not Found", Body: "unexpected fixture path", Mime: "application/json"}, nil
	}
	return LocalReply{Body: body2, Status: "200 OK", Mime: "application/json"}, nil
}

func researchJSON(request SearchRequest) string {
	if request.Path == "/fixture/works" && searchParam(request, "search") == "deep" {
		n, _ := rt.ParseCount(searchParam(request, "per-page"))
		page, err := rt.ParseCount(searchParam(request, "page"))
		if err != nil {
			page = 1
		}
		start := (page - 1) * n
		var rows []string
		end := min(start+n, 219)
		for i := start; i < end; i++ {
			rows = append(rows, `{"id":"W`+strconv.Itoa(i)+`","title":"Study `+strconv.Itoa(i)+"\"}")
		}
		return "{\"results\":[" + strings.Join(rows, ",") + "]}"
	}
	if strings.HasPrefix(request.Path, "/fixture/details/biorxiv/") {
		return `{"collection":[{"title":"Learning field notes","authors":"Sam; June","date":"2025-03-12","category":"education","doi":"10.9999/field"},{"title":"Unrelated text"}]}`
	}
	switch request.Path {
	case "/fixture/europepmc/webservices/rest/search":
		return `{"resultList":{"result":[{"title":"Student journals","pmid":"145","authorString":"June, Alex","pubYear":"2024","journalTitle":"Example Journal","citedByCount":5}]}}`
	case "/fixture/entrez/eutils/esearch.fcgi":
		if searchParam(request, "term") == "empty" {
			return `{"esearchresult":{"idlist":["","bad"]}}`
		}
		return `{"esearchresult":{"idlist":["123","","a1","4,5","007"]}}`
	case "/fixture/entrez/eutils/esummary.fcgi":
		return `{"result":{"123":{"title":"Reading outcomes","pubdate":"2025 Jan","authors":[{"name":"Alex"}],"articleids":[{"idtype":"doi","value":"10.9999/read"}]},"007":{"title":"Another publication","source":"Journal"}}}`
	case "/fixture/api/v2/studies":
		return `{"studies":[{"protocolSection":{"identificationModule":{"nctId":"NCT00000001","briefTitle":"Teaching study"},"statusModule":{"overallStatus":"COMPLETED"}}}]}`
	case "/fixture/api/records":
		return `{"hits":{"hits":[{"id":91,"metadata":{"title":"Class notes","publication_date":"2025-01-08","creators":[{"name":"Ada","affiliation":"Example College"}],"description":"<p>Notes</p>"}}]}}`
	case "/fixture/dois":
		return `{"data":[{"attributes":{"titles":[{"title":"Classroom dataset"}],"doi":"10.9999/data","publicationYear":2024}}]}`
	case "/fixture/api/daily_papers":
		return `[{"paper":{"title":"Learning with pictures","id":"2501.99999","summary":"Teaching notes","upvotes":14}},{"paper":{"title":"Other topic"}}]`
	case "/fixture/api/models":
		return `[{"id":"example/notes-model","likes":7,"downloads":312}]`
	case "/fixture/api/datasets":
		return `[{"id":"example/notes-corpus","likes":6,"downloads":14}]`
	case "/fixture/api/v1/doc/document/":
		return `{"objects":[{"name":"rfc99999","title":"Example format","abstract":"Notes for readers."}]}`
	case "/fixture/search/repositories":
		return `{"items":[{"full_name":"example/notes","html_url":"https://github.com/example/notes","stargazers_count":28}]}`
	case "/fixture/search/issues":
		return `{"items":[{"title":"Improve text display","number":4,"html_url":"https://github.com/example/notes/issues/4","comments":12}]}`
	case "/fixture/-/v1/search":
		return `{"objects":[{"package":{"name":"notes-js","version":"1.4.0","description":"Editor"}}]}`
	case "/fixture/api/v1/crates":
		return `{"crates":[{"name":"notes-rs","newest_version":"0.4","downloads":42}]}`
	case "/fixture/pypi/%40team%2Fnotes%2B~%2A/json":
		return `{"info":{"name":"notes-py","version":"2.0","summary":"Printer"}}`
	case "/fixture/v3/systems/npm/packages/%40team%2Fnotes%2B~%2A":
		return `{"packageKey":{"name":"@team/notes","system":"NPM"},"versions":[{"isDefault":true,"versionKey":{"version":"1.0"}}]}`
	case "/fixture/api/v1/documents.json":
		return `{"results":[{"title":"Student notice","document_number":"2025-123","publication_date":"2025-05-04"}]}`
	case "/fixture/api/v2/wds":
		return `{"documents":{"facets":{"display_title":"Skip"},"item":{"id":"25","display_title":"Education records","docdt":"2024-01-01"}}}`
	case "/fixture/api/v1/search":
		return `{"hits":[{"title":"Notebook launch","objectID":"8","points":31}]}`
	case "/fixture/2.3/search/advanced":
		return `{"items":[{"title":"<b>How</b> to write notes?","question_id":24,"score":3,"link":"https://example.invalid/q/24"}]}`
	case "/fixture/w/api.php":
		if searchParam(request, "action") == "query" {
			return `{"query":{"search":[{"title":"School notes","pageid":41,"snippet":"<i>Useful</i> tips"}]}}`
		}
		return `{"search":[{"id":"Q004","label":"Exercise book","description":"Paper notebook"}]}`
	case "/fixture/institutions":
		return `{"results":[{"id":"https://openalex.org/I1234","display_name":"Example College","ror":"https://ror.org/example"}]}`
	case "/fixture/works":
		if !(searchParam(request, "search") == "") {
			return `{"results":[{"id":"https://openalex.org/W1","title":"Learning with notes","doi":"https://doi.org/10.9999/shared","publication_year":2025,"publication_date":"2025-04-15","cited_by_count":24,"is_retracted":false,"primary_location":{"source":{"display_name":"Learning Journal","type":"journal","is_core":true}},"authorships":[{"author":{"display_name":"A. Writer"},"institutions":[{"id":"https://openalex.org/I1234","display_name":"Example College","ror":"https://ror.org/example"},{"id":"https://openalex.org/I1234","display_name":"Example College","ror":"https://ror.org/example"}]}]},{"id":"W2","title":"Previous study","publication_year":2020,"is_retracted":true},{"id":"W3","title":"Early draft","publication_year":2026,"primary_location":{"source":{"type":"repository"}}},{"title":""}]}`
		}
		return `{"message":{"items":[{"DOI":"10.9999/shared","title":["Learning with notes"],"type":"journal-article","container-title":["Learning Journal"],"published-print":{"date-parts":[[2025]]},"author":[{"given":"Ada","family":"Writer"}]},{"DOI":"10.9999/second","title":["Another study"],"type":"journal-article","container-title":["Learning Journal"],"published-print":{"date-parts":[[2025]]},"author":[{"given":"Ada","family":"Writer"}]}]}}`
	case "/fixture/graph/v1/paper/search":
		return `{"data":[{"title":"Note taking","paperId":"notes","year":2024,"venue":"Example","url":"https://example.invalid/paper","externalIds":{"DOI":"10.9999/third"},"citationCount":4,"authors":[{"name":"June"}],"openAccessPdf":{"url":"https://example.invalid/notes.pdf"}}]}`
	case "/fixture/notes/search":
		return `{"notes":[{"forum":"forum-7","content":{"title":{"value":"Learning together"},"venue":{"value":"Submitted"},"TLDR":{"value":"Local example"},"pdf":{"value":"/pdf?id=forum-7"}}}]}`
	case "/fixture/v2/organizations":
		return `{"items":[{"id":"https://ror.org/example","names":[{"value":"Example College","types":["ror_display"]}]}]}`
	case "/fixture/eric/":
		return `{"response":{"docs":[{"id":"E1","title":"Practice exercises","peerreviewed":"T","author":["Alex"],"publicationdateyear":"2024"}]}}`
	case "/fixture/search/":
		return `{"response":{"docs":[{"docid":"H1","title_s":["Cahiers"],"authFullName_s":["June"],"producedDateY_i":2025,"uri_s":"https://example.invalid/cahiers","doiId_s":"10.9999/hal","docType_s":"ART"}]}}`
	default:
		return ""
	}
}
