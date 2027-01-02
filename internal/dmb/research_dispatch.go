package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RhContext struct {
	Query           string
	Limit           int
	PeerReviewed    bool
	Since           *uint32
	InstitutionIds  []string
	UniversityQuery string
	APIBase         string
	PageQuery       string
}

func rhEndpoint(ctx RhContext, defaultBase, pathAndQuery string) string {
	var base string
	if ctx.APIBase == "" {
		base = defaultBase
	} else {
		base = ctx.APIBase
	}
	n := len(base)
	for n > 0 && base[n-1] == 47 {
		n--
	}
	return base[:n] + pathAndQuery
}

// Query strings use form encoding. A URL path component instead leaves ~
// literal and escapes spaces and asterisks, with no dot segments allowed.
func rhPathSegment(segment string) (string, error) {
	if segment == "" || segment == "." || segment == ".." {
		return "", UsageError{Message: "invalid URL path segment: " + jsonx.Encode(segment)}
	}
	return rt.Replace(rt.Replace(rt.Replace(trendingForm(segment), "+", "%20"), "*", "%2A"), "%7E", "~"), nil
}

func rhPackage(query, ecosystem string) (string, string) {
	first, _ := rt.At(rt.Fields(query), 0)
	for i := range len(first) {
		if first[i] == 58 {
			if i > 0 && i+1 < len(first) {
				return first[:i], first[i+1 : len(first)]
			}
			break
		}
	}
	return ecosystem, first
}

func rhOpenalexPath(ctx RhContext) string {
	var filters []string
	if !(len(ctx.InstitutionIds) == 0) {
		filters = append(filters, "authorships.institutions.lineage:"+strings.Join(ctx.InstitutionIds, "|"))
	}
	if ctx.PeerReviewed {
		filters = append(filters, "primary_location.source.type:journal|conference")
		filters = append(filters, "is_retracted:false")
	}
	if ctx.Since != nil {
		filters = append(filters, "from_publication_date:"+strconv.Itoa(int(*ctx.Since))+"-01-01")
	}
	path := "/works?search=" + trendingForm(ctx.Query) + "&per-page=" + strconv.Itoa(ctx.Limit)
	if len(filters) == 0 {
		return path
	}
	return path + "&filter=" + trendingForm(strings.Join(filters, ","))
}

