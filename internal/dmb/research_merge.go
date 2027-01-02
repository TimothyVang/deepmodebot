package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhRichness(hit jsonx.Value) int {
	score := min(len(visualStrings(hit, "authors")), 3)
	if !(boardDisplay(hit, "doi", "") == "") {
		score += 3
	}
	if !(len(visualStrings(hit, "institutions")) == 0) {
		score += 3
	}
	v, _ := hit.Get("citations")
	if v.AsInt() != nil {
		score += 2
	}
	if mcpBool(hit, "peer_reviewed") {
		score += 2
	}
	if !(boardDisplay(hit, "pdf_url", "") == "") {
		score++
	}
	return score
}

func rhRankKey(hit jsonx.Value) string {
	doi := rt.AsciiLower(rt.Trim(boardDisplay(hit, "doi", "")))
	for _, prefixValue := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		v, v2 := strings.CutPrefix(doi, prefixValue)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			doi = rt.Trim(result.Value)
			break
		}
	}
	if !(doi == "") {
		return "doi:" + doi
	}
	source := boardDisplay(hit, "source", "")
	id := boardDisplay(hit, "id", "")
	if ciIn([]string{"github-repos", "github-issues", "npm", "pypi", "crates", "deps-dev"}, source) && !(id == "") {
		return source + ":" + id
	}
	words := rhWords(boardDisplay(hit, "title", ""))
	if !(len(words) == 0) {
		return "title:" + strings.Join(words, " ")
	}
	return source + ":" + id + ":" + boardDisplay(hit, "url", "")
}

func rhDedupKey(hit jsonx.Value) string {
	doi := boardDisplay(hit, "doi", "")
	if !(doi == "") {
		return "doi:" + rt.AsciiLower(doi)
	}
	var norm strings.Builder
	norm.WriteString("title:")
	for c := range rt.Chars(boardDisplay(hit, "title", "")) {
		if rt.IsAlphanumeric(c) {
			norm.WriteRune(rune(c))
		}
	}
	return rt.AsciiLower(norm.String())
}

func rhMergeDetails(fields *rt.Map[string, jsonx.Value], preferred, other jsonx.Value, ranked bool) {
	if !ranked {
		return
	}
	for _, key := range []string{"title", "summary", "url"} {
		if boardDisplay(preferred, key, "") == "" {
			rhOptional(fields, key, boardDisplay(other, key, ""))
		}
	}
}

func rhMergeDuplicate(existing, incoming jsonx.Value, ranked bool) jsonx.Value {
	preferNew := rhRichness(incoming) > rhRichness(existing)
	var preferred jsonx.Value
	if preferNew {
		preferred = incoming
	} else {
		preferred = existing
	}
	var other jsonx.Value
	if preferNew {
		other = existing
	} else {
		other = incoming
	}
	fields := decisionFields(preferred)
	rhMergeDetails(&fields, preferred, other, ranked)
	if mcpBool(other, "retracted") {
		fields.Insert("retracted", jsonx.Bool(true))
	}
	for _, key := range []string{"code_urls", "institutions"} {
		values := visualStrings(preferred, key)
		for _, item := range visualStrings(other, key) {
			if !slices.Contains(values, item) {
				values = append(values, item)
			}
		}
		if !(len(values) == 0) {
			fields.Insert(key, modelList(values))
		}
	}
	return rulesObj(fields)
}

func rhEligible(hit jsonx.Value, peer bool, since *uint32) bool {
	if peer && !mcpBool(hit, "peer_reviewed") {
		return false
	}
	if since == nil {
		return true
	}
	v, _ := hit.Get("year")
	found := v.AsInt()
	if found == nil {
		return true
	}
	return *found >= int(*since)
}

func rhMerge(hits []jsonx.Value, peer bool, since *uint32, query string) []jsonx.Value {
	var indices rt.Map[string, int]
	var positions rt.Map[string, int]
	var votes []RhVotes
	ranked := !(query == "")
	var out []jsonx.Value
	for _, hit := range hits {
		if !rhEligible(hit, peer, since) {
			continue
		}
		var key string
		if ranked {
			key = rhRankKey(hit)
		} else {
			key = rhDedupKey(hit)
		}
		index, ok := indices.Get(key)
		if !ok {
			index = len(out)
		}
		if index == len(out) {
			indices.Insert(key, index)
			out = append(out, hit)
			if ranked {
				votes = append(votes, RhVotes{})
			}
		} else {
			merged := rhMergeDuplicate(out[index], hit, ranked)
			out[index] = merged
		}
		if ranked {
			rhVote(&votes[index], &positions, boardDisplay(hit, "source", ""))
		}
	}
	if ranked {
		return rhRank(out, votes, query)
	}
	return out
}

func rhQuarantine(hits []jsonx.Value) ([]jsonx.Value, []jsonx.Value) {
	clean, blocked := netFilterHits(hits)
	var records []jsonx.Value
	for _, hit := range blocked {
		records = append(records, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "source", B: cockpitStr(hit.Source)}, rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(hit.ID)}, rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(hit.URL)}, rt.Tuple2[string, jsonx.Value]{A: "rules", B: modelList(hit.Rules)}}))
	}
	return clean, records
}
