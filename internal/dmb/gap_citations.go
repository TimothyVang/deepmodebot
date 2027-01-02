package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func gapCell(text string) string {
	return rt.Replace(rt.Replace(rt.Replace(text, "|", "\\|"), "\r", " "), "\n", " ")
}

func gapLedgerScopeEntities(ledger ResearchLedger) []string {
	if len(ledger.ScopeEntities) == 0 {
		return gapExtractScopeEntities(ledger.Question)
	}
	return slices.Clone(ledger.ScopeEntities)
}

func gapUncoveredScopeEntities(ledger ResearchLedger, scope []string) []string {
	if len(scope) == 0 {
		return []string{}
	}
	var text strings.Builder
	for _, c := range ledger.Claims {
		if !gapActive(c) {
			continue
		}
		text.WriteString(c.Claim + "\n" + c.PrimaryReceipt + "\n" + c.Caveat + "\n" + c.CounterfactualCheck + "\n" + strings.Join(c.Tags, " ") + "\n")
	}
	for _, g := range ledger.Gaps {
		text.WriteString(g.Capability + "\n" + g.SourceRef + "\n" + g.RepoEvidence + "\n" + g.Leverage + "\n")
	}
	lower := httpCatalogLower(text.String())
	tokens := gapCoverageTokens(text.String())
	var missing []string
	for _, entity := range scope {
		key := httpCatalogLower(entity)
		var word bool
		found := false
		for c2 := range rt.Chars(key) {
			if !rt.IsAlphanumeric(c2) {
				word = false
				found = true
				break
			}
		}
		if !found {
			word = true
		}
		var covered bool
		if word {
			covered = tokens.Has(key)
		} else {
			covered = strings.Contains(lower, key)
		}
		if !covered {
			missing = append(missing, entity)
		}
	}
	return missing
}

func gapTrimEnd(text, chars string) string {
	end := len(text)
	for end > 0 && text[end-1] < 128 && strings.Contains(chars, text[end-1:end]) {
		end--
	}
	return text[:end]
}

func gapNormalizeReference(raw string) string {
	lower := httpCatalogLower(gapTrimEnd(rt.Trim(mdTrim(rt.Trim(raw), "<>`\"'")), ".,;/"))
	var start int
	if strings.HasPrefix(lower, "https://") {
		start = 8
	} else if strings.HasPrefix(lower, "http://") {
		start = 7
	} else {
		start = 0
	}
	if strings.HasPrefix(lower[start:len(lower)], "www.") {
		start += 4
	}
	bare := lower[start:len(lower)]
	for _, p := range []string{"doi.org/", "dx.doi.org/"} {
		if strings.HasPrefix(bare, p) {
			return "doi:" + bare[len(p):len(bare)]
		}
	}
	if strings.HasPrefix(bare, "arxiv.org/abs/") {
		return "arxiv:" + bare[14:len(bare)]
	}
	return bare
}

func gapCanonicalReferences(ledger ResearchLedger) []string {
	var sources []string
	for _, c := range ledger.Claims {
		if gapActive(c) {
			sources = append(sources, c.PrimaryReceipt)
		}
	}
	for _, g := range ledger.Gaps {
		for _, s := range []string{g.SourceRef, g.RepoEvidence} {
			if !strings.HasPrefix(s, "scan:") && !strings.HasPrefix(s, "missing:") {
				sources = append(sources, s)
			}
		}
	}
	var refs []string
	var seen rt.Set[string]
	for _, source := range sources {
		value := rt.Trim(source)
		if value == "" {
			continue
		}
		key := gapNormalizeReference(value)
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		refs = append(refs, value)
	}
	return refs
}

func gapRefIndex(refs []string) rt.Map[string, int] {
	var index rt.Map[string, int]
	for i := range len(refs) {
		index.Insert(gapNormalizeReference(refs[i]), i+1)
	}
	return index
}

func gapCite(index rt.Map[string, int], source string) string {
	n, ok := index.Get(gapNormalizeReference(source))
	if !ok {
		return ""
	}
	return " [" + strconv.Itoa(n) + "]"
}

