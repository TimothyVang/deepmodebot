package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhParseGithubRepos(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, repo := range rulesRows(v, "items") {
		name := rhClean(repo, "full_name")
		if name == "" {
			continue
		}
		url := rhClean(repo, "html_url")
		stars := cqAckNumber(repo, "stargazers_count")
		v2, _ := repo.Get("license")
		license := rhClean(v2, "spdx_id")
		date := rhClean(repo, "pushed_at")
		out = append(out, rhHit(RhHit{
			Source:       "github-repos",
			ID:           name,
			Title:        name,
			URL:          url,
			CodeUrls:     []string{url},
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			Citations:    new(stars),
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Extra:        "stars=" + strconv.Itoa(stars) + " license=" + license,
			Summary:      truncateChars(rhClean(repo, "description"), 360),
		}))
	}
	return out
}

func rhParseGithubIssues(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, issue := range rulesRows(v, "items") {
		title := rhClean(issue, "title")
		url := rhClean(issue, "html_url")
		if title == "" || url == "" {
			continue
		}
		id := rhClean(issue, "number")
		if id == "" {
			id = url
		}
		date := rhClean(issue, "created_at")
		state := rhClean(issue, "state")
		comments := cqAckNumber(issue, "comments")
		out = append(out, rhHit(RhHit{
			Source:       "github-issues",
			ID:           id,
			Title:        title,
			URL:          url,
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Extra:        "state=" + state + " comments=" + strconv.Itoa(comments),
			Summary:      truncateChars(rhClean(issue, "body"), 300),
		}))
	}
	return out
}

func rhParseNpm(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, row := range rulesRows(v, "objects") {
		pkg, ok := row.Get("package")
		if !ok {
			continue
		}
		name := rhClean(pkg, "name")
		if name == "" {
			continue
		}
		title := name + "@" + rhClean(pkg, "version")
		date := rhClean(pkg, "date")
		links, _ := pkg.Get("links")
		out = append(out, rhHit(RhHit{
			Source:       "npm",
			ID:           "npm:" + title,
			Title:        title,
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			URL:          rhClean(links, "npm"),
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Summary:      truncateChars(rhClean(pkg, "description"), 320),
			CodeUrls:     extractGithubUrls([]string{rhClean(links, "repository")}),
		}))
	}
	return out
}

func rhParseCrates(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, pkg := range rulesRows(v, "crates") {
		name := rhClean(pkg, "name")
		if name == "" {
			continue
		}
		title := name + "@" + rhClean(pkg, "newest_version")
		downloads := cqAckNumber(pkg, "downloads")
		out = append(out, rhHit(RhHit{
			Source:       "crates",
			ID:           "crates:" + title,
			Title:        title,
			URL:          "https://crates.io/crates/" + name,
			Citations:    new(downloads),
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Summary:      truncateChars(rhClean(pkg, "description"), 320),
			Extra:        "downloads=" + strconv.Itoa(downloads),
			CodeUrls:     extractGithubUrls([]string{rhClean(pkg, "repository")}),
		}))
	}
	return out
}

func rhParsePypi(v jsonx.Value) []jsonx.Value {
	info, ok := v.Get("info")
	if !ok {
		return []jsonx.Value{}
	}
	name := rhClean(info, "name")
	if name == "" {
		return []jsonx.Value{}
	}
	title := name + "@" + rhClean(info, "version")
	url := rhClean(info, "package_url")
	if url == "" {
		url = "https://pypi.org/project/" + name + "/"
	}
	return []jsonx.Value{rhHit(RhHit{
		Source:       "pypi",
		ID:           "pypi:" + title,
		Title:        title,
		URL:          url,
		PeerReviewed: new(false),
		EvidenceHint: "docs-only",
		Summary:      truncateChars(rhClean(info, "summary"), 320),
		Extra:        "license=" + rhClean(info, "license"),
		CodeUrls:     extractGithubUrls([]string{rhClean(info, "home_page")}),
	})}
}

func rhParseDepsDev(v jsonx.Value) []jsonx.Value {
	key, ok := v.Get("packageKey")
	if !ok {
		return []jsonx.Value{}
	}
	sysValue := rhClean(key, "system")
	name := rhClean(key, "name")
	if name == "" {
		return []jsonx.Value{}
	}
	versions := rulesRows(v, "versions")
	latest := ""
	for _, row := range versions {
		v2, _ := row.Get("versionKey")
		latest = boardDisplay(v2, "version", "")
		v3, _ := row.Get("isDefault")
		if rt.Equal(v3.AsBool(), new(true)) {
			break
		}
	}
	return []jsonx.Value{rhHit(RhHit{
		Source:       "deps-dev",
		ID:           "deps:" + sysValue + ":" + name + "@" + latest,
		Title:        sysValue + "/" + name + "@" + latest,
		URL:          "https://deps.dev/" + rt.AsciiLower(sysValue) + "/" + name,
		PeerReviewed: new(false),
		EvidenceHint: "measured",
		Extra:        "versions=" + strconv.Itoa(len(versions)),
	})}
}

