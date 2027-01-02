package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func gapSlug(text string) bool {
	return findRule(compileRule("^[a-z0-9]+(?:-[a-z0-9]+)*$"), text, 0) != nil
}

func gapTrivialProbe(text string) bool {
	return findRule(compileRule("(?i)^(?:ok|yes|checked|done|none|n/a|na|verified|looks\\s+good|true)\\.?$"), text, 0) != nil
}

func gapUniversalClaim(text string) bool {
	return findRule(compileRule(`(?i)(?:^|[^A-Za-z0-9_])(?:100%|always\s+works|never\s+fails|zero\s+(?:bugs|errors|failures|gaps)|completely\s+bug[- ]free|supports?\s+all|handles?\s+every|guaranteed\s+to)(?:$|[^A-Za-z0-9_])`), text, 0) != nil
}

func gapAdversarialSignal(text string) bool {
	return findRule(compileRule(`(?i)\b(?:issues?|bugs?|changelog|breaking|cve|advisor(?:y|ies)|source|code|line|repro|cmd:|test|benchmark|edge|limit|timeout|race|contradict|mismatch|falsif|counterexample|fail|regression|retract\w*|errat\w*|corrigendum|replicat\w*|sample\s+size|p-value|confound\w*|preprint|peer[- ]review\w*|methodolog\w*|ablation|meta[- ]analys\w*|rct|randomiz\w*|conflict|cohort|bias|generaliz\w*|effect\s+size|terminated|withdrawn|counterfactual\w*|lexical|overlap\w*|ssrf|injection\w*|fail-open|bypass\w*|deadlock\w*|drift\w*)\b`), text, 0) != nil
}

func gapSpace(text string) bool {
	for c := range rt.Chars(text) {
		if rt.IsSpace(c) {
			return true
		}
	}
	return false
}

func gapDigits(text string) bool {
	return !(text == "") && rgDigits(text)
}

func gapClassifyStructuredReceipt(raw string) *string {
	at, ok := rt.Find(raw, ":")
	if !ok {
		return nil
	}
	body := rt.Trim(raw[at+1 : len(raw)])
	if body == "" || gapSpace(body) {
		return nil
	}
	subject := rt.AsciiLower(raw[:at])
	return gapClassifyBySubject(body, subject)
}

func gapClassifyBySubject(body, subject string) *string {
	switch subject {
	case "doi":
		if strings.HasPrefix(body, "10.") && strings.Contains(body, "/") {
			return new("doi")
		}
	case "pmid":
		if gapDigits(body) {
			return new("pubmed")
		}
	case "pmcid":
		if strings.HasPrefix(body, "PMC") && len(body) > 3 {
			return new("pubmed")
		}
	case "arxiv":
		if len(body) >= 6 {
			return new("arxiv")
		}
	case "nct":
		if strings.HasPrefix(body, "NCT") && len(body) >= 7 {
			return new("clinical-trial")
		}
	case "ror":
		if len(body) >= 6 {
			return new("ror")
		}
	case "cve":
		if strings.HasPrefix(rt.AsciiUpper(body), "CVE-") {
			return new("advisory")
		}
	case "ghsa":
		if strings.HasPrefix(rt.AsciiUpper(body), "GHSA-") {
			return new("advisory")
		}
	case "rfc":
		if gapDigits(body) {
			return new("rfc")
		}
	default:
	}
	return nil
}

