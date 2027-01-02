package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type Seed struct {
	Seed   string `json:"seed,required"`
	Kind   string `json:"kind,required"`
	Pinned bool   `json:"pinned,required"`
}

type SeedAnalysis struct {
	Seeds            []Seed `json:"seeds,required"`
	DeAnchorRequired bool   `json:"de_anchor_required,required"`
	SeedBlindPrompt  string `json:"seed_blind_prompt,required"`
}

func hasUnpinnedLink(analysis SeedAnalysis) bool {
	if !analysis.DeAnchorRequired {
		return false
	}
	for _, item := range analysis.Seeds {
		if !item.Pinned && (item.Kind == "url" || item.Kind == "repo") {
			return true
		}
	}
	return false
}

func seedNormalize(text string) string {
	return strings.Join(rt.Fields(text), " ")
}

func sanitizeSeed(raw string) string {
	var clean strings.Builder
	for c := range rt.Chars(raw) {
		if c <= 31 || c == 96 || c >= 127 && c <= 159 {
			clean.WriteString(" ")
		} else {
			clean.WriteRune(rune(c))
		}
	}
	var result strings.Builder
	count := 0
	for c := range rt.Chars(seedNormalize(clean.String())) {
		if count == 120 {
			break
		}
		result.WriteRune(rune(c))
		count++
	}
	return rt.Replace(rt.Replace(result.String(), "<", "&lt;"), ">", "&gt;")
}

func seedDefect(rules rt.Map[string, Pattern], text string) bool {
	return matches(rules, "fix", text) && !matches(rules, "fix_whole_system", text) || !matches(rules, "build_lead", text) && matches(rules, "defect", text)
}

func isDefectFix(text string) bool {
	return seedDefect(quotaRules(), text)
}

type SeedMention struct {
	Start int
	End   int
	Cut   int
	Stop  int
	Name  string
	Kind  string
}

func seedRepository(raw string) *rt.Tuple2[string, string] {
	path := rt.Split(rt.Split(raw, "?")[0], "#")[0]
	lower := rt.AsciiLower(path)
	var i int
	if strings.HasPrefix(lower, "https://") {
		i = 8
	} else if strings.HasPrefix(lower, "http://") {
		i = 7
	} else {
		i = 0
	}
	if strings.HasPrefix(lower[i:len(lower)], "www.") {
		i += 4
	}
	if !strings.HasPrefix(lower[i:len(lower)], "github.com/") {
		return nil
	}
	i += 11
	parts := rt.Split(path[i:len(path)], "/")
	if len(parts) < 2 || parts[0] == "" {
		return nil
	}
	reserved := []string{"about", "apps", "collections", "customer-stories", "enterprise", "explore", "features", "login", "marketplace", "orgs", "pricing", "search", "security", "settings", "sponsors", "topics", "trending", "users"}
	if slices.Contains(reserved, rt.AsciiLower(parts[0])) {
		return nil
	}
	for _, c := range []byte(parts[0]) {
		if !rt.IsASCIIAlnum(c) && c != 45 {
			return nil
		}
	}
	repo := parts[1]
	if strings.HasSuffix(repo, ".git") {
		repo = repo[:len(repo)-4]
	}
	if repo == "" || repo == "." || repo == ".." {
		return nil
	}
	for _, c2 := range []byte(repo) {
		if !rt.IsASCIIAlnum(c2) && c2 != 45 && c2 != 95 && c2 != 46 {
			return nil
		}
	}
	sub := mdTrim(path[i+len(parts[0])+1+len(parts[1]):len(path)], "/")
	return new(rt.Tuple2[string, string]{A: parts[0] + "/" + repo, B: sub})
}

func seedLinks(rules rt.Map[string, Pattern], text string, defect bool) []SeedMention {
	var links []SeedMention
	work := compileRule("(?i)^(?:pull|issues|discussions|actions/runs)/\\d+\\b")
	for _, hit := range captures(rules, "link", text) {
		if hit.Start > 0 {
			prev := rt.DecodeChar(text, rt.FloorCharBoundary(text, hit.Start-1)).C
			if rt.IsAlphanumeric(prev) || prev == 46 || prev == 45 || prev == 47 || prev == 64 {
				continue
			}
		}
		raw := gapTrimEnd(hit.Groups[0], ".,;:!?]")
		if matches(rules, "loopback", raw) {
			continue
		}
		name := sanitizeSeed(raw)
		kind := "url"
		if found := seedRepository(raw); found != nil {
			if findRule(work, found.B, 0) != nil || defect && strings.HasPrefix(found.B, "blob/") {
				continue
			}
			kind = "repo"
			name = found.A
		}
		end := hit.Start + len(raw)
		links = append(links, SeedMention{Start: hit.Start, End: end, Cut: hit.Start, Stop: end, Name: name, Kind: kind})
	}
	return links
}

// Fill every byte of each URL, preserving offsets for subsequent masking.
func seedBlank(text string, links []SeedMention, filler string) string {
	var result strings.Builder
	pos := 0
	for _, link := range links {
		result.WriteString(text[pos:link.Start])
		end := link.End
		for i := link.Start; i < end; i++ {
			result.WriteString(filler)
		}
		pos = link.End
	}
	result.WriteString(text[pos:len(text)])
	return result.String()
}

