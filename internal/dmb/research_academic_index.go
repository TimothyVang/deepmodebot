package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhParseOpenalexInstitutionID(v jsonx.Value) *rt.Tuple3[string, string, string] {
	items := rulesRows(v, "results")
	if len(items) == 0 {
		return nil
	}
	id := rhClean(items[0], "id")
	if id == "" {
		return nil
	}
	return new(rt.Tuple3[string, string, string]{A: id, B: rhClean(items[0], "display_name"), C: rhClean(items[0], "ror")})
}

func rhOpenalexPeople(work jsonx.Value) ([]string, []string) {
	var authors []string
	var insts []string
	rows := rulesRows(work, "authorships")
	for i := range min(12, len(rows)) {
		v, _ := rows[i].Get("author")
		authors = append(authors, rhClean(v, "display_name"))
		orgs := rulesRows(rows[i], "institutions")
		for j := range min(4, len(orgs)) {
			insts = append(insts, rhClean(orgs[j], "display_name"))
		}
	}
	return rhDedup(authors, 8), rhDedup(insts, 6)
}

func rhPeerHint(peer bool) string {
	if peer {
		return "peer-reviewed"
	}
	return "preprint"
}

func rhParseOpenalex(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, w := range rulesRows(v, "results") {
		title := rhClean(w, "title")
		if title == "" {
			continue
		}
		doi := rhNormalizeDoi(rhClean(w, "doi"))
		id := rhClean(w, "id")
		v2, _ := w.Get("primary_location")
		source, _ := v2.Get("source")
		venue := rhClean(source, "display_name")
		kind := rhClean(source, "type")
		preprint := kind == "repository" || strings.Contains(rt.AsciiLower(venue), "arxiv") || strings.HasPrefix(rt.AsciiLower(doi), "10.48550/arxiv.")
		peer := !preprint && (mcpBool(source, "is_core") || ciIn([]string{"journal", "conference", "book series"}, kind))
		retracted := mcpBool(w, "is_retracted")
		authors, institutions := rhOpenalexPeople(w)
		published := rhClean(w, "publication_date")
		v3, _ := w.Get("publication_year")
		year := v3.AsInt()
		if year == nil {
			year = rhYearFromStr(published)
		}
		var url string
		if doi == "" {
			url = id
		} else {
			url = "https://doi.org/" + doi
		}
		v4, _ := w.Get("open_access")
		v6 := rhClean(v4, "oa_url")
		v5, _ := w.Get("cited_by_count")
		v8 := v5.AsInt()
		v9 := new(peer)
		var v7 string
		if retracted {
			v7 = "unverified"
		} else {
			v7 = rhPeerHint(peer)
		}
		out = append(out, rhHit(RhHit{
			Source:       "openalex",
			ID:           id,
			Title:        title,
			Authors:      authors,
			Institutions: institutions,
			Venue:        venue,
			Year:         year,
			Published:    published,
			URL:          url,
			PdfURL:       v6,
			Doi:          doi,
			Citations:    v8,
			PeerReviewed: v9,
			Retracted:    retracted,
			EvidenceHint: v7,
			Extra:        rhClean(w, "type"),
		}))
	}
	return out
}

func rhParseRor(v jsonx.Value, limit int) []jsonx.Value {
	items := rulesRows(v, "items")
	var out []jsonx.Value
	for i := range min(limit, len(items)) {
		id := rhClean(items[i], "id")
		names := rulesRows(items[i], "names")
		if len(names) == 0 {
			continue
		}
		title := rhClean(names[0], "value")
		for _, name := range names {
			if rt.Contains(rulesRows(name, "types"), cockpitStr("ror_display")) {
				title = rhClean(name, "value")
				break
			}
		}
		if title == "" {
			continue
		}
		url := id
		for _, link := range rulesRows(items[i], "links") {
			if boardDisplay(link, "type", "") == "website" {
				url = boardDisplay(link, "value", id)
				break
			}
		}
		found := rvPointer(items[i], "/locations/0/geonames_details")
		if found == nil {
			found = new(jsonx.Value{})
		}
		country := rhClean(*found, "country_name")
		extra := "ror=" + id + " country=" + country
		out = append(out, rhHit(RhHit{Source: "ror", ID: id, Title: title, Institutions: []string{title}, URL: url, EvidenceHint: "docs-only", Extra: extra}))
	}
	return out
}