func gapRefsBlock(refs []string) string {
	lines := []string{"## References", ""}
	if len(refs) == 0 {
		lines = append(lines, "_No canonical references recorded._")
	}
	for i := range len(refs) {
		r := refs[i]
		var display string
		if strings.HasPrefix(r, "https://") || strings.HasPrefix(r, "http://") {
			display = "<" + r + ">"
		} else if strings.Contains(r, "`") {
			display = "`` " + r + " ``"
		} else {
			display = "`" + r + "`"
		}
		lines = append(lines, "- ["+strconv.Itoa(i+1)+"] "+display)
	}
	return strings.Join(lines, "\n")
}

func gapRenderQuestions(questions []ResearchQuestion, lines *[]string) {
	if len(questions) == 0 {
		return
	}
	resolved := 0
	high := 0
	for _, q := range questions {
		if q.Status == "resolved" {
			resolved++
		}
		if q.Priority == "high" && gapOpen(q) {
			high++
		}
	}
	*lines = append(*lines, "## Question Bank & Coverage\n\nResolved `"+strconv.Itoa(resolved)+"/"+strconv.Itoa(len(questions))+"`; open high-priority: `"+strconv.Itoa(high)+"`.\n")
	*lines = append(*lines, "| ID | Priority | Status | Question |")
	*lines = append(*lines, "| :--- | :--- | :--- | :--- |")
	for _, q2 := range questions {
		*lines = append(*lines, "| `"+gapCell(q2.ID)+"` | `"+gapCell(q2.Priority)+"` | `"+gapCell(q2.Status)+"` | "+gapCell(q2.Question)+" |")
	}
	*lines = append(*lines, "")
}

func gapSupportScore(score float64) string {
	n := math.Abs(score)
	scaled := n * 100.0
	rounded := math.RoundToEven(scaled)
	if math.Abs(rounded-scaled) == 0.5 {
		residual := n*64.0 - scaled + n*32.0 + n*4.0
		if residual < 0.0 {
			rounded = scaled - 0.5
		}
		if residual > 0.0 {
			rounded = scaled + 0.5
		}
	}
	value := int(rounded)
	var sign string
	if score < 0.0 {
		sign = "-"
	} else {
		sign = ""
	}
	return sign + strconv.Itoa(value/100) + "." + strconv.Itoa(value/10%10) + strconv.Itoa(value%10)
}

func gapClaimLine(c ResearchClaim, index rt.Map[string, int], active bool) string {
	support := ""
	cite := ""
	trailing := ""
	if active {
		cite = gapCite(index, c.PrimaryReceipt)
		if c.Support != nil {
			support = " / support " + c.Support.Band + " " + gapSupportScore(c.Support.Score)
		}
		if !(c.CounterfactualCheck == "") {
			trailing += ("; Counterfactual: " + c.CounterfactualCheck)
		}
		if !(c.Caveat == "") {
			trailing += (" (Bound: " + c.Caveat + ")")
		}
	}
	return "- **" + c.ID + "** [" + c.EvidenceTier + " / " + c.DisconfirmationResult + " / " + c.CurationStatus + support + "]: " + c.Claim + cite + " — Source: `" + c.PrimaryReceipt + "`; Disconfirmation probe: " + c.DisconfirmationProbe + trailing
}

func gapRenderClaims(ledger ResearchLedger, index rt.Map[string, int], lines *[]string) {
	*lines = append(*lines, "## Verified Claims & Disconfirmation Receipts\n")
	var inactive []string
	for _, c := range ledger.Claims {
		if gapActive(c) {
			*lines = append(*lines, gapClaimLine(c, index, true))
		} else {
			inactive = append(inactive, gapClaimLine(c, index, false))
		}
	}
	if len(ledger.Claims) == len(inactive) {
		*lines = append(*lines, "- _No active claims._")
	}
	if !(len(ledger.Contradictions) == 0) {
		*lines = append(*lines, "\n## Contradictions\n")
		*lines = append(*lines, "| ID | Status | Claims | Summary | Resolution |")
		*lines = append(*lines, "| :--- | :--- | :--- | :--- | :--- |")
		for _, x := range ledger.Contradictions {
			*lines = append(*lines, "| `"+gapCell(x.ID)+"` | `"+gapCell(x.Status)+"` | `"+gapCell(x.ClaimA)+"` vs `"+gapCell(x.ClaimB)+"` | "+gapCell(x.Summary)+" | "+gapCell(x.Resolution)+" |")
		}
	}
	if !(len(inactive) == 0) {
		*lines = append(*lines, "\n## Refuted / Discarded Evidence\n")
		for _, line := range inactive {
			*lines = append(*lines, line)
		}
	}
}