func stripReferenceLinks(text string) string {
	return stripReferenceLinksWithRules(quotaRules(), text)
}

func stripReferenceLinksWithRules(rules rt.Map[string, Pattern], text string) string {
	return seedBlank(text, seedLinks(rules, text, seedDefect(rules, text)), " ")
}

func seedProduct(name string, strict bool) bool {
	if len(name) < 2 {
		return false
	}
	skip := []string{"", "a", "an", "the", "and", "or"}
	ordinary := []string{"a", "above", "always", "an", "any", "before", "below", "bug", "current", "each", "every", "existing", "expected", "for", "how", "i", "if", "in", "it", "its", "link", "mine", "my", "normal", "old", "on", "other", "our", "ours", "previous", "real", "so", "something", "that", "the", "their", "there", "there's", "these", "they", "this", "those", "to", "usual", "we", "what", "when", "with", "you", "your", "yours"}
	found := false
	for _, word := range rt.Split(rt.Replace(name, ",", " "), " ") {
		lower := rt.AsciiLower(word)
		if slices.Contains(skip, lower) {
			continue
		}
		if !found && slices.Contains(ordinary, lower) {
			return false
		}
		found = true
		if !strict {
			return true
		}
		for c := range rt.Chars(word) {
			if rt.UpperChar(c) != c {
				return true
			}
		}
	}
	return false
}

func seedExamples(prose string) []SeedMention {
	// Match introducers case-insensitively, then preserve case when checking for proper nouns.
	prefixes := []string{`(?i)(\b(?:for\s+example|e\.g\.|such\s+as),?\s+)`, `(?i)(\blooks\s+like\s+)`, `(?i)(\b(?:similar\s+to|inspired\s+by|modell?ed\s+(?:on|after)|along\s+the\s+lines\s+of|something\s+like|kind\s+of\s+like|look\s+like|to\s+the\s+standard\s+of)\s+)`, `(?i)\b(?:app|tool|ui|agent|system|bot|platform|workflow|service|site|website|library|framework|model|ai|interface|dashboard|editor|canvas|experience)\s+(like\s+)`, `(?i)\b(?:rebuild|redesign)\b[^.!?]{0,40}(\bto\s+match\s+)`, "(?i)(\\busing\\s+)"}
	anyValue := `[A-Za-z0-9][\w+/-]*(?:\.[\w+/-]+)*`
	capValue := `[A-Z][\w+/-]*(?:\.[\w+/-]+)*`
	run := capValue + "(?: +" + capValue + ")*"
	caps := run + "(?:(?: *, *" + run + ")* *,? +(?:and|or) +" + run + ")?"
	art := "(?:[Aa][Nn]?|[Tt][Hh][Ee])"
	suffix := art + " +" + anyValue + " +(?:[Aa][Pp][Pp]|[Uu][Ii]|[Tt][Oo][Oo][Ll]|[Bb][Oo][Tt]|[Ss][Ii][Tt][Ee])\\b"
	strict := suffix + "|(?:" + art + " +)?" + caps
	proper := compileRule("^(" + strict + ")")
	loose := compileRule("^(" + strict + "|" + anyValue + "(?: +or +" + anyValue + ")*)")
	using := compileRule("(?i)^(" + anyValue + "(?: +" + anyValue + ")?) +as +(?:an? +)?(?:reference|example|starting +point)\\b")
	negated := compileRule(`(?i)(?:\bnot|n't|n\u{2019}t|\bdont|\bnever|\bavoid)(?:\s+\w+){0,3}\s*$`)
	var result []SeedMention
	for i := range len(prefixes) {
		prefixValue := compileRule(prefixes[i])
		at := 0
		for at < len(prose) {
			found := findRule(prefixValue, prose, at)
			if found == nil {
				break
			}
			at = found.End
			tail := prose[at:len(prose)]
			var found2 *Hit
			if i == 5 {
				found2 = findRule(using, tail, 0)
			} else if i == 2 || i == 3 {
				found2 = findRule(loose, tail, 0)
			} else {
				found2 = findRule(proper, tail, 0)
			}
			if found2 == nil {
				continue
			}
			name := found2.Groups[1]
			cut := found.Offsets[1]
			at += found2.End
			if !seedProduct(name, i < 2) || findRule(negated, prose[:cut], 0) != nil {
				continue
			}
			result = append(result, SeedMention{Start: found.End, End: found.End + len(name), Cut: cut, Stop: at, Name: sanitizeSeed(name), Kind: "example"})
		}
	}
	return result
}

func seedSentenceEnd(text string, i int) bool {
	b := text[i]
	if b == 59 || b == 33 || b == 63 {
		return true
	}
	if b != 46 || i+1 < len(text) && text[i+1] != 32 {
		return false
	}
	return !(strings.HasSuffix(text[:i], "e.g") || strings.HasSuffix(text[:i], "i.e"))
}