// Parse from the right to preserve drive letters and optional column numbers.
func gapSplitReceiptPathAndSpan(raw string) (string, string, string) {
	whole := rt.Trim(raw)
	at, ok := rt.FindLast(raw, ":")
	if !ok {
		return whole, "", ""
	}
	if at <= 1 {
		return whole, "", ""
	}
	head := raw[:at]
	tail := rt.Trim(raw[at+1 : len(raw)])
	v, v2 := rt.Find(tail, "-")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		first := tail[:result.Value]
		last := tail[result.Value+1 : len(tail)]
		if gapDigits(first) && gapDigits(last) {
			return rt.Trim(head), first, last
		}
		return whole, "", ""
	}
	if !gapDigits(tail) {
		return whole, "", ""
	}
	v3, v4 := rt.FindLast(head, ":")
	if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
		line := head[result2.Value+1 : len(head)]
		if result2.Value > 1 && gapDigits(line) {
			return rt.Trim(head[:result2.Value]), line, line
		}
	}
	return rt.Trim(head), tail, tail
}

func gapSplitReceiptPathAndLine(raw string) (string, string) {
	path, start, _ := gapSplitReceiptPathAndSpan(raw)
	return path, start
}

func gapVersioned(raw string) *bool {
	colon, ok := rt.Find(raw, ":")
	if !ok {
		return nil
	}
	if strings.HasPrefix(raw, "/") {
		return nil
	}
	left := raw[:colon]
	at, ok2 := rt.Find(left, "@")
	if !ok2 {
		return nil
	}
	return new(!(rt.Trim(left[:at]) == "") && !(rt.Trim(left[at+1:len(left)]) == "") && !(rt.Trim(raw[colon+1:len(raw)]) == ""))
}

func gapReadLines(h *Host, path string) *[]string {
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return nil
	}
	return new(rt.Lines(rt.Lossy(bytesValue)))
}

func gapVerifyLocalFileSpan(h *Host, path string, part, raw string, span rt.Tuple2[string, string]) error {
	start, end := span.A, span.B
	if !f2pRegular(h, path) {
		return UsageError{Message: "receipt line spec `" + start + "` is attached to a directory, not a file: " + part}
	}
	first, err := rt.ParseCount(start)
	if err != nil {
		return UsageError{Message: "unparseable receipt line spec in " + raw}
	}
	last, err := rt.ParseCount(end)
	if err != nil {
		return UsageError{Message: "unparseable receipt line spec in " + raw}
	}
	if first == 0 {
		return UsageError{Message: "receipt start line must be >= 1 in " + part}
	}
	if last < first {
		return UsageError{Message: "receipt line range " + strconv.Itoa(first) + "-" + strconv.Itoa(last) + " is inverted in " + part}
	}
	found := gapReadLines(h, path)
	if found == nil {
		found = new([]string{})
	}
	total := len(*found)
	if last > total {
		return UsageError{Message: "receipt line " + strconv.Itoa(last) + " out of range (1.." + strconv.Itoa(total) + ") in " + part}
	}
	return nil
}

func gapReceiptTarget(h *Host, root, part string) *string {
	safe, err := realPath(h, root)
	if err != nil {
		return nil
	}
	path, err := realPath(h, nativeJoin(safe, part))
	if err != nil {
		return nil
	}
	v, _ := inside(h, path, safe)
	if !v {
		return nil
	}
	return new(path)
}

