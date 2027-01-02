package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhParseEuropepmc(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	v2, _ := v.Get("resultList")
	for _, row := range rulesRows(v2, "result") {
		title := rhClean(row, "title")
		if title == "" {
			continue
		}
		pmid := rhClean(row, "pmid")
		pmcid := rhClean(row, "pmcid")
		doi := rhNormalizeDoi(rhClean(row, "doi"))
		kind := rhClean(row, "pubType")
		peer := !strings.Contains(rt.AsciiLower(kind), "preprint") && rhClean(row, "source") != "PPR"
		var id string
		if pmid == "" {
			id = rhClean(row, "id")
		} else {
			id = "pmid:" + pmid
		}
		var url string
		if !(pmid == "") {
			url = "https://europepmc.org/article/MED/" + pmid
		} else if !(doi == "") {
			url = "https://doi.org/" + doi
		} else {
			url = "https://europepmc.org/article/PPR/" + id
		}
		var authors []string
		raw := rt.Split(rhClean(row, "authorString"), ",")
		for i := range min(8, len(raw)) {
			author := rt.Trim(raw[i])
			n := len(author)
			for n > 0 && author[n-1] == 46 {
				n--
			}
			if n > 0 {
				authors = append(authors, author[:n])
			}
		}
		published := rhClean(row, "pubYear")
		v4 := rhClean(row, "journalTitle")
		v5 := rhYearFromStr(published)
		v3, _ := row.Get("citedByCount")
		out = append(out, rhHit(RhHit{
			Source:       "europepmc",
			ID:           id,
			Title:        title,
			Authors:      authors,
			Venue:        v4,
			Year:         v5,
			Published:    published,
			URL:          url,
			Doi:          doi,
			Pmid:         pmid,
			Citations:    v3.AsInt(),
			PeerReviewed: new(peer),
			EvidenceHint: rhPeerHint(peer),
			Extra:        "pmcid=" + pmcid + " type=" + kind,
		}))
	}
	return out
}

func rhParsePubmedEsearch(v jsonx.Value) []string {
	var ids []string
	v2, _ := v.Get("esearchresult")
	for _, item := range rulesRows(v2, "idlist") {
		if found := item.AsString(); found != nil {
			ids = append(ids, *found)
		}
	}
	return ids
}

func rhParsePubmedEsummary(v jsonx.Value, ids []string) []jsonx.Value {
	var out []jsonx.Value
	result, _ := v.Get("result")
	for _, id := range ids {
		row, ok2 := result.Get(id)
		if !ok2 {
			continue
		}
		title := rhClean(row, "title")
		if title == "" {
			continue
		}
		published := rhClean(row, "pubdate")
		doi := ""
		for _, article := range rulesRows(row, "articleids") {
			if boardDisplay(article, "idtype", "") == "doi" {
				doi = rhNormalizeDoi(boardDisplay(article, "value", ""))
				break
			}
		}
		out = append(out, rhHit(RhHit{
			Source:       "pubmed",
			ID:           "pmid:" + id,
			Title:        title,
			Authors:      rhNamedAuthors(row),
			Venue:        rhClean(row, "fulljournalname"),
			Year:         rhYearFromStr(published),
			Published:    published,
			URL:          "https://pubmed.ncbi.nlm.nih.gov/" + id + "/",
			Doi:          doi,
			Pmid:         id,
			PeerReviewed: new(true),
			EvidenceHint: "peer-reviewed",
		}))
	}
	return out
}

func rhNote(content jsonx.Value, key string, plain bool) string {
	v, _ := content.Get(key)
	value := rhClean(v, "value")
	if plain && value == "" {
		return rhClean(content, key)
	}
	return value
}

func rhParseOpenreview(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, note := range rulesRows(v, "notes") {
		content, _ := note.Get("content")
		title := rhNote(content, "title", true)
		if title == "" {
			continue
		}
		forum := rhClean(note, "forum")
		if forum == "" {
			forum = rhClean(note, "id")
		}
		venue := rhNote(content, "venue", true)
		lower := rt.AsciiLower(venue)
		peer := !(lower == "") && !strings.Contains(lower, "submitted") && !strings.Contains(lower, "withdrawn") && !strings.Contains(lower, "rejected")
		summary := rhNote(content, "TLDR", false)
		if summary == "" {
			summary = rhNote(content, "abstract", false)
		}
		pdf := rhNote(content, "pdf", false)
		if strings.HasPrefix(pdf, "/") {
			pdf = "https://openreview.net" + pdf
		}
		out = append(out, rhHit(RhHit{
			Source:       "openreview",
			ID:           "openreview:" + forum,
			Title:        title,
			Venue:        venue,
			URL:          "https://openreview.net/forum?id=" + forum,
			PdfURL:       pdf,
			PeerReviewed: new(peer),
			EvidenceHint: rhPeerHint(peer),
			Summary:      truncateChars(summary, 360),
			CodeUrls:     extractGithubUrls([]string{summary}),
		}))
	}
	return out
}

func rhParseEric(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	v2, _ := v.Get("response")
	for _, doc := range rulesRows(v2, "docs") {
		title := rhClean(doc, "title")
		if title == "" {
			continue
		}
		id := rhClean(doc, "id")
		peer := rt.AsciiLower(rhClean(doc, "peerreviewed")) == "t"
		names := rulesRows(doc, "author")
		var authors []string
		for i := range min(8, len(names)) {
			if found := names[i].AsString(); found != nil {
				authors = append(authors, simWs(*found))
			}
		}
		url := rhClean(doc, "url")
		if url == "" {
			url = "https://eric.ed.gov/?id=" + id
		}
		v4 := rhClean(doc, "source")
		v3, _ := doc.Get("publicationdateyear")
		v6 := v3.AsInt()
		v7 := new(peer)
		var v5 string
		if peer {
			v5 = "peer-reviewed"
		} else {
			v5 = "docs-only"
		}
		out = append(out, rhHit(RhHit{
			Source:       "eric",
			ID:           id,
			Title:        title,
			Authors:      authors,
			Venue:        v4,
			Year:         v6,
			URL:          url,
			PeerReviewed: v7,
			EvidenceHint: v5,
			Summary:      truncateChars(rhClean(doc, "description"), 360),
		}))
	}
	return out
}