func gapRenderResearchMarkdown(ledger ResearchLedger) string {
	refs := gapCanonicalReferences(ledger)
	index := gapRefIndex(refs)
	lines := []string{"# Research & Gap Brief: " + ledger.Question, "", "As-of: `" + ledger.AsOf + "` | Slug: `" + ledger.Slug + "`", ""}
	gapRenderQuestions(ledger.Questions, &lines)
	uncovered := gapUncoveredScopeEntities(ledger, gapLedgerScopeEntities(ledger))
	if !(len(uncovered) == 0) {
		var list []string
		for _, entity := range uncovered {
			list = append(list, "`"+entity+"`")
		}
		lines = append(lines, "> **Uncovered scope entities:** "+strings.Join(list, ", ")+"\n")
	}
	gapRenderClaims(ledger, index, &lines)
	lines = append(lines, "\n## SOTA vs Target-Repo Differential Gap Matrix\n")
	lines = append(lines, "| ID | Priority | Capability / Invariant | Upstream Source | Repo State | Repo Evidence | Actionable Leverage |")
	lines = append(lines, "| :--- | :--- | :--- | :--- | :--- | :--- | :--- |")
	for rank := range 3 {
		for _, g := range ledger.Gaps {
			var priority int
			if g.Priority == "P0" {
				priority = 0
			} else if g.Priority == "P1" {
				priority = 1
			} else {
				priority = 2
			}
			if priority != rank {
				continue
			}
			src := gapCite(index, g.SourceRef)
			repo := gapCite(index, g.RepoEvidence)
			lines = append(lines, "| `"+gapCell(g.ID)+"` | `"+gapCell(g.Priority)+"` | "+gapCell(g.Capability)+" | `"+gapCell(g.SourceRef)+"`"+src+" | `"+gapCell(g.RepoState)+"` | `"+gapCell(g.RepoEvidence)+"`"+repo+" | "+gapCell(g.Leverage)+" |")
		}
	}
	lines = append(lines, "")
	lines = append(lines, gapRefsBlock(refs))
	checked := cqAckNumber(ledger.RepoGapBaseline, "files_checked")
	counts, _ := ledger.RepoGapBaseline.Get("counts")
	lines = append(lines, "\n## Deterministic Repo Gap Baseline\n")
	lines = append(lines, "- Scanned `"+strconv.Itoa(checked)+"` files: `P0="+strconv.Itoa(cqAckNumber(counts, "P0"))+"`, `P1="+strconv.Itoa(cqAckNumber(counts, "P1"))+"`, `P2="+strconv.Itoa(cqAckNumber(counts, "P2"))+"`.\n")
	return strings.Join(lines, "\n")
}

type GapReference struct {
	N      int    `json:"n,required"`
	Target string `json:"target,required"`
}

type GapReportScan struct {
	Code      []bool
	Section   *int
	End       int
	Citations rt.Set[int]
	Entries   []GapReference
}

func gapRunLength(text string, start int, marker byte) int {
	j := start
	for j < len(text) && text[j] == marker {
		j++
	}
	return j - start
}

func gapRefTarget(text string, url Pattern) string {
	if found := findRule(url, text, 0); found != nil {
		return gapTrimEnd(found.Groups[0], ".,;:")
	}
	v, v2 := rt.Find(text, "`")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		body := result.Value + gapRunLength(text, result.Value, 96)
		rest := text[body:len(text)]
		v3, v4 := rt.Find(rest, text[result.Value:body])
		if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
			return rt.Trim(rest[:result2.Value])
		}
	}
	return rt.Trim(text)
}

func gapScanHeading(lines []string, i, n int, heading Pattern, scan *GapReportScan) {
	tValue := rt.Trim(lines[i])
	if !strings.HasPrefix(tValue, "#") || n > 6 || n < len(tValue) && !rt.IsSpace(rt.DecodeChar(tValue, n).C) {
		return
	}
	if scan.Section != nil {
		if scan.End == len(lines) {
			scan.End = i
		}
	} else if strings.HasPrefix(lines[i], "#") && findRule(heading, tValue, 0) != nil {
		scan.Section = new(i)
	}
}