func gapVerifyLocalOrExternalReceipt(h *Host, receipt, root string) (string, error) {
	r := rt.Trim(receipt)
	if r == "" {
		return "", UsageError{Message: "empty receipt"}
	}
	if found := gapClassifyStructuredReceipt(r); found != nil {
		return *found, nil
	}
	for _, prefixValue := range []string{"https://", "http://"} {
		if strings.HasPrefix(r, prefixValue) {
			host := r[len(prefixValue):len(r)]
			if !gapSpace(host) && (strings.Contains(host, ".") || strings.HasPrefix(host, "localhost")) {
				return "url", nil
			}
			return "", UsageError{Message: "malformed URL receipt: " + receipt}
		}
	}
	if strings.HasPrefix(r, "cmd:") && len(r) > 6 {
		return "command", nil
	}
	for _, prefixValue2 := range []string{"scan:", "missing:"} {
		if strings.HasPrefix(r, prefixValue2) && !(rt.Trim(r[len(prefixValue2):len(r)]) == "") {
			return "scan-state", nil
		}
	}
	versioned := gapVersioned(r)
	if rt.Equal(versioned, new(true)) {
		return "versioned-source", nil
	}
	part, start, end := gapSplitReceiptPathAndSpan(r)
	target := gapReceiptTarget(h, root, part)
	ok := target == nil
	if !ok {
		v, _ := h.Fs.Exists(rt.Or(target, ""))
		ok = !v
	}
	if ok {
		if rt.Equal(versioned, new(false)) {
			return "", UsageError{Message: "malformed versioned-source receipt " + simDebug(r) + " (expected non-empty repo@ref:path)"}
		}
		if target == nil {
			return "", UsageError{Message: "receipt path escapes root: " + receipt}
		}
		return "", UsageError{Message: "receipt path does not exist on disk: " + part}
	}
	if !(start == "") {
		if err := gapVerifyLocalFileSpan(h, rt.Or(target, ""), part, receipt, rt.Tuple2[string, string]{A: start, B: end}); err != nil {
			return "", err
		}
	}
	return "local-file", nil
}

func gapReceiptWindowText(h *Host, receipt, root string) *string {
	part, start, end := gapSplitReceiptPathAndSpan(rt.Trim(receipt))
	found := gapReceiptTarget(h, root, part)
	if found == nil {
		return nil
	}
	path := *found
	if !f2pRegular(h, path) {
		return nil
	}
	found2 := gapReadLines(h, path)
	if found2 == nil {
		return nil
	}
	lines := *found2
	first, _ := rt.ParseCount(start)
	last, _ := rt.ParseCount(end)
	lo := 0
	hi := min(gapSupportHeadLines, len(lines))
	if first > 0 && last >= first {
		if first > gapSupportContextLines {
			lo = first - gapSupportContextLines - 1
		}
		hi = min(len(lines), min(last, math.MaxInt-gapSupportContextLines)+gapSupportContextLines)
	}
	if lo >= hi {
		return new("")
	}
	return new(strings.Join(slices.Clone(lines[lo:hi]), "\n"))
}

func gapChars(text string) int {
	n := 0
	for range rt.Chars(text) {
		n++
	}
	return n
}

func gapNumeric(text string) bool {
	dot, ok := rt.Find(text, ".")
	if !ok {
		return gapDigits(text)
	}
	return gapDigits(text[:dot]) && gapDigits(text[dot+1:len(text)])
}

func gapStopSet() rt.Set[string] {
	var words rt.Set[string]
	for _, w := range gapStopwords() {
		words.Insert(w)
	}
	return words
}

func gapSignificant(w string, stop rt.Set[string], short []string) bool {
	return !stop.Has(w) && !rgDigits(w) && (gapChars(w) >= 3 || slices.Contains(short, w))
}

func gapCamelComponents(word string) []string {
	var out []string
	i := 0
	start := 0
	previousUpper := false
	previousLowerOrDigit := false
	for i < len(word) {
		ch := rt.DecodeChar(word, i)
		upper := rt.LowerChar(ch.C) != ch.C
		if i > start && upper {
			nextLower := false
			if i+ch.Len < len(word) {
				next := rt.DecodeChar(word, i+ch.Len).C
				nextLower = rt.UpperChar(next) != next
			}
			if previousLowerOrDigit || previousUpper && nextLower {
				out = append(out, httpCatalogLower(word[start:i]))
				start = i
			}
		}
		previousUpper = upper
		previousLowerOrDigit = rt.UpperChar(ch.C) != ch.C || ch.C >= 48 && ch.C <= 57
		i += ch.Len
	}
	if start < len(word) {
		out = append(out, httpCatalogLower(word[start:len(word)]))
	}
	return out
}