func seedMentions(rules rt.Map[string, Pattern], text, prose string, links []SeedMention, defect bool) []SeedMention {
	anchors := quotaAnchorCount(rules, seedBlank(text, links, " "))
	if defect && anchors > 0 && findRule(compileRule("(?i)\\b(?:build|rebuild|create|make|design|implement)\\b"), text, 0) == nil {
		return []SeedMention{}
	}
	result := seedExamples(prose)
	if defect && len(result) == 0 {
		return result
	}
	for _, link := range links {
		connectors := captures(rules, "connector", text[:link.Start])
		if len(connectors) == 0 && (link.Kind != "repo" || anchors > 0) {
			continue
		}
		item := link
		if !(len(connectors) == 0) {
			item.Cut = connectors[0].Start
		}
		result = append(result, item)
	}
	return result
}

func seedRemove(text string, cuts *[]SeedMention) string {
	slices.SortStableFunc(*cuts, func(a SeedMention, b SeedMention) int {
		if a.Cut < b.Cut {
			return -1
		}
		if a.Cut > b.Cut {
			return 1
		}
		return 0
	})
	var result strings.Builder
	pos := 0
	for _, span := range *cuts {
		if pos < span.Cut {
			result.WriteString(text[pos:span.Cut])
			result.WriteString(" ")
		}
		if span.Stop > pos {
			pos = span.Stop
		}
	}
	result.WriteString(text[pos:len(text)])
	clean := seedNormalize(result.String())
	marks := []string{".", ",", ";", ":", "!", "?", ")"}
	for _, mark := range marks {
		clean = rt.Replace(clean, " "+mark, mark)
	}
	return mdTrim(rt.Replace(clean, "()", ""), " ,;-")
}

func analyzeSeeds(prompt string) SeedAnalysis {
	return analyzeSeedsWithRules(quotaRules(), prompt)
}

func analyzeSeedsWithRules(rules rt.Map[string, Pattern], prompt string) SeedAnalysis {
	text := seedNormalize(prompt)
	defect := seedDefect(rules, text)
	links := seedLinks(rules, text, defect)
	prose := seedBlank(text, links, "\x01")
	mentions := seedMentions(rules, text, prose, links, defect)
	var seeds []Seed
	var known rt.Map[string, int]
	for _, item := range mentions {
		start := item.Start
		end := item.End
		for start > 0 && !seedSentenceEnd(prose, start-1) {
			start--
		}
		for end < len(prose) && !seedSentenceEnd(prose, end) {
			end++
		}
		pinned := matches(rules, "pin", prose[start:end])
		key := rt.AsciiLower(item.Name)
		v, v2 := known.Get(key)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			if pinned {
				seeds[result.Value].Pinned = true
			}
		} else {
			known.Insert(key, len(seeds))
			seeds = append(seeds, Seed{Seed: item.Name, Kind: item.Kind, Pinned: pinned})
		}
	}
	var cuts []SeedMention
	if !quotaMinimal(rules, text) {
		for _, item2 := range mentions {
			idx, ok := known.Get(rt.AsciiLower(item2.Name))
			if !ok {
				continue
			}
			if !seeds[idx].Pinned {
				cuts = append(cuts, item2)
			}
		}
	}
	required := !(len(cuts) == 0)
	var blind string
	if required {
		blind = seedRemove(text, &cuts)
	} else {
		blind = text
	}
	return SeedAnalysis{Seeds: seeds, DeAnchorRequired: required, SeedBlindPrompt: blind}
}

// Compare literal characters rather than compiling user input into an expression.
func seedMaskQuote(text, quote string) string {
	var needle []uint32
	for c := range rt.Chars(quote) {
		needle = append(needle, rt.LowerChar(c))
	}
	if len(needle) < 3 {
		return text
	}
	left := wordChar(needle[0])
	right := wordChar(needle[len(needle)-1])
	var masked strings.Builder
	pos := 0
	previous := false
	for pos < len(text) {
		first := rt.DecodeChar(text, pos)
		if !(left && previous) && rt.LowerChar(first.C) == needle[0] {
			end := pos
			found := false
			for _, expected := range needle {
				if end == len(text) {
					found = true
					break
				}
				next := rt.DecodeChar(text, end)
				if rt.LowerChar(next.C) != expected {
					found = true
					break
				}
				end += next.Len
			}
			if !found && !(right && end < len(text) && wordChar(rt.DecodeChar(text, end).C)) {
				masked.WriteString("[SEED-MASKED]")
				pos = end
				previous = right
				continue
			}
		}
		masked.WriteRune(rune(first.C))
		previous = wordChar(first.C)
		pos += first.Len
	}
	return masked.String()
}

func maskSeeds(prompt string, quotes []string) string {
	rules := quotaRules()
	masked := analyzeSeedsWithRules(rules, prompt).SeedBlindPrompt
	if len(quotes) == 0 || quotaMinimal(rules, masked) {
		return masked
	}
	for _, quote := range quotes {
		masked = seedMaskQuote(masked, seedNormalize(quote))
	}
	return masked
}
