package dmb

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func candidateText(row jsonx.Value, key, fallback string) string {
	if text := hookString(row, key); text != nil && *text != "" {
		return *text
	}
	return fallback
}

func candidateFlag(row jsonx.Value, key string) string {
	v, _ := row.Get(key)
	if v.IsNull() {
		return key + ": unknown"
	}
	return fmt.Sprintf("%s: %t", key, rt.Or(v.AsBool(), false))
}

func candidateLine(row jsonx.Value) string {
	parts := []string{
		"[" + candidateText(row, "name", "") + "](" + candidateText(row, "url", "") + ")",
		"review: " + candidateText(row, "review", "unknown"),
		"revision: " + candidateText(row, "revision", "unknown"),
		"license metadata: " + candidateText(row, "license_id_observed", "unknown") + " (verify component terms)",
		candidateFlag(row, "archived") + "; " + candidateFlag(row, "fork"),
	}
	for _, field := range []string{"description_excerpt", "adoption_limit"} {
		if text := candidateText(row, field, ""); text != "" {
			parts = append(parts, text)
		}
	}
	return "- " + strings.Join(parts, " · ")
}

type candidateMatch struct {
	row  jsonx.Value
	name string
	hits int
}

func candidateSearch(rows []jsonx.Value, terms []string) []candidateMatch {
	terms = slices.Clone(terms)
	for i := range terms {
		terms[i] = rt.AsciiLower(terms[i])
	}
	var matches []candidateMatch
	for _, row := range rows {
		name := rt.AsciiLower(candidateText(row, "name", ""))
		text := name + " " + rt.AsciiLower(candidateText(row, "description_excerpt", "")+" "+candidateText(row, "language", ""))
		hits := 0
		for _, term := range terms {
			if strings.Contains(text, term) {
				hits++
			}
		}
		if hits > 0 {
			matches = append(matches, candidateMatch{row, name, hits})
		}
	}
	slices.SortStableFunc(matches, func(a, b candidateMatch) int {
		if order := cmp.Compare(b.hits, a.hits); order != 0 {
			return order
		}
		return cmp.Compare(a.name, b.name)
	})
	return matches
}

func trendingCandidates(h *Host, opts TrendingOptions) byte {
	raw, err := packageAsset(h, "native/data/repo-candidates.json")
	if err != nil {
		h.Stdio.Eprintln("trending candidates: " + trendingError(err))
		return 1
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		h.Stdio.Eprintln("trending candidates: invalid repo-candidates.json: " + guardJSONError(raw, err.(jsonx.Bad)))
		return 1
	}
	matches := candidateSearch(rulesRows(doc, "repositories"), opts.Terms)
	observed := candidateText(doc, "observed_at", "unknown")
	shown := matches[:min(len(matches), opts.Req.Limit)]
	if opts.JSON {
		rows := make([]jsonx.Value, 0, len(shown))
		for _, match := range shown {
			rows = append(rows, match.row)
		}
		out := jsonx.Object([]string{"observed_at", "count", "results"}, []jsonx.Value{cockpitStr(observed), cockpitNum(len(matches)), jsonx.List(rows)})
		rulesPrint(h, prettyJSON(out.Encode()))
		return 0
	}
	rulesPrint(h, fmt.Sprintf("candidate snapshot %s; %d metadata matches; capture is not suitability or licensing approval", observed, len(matches)))
	for _, match := range shown {
		rulesPrint(h, candidateLine(match.row))
	}
	return 0
}
