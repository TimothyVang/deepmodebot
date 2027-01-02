package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RhFrontier struct {
	Pending  []RhDocument
	Visited  rt.Set[string]
	Terms    []string
	Patterns []rt.Tuple2[string, Pattern]
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RhFrontier) SetDefaults() {
	v.Patterns = netGuardPatterns()
}

func rhSeed(frontier *RhFrontier, hit jsonx.Value) {
	candidates := []string{loopTrim(hit, "url"), loopTrim(hit, "id")}
	for _, url := range visualStrings(hit, "code_urls") {
		candidates = append(candidates, url)
	}
	for _, url2 := range candidates {
		found := rhDocument(url2)
		if found == nil {
			continue
		}
		doc := *found
		frontier.Pending = append(frontier.Pending, doc)
		break
	}
}

func rhFollow(frontier *RhFrontier, doc RhDocument, body RhBody, raw string) {
	if doc.Depth >= 2 {
		return
	}
	links := slices.Clone(body.Links)
	if doc.Kind != "abstract" {
		var source string
		if doc.Kind == "article_html" {
			source = raw
		} else {
			source = body.Text
		}
		var rules rt.Map[string, Pattern]
		rules.Insert("cite", compileRule(`https://(?:arxiv\.org/(?:abs|html)|github\.com)/[^\s\]\)<>\"']+`))
		for _, hit := range captures(rules, "cite", source) {
			links = append(links, gapTrimEnd(hit.Groups[0], ".,;:/"))
			if len(links) >= 64 {
				break
			}
		}
	}
	for _, url := range links {
		found := rhDocument(url)
		if found == nil {
			continue
		}
		child := *found
		if frontier.Visited.Has(child.URL) {
			continue
		}
		child.Parent = doc.URL
		child.Depth = doc.Depth + 1
		frontier.Pending = append(frontier.Pending, child)
		break
	}
}

func rhNextDocument(frontier *RhFrontier) *RhDocument {
	for !(len(frontier.Pending) == 0) {
		doc, ok := rt.Pop(&frontier.Pending)
		if !ok {
			break
		}
		if frontier.Visited.Insert(doc.URL) {
			return new(doc)
		}
	}
	return nil
}

func rhConsume(reading *RhReading, frontier *RhFrontier, doc RhDocument, raw string) {
	found := rhDecodeDocument(doc, raw)
	if found == nil {
		reading.Unavailable++
		return
	}
	body := *found
	if !(len(netGuardScan(body.Text, frontier.Patterns)) == 0) || doc.Kind == "article_html" && !(len(netGuardScan(raw, frontier.Patterns)) == 0) {
		reading.Quarantined++
		return
	}
	found2 := rhPassages(doc, body.Text, frontier.Terms)
	if found2 == nil {
		reading.Unrelated++
		return
	}
	row := *found2
	reading.Evidence = append(reading.Evidence, row)
	rhFollow(frontier, doc, body, raw)
}

func rhInvestigate(h *Host, report jsonx.Value) LoopInvestigation {
	research := LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}}
	seeds := loopPublicSources(&research, report)
	frontier := RhFrontier{Terms: rhQueryTerms(rhWords(boardDisplay(report, "query", ""))), Patterns: netGuardPatterns()}
	if len(frontier.Terms) == 0 {
		return research
	}
	for _, hit := range seeds {
		rhSeed(&frontier, hit)
	}
	slices.Reverse(frontier.Pending)
	start := h.Clock.Now()
	reading := RhReading{Judgment: "insufficient"}
	for reading.Attempted < 8 && h.Clock.Now()-start < 15000000000 {
		found := rhNextDocument(&frontier)
		if found == nil {
			break
		}
		doc := *found
		reading.Attempted++
		status, raw, err := netGet(h, doc.Endpoint, 1048576, 3000)
		if err != nil {
			reading.Unavailable++
			continue
		}
		if status != 200 {
			reading.Unavailable++
			continue
		}
		rhConsume(&reading, &frontier, doc, raw)
	}
	reading.Judgment = rhJudgment(reading.Evidence)
	research.Reading = reading
	return research
}