func gapRawWords(text string) []string {
	var out []string
	i := 0
	start := 0
	for i < len(text) {
		ch := rt.DecodeChar(text, i)
		if !wordChar(ch.C) && ch.C != 45 && ch.C != 46 {
			if i > start {
				word := mdTrim(text[start:i], "_.-")
				if !(word == "") {
					out = append(out, word)
				}
			}
			start = i + ch.Len
		}
		i += ch.Len
	}
	if start < len(text) {
		tail := mdTrim(text[start:len(text)], "_.-")
		if !(tail == "") {
			out = append(out, tail)
		}
	}
	return out
}

type GapLex struct {
	Seq     []string
	Terms   rt.Set[string]
	Numbers rt.Set[string]
}

func gapLexPiece(piece string, stop rt.Set[string], short []string, p *GapLex) {
	var components []string
	for _, part := range rt.Split(rt.Replace(piece, "-", "_"), "_") {
		for _, comp := range gapCamelComponents(part) {
			components = append(components, comp)
		}
	}
	if len(components) > 1 {
		whole := httpCatalogLower(piece)
		if gapSignificant(whole, stop, short) {
			p.Terms.Insert(whole)
		}
	}
	for _, comp := range components {
		if gapNumeric(comp) {
			p.Numbers.Insert(comp)
		} else if gapSignificant(comp, stop, short) {
			p.Terms.Insert(comp)
			p.Seq = append(p.Seq, comp)
		}
	}
}

func gapLexProfile(text string, stop rt.Set[string], short []string) GapLex {
	p := GapLex{}
	for _, word := range gapRawWords(text) {
		if gapNumeric(word) {
			p.Numbers.Insert(word)
			continue
		}
		for _, piece := range rt.Split(word, ".") {
			if piece == "" {
				continue
			}
			if gapNumeric(piece) {
				p.Numbers.Insert(piece)
				continue
			}
			gapLexPiece(piece, stop, short, &p)
		}
	}
	return p
}

func gapWordSet(text string) rt.Set[string] {
	var words rt.Set[string]
	stop := gapStopSet()
	short := gapShortTechTokens()
	for _, raw := range gapRawWords(text) {
		w := httpCatalogLower(raw)
		if gapSignificant(w, stop, short) && !gapNumeric(w) {
			words.Insert(w)
		}
	}
	return words
}

func gapCoverageTokens(text string) rt.Set[string] {
	var out rt.Set[string]
	for _, word := range gapRawWords(text) {
		out.Insert(httpCatalogLower(word))
		for _, piece := range rt.Split(word, ".") {
			if piece == "" {
				continue
			}
			out.Insert(httpCatalogLower(piece))
			for _, part := range rt.Split(rt.Replace(piece, "-", "_"), "_") {
				if part == "" {
					continue
				}
				out.Insert(httpCatalogLower(part))
				for _, comp := range gapCamelComponents(part) {
					out.Insert(comp)
				}
			}
		}
	}
	return out
}

func gapPhraseSet(seq []string) rt.Set[string] {
	var phrases rt.Set[string]
	end := len(seq)
	for i := 1; i < end; i++ {
		phrases.Insert(seq[i-1] + " " + seq[i])
		if i > 1 {
			phrases.Insert(seq[i-2] + " " + seq[i-1] + " " + seq[i])
		}
	}
	return phrases
}

func gapOverlap(a, b rt.Set[string]) int {
	count := 0
	for _, w := range a.Items() {
		if b.Has(w) {
			count++
		}
	}
	return count
}

func gapRecall(a, b rt.Set[string]) float64 {
	if a.Len() == 0 {
		return 0.0
	}
	return float64(gapOverlap(a, b)) / float64(a.Len())
}

func gapJaccard(a, b rt.Set[string]) float64 {
	common := gapOverlap(a, b)
	total := a.Len() + b.Len() - common
	if total == 0 {
		return 0.0
	}
	return float64(common) / float64(total)
}

func gapRound4(x float64) float64 {
	return math.Round(x*10000.0) / 10000.0
}