func rhPubmedIds(raw []string) []string {
	var ids []string
	for _, id := range raw {
		if !(id == "") && rgDigits(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func rhPubmed(h *Host, ctx RhContext) ([]jsonx.Value, error) {
	base := "https://eutils.ncbi.nlm.nih.gov"
	path := "/entrez/eutils/esearch.fcgi?db=pubmed&term=" + trendingForm(ctx.Query) + "&retmax=" + strconv.Itoa(ctx.Limit) + "&retmode=json"
	search, err := rhGet(h, rhPageURL(ctx, base, path))
	if err != nil {
		return nil, err
	}
	ids := rhPubmedIds(rhParsePubmedEsearch(search))
	if len(ids) == 0 {
		return []jsonx.Value{}, nil
	}
	summary := "/entrez/eutils/esummary.fcgi?db=pubmed&id=" + strings.Join(ids, ",") + "&retmode=json"
	v, err := rhGet(h, rhEndpoint(ctx, base, summary))
	if err != nil {
		return nil, err
	}
	return rhParsePubmedEsummary(v, ids), nil
}

func rhPaging(source string) (string, int) {
	switch source {
	case "ror":
		return "page", 20
	case "wikidata":
		return "continue", 50
	case "openalex", "github-repos", "github-issues", "crates", "stackexchange", "federalregister", "zenodo":
		return "page", 100
	case "semanticscholar", "openreview", "ietf":
		return "offset", 100
	case "pubmed":
		return "retstart", 100
	case "crossref":
		return "offset", 1000
	case "eric", "hal":
		return "start", 100
	case "npm":
		return "from", 250
	case "wikipedia":
		return "sroffset", 500
	default:
		return "", 0
	}
}

func rhFetch(h *Host, source string, ctx RhContext) ([]jsonx.Value, error) {
	param, width := rhPaging(source)
	if width == 0 || ctx.Limit <= width {
		v, err := rhFetchPage(h, source, ctx)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	page := rt.Clone(ctx)
	var hits []jsonx.Value
	var starts rt.Set[string]
	offset := 0
	for offset < ctx.Limit {
		remaining := ctx.Limit - offset
		if param == "page" {
			page.Limit = width
		} else {
			page.Limit = min(remaining, width)
		}
		if offset > 0 {
			var value int
			if param == "page" {
				value = 1 + offset/width
			} else {
				value = offset
			}
			page.PageQuery = "&" + param + "=" + strconv.Itoa(value)
		}
		rows, err := rhFetchPage(h, source, page)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		key := rhDedupKey(rows[0]) + ":" + rhDedupKey(rows[len(rows)-1])
		if starts.Has(key) {
			break
		}
		starts.Insert(key)
		for _, row := range rows {
			if len(hits) == ctx.Limit {
				break
			}
			hits = append(hits, row)
		}
		if len(rows) < page.Limit || remaining <= width {
			break
		}
		offset += width
	}
	return hits, nil
}

func rhPageURL(ctx RhContext, base, path string) string {
	return rhEndpoint(ctx, base, path+ctx.PageQuery)
}

func rhFetchPage(h *Host, source string, ctx RhContext) ([]jsonx.Value, error) {
	q := trendingForm(ctx.Query)
	n := ctx.Limit
	switch source {
	case "arxiv":
		var base string
		if ctx.APIBase == "" {
			base = defaultArxivAPI
		} else {
			base = ctx.APIBase
		}
		v, err := rhArxiv(h, base, ctx.Query, n, 18000)
		if err != nil {
			return nil, err
		}
		return v, nil
	case "pubmed":
		v, err := rhPubmed(h, ctx)
		if err != nil {
			return nil, err
		}
		return v, nil
	case "openalex":
		path := rhOpenalexPath(ctx)
		v2, err := rhGet(h, rhPageURL(ctx, "https://api.openalex.org", path))
		if err != nil {
			return nil, err
		}
		return rhParseOpenalex(v2), nil
	case "ror":
		var term string
		if ctx.UniversityQuery == "" {
			term = q
		} else {
			term = trendingForm(ctx.UniversityQuery)
		}
		path2 := "/v2/organizations?query=" + term
		v3, err := rhGet(h, rhPageURL(ctx, "https://api.ror.org", path2))
		if err != nil {
			return nil, err
		}
		return rhParseRor(v3, n), nil
	case "crossref":
		var since string
		if ctx.Since != nil {
			since = "&filter=from-pub-date:" + strconv.Itoa(int(*ctx.Since))
		} else {
			since = ""
		}
		path3 := "/works?query=" + q + "&rows=" + strconv.Itoa(n) + since
		v4, err := rhGet(h, rhPageURL(ctx, "https://api.crossref.org", path3))
		if err != nil {
			return nil, err
		}
		return rhParseCrossref(v4), nil
	case "semanticscholar":
		path4 := "/graph/v1/paper/search?query=" + q + "&limit=" + strconv.Itoa(n) + "&fields=title,year,citationCount,venue,url,externalIds,openAccessPdf,authors"
		v5, err := rhGet(h, rhPageURL(ctx, "https://api.semanticscholar.org", path4))
		if err != nil {
			return nil, err
		}
		return rhParseSemanticscholar(v5), nil
	case "openreview":
		path5 := "/notes/search?term=" + q + "&limit=" + strconv.Itoa(n)
		v6, err := rhGet(h, rhPageURL(ctx, "https://api2.openreview.net", path5))
		if err != nil {
			return nil, err
		}
		return rhParseOpenreview(v6), nil
	case "eric":
		path6 := "/eric/?search=" + q + "&rows=" + strconv.Itoa(n) + "&format=json"
		v7, err := rhGet(h, rhPageURL(ctx, "https://api.ies.ed.gov", path6))
		if err != nil {
			return nil, err
		}
		return rhParseEric(v7), nil
	case "hal":
		path7 := "/search/?q=" + q + "&rows=" + strconv.Itoa(n) + "&wt=json&fl=docid,title_s,authFullName_s,producedDateY_i,uri_s,doiId_s,docType_s"
		v8, err := rhGet(h, rhPageURL(ctx, "https://api.archives-ouvertes.fr", path7))
		if err != nil {
			return nil, err
		}
		return rhParseHal(v8), nil
	case "europepmc":
		path8 := "/europepmc/webservices/rest/search?query=" + q + "&format=json&pageSize=" + strconv.Itoa(n)
		v9, err := rhGet(h, rhEndpoint(ctx, "https://www.ebi.ac.uk", path8))
		if err != nil {
			return nil, err
		}
		return rhParseEuropepmc(v9), nil
	case "clinicaltrials":
		path9 := "/api/v2/studies?query.term=" + q + "&pageSize=" + strconv.Itoa(n)
		v10, err := rhGet(h, rhEndpoint(ctx, "https://clinicaltrials.gov", path9))
		if err != nil {
			return nil, err
		}
		return rhParseClinicaltrials(v10), nil
	case "biorxiv":
		today := repoToday(h)
		path10 := "/details/biorxiv/" + repoShiftDate(today, -30) + "/" + today + "/0/json"
		v11, err := rhGet(h, rhEndpoint(ctx, "https://api.biorxiv.org", path10))
		if err != nil {
			return nil, err
		}
		return rhParseBiorxiv(v11, ctx.Query, n), nil
	case "zenodo":
		path11 := "/api/records?q=" + q + "&size=" + strconv.Itoa(n)
		v12, err := rhGet(h, rhPageURL(ctx, "https://zenodo.org", path11))
		if err != nil {
			return nil, err
		}
		return rhParseZenodo(v12), nil
	case "datacite":
		path12 := "/dois?query=" + q + "&page[size]=" + strconv.Itoa(n)
		v13, err := rhGet(h, rhEndpoint(ctx, "https://api.datacite.org", path12))
		if err != nil {
			return nil, err
		}
		return rhParseDatacite(v13), nil
	case "hf-papers":
		path13 := "/api/daily_papers?limit=50"
		v14, err := rhGet(h, rhEndpoint(ctx, "https://huggingface.co", path13))
		if err != nil {
			return nil, err
		}
		return rhParseHfPapers(v14, ctx.Query, n), nil
	case "hf-models":
		path14 := "/api/models?search=" + q + "&limit=" + strconv.Itoa(n)
		v15, err := rhGet(h, rhEndpoint(ctx, "https://huggingface.co", path14))
		if err != nil {
			return nil, err
		}
		return rhParseHfHub(v15, source), nil
	case "hf-datasets":
		path15 := "/api/datasets?search=" + q + "&limit=" + strconv.Itoa(n)
		v16, err := rhGet(h, rhEndpoint(ctx, "https://huggingface.co", path15))
		if err != nil {
			return nil, err
		}
		return rhParseHfHub(v16, source), nil
	case "ietf":
		path16 := "/api/v1/doc/document/?type=rfc&title__icontains=" + q + "&limit=" + strconv.Itoa(n) + "&format=json"
		v17, err := rhGet(h, rhPageURL(ctx, "https://datatracker.ietf.org", path16))
		if err != nil {
			return nil, err
		}
		return rhParseIetf(v17), nil
	case "github-repos":
		path17 := "/search/repositories?q=" + q + "&sort=stars&order=desc&per_page=" + strconv.Itoa(n)
		v18, err := rhGet(h, rhPageURL(ctx, "https://api.github.com", path17))
		if err != nil {
			return nil, err
		}
		return rhParseGithubRepos(v18), nil
	case "github-issues":
		term2 := trendingForm(ctx.Query + " is:issue is:open")
		path18 := "/search/issues?q=" + term2 + "&sort=comments&order=desc&per_page=" + strconv.Itoa(n)
		v19, err := rhGet(h, rhPageURL(ctx, "https://api.github.com", path18))
		if err != nil {
			return nil, err
		}
		return rhParseGithubIssues(v19), nil
	case "npm":
		path19 := "/-/v1/search?text=" + q + "&size=" + strconv.Itoa(n)
		v20, err := rhGet(h, rhPageURL(ctx, "https://registry.npmjs.org", path19))
		if err != nil {
			return nil, err
		}
		return rhParseNpm(v20), nil
	case "crates":
		path20 := "/api/v1/crates?q=" + q + "&per_page=" + strconv.Itoa(n)
		v21, err := rhGet(h, rhPageURL(ctx, "https://crates.io", path20))
		if err != nil {
			return nil, err
		}
		return rhParseCrates(v21), nil
	case "pypi":
		_, pkg := rhPackage(ctx.Query, "pypi")
		v22, err := rhPathSegment(pkg)
		if err != nil {
			return nil, err
		}
		path21 := "/pypi/" + v22 + "/json"
		v23, err := rhGet(h, rhEndpoint(ctx, "https://pypi.org", path21))
		if err != nil {
			return nil, err
		}
		return rhParsePypi(v23), nil
	case "deps-dev":
		sysValue, pkg2 := rhPackage(ctx.Query, "npm")
		v24, err := rhPathSegment(sysValue)
		if err != nil {
			return nil, err
		}
		v25, err := rhPathSegment(pkg2)
		if err != nil {
			return nil, err
		}
		path22 := "/v3/systems/" + v24 + "/packages/" + v25
		v26, err := rhGet(h, rhEndpoint(ctx, "https://api.deps.dev", path22))
		if err != nil {
			return nil, err
		}
		return rhParseDepsDev(v26), nil
	case "federalregister":
		path23 := "/api/v1/documents.json?conditions[term]=" + q + "&per_page=" + strconv.Itoa(n)
		v27, err := rhGet(h, rhPageURL(ctx, "https://www.federalregister.gov", path23))
		if err != nil {
			return nil, err
		}
		return rhParseFederalregister(v27), nil
	case "worldbank":
		path24 := "/api/v2/wds?format=json&qterm=" + q + "&rows=" + strconv.Itoa(n)
		v28, err := rhGet(h, rhEndpoint(ctx, "https://search.worldbank.org", path24))
		if err != nil {
			return nil, err
		}
		return rhParseWorldbank(v28), nil
	case "hn":
		path25 := "/api/v1/search?query=" + q + "&hitsPerPage=" + strconv.Itoa(n)
		v29, err := rhGet(h, rhEndpoint(ctx, "https://hn.algolia.com", path25))
		if err != nil {
			return nil, err
		}
		return rhParseHn(v29), nil
	case "x":
		v30, err := rhFetchX(h, ctx)
		if err != nil {
			return nil, err
		}
		return v30, nil
	case "stackexchange":
		path26 := "/2.3/search/advanced?order=desc&sort=relevance&q=" + q + "&site=stackoverflow&pagesize=" + strconv.Itoa(n)
		v31, err := rhGet(h, rhPageURL(ctx, "https://api.stackexchange.com", path26))
		if err != nil {
			return nil, err
		}
		return rhParseStackexchange(v31), nil
	case "wikipedia":
		path27 := "/w/api.php?action=query&list=search&srsearch=" + q + "&srlimit=" + strconv.Itoa(n) + "&format=json"
		v32, err := rhGet(h, rhPageURL(ctx, "https://en.wikipedia.org", path27))
		if err != nil {
			return nil, err
		}
		return rhParseWikipedia(v32), nil
	case "wikidata":
		path28 := "/w/api.php?action=wbsearchentities&search=" + q + "&language=en&limit=" + strconv.Itoa(n) + "&format=json"
		v33, err := rhGet(h, rhPageURL(ctx, "https://www.wikidata.org", path28))
		if err != nil {
			return nil, err
		}
		return rhParseWikidata(v33), nil
	default:
		return nil, UsageError{Message: "unknown source `" + source + "`; run `dmb net sources --live-only` to list valid adapters"}
	}
}