func rhParseFederalregister(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, doc := range rulesRows(v, "results") {
		title := rhClean(doc, "title")
		if title == "" {
			continue
		}
		date := rhClean(doc, "publication_date")
		out = append(out, rhHit(RhHit{
			Source:       "federalregister",
			ID:           "fr:" + rhClean(doc, "document_number"),
			Title:        title,
			Venue:        "US Federal Register (" + rhClean(doc, "type") + ")",
			Year:         rhYearFromStr(date),
			Published:    date,
			URL:          rhClean(doc, "html_url"),
			PeerReviewed: new(false),
			EvidenceHint: "spec-rfc",
			Summary:      truncateChars(rhClean(doc, "abstract"), 360),
		}))
	}
	return out
}

func rhParseWorldbank(v jsonx.Value) []jsonx.Value {
	v2, _ := v.Get("documents")
	docs := decisionFields(v2)
	keys := slices.Clone(docs.Keys())
	rt.Sort(keys)
	var out []jsonx.Value
	for _, key := range keys {
		if key == "facets" {
			continue
		}
		doc, ok2 := docs.Get(key)
		if !ok2 {
			continue
		}
		title := rhClean(doc, "display_title")
		if title == "" {
			continue
		}
		date := rhClean(doc, "docdt")
		out = append(out, rhHit(RhHit{
			Source:       "worldbank",
			ID:           "wb:" + rhClean(doc, "id"),
			Title:        title,
			Venue:        "World Bank (" + rhClean(doc, "docty") + ")",
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			URL:          rhClean(doc, "url"),
			PdfURL:       rhClean(doc, "pdfurl"),
			Doi:          rhNormalizeDoi(rhClean(doc, "doi")),
			PeerReviewed: new(false),
			EvidenceHint: "measured",
		}))
	}
	return out
}

func rhParseHn(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, item := range rulesRows(v, "hits") {
		title := rhClean(item, "title")
		if title == "" {
			continue
		}
		id := rhClean(item, "objectID")
		hn := "https://news.ycombinator.com/item?id=" + id
		url := rhClean(item, "url")
		if url == "" {
			url = hn
		}
		date := rhClean(item, "created_at")
		points := cqAckNumber(item, "points")
		comments := cqAckNumber(item, "num_comments")
		out = append(out, rhHit(RhHit{
			Source:       "hn",
			ID:           "hn:" + id,
			Title:        title,
			Authors:      []string{rhClean(item, "author")},
			URL:          url,
			Year:         rhYearFromStr(date),
			Published:    firstChars(date, 10),
			Citations:    new(points),
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Extra:        "points=" + strconv.Itoa(points) + " comments=" + strconv.Itoa(comments) + " hn=" + hn,
		}))
	}
	return out
}

func rhParseStackexchange(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, item := range rulesRows(v, "items") {
		title := rhStripHTMLTags(rhClean(item, "title"))
		if title == "" {
			continue
		}
		id := cqAckNumber(item, "question_id")
		v2, _ := item.Get("score")
		score := rt.Or(v2.AsInt64(), 0)
		answers := cqAckNumber(item, "answer_count")
		out = append(out, rhHit(RhHit{
			Source:       "stackexchange",
			ID:           "so:" + strconv.Itoa(id),
			Title:        title,
			URL:          rhClean(item, "link"),
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Extra:        "score=" + strconv.FormatInt(score, 10) + " answers=" + strconv.Itoa(answers),
		}))
	}
	return out
}

func rhParseWikipedia(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	v2, _ := v.Get("query")
	for _, item := range rulesRows(v2, "search") {
		title := rhClean(item, "title")
		if title == "" {
			continue
		}
		slug := rt.Replace(title, " ", "_")
		out = append(out, rhHit(RhHit{
			Source:       "wikipedia",
			ID:           "wiki:" + slug,
			Title:        title,
			URL:          "https://en.wikipedia.org/wiki/" + slug,
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Summary:      truncateChars(rhStripHTMLTags(rhClean(item, "snippet")), 300),
		}))
	}
	return out
}

func rhParseWikidata(v jsonx.Value) []jsonx.Value {
	var out []jsonx.Value
	for _, item := range rulesRows(v, "search") {
		id := rhClean(item, "id")
		label := rhClean(item, "label")
		if id == "" || label == "" {
			continue
		}
		out = append(out, rhHit(RhHit{
			Source:       "wikidata",
			ID:           "wikidata:" + id,
			Title:        label + " (" + id + ")",
			URL:          "https://www.wikidata.org/wiki/" + id,
			PeerReviewed: new(false),
			EvidenceHint: "docs-only",
			Summary:      rhClean(item, "description"),
		}))
	}
	return out
}