func gapScanLayout(lines []string, scan *GapReportScan) {
	heading := compileRule(`(?i)^#{1,4}\s*(?:references|sources|bibliography|works\s+cited)\s*$`)
	var fence byte
	width := 0
	scan.End = len(lines)
	for i := range len(lines) {
		tValue := rt.Trim(lines[i])
		var ch byte
		if tValue == "" {
			ch = 0
		} else {
			ch = tValue[0]
		}
		n := gapRunLength(tValue, 0, ch)
		if fence != 0 {
			scan.Code = append(scan.Code, true)
			if ch == fence && n >= width && n == len(tValue) {
				fence = 0
			}
		} else if (ch == 96 || ch == 126) && n >= 3 {
			scan.Code = append(scan.Code, true)
			fence = ch
			width = n
		} else {
			scan.Code = append(scan.Code, false)
			gapScanHeading(lines, i, n, heading, scan)
		}
	}
}

// Split only at closed spans. Unmatched backticks remain plain text.
func gapSpans(line string) []SlopRange {
	var spans []SlopRange
	pos := 0
	for pos < len(line) {
		if line[pos] != 96 {
			pos++
			continue
		}
		width := gapRunLength(line, pos, 96)
		start := pos
		pos += width
		j := pos
		for j < len(line) {
			if line[j] != 96 {
				j++
				continue
			}
			run := gapRunLength(line, j, 96)
			j += run
			if run == width {
				spans = append(spans, SlopRange{Start: start, End: j})
				pos = j
				break
			}
		}
	}
	return spans
}

func gapPlain(line string) string {
	var plain strings.Builder
	start := 0
	for _, span := range gapSpans(line) {
		plain.WriteString(line[start:span.Start])
		plain.WriteString(" ")
		start = span.End
	}
	plain.WriteString(line[start:len(line)])
	return plain.String()
}

func gapCitationPattern() Pattern {
	return compileRule(`\[(\d+(?:\s*,\s*\d+)*)\]`)
}

func gapScanReport(text string) GapReportScan {
	lines := rt.Lines(text)
	scan := GapReportScan{Citations: rt.Set[int]{}}
	gapScanLayout(lines, &scan)
	entry := compileRule(`^\s*(?:[-*+]\s+)?(?:\[(\d+)\]:?|(\d+)[.)])\s+(.+?)\s*$`)
	url := compileRule("https?://[^\\s<>`\\]\\)\"']+")
	citation := gapCitationPattern()
	for i := range len(lines) {
		if scan.Code[i] || rt.Equal(scan.Section, new(i)) {
			continue
		}
		found := scan.Section
		if found == nil {
			found = new(len(lines))
		}
		if i > *found && i < scan.End {
			if found2 := findRule(entry, lines[i], 0); found2 != nil {
				var digit string
				if found2.Groups[1] == "" {
					digit = found2.Groups[2]
				} else {
					digit = found2.Groups[1]
				}
				n, err := rt.ParseCount(digit)
				if err != nil {
					n = math.MaxInt
				}
				scan.Entries = append(scan.Entries, GapReference{N: n, Target: gapRefTarget(found2.Groups[3], url)})
			}
			continue
		}
		if !strings.Contains(lines[i], "[") {
			continue
		}
		plain := gapPlain(lines[i])
		gapScanCitations(&scan, citation, plain)
	}
	return scan
}

func gapScanCitations(scan *GapReportScan, citation Pattern, plain string) {
	pos := 0
	for {
		found2 := findRule(citation, plain, pos)
		if found2 == nil {
			break
		}
		for _, num := range rt.Split(found2.Groups[1], ",") {
			v, err := rt.ParseCount(rt.Trim(num))
			if err != nil {
				v = math.MaxInt
			}
			scan.Citations.Insert(v)
		}
		pos = found2.End
	}
}

func gapRemapSegment(text string, pattern Pattern, remap rt.Map[int, int]) string {
	var out strings.Builder
	pos := 0
	for {
		found := findRule(pattern, text, pos)
		if found == nil {
			break
		}
		out.WriteString(text[pos:found.Start])
		var parts []string
		for _, part := range rt.Split(found.Groups[1], ",") {
			raw := rt.Trim(part)
			number := rt.Try(rt.ParseCount(raw)).Option()
			if number != nil {
				v, v2 := remap.Get(*number)
				if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
					parts = append(parts, strconv.Itoa(result.Value))
					continue
				}
			}
			parts = append(parts, raw)
		}
		out.WriteString("[" + strings.Join(parts, ", ") + "]")
		pos = found.End
	}
	out.WriteString(text[pos:len(text)])
	return out.String()
}