func gapScoreClaimSupport(claim, sourceText string) ClaimSupport {
	stop := gapStopSet()
	short := gapShortTechTokens()
	c := gapLexProfile(claim, stop, short)
	s := gapLexProfile(sourceText, stop, short)
	matchedTerms := gapOverlap(c.Terms, s.Terms)
	totalTerms := c.Terms.Len()
	var terms float64
	if totalTerms == 0 {
		terms = 0.0
	} else {
		terms = float64(matchedTerms) / float64(totalTerms)
	}
	phrases := gapPhraseSet(c.Seq)
	var phrase float64
	if phrases.Len() == 0 {
		phrase = terms
	} else {
		phrase = gapRecall(phrases, gapPhraseSet(s.Seq))
	}
	var numericScore *float64
	weighted := 0.50*phrase + 0.50*terms
	if c.Numbers.Len() > 0 {
		numbers := gapRecall(c.Numbers, s.Numbers)
		numericScore = new(gapRound4(numbers))
		weighted = 0.40*phrase + 0.35*terms + 0.25*numbers
	}
	var score float64
	if matchedTerms == 0 {
		score = 0.0
	} else {
		score = gapRound4(weighted)
	}
	var band string
	if score >= gapHighSupportFloor {
		band = "high"
	} else if score >= gapMediumSupportFloor {
		band = "medium"
	} else {
		band = "low"
	}
	return ClaimSupport{
		Score:        score,
		Band:         band,
		PhraseScore:  gapRound4(phrase),
		TermScore:    gapRound4(terms),
		NumericScore: numericScore,
		MatchedTerms: matchedTerms,
		TotalTerms:   totalTerms,
	}
}

func gapLocalClaimSupport(h *Host, claim ResearchClaim, receiptKind, root string) *rt.Tuple2[ClaimSupport, int] {
	if receiptKind != "local-file" {
		return nil
	}
	found := gapReceiptWindowText(h, claim.PrimaryReceipt, root)
	if found == nil {
		return nil
	}
	window := *found
	return new(rt.Tuple2[ClaimSupport, int]{A: gapScoreClaimSupport(claim.Claim, window), B: gapChars(rt.Trim(window))})
}

type GapEntityPatterns struct {
	Identifier Pattern
	Repository Pattern
	Compound   Pattern
	Stop       rt.Set[string]
	Prefixes   []string
	Leads      []string
	Acronyms   []string
}

func gapHasLetter(raw string) bool {
	for _, c := range []byte(raw) {
		if suppressionAlpha(c) {
			return true
		}
	}
	return false
}

func gapScopeCompound(token, lower string, rules GapEntityPatterns) bool {
	if strings.Contains(token, "_") {
		return true
	}
	parts := rt.Split(lower, "-")
	last := parts[len(parts)-1]
	if strings.HasSuffix(last, "ed") || strings.HasSuffix(last, "ing") || ciIn([]string{"only", "first", "aware", "free", "safe", "level", "scale", "wide", "ready"}, last) {
		return false
	}
	for _, p := range parts {
		if rules.Stop.Has(p) || len(p) == 1 && suppressionAlpha(p[0]) {
			return false
		}
	}
	return !slices.Contains(rules.Prefixes, parts[0])
}

func gapScopeMixed(token string) bool {
	upper := false
	alpha := false
	digit := false
	count := 0
	for ch := range rt.Chars(token) {
		count++
		if ch == 46 || ch == 43 || ch == 35 {
			continue
		}
		if !rt.IsAlphanumeric(ch) {
			return false
		}
		if ch >= 48 && ch <= 57 {
			digit = true
		} else {
			alpha = true
		}
		if rt.LowerChar(ch) != ch {
			upper = true
		}
	}
	return count >= 2 && (upper || alpha && digit)
}

