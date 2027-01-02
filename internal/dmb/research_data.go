package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhSingleInstitution(name string) []string {
	var out []string
	if !(name == "") {
		out = append(out, name)
	}
	return out
}

func rhParseClinicaltrials(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, study := range rulesRows(v, "studies") {
		protocol, _ := study.Get("protocolSection")
		info, _ := protocol.Get("identificationModule")
		nct := rhClean(info, "nctId")
		title := rhClean(info, "briefTitle")
		if title == "" {
			title = rhClean(info, "officialTitle")
		}
		if nct == "" || title == "" {
			continue
		}
		v2, _ := info.Get("organization")
		org := rhClean(v2, "fullName")
		status, _ := protocol.Get("statusModule")
		v3, _ := status.Get("startDateStruct")
		start := rhClean(v3, "date")
		design, _ := protocol.Get("designModule")
		enrollment, _ := design.Get("enrollmentInfo")
		state := rhClean(status, "overallStatus")
		kind := rhClean(design, "studyType")
		extra := "status=" + state + " type=" + kind
		v4, _ := enrollment.Get("count")
		if found := v4.AsInt(); found != nil {
			extra += (" enrollment=" + strconv.Itoa(*found))
		}
		out = append(out, rhHit(RhHit{
			Source:       "clinicaltrials",
			ID:           "nct:" + nct,
			Title:        title,
			Institutions: rhSingleInstitution(org),
			Year:         rhYearFromStr(start),
			Published:    start,
			URL:          "https://clinicaltrials.gov/study/" + nct,
			PeerReviewed: new(false),
			EvidenceHint: "measured",
			Extra:        extra,
		}))
	}
	return out
}

func rhParseBiorxiv(v jsonx.Value, query string, limit int) []jsonx.Value {
	var out []jsonx.Value
	for _, item := range rulesRows(v, "collection") {
		title := rhClean(item, "title")
		summary := rhClean(item, "abstract")
		category := rhClean(item, "category")
		if title == "" || !rhMatchesTerms(title+" "+summary+" "+category, query) {
			continue
		}
		doi := rhNormalizeDoi(rhClean(item, "doi"))
		date := rhClean(item, "date")
		names := rt.Split(rhClean(item, "authors"), ";")
		var authors []string
		for i := range min(len(names), 8) {
			name := rt.Trim(names[i])
			if !(name == "") {
				authors = append(authors, name)
			}
		}
		out = append(out, rhHit(RhHit{
			Source:       "biorxiv",
			ID:           "doi:" + doi,
			Title:        title,
			Authors:      authors,
			Institutions: rhSingleInstitution(rhClean(item, "author_corresponding_institution")),
			Venue:        "bioRxiv (" + category + ")",
			Year:         rhYearFromStr(date),
			Published:    date,
			URL:          "https://doi.org/" + doi,
			Doi:          doi,
			PeerReviewed: new(false),
			EvidenceHint: "preprint",
			Summary:      truncateChars(summary, 360),
		}))
		if len(out) >= limit {
			break
		}
	}
	return out
}

func rhZenodoCreators(metadata jsonx.Value) ([]string, []string) {
	var authors []string
	var institutions []string
	rows := rulesRows(metadata, "creators")
	for i := range min(len(rows), 8) {
		name := rhClean(rows[i], "name")
		affiliation := rhClean(rows[i], "affiliation")
		if !(name == "") {
			authors = append(authors, name)
		}
		if !(affiliation == "") {
			institutions = append(institutions, affiliation)
		}
	}
	return authors, rhDedup(institutions, 5)
}

func rhParseZenodo(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	v2, _ := v.Get("hits")
	for _, hValue := range rulesRows(v2, "hits") {
		meta, _ := hValue.Get("metadata")
		title := rhClean(meta, "title")
		if title == "" {
			continue
		}
		doi := rhNormalizeDoi(rhClean(hValue, "doi"))
		date := rhClean(meta, "publication_date")
		v3, _ := meta.Get("resource_type")
		kind := rhClean(v3, "title")
		authors, institutions := rhZenodoCreators(meta)
		desc := rhStripHTMLTags(rhClean(meta, "description"))
		v4, _ := hValue.Get("links")
		url := rhClean(v4, "self_html")
		if url == "" {
			url = "https://doi.org/" + doi
		}
		out = append(out, rhHit(RhHit{
			Source:       "zenodo",
			ID:           "doi:" + doi,
			Title:        title,
			Authors:      authors,
			Institutions: institutions,
			Venue:        "Zenodo (" + kind + ")",
			Year:         rhYearFromStr(date),
			Published:    date,
			URL:          url,
			Doi:          doi,
			PeerReviewed: new(false),
			EvidenceHint: "preprint",
			Summary:      truncateChars(desc, 360),
			CodeUrls:     extractGithubUrls([]string{desc}),
		}))
	}
	return out
}