func gapRemapLine(line string, pattern Pattern, remap rt.Map[int, int]) string {
	var out strings.Builder
	pos := 0
	for _, span := range gapSpans(line) {
		out.WriteString(gapRemapSegment(line[pos:span.Start], pattern, remap))
		out.WriteString(line[span.Start:span.End])
		pos = span.End
	}
	out.WriteString(gapRemapSegment(line[pos:len(line)], pattern, remap))
	return out.String()
}

func gapReferenceNumbers(scan GapReportScan, refs []string) rt.Map[int, int] {
	index := gapRefIndex(refs)
	var remap rt.Map[int, int]
	for _, entry := range scan.Entries {
		n, ok := index.Get(gapNormalizeReference(entry.Target))
		if !ok {
			continue
		}
		remap.Insert(entry.N, n)
	}
	return remap
}

func gapRepairedReport(text string, scan GapReportScan, refs []string) string {
	lines := rt.Lines(text)
	remap := gapReferenceNumbers(scan, refs)
	var needsRemap bool
	needsRemap = gapNeedsRemap(remap, needsRemap)
	pattern := gapCitationPattern()
	var out []string
	found2 := scan.Section
	if found2 == nil {
		found2 = new(len(lines))
	}
	start := *found2
	if scan.Section == nil {
		for start > 0 && rt.Trim(lines[start-1]) == "" {
			start--
		}
	}
	for i := range len(lines) {
		if i == start && scan.Section != nil {
			out = append(out, gapRefsBlock(refs))
			if scan.End < len(lines) {
				out = append(out, "")
			}
		}
		if i >= start && i < scan.End {
			continue
		}
		if needsRemap && !scan.Code[i] && strings.Contains(lines[i], "[") {
			out = append(out, gapRemapLine(lines[i], pattern, remap))
		} else {
			out = append(out, lines[i])
		}
	}
	if scan.Section == nil {
		if !(len(out) == 0) {
			out = append(out, "")
		}
		out = append(out, gapRefsBlock(refs))
	}
	return strings.Join(out, "\n") + "\n"
}

func gapNeedsRemap(remap rt.Map[int, int], needsRemap bool) bool {
	found := false
	for _, n := range remap.Keys() {
		v, ok := remap.Get(n)
		if !ok {
			v = n
		}
		if v == n {
			continue
		}
		needsRemap = true
		found = true
		break

	}
	if !found {
		needsRemap = false
	}
	return needsRemap
}

type GapUnmatched struct {
	N        int     `json:"n,required"`
	Target   string  `json:"target,required"`
	Expected *string `json:"expected"`
}

type GapPreRepair struct {
	InvalidInline    []int `json:"invalid_inline,required"`
	UnmatchedRefs    int   `json:"unmatched_refs,required"`
	HallucinatedRefs int   `json:"hallucinated_refs,required"`
}