func rhCrossrefYear(work jsonx.Value) *int {
	for _, key := range []string{"published-print", "published-online", "created"} {
		if found := rvPointer(work, "/"+key+"/date-parts/0/0"); found != nil {
			return found.AsInt()
		}
	}
	return nil
}

func rhParseCrossref(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	v2, _ := v.Get("message")
	for _, w := range rulesRows(v2, "items") {
		title := rhFirst(w, "title")
		if title == "" {
			continue
		}
		doi := rhNormalizeDoi(rhClean(w, "DOI"))
		venue := rhFirst(w, "container-title")
		publisher := rhClean(w, "publisher")
		if venue == "" {
			venue = publisher
		}
		var authors []string
		people := rulesRows(w, "author")
		for i := range min(8, len(people)) {
			full := rt.Trim(rhClean(people[i], "given") + " " + rhClean(people[i], "family"))
			if !(full == "") {
				authors = append(authors, full)
			}
		}
		kind := rhClean(w, "type")
		peer := ciIn([]string{"journal-article", "proceedings-article", "book-chapter", "monograph"}, kind)
		url := rhClean(w, "URL")
		if url == "" && !(doi == "") {
			url = "https://doi.org/" + doi
		}
		v4 := rhCrossrefYear(w)
		v3, _ := w.Get("is-referenced-by-count")
		out = append(out, rhHit(RhHit{
			Source:       "crossref",
			ID:           "doi:" + doi,
			Title:        title,
			Authors:      authors,
			Venue:        venue,
			Year:         v4,
			URL:          url,
			Doi:          doi,
			Citations:    v3.AsInt(),
			PeerReviewed: new(peer),
			EvidenceHint: rhPeerHint(peer),
			Extra:        "type=" + kind + " publisher=" + publisher,
		}))
	}
	return out
}

func rhNamedAuthors(row jsonx.Value) []string {
	people := rulesRows(row, "authors")
	var out []string
	for i := range min(8, len(people)) {
		v, _ := people[i].Get("name")
		if found := v.AsString(); found != nil {
			out = append(out, simWs(*found))
		}
	}
	return out
}

func rhParseSemanticscholar(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, p := range rulesRows(v, "data") {
		title := rhClean(p, "title")
		if title == "" {
			continue
		}
		ids, _ := p.Get("externalIds")
		venue := rhClean(p, "venue")
		peer := !(venue == "") && rt.AsciiLower(venue) != "arxiv"
		v3 := rhClean(p, "paperId")
		v4 := rhNamedAuthors(p)
		v2, _ := p.Get("year")
		v6 := v2.AsInt()
		v7 := rhClean(p, "url")
		v5, _ := p.Get("openAccessPdf")
		v9 := rhClean(v5, "url")
		v10 := rhNormalizeDoi(rhClean(ids, "DOI"))
		v11 := rhClean(ids, "PubMed")
		v8, _ := p.Get("citationCount")
		out = append(out, rhHit(RhHit{
			Source:       "semanticscholar",
			ID:           v3,
			Title:        title,
			Authors:      v4,
			Venue:        venue,
			Year:         v6,
			URL:          v7,
			PdfURL:       v9,
			Doi:          v10,
			Pmid:         v11,
			Citations:    v8.AsInt(),
			PeerReviewed: new(peer),
			EvidenceHint: rhPeerHint(peer),
		}))
	}
	return out
}
