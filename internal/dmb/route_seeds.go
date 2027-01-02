package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DecisionSeeds struct {
	Seeds          []Seed
	UnpinnedQuotes []string
	Compare        bool
}

var routeSeedExempt []string = []string{"bug-fix", "pr-review", "pr-conversation", "babysit", "worktree-cleanup", "no-comments", "pause-safely", "session-pickup", "handoff"}

func routeSeedMerge(seeds *[]Seed, candidate Seed) {
	name := rt.AsciiLower(candidate.Seed)
	for i := range len(*seeds) {
		if rt.AsciiLower((*seeds)[i].Seed) == name {
			if candidate.Pinned {
				(*seeds)[i].Pinned = true
			}
			return
		}
	}
	*seeds = append(*seeds, candidate)
}

func routeSeedCandidate(idx int, entry jsonx.Value, normalized string, violations *[]string) *rt.Tuple2[Seed, string] {
	kind := rt.AsciiLower(rt.Trim(boardDisplay(entry, "kind", "")))
	if !ciIn([]string{"repo", "url", "example", "mechanism"}, kind) {
		*violations = append(*violations, "candidate_seeds["+strconv.Itoa(idx)+"] kind must be repo, url, example, or mechanism")
		return nil
	}
	seed := sanitizeSeed(rt.Trim(boardDisplay(entry, "seed", "")))
	if seed == "" {
		*violations = append(*violations, "candidate_seeds["+strconv.Itoa(idx)+"] requires a non-empty seed")
		return nil
	}
	quote := rt.Trim(boardDisplay(entry, "quote", ""))
	if !(normalized == "") && (quote == "" || !strings.Contains(normalized, httpCatalogLower(seedNormalize(quote)))) {
		*violations = append(*violations, "candidate_seeds["+strconv.Itoa(idx)+"] quote "+simDebug(quote)+" is not a verbatim substring of the prompt")
		return nil
	}
	v, _ := entry.Get("pinned")
	pinned := rt.Or(v.AsBool(), false)
	return new(rt.Tuple2[Seed, string]{A: Seed{Seed: seed, Kind: kind, Pinned: pinned}, B: quote})
}

func routeSeeds(decision jsonx.Value, prompt, primary string, violations *[]string) DecisionSeeds {
	reported, _ := decision.Get("candidate_seeds")
	result := DecisionSeeds{}
	if reported.IsList() {
		items := reported.Items()

		normalized := httpCatalogLower(seedNormalize(prompt))
		for i := range len(items) {
			found := routeSeedCandidate(i, items[i], normalized, violations)
			if found == nil {
				continue
			}
			if !found.A.Pinned {
				result.UnpinnedQuotes = append(result.UnpinnedQuotes, found.B)
			}
			routeSeedMerge(&result.Seeds, found.A)
		}
	} else if !reported.IsNull() {
		*violations = append(*violations, "candidate_seeds must be a JSON list of seed objects")
	}
	rules := quotaRules()
	for _, item := range analyzeSeedsWithRules(rules, prompt).Seeds {
		routeSeedMerge(&result.Seeds, item)
	}
	if !slices.Contains(routeSeedExempt, primary) && !quotaMinimal(rules, prompt) {
		for _, item2 := range result.Seeds {
			if !item2.Pinned {
				result.Compare = true
				break
			}
		}
	}
	return result
}

func routeCompares(seeds DecisionSeeds, kinds []string) bool {
	if !seeds.Compare {
		return false
	}
	for _, item := range seeds.Seeds {
		if !item.Pinned && slices.Contains(kinds, item.Kind) {
			return true
		}
	}
	return false
}

func routeSeedSize(seeds DecisionSeeds, size string, readOnly bool) *string {
	if !readOnly && size == "S" && routeCompares(seeds, []string{"repo", "url"}) {
		return new("prompt offers an unpinned outside repo or URL as a reference; use M or L so it can be compared with alternatives")
	}
	return nil
}

// The verifier filters the result against the live catalog.
func routeCompanions(seeds DecisionSeeds, primary, size string, readOnly bool, present []string) []string {
	var out []string
	if seeds.Compare && (!readOnly || ciIn([]string{"research", "grill", "product-lens", "reframe"}, primary)) && primary != "prior-art" && !slices.Contains(present, "prior-art") {
		out = append(out, "prior-art")
	}
	if !readOnly && (size == "M" || size == "L") && !ciIn([]string{"tournament", "arena", "architect"}, primary) && !slices.Contains(present, "architect") && routeCompares(seeds, []string{"repo", "url", "mechanism"}) {
		out = append(out, "architect")
	}
	return out
}

func routeRaiseGrill(seeds DecisionSeeds, grill, size string, readOnly bool) string {
	if seeds.Compare {
		if !readOnly && (size == "M" || size == "L") && (grill == "none" || grill == "checks") {
			return "both"
		}
		if grill == "none" {
			return "plan"
		}
	}
	return grill
}

type RouteSeedLedger struct {
	UnderlyingJob   string `json:"underlying_job,required"`
	SeedBlindPrompt string `json:"seed_blind_prompt,required"`
	CandidateSeeds  []Seed `json:"candidate_seeds,required"`
	MinAlternatives int    `json:"min_alternatives,required"`
}

func routeLedger(seeds DecisionSeeds, decision jsonx.Value, intent, prompt string) jsonx.Value {
	job := rt.Trim(boardDisplay(decision, "underlying_job", ""))
	var v string
	if job == "" {
		v = intent
	} else {
		v = job
	}
	var v2 string
	if seeds.Compare {
		v2 = maskSeeds(prompt, seeds.UnpinnedQuotes)
	} else {
		v2 = prompt
	}
	v4 := slices.Clone(seeds.Seeds)
	var v3 int
	if seeds.Compare {
		v3 = 2
	} else {
		v3 = 0
	}
	ledger := RouteSeedLedger{UnderlyingJob: v, SeedBlindPrompt: v2, CandidateSeeds: v4, MinAlternatives: v3}
	v5, err := jsonx.Parse(jsonx.Encode(ledger))
	if err != nil {
		v5 = jsonx.Value{}
	}
	return v5
}