type GapCitations struct {
	OK                   bool           `json:"ok"`
	CanonicalCount       int            `json:"canonical_count,required"`
	HasReferencesSection bool           `json:"has_references_section,required"`
	InlineRefs           []int          `json:"inline_refs"`
	InvalidInline        []int          `json:"invalid_inline"`
	LlmRefEntries        int            `json:"llm_ref_entries,required"`
	UnmatchedRefs        int            `json:"unmatched_refs"`
	Unmatched            []GapUnmatched `json:"unmatched"`
	UncitedCanonical     []jsonx.Value  `json:"uncited_canonical"`
	PreRepair            *GapPreRepair  `json:"pre_repair,omitempty"`
	HallucinatedRefs     []GapReference `json:"hallucinated_refs,omitempty"`
	File                 string         `json:"file"`
	Canonical            []string       `json:"canonical"`
	Repaired             bool           `json:"repaired"`
	Changed              bool           `json:"changed"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GapCitations) SetDefaults() {
	v.OK = true
}

func gapCitationAudit(scan GapReportScan, refs []string) GapCitations {
	audit := GapCitations{CanonicalCount: len(refs), HasReferencesSection: scan.Section != nil, LlmRefEntries: len(scan.Entries), OK: true}
	for _, n := range scan.Citations.Items() {
		audit.InlineRefs = append(audit.InlineRefs, n)
	}
	rt.Sort(audit.InlineRefs)
	for _, n2 := range audit.InlineRefs {
		if n2 == 0 || n2 > len(refs) {
			audit.InvalidInline = append(audit.InvalidInline, n2)
		}
	}
	index := gapRefIndex(refs)
	for _, entry := range scan.Entries {
		n3 := entry.N
		key := gapNormalizeReference(entry.Target)
		if !index.Has(key) {
			audit.HallucinatedRefs = append(audit.HallucinatedRefs, entry)
		}
		var expected *string
		if n3 > 0 && n3 <= len(refs) {
			if gapNormalizeReference(refs[n3-1]) == key {
				continue
			}
			expected = new(refs[n3-1])
		}
		audit.Unmatched = append(audit.Unmatched, GapUnmatched{N: n3, Target: entry.Target, Expected: expected})
	}
	audit.UnmatchedRefs = len(audit.Unmatched)
	for i := range len(refs) {
		if !scan.Citations.Has(i + 1) {
			row := "{\"n\":" + strconv.Itoa(i+1) + ",\"ref\":" + jsonx.Encode(refs[i]) + "}"
			v, err := jsonx.Parse(row)
			if err != nil {
				v = jsonx.Value{}
			}
			audit.UncitedCanonical = append(audit.UncitedCanonical, v)
		}
	}
	audit.OK = len(audit.InvalidInline) == 0 && len(audit.Unmatched) == 0
	return audit
}

func gapCheckCitations(h *Host, target LedgerTarget, report string, repair bool) (jsonx.Value, error) {
	path, ledger, err := gapLoad(h, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	root, err := gapSafeRoot(h, ledger)
	if err != nil {
		return jsonx.Value{}, err
	}
	var raw string
	if rt.IsAbsolute(report) {
		raw = report
	} else {
		raw = nativeJoin(root, report)
	}
	file, err := realPath(h, raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot resolve report " + raw}
	}
	v, _ := inside(h, file, root)
	if !v {
		return jsonx.Value{}, UsageError{Message: "report path " + file + " escapes root " + root}
	}
	text, err := h.Fs.ReadText(file)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return jsonx.Value{}, UsageError{Message: "cannot read report " + file + ": " + gateMapError(failure.Kind)}
		case rt.Malformed:
			return jsonx.Value{}, UsageError{Message: "cannot read report " + file + ": stream did not contain valid UTF-8"}
		default:
			panic("unreachable")
		}
	}
	refs := gapCanonicalReferences(ledger)
	scan := gapScanReport(text)
	audit := gapCitationAudit(scan, refs)
	if repair {
		fixed := gapRepairedReport(text, scan, refs)
		if fixed != text {
			if err := gapWrite(h, file, fixed); err != nil {
				return jsonx.Value{}, err
			}
		}
		pre := GapPreRepair{
			InvalidInline:    slices.Clone(audit.InvalidInline),
			UnmatchedRefs:    audit.UnmatchedRefs,
			HallucinatedRefs: len(audit.HallucinatedRefs),
		}
		original := slices.Clone(audit.HallucinatedRefs)
		audit = gapCitationAudit(gapScanReport(fixed), refs)
		audit.PreRepair = new(pre)
		audit.Changed = fixed != text
		if !(len(original) == 0) {
			audit.OK = false
			audit.HallucinatedRefs = original
		}
	}
	audit.Repaired = repair
	audit.File = file
	audit.Canonical = refs
	detail, err := jsonx.Parse("{\"ok\":" + strconv.FormatBool(audit.OK) + ",\"repaired\":" + strconv.FormatBool(repair) + ",\"changed\":" + strconv.FormatBool(audit.Changed) + "}")
	if err != nil {
		detail = jsonx.Value{}
	}
	v2, _ := rt.FileName(rt.Replace(file, "\\", "/"))
	gapAppendResearchAudit(h, path, ledger, "check-citations", v2, detail)
	v3, err := jsonx.Parse(jsonx.Encode(audit))
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot encode citation audit"}
	}
	return v3, nil
}
