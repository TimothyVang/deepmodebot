package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RhHit struct {
	Source       string   `json:"source,required"`
	ID           string   `json:"id,required"`
	Title        string   `json:"title,required"`
	Authors      []string `json:"authors"`
	Institutions []string `json:"institutions"`
	Venue        string   `json:"venue"`
	Year         *int     `json:"year"`
	Published    string   `json:"published"`
	URL          string   `json:"url"`
	PdfURL       string   `json:"pdf_url"`
	Doi          string   `json:"doi"`
	Pmid         string   `json:"pmid"`
	Citations    *int     `json:"citations"`
	PeerReviewed *bool    `json:"peer_reviewed"`
	Retracted    bool     `json:"retracted"`
	EvidenceHint string   `json:"evidence_hint"`
	Summary      string   `json:"summary"`
	CodeUrls     []string `json:"code_urls"`
	Extra        string   `json:"extra"`
}

func rhOptional(fields *rt.Map[string, jsonx.Value], key, value string) {
	if !(value == "") {
		fields.Insert(key, cockpitStr(value))
	}
}

func rhHit(hValue RhHit) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("source", cockpitStr(hValue.Source))
	fields.Insert("id", cockpitStr(hValue.ID))
	fields.Insert("title", cockpitStr(hValue.Title))
	if !(len(hValue.Authors) == 0) {
		fields.Insert("authors", modelList(hValue.Authors))
	}
	if !(len(hValue.Institutions) == 0) {
		fields.Insert("institutions", modelList(hValue.Institutions))
	}
	rhOptional(&fields, "venue", hValue.Venue)
	if hValue.Year != nil {
		fields.Insert("year", cockpitNum(*hValue.Year%4294967296))
	}
	rhOptional(&fields, "published", hValue.Published)
	rhOptional(&fields, "url", hValue.URL)
	rhOptional(&fields, "pdf_url", hValue.PdfURL)
	rhOptional(&fields, "doi", hValue.Doi)
	rhOptional(&fields, "pmid", hValue.Pmid)
	if hValue.Citations != nil {
		fields.Insert("citations", cockpitNum(*hValue.Citations))
	}
	if hValue.PeerReviewed != nil {
		fields.Insert("peer_reviewed", jsonx.Bool(*hValue.PeerReviewed))
	}
	if hValue.Retracted {
		fields.Insert("retracted", jsonx.Bool(true))
	}
	rhOptional(&fields, "evidence_hint", hValue.EvidenceHint)
	rhOptional(&fields, "summary", hValue.Summary)
	if !(len(hValue.CodeUrls) == 0) {
		fields.Insert("code_urls", modelList(hValue.CodeUrls))
	}
	rhOptional(&fields, "extra", hValue.Extra)
	return rulesObj(fields)
}

func rhClean(v jsonx.Value, key string) string {
	return simWs(boardDisplay(v, key, ""))
}

func rhFirst(v jsonx.Value, key string) string {
	values := rulesRows(v, key)
	if len(values) == 0 {
		return ""
	}
	return simWs(rt.Or(values[0].AsString(), ""))
}

func rhNormalizeDoi(raw string) string {
	s := rt.Trim(raw)
	for _, prefixValue := range []string{"https://doi.org/", "http://doi.org/", "doi:", "DOI:"} {
		if strings.HasPrefix(s, prefixValue) {
			return rt.Trim(s[len(prefixValue):])
		}
	}
	return s
}

func rhYearFromStr(text string) *int {
	s := rt.Trim(text)
	if len(s) < 4 {
		return nil
	}
	for i := range 4 {
		if s[i] < 48 || s[i] > 57 {
			return nil
		}
	}
	v, err := rt.ParseCount(s[:4])
	if err != nil {
		return nil
	}
	return new(v)
}

func rhStripHTMLTags(text string) string {
	var out strings.Builder
	tag := false
	for c := range rt.Chars(text) {
		if c == 60 {
			tag = true
		} else if c == 62 {
			tag = false
			out.WriteString(" ")
		} else if !tag {
			out.WriteRune(rune(c))
		}
	}
	return simWs(out.String())
}

func rhDedup(items []string, limit int) []string {
	var out []string
	var seen rt.Set[string]
	for _, item := range items {
		clean := simWs(item)
		key := rt.AsciiLower(clean)
		if key == "" || seen.Has(key) {
			continue
		}
		seen.Insert(key)
		out = append(out, clean)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func rhMatchesTerms(haystack, query string) bool {
	lower := rt.AsciiLower(haystack)
	total := 0
	matched := 0
	for _, term := range rt.Fields(query) {
		pos := 0
		first := len(term)
		end := 0
		for pos < len(term) {
			c := rt.DecodeCharBounded(term, pos, len(term))
			if rt.IsAlphanumeric(c.C) {
				if first == len(term) {
					first = pos
				}
				end = pos + c.Len
			}
			pos += c.Len
		}
		if end < first+2 {
			continue
		}
		total++
		if strings.Contains(lower, rt.AsciiLower(term[first:end])) {
			matched++
		}
	}
	return matched == total || total >= 5 && matched*4 >= total*3
}