func rhParseHal(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	v2, _ := v.Get("response")
	for _, doc := range rulesRows(v2, "docs") {
		title := rhFirst(doc, "title_s")
		if title == "" {
			continue
		}
		kind := rhClean(doc, "docType_s")
		peer := ciIn([]string{"ART", "COMM", "COUV", "THESE", "HDR"}, kind)
		names := rulesRows(doc, "authFullName_s")
		var authors []string
		for i := range min(len(names), 8) {
			if found := names[i].AsString(); found != nil {
				authors = append(authors, simWs(*found))
			}
		}
		id := rhClean(doc, "docid")
		v4 := "HAL (" + kind + ")"
		v3, _ := doc.Get("producedDateY_i")
		v6 := v3.AsInt()
		v7 := rhClean(doc, "uri_s")
		v8 := rhNormalizeDoi(rhClean(doc, "doiId_s"))
		v9 := new(peer)
		var v5 string
		if peer {
			v5 = "peer-reviewed"
		} else {
			v5 = "preprint"
		}
		out = append(out, rhHit(RhHit{
			Source:       "hal",
			ID:           "hal:" + id,
			Title:        title,
			Authors:      authors,
			Venue:        v4,
			Year:         v6,
			URL:          v7,
			Doi:          v8,
			PeerReviewed: v9,
			EvidenceHint: v5,
		}))
	}
	return out
}

func rhParseDatacite(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, item := range rulesRows(v, "data") {
		attrs, _ := item.Get("attributes")
		v2, _ := attrs.Get("titles")
		v3, _ := v2.At(0)
		title := rhClean(v3, "title")
		if title == "" {
			continue
		}
		doi := rhNormalizeDoi(rhClean(attrs, "doi"))
		url := rhClean(attrs, "url")
		if url == "" {
			url = "https://doi.org/" + doi
		}
		v5 := rhClean(attrs, "publisher")
		v4, _ := attrs.Get("publicationYear")
		v7 := v4.AsInt()
		v6, _ := attrs.Get("citationCount")
		v9 := v6.AsInt()
		v10 := new(false)
		v8, _ := attrs.Get("types")
		out = append(out, rhHit(RhHit{
			Source:       "datacite",
			ID:           "doi:" + doi,
			Title:        title,
			Venue:        v5,
			Year:         v7,
			URL:          url,
			Doi:          doi,
			Citations:    v9,
			PeerReviewed: v10,
			EvidenceHint: "preprint",
			Extra:        rhClean(v8, "resourceTypeGeneral"),
		}))
	}
	return out
}

func rhParseHfPapers(v jsonx.Value, query string, limit int) []jsonx.Value {
	var out []jsonx.Value
	if !v.IsList() {
		return out
	}
	items := v.Items()
	for i := range len(items) {
		var item jsonx.Value = items[i]
		paper, ok := item.Get("paper")
		if !ok {
			paper = item
		}
		title := rhClean(paper, "title")
		if title == "" {
			title = rhClean(item, "title")
		}
		summary := rhClean(item, "summary")
		if summary == "" {
			summary = rhClean(paper, "summary")
		}
		if title == "" || !rhMatchesTerms(title+" "+summary, query) {
			continue
		}
		id := rhClean(paper, "id")
		date := rhClean(paper, "publishedAt")
		v2, _ := paper.Get("upvotes")
		votes := rt.Or(v2.AsInt(), 0)
		out = append(out, rhHit(RhHit{
			Source:       "hf-papers",
			ID:           "arxiv:" + id,
			Title:        title,
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			URL:          "https://huggingface.co/papers/" + id,
			PdfURL:       "https://arxiv.org/pdf/" + id + ".pdf",
			PeerReviewed: new(false),
			EvidenceHint: "preprint",
			Summary:      truncateChars(summary, 360),
			CodeUrls:     extractGithubUrls([]string{summary}),
			Extra:        "upvotes=" + strconv.Itoa(votes),
		}))
		if len(out) >= limit {
			break
		}
	}
	return out
}

func rhParseHfHub(v jsonx.Value, source string) []jsonx.Value {
	var out []jsonx.Value
	if !v.IsList() {
		return out
	}
	items := v.Items()
	var base string
	if source == "hf-datasets" {
		base = "https://huggingface.co/datasets/"
	} else {
		base = "https://huggingface.co/"
	}
	for i := range len(items) {
		var item jsonx.Value = items[i]
		id := rhClean(item, "id")
		if id == "" {
			continue
		}
		v2, _ := item.Get("downloads")
		downloads := rt.Or(v2.AsInt(), 0)
		v3, _ := item.Get("likes")
		likes := rt.Or(v3.AsInt(), 0)
		pipe := rhClean(item, "pipeline_tag")
		out = append(out, rhHit(RhHit{
			Source:       source,
			ID:           id,
			Title:        id,
			URL:          base + id,
			EvidenceHint: "docs-only",
			Extra:        "downloads=" + strconv.Itoa(downloads) + " likes=" + strconv.Itoa(likes) + " tag=" + pipe,
		}))
	}
	return out
}

func rhParseIetf(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, obj := range rulesRows(v, "objects") {
		name := rhClean(obj, "name")
		title := rhClean(obj, "title")
		if name == "" || title == "" {
			continue
		}
		rfc := rhClean(obj, "rfc")
		date := rhClean(obj, "time")
		var id string
		if rfc == "" {
			id = name
		} else {
			id = "rfc:" + rfc
		}
		var url string
		if rfc == "" {
			url = "https://datatracker.ietf.org/doc/" + name + "/"
		} else {
			url = "https://www.rfc-editor.org/rfc/rfc" + rfc
		}
		out = append(out, rhHit(RhHit{
			Source:       "ietf",
			ID:           id,
			Title:        title,
			Venue:        "IETF RFC",
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			URL:          url,
			PeerReviewed: new(true),
			EvidenceHint: "spec-rfc",
			Summary:      truncateChars(rhClean(obj, "abstract"), 360),
		}))
	}
	return out
}
