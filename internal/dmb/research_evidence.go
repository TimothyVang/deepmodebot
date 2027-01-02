package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RhExcerpt struct {
	URL        string `json:"url,required"`
	Kind       string `json:"kind,required"`
	Parent     string `json:"parent,required"`
	Depth      int    `json:"depth,required"`
	Context    string `json:"context"`
	Benefit    string `json:"benefit"`
	Limitation string `json:"limitation"`
}

type RhReading struct {
	Evidence    []RhExcerpt `json:"evidence"`
	Attempted   int         `json:"attempted"`
	Unavailable int         `json:"unavailable"`
	Quarantined int         `json:"quarantined"`
	Unrelated   int         `json:"unrelated"`
	Judgment    string      `json:"judgment"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RhReading) SetDefaults() {
	v.Judgment = "insufficient"
}

func rhPassageKind(words []string) int {
	if len(words) >= 2 && words[0] == "do" && words[1] == "not" {
		return 0
	}
	for _, word := range []string{"cannot", "fails", "failure", "failures", "slower", "regression", "limitations", "incompatible", "overhead", "worse", "unsupported", "risk", "risks"} {
		if slices.Contains(words, word) {
			return 2
		}
	}
	for _, word2 := range []string{"faster", "improve", "improves", "improved", "reduces", "reduced", "outperforms", "speedup", "supports", "supported"} {
		if !slices.Contains(words, word2) {
			continue
		}
		if slices.Contains(words, "not") || slices.Contains(words, "never") || slices.Contains(words, "no") {
			return 2
		}
		return 1
	}
	return 0
}

func rhPassages(doc RhDocument, text string, terms []string) *RhExcerpt {
	best := []string{"", "", ""}
	scores := []int{0, 0, 0}
	prose := rt.Replace(text, ". ", ".\n")
	if strings.Contains(prose, "://") {
		var rules rt.Map[string, Pattern]
		rules.Insert("url", compileRule("(?i)https?://[^\\s\\)<>]+"))
		prose = replaceMatches(rules, "url", prose, " ")
	}
	for _, sentence := range rt.Split(prose, "\n") {
		offset := 0
		for offset < len(sentence) {
			end := rt.FloorCharBoundary(sentence, min(offset+360, len(sentence)))
			part := rt.Trim(sentence[offset:end])
			offset = end
			words := rhWords(part)
			score := 0
			for _, term := range terms {
				if slices.Contains(words, term) {
					score++
				}
			}
			if score < min(2, len(terms)) || len(words) < 4 {
				continue
			}
			kind := rhPassageKind(words)
			if score <= scores[kind] {
				continue
			}
			scores[kind] = score
			best[kind] = simWs(part)
		}
	}
	if rt.Equal(scores, []int{0, 0, 0}) {
		return nil
	}
	return new(RhExcerpt{
		URL:        doc.URL,
		Kind:       doc.Kind,
		Parent:     doc.Parent,
		Depth:      doc.Depth,
		Context:    best[0],
		Benefit:    best[1],
		Limitation: best[2],
	})
}

func rhJudgment(evidence []RhExcerpt) string {
	benefit := false
	caveat := false
	for _, row := range evidence {
		if !(row.Benefit == "") {
			benefit = true
		}
		if !(row.Limitation == "") {
			caveat = true
		}
	}
	if caveat && benefit {
		return "test_both_conditions"
	}
	if caveat {
		return "probe_limitation"
	}
	if benefit {
		return "replicate_claim"
	}
	if len(evidence) == 0 {
		return "insufficient"
	}
	return "context_only"
}