func gapScopeCandidate(token string, rules GapEntityPatterns) bool {
	if findRule(rules.Identifier, token, 0) != nil {
		return true
	}
	if found := findRule(rules.Repository, token, 0); found != nil {
		for i := 1; i < 3; i++ {
			if !gapHasLetter(found.Groups[i]) || rules.Stop.Has(httpCatalogLower(found.Groups[i])) {
				return false
			}
		}
		return true
	}
	lower := httpCatalogLower(token)
	if findRule(rules.Compound, token, 0) != nil {
		return gapScopeCompound(token, lower, rules)
	}
	if strings.HasPrefix(lower, "v") && gapDigits(lower[1:len(lower)]) {
		return false
	}
	var stem string
	if strings.HasSuffix(lower, "s") {
		stem = lower[:len(lower)-1]
	} else {
		stem = lower
	}
	if rules.Stop.Has(lower) || slices.Contains(rules.Leads, lower) || slices.Contains(rules.Acronyms, lower) || slices.Contains(rules.Acronyms, stem) {
		return false
	}
	return gapScopeMixed(token)
}

func gapScopeTrim(raw string) string {
	marks := "\"'`()[]{}<>,;:!?.*“”‘’"
	start := 0
	end := len(raw)
	for start < end {
		next := start + rt.DecodeChar(raw, start).Len
		if !strings.Contains(marks, raw[start:next]) {
			break
		}
		start = next
	}
	for end > start {
		prev := rt.FloorCharBoundary(raw, end-1)
		if !strings.Contains(marks, raw[prev:end]) {
			break
		}
		end = prev
	}
	token := raw[start:end]
	if strings.HasSuffix(token, "'s") {
		return token[:len(token)-2]
	}
	if strings.HasSuffix(token, "’s") {
		return token[:len(token)-4]
	}
	return token
}

func gapScopeRepo(token string, at int) string {
	var parts []string
	tail := token[at+11 : len(token)]
	for _, part := range rt.Split(tail, "/") {
		if !(part == "") {
			parts = append(parts, part)
		}
		if len(parts) == 2 {
			break
		}
	}
	if len(parts) == 2 {
		repo := parts[1]
		for strings.HasSuffix(repo, ".git") {
			repo = repo[:len(repo)-4]
		}
		return parts[0] + "/" + repo
	}
	return ""
}

func gapExtractScopeEntities(query string) []string {
	rules := GapEntityPatterns{
		Identifier: compileRule(`(?i)^(?:CVE-\d{4}-\d{4,}|GHSA(?:-[0-9a-z]{4}){3}|RFC-?\d{1,5})$`),
		Repository: compileRule("^([A-Za-z0-9][A-Za-z0-9_.-]*)/([A-Za-z0-9][A-Za-z0-9_.-]*)$"),
		Compound:   compileRule("^[A-Za-z][A-Za-z0-9]*(?:[-_][A-Za-z0-9]+)+$"),
		Stop:       gapStopSet(),
		Prefixes:   gapHyphenPrefixWords(),
		Leads:      gapScopeLeadWords(),
		Acronyms:   gapGenericAcronyms(),
	}
	var tokens []string
	for _, raw := range rt.Fields(query) {
		token := gapScopeTrim(raw)
		if !(token == "") {
			tokens = append(tokens, token)
		}
	}
	var out []string
	var seen rt.Set[string]
	i := 0
	for i < len(tokens) {
		token := tokens[i]
		i++
		entity := ""
		if rt.AsciiLower(token) == "rfc" && i < len(tokens) && gapDigits(tokens[i]) {
			entity = token + " " + tokens[i]
			i++
		} else {
			v, v2 := rt.Find(token, "github.com/")
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				entity = gapScopeRepo(token, result.Value)
			} else if !strings.Contains(token, "://") && gapScopeCandidate(token, rules) {
				entity = token
			}
		}
		if !(entity == "") && seen.Insert(httpCatalogLower(entity)) {
			out = append(out, entity)
		}
	}
	return out
}
