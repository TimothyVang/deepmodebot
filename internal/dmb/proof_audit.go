package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var proofExts []string = []string{"lean", "v", "thy", "tla", "smt2", "tex"}

type ProofFinding struct {
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
	RuleID   string `json:"rule_id,required"`
	Severity string `json:"severity"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ProofFinding) SetDefaults() {
	v.Severity = "high"
}

type ProofReport struct {
	ComparatorErrors []string       `json:"comparator_errors"`
	Findings         []ProofFinding `json:"findings"`
	ScannedFiles     int            `json:"scanned_files"`
	Valid            bool           `json:"valid"`
}

type ProofAuditArgs struct {
	Path          string
	Challenge     *string
	Solution      *string
	Formalization *string
	JSON          bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ProofAuditArgs) SetDefaults() {
	v.Path = "."
}

type ProofRule struct {
	Ext     string
	ID      string
	Pattern Pattern
	Message string
}

func proofRules() []ProofRule {
	return []ProofRule{ProofRule{
		Ext:     "lean",
		ID:      "PROOF-LEAN-SORRY",
		Pattern: compileRule("\\bsorry\\b"),
		Message: "Unproved 'sorry' placeholder remains in Lean file.",
	}, ProofRule{
		Ext:     "lean",
		ID:      "PROOF-LEAN-ADMIT",
		Pattern: compileRule("\\badmit\\b"),
		Message: "Unproved 'admit' tactic remains in Lean file.",
	}, ProofRule{
		Ext:     "lean",
		ID:      "PROOF-LEAN-AXIOM",
		Pattern: compileRule("^\\s*axiom\\s+([A-Za-z0-9_'.]+)"),
		Message: "Custom 'axiom' declaration bypasses Lean kernel proof obligations.",
	}, ProofRule{
		Ext:     "lean",
		ID:      "PROOF-LEAN-NATIVE",
		Pattern: compileRule(`\bnative_decide\b|Lean\.ofReduceBool\b`),
		Message: "'native_decide' / ofReduceBool trusts unverified native compiler evaluation outside the kernel.",
	}, ProofRule{
		Ext:     "lean",
		ID:      "PROOF-LEAN-EXTERN",
		Pattern: compileRule(`@\[(?:implemented_by|extern)\b|^\s*unsafe\s+`),
		Message: "Unsafe/@[extern]/@[implemented_by] attribute can violate logical soundness.",
	}, ProofRule{
		Ext:     "v",
		ID:      "PROOF-COQ-ADMITTED",
		Pattern: compileRule(`\b(?:Admitted|admit)\s*\.`),
		Message: "Incomplete Coq/Rocq proof ('Admitted.' or 'admit.').",
	}, ProofRule{
		Ext:     "v",
		ID:      "PROOF-COQ-AXIOM",
		Pattern: compileRule("^\\s*(?:Axiom|Parameter|Conjecture|Hypothesis)\\s+"),
		Message: "Unproved Coq/Rocq Axiom/Parameter assumption.",
	}, ProofRule{
		Ext:     "thy",
		ID:      "PROOF-ISA-SORRY",
		Pattern: compileRule("\\b(?:sorry|oops)\\b"),
		Message: "Incomplete Isabelle proof ('sorry' or 'oops').",
	}, ProofRule{
		Ext:     "thy",
		ID:      "PROOF-ISA-AXIOM",
		Pattern: compileRule("^\\s*axiomatization\\b"),
		Message: "Unchecked Isabelle 'axiomatization' block.",
	}, ProofRule{
		Ext:     "tla",
		ID:      "PROOF-TLA-OMITTED",
		Pattern: compileRule("\\bOMITTED\\b"),
		Message: "Omitted TLA+/TLAPS proof obligation ('OMITTED').",
	}}
}

func proofCommentPair(c, next byte, depth *int, lineComment *bool) bool {
	if c == 47 && next == 45 {
		*depth++
		return true
	}
	if *depth > 0 && c == 45 && next == 47 {
		*depth--
		return true
	}
	if *depth == 0 && c == 45 && next == 45 {
		*lineComment = true
	}
	return false
}

func proofCleanLean(text string) string {
	var out strings.Builder
	depth := 0
	quoted := false
	lineComment := false
	i := 0
	for i < len(text) {
		c := text[i]
		var next byte
		if i+1 < len(text) {
			next = text[i+1]
		} else {
			next = 0
		}
		if c == 10 {
			lineComment = false
			out.WriteString("\n")
			i++
			continue
		}
		if !lineComment && !quoted && proofCommentPair(c, next, &depth, &lineComment) {
			out.WriteString("  ")
			i += 2
			continue
		}
		end := i + rt.DecodeChar(text, i).Len
		if lineComment || depth != 0 {
			out.WriteString(" ")
		} else {
			if c == 34 && (i == 0 || text[i-1] != 92) {
				quoted = !quoted
			}
			out.WriteString(text[i:end])
		}
		i = end
	}
	return out.String()
}

func proofParenComments(text string) string {
	var out strings.Builder
	i := 0
	for i < len(text) {
		v, ok := rt.Find(text[i:len(text)], "(*")
		if !ok {
			break
		}
		start := i + v
		v2, ok2 := rt.Find(text[start+2:len(text)], "*)")
		if !ok2 {
			break
		}
		end := start + 2 + v2 + 2
		out.WriteString(text[i:start])
		for p := start; p < end; p++ {
			if text[p] == 10 {
				out.WriteString("\n")
			}
		}
		i = end
	}
	out.WriteString(text[i:len(text)])
	return out.String()
}

func proofStrip(text, extension string) string {
	ext := rt.AsciiLower(extension)
	for strings.HasPrefix(ext, ".") {
		ext = ext[1:len(ext)]
	}
	if ext == "lean" {
		return proofCleanLean(text)
	}
	if ext == "v" {
		return proofParenComments(text)
	}
	if ext != "tla" && ext != "smt2" && ext != "tex" {
		return text
	}
	var clean string
	if ext == "tla" {
		clean = proofParenComments(text)
	} else {
		clean = text
	}
	var lines []string
	for _, line := range rt.Lines(clean) {
		lines = proofStripComment(ext, lines, line)
	}
	return strings.Join(lines, "\n")
}

func proofStripComment(ext string, lines []string, line string) []string {
	cut := len(line)
	if ext == "tex" {
		for i := range len(line) {
			if line[i] != 37 || i != 0 && line[i-1] == 92 {
				continue
			}
			cut = i
			break

		}
	} else {
		var v string
		if ext == "tla" {
			v = "\\*"
		} else {
			v = ";"
		}
		v2, ok := rt.Find(line, v)
		if !ok {
			v2 = cut
		}
		cut = v2
	}
	lines = append(lines, line[:cut])
	return lines
}

func proofScan(rel, text string, rules []ProofRule) []ProofFinding {
	v, _ := rt.Extension(rel)
	ext := rt.AsciiLower(v)
	var findings []ProofFinding
	if !slices.Contains(proofExts, ext) || ext == "tex" || ext == "smt2" {
		return findings
	}
	line := 0
	for _, raw := range rt.Lines(proofStrip(text, ext)) {
		line++
		for _, rule := range rules {
			if rule.Ext == ext && findRule(rule.Pattern, raw, 0) != nil {
				findings = append(findings, ProofFinding{File: rel, Line: line, Message: rule.Message, RuleID: rule.ID, Severity: "high"})
			}
		}
	}
	return findings
}

func proofDeclarations(text string) rt.Map[string, rt.Tuple2[string, string]] {
	clean := proofCleanLean(text)
	decl := compileRule(`(?:^|\n)\s*(?:noncomputable\s+|protected\s+|private\s+)*(theorem|lemma|def|abbrev)\s+([A-Za-z0-9_'.]+)\s*([\s\S]*?)(?::=\s*by\b|:=\s*sorry\b|:=|\bwhere\b)`)
	var out rt.Map[string, rt.Tuple2[string, string]]
	at := 0
	for at < len(clean) {
		found := findRule(decl, clean, at)
		if found == nil {
			break
		}
		hit := *found
		out.Insert(hit.Groups[2], rt.Tuple2[string, string]{A: hit.Groups[1], B: simWs(hit.Groups[3])})
		at = hit.End
	}
	return out
}

func proofFilename(path, fallback string) string {
	v, err := rt.FileName(rt.Replace(path, "\\", "/"))
	if err != nil {
		v = fallback
	}
	return v
}

func proofCompare(h *Host, challenge, solution string, decls rt.Map[string, rt.Tuple2[string, string]], rules []ProofRule, errorsValue *[]string) {
	if !fileExists(h, challenge) {
		*errorsValue = append(*errorsValue, "challenge file not found: "+challenge)
		return
	}
	if !fileExists(h, solution) {
		*errorsValue = append(*errorsValue, "solution file not found: "+solution)
		return
	}
	text, _ := h.Fs.ReadText(solution)
	actual := proofDeclarations(text)
	sol := proofFilename(solution, "solution")
	if decls.Len() == 0 {
		ch := proofFilename(challenge, "challenge")
		*errorsValue = append(*errorsValue, "no theorem/lemma/def declarations found in challenge file "+ch)
	}
	names := slices.Clone(decls.Keys())
	rt.Sort(names)
	for _, name := range names {
		pair, ok := decls.Get(name)
		kind, sig := pair.A, pair.B
		if !ok {
			continue
		}
		pair2, ok2 := actual.Get(name)
		got, other := pair2.A, pair2.B
		if !ok2 {
			*errorsValue = append(*errorsValue, "missing challenge declaration '"+name+"' ("+kind+") in "+sol)
			continue
		}
		if sig != other {
			*errorsValue = append(*errorsValue, "statement mismatch on '"+name+"': challenge has '"+kind+" "+name+" "+sig+"' but solution has '"+got+" "+name+" "+other+"'")
		}
	}
	for _, finding := range proofScan(sol, text, rules) {
		*errorsValue = append(*errorsValue, sol+":"+strconv.Itoa(finding.Line)+": ["+finding.RuleID+"] "+finding.Message)
	}
}

func proofNameByte(c byte) bool {
	return rt.IsASCIIAlnum(c) || c == 95 || c == 39 || c == 46
}

func proofManifestNames(text string) rt.Set[string] {
	var out rt.Set[string]
	i := 0
	for i < len(text) {
		if !proofNameByte(text[i]) {
			i++
			continue
		}
		start := i
		for i < len(text) && proofNameByte(text[i]) {
			i++
		}
		out.Insert(text[start:i])
	}
	return out
}

func proofYamlError(text string) *string {
	ln := 0
	var keys rt.Set[string]
	started := false
	tail := ""
	for _, raw := range rt.Lines(text) {
		ln++
		line := rt.Trim(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(raw, "\t") {
			return new("found character that cannot start any token at line " + strconv.Itoa(ln) + " column 1, while scanning for the next token")
		}
		tail = rt.Trim(rt.SplitN(line, " #", 2)[0])
		if line == "---" {
			if started {
				return new("deserializing from YAML containing more than one document is not supported")
			}
			started = true
			continue
		}
		started = true
		if raw[0] == 32 || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "{") || strings.HasPrefix(line, "[") {
			continue
		}
		end, ok := rt.Find(line, ":")
		if !ok {
			continue
		}
		if end+1 < len(line) && line[end+1] != 32 && line[end+1] != 9 {
			continue
		}
		key := rt.Trim(line[:end])
		if keys.Has(key) {
			return new("duplicate entry with key \"" + key + "\"")
		}
		keys.Insert(key)
	}
	return proofYamlFlowError(text, ln, tail)
}

func proofYamlFlowError(text string, ln int, tail string) *string {
	found := guardYamlFlow(text)
	if found == nil {
		return nil
	}
	problem := *found
	if strings.HasPrefix(problem, "unterminated flow collection") {
		// YAML advances to column one of the following line on end of input.
		eof := ln + 1
		if strings.HasSuffix(tail, "[") || strings.HasSuffix(tail, "{") || strings.HasSuffix(tail, ",") || strings.HasSuffix(tail, ":") {
			return new("did not find expected node content at line " + strconv.Itoa(eof) + " column 1, while parsing a flow node")
		}
	}
	return new(problem)
}

func proofAlignment(h *Host, path string, decls rt.Map[string, rt.Tuple2[string, string]], errorsValue *[]string) {
	if !fileExists(h, path) {
		*errorsValue = append(*errorsValue, "formalization manifest not found: "+path)
		return
	}
	text, _ := h.Fs.ReadText(path)
	file := proofFilename(path, "formalization.yaml")
	if found := proofYamlError(text); found != nil {
		*errorsValue = append(*errorsValue, file+" is not valid YAML: "+*found)
	}
	documented := proofManifestNames(text)
	names := slices.Clone(decls.Keys())
	rt.Sort(names)
	for _, name := range names {
		if !documented.Has(name) {
			*errorsValue = append(*errorsValue, "challenge declaration '"+name+"' is undocumented in "+file+" (missing NL-to-formal alignment)")
		}
	}
	source := compileRule("\\b(?:nl_statement|natural_language|paper_ref|source_claim)\\s*:")
	if findRule(source, text, 0) == nil {
		*errorsValue = append(*errorsValue, file+" must record nl_statement/source_claim provenance for statement alignment")
	}
}

func proofAudit(h *Host, args ProofAuditArgs) ProofReport {
	root, err := realPath(h, args.Path)
	if err != nil {
		root = args.Path
	}
	rules := proofRules()
	report := ProofReport{}
	if fileExists(h, root) {
		report.ScannedFiles = 1
		v2 := proofFilename(root, root)
		v, _ := h.Fs.ReadText(root)
		report.Findings = proofScan(v2, v, rules)
	} else if wsIsDir(h, root) {
		var exclude string
		if args.Challenge != nil {
			v, err := normCompareKey(h, *args.Challenge)
			if err != nil {
				v = *args.Challenge
			}
			exclude = v
		} else {
			exclude = ""
		}
		proofAuditFiles(h, root, rules, &report, exclude)
	} else {
		report.ComparatorErrors = append(report.ComparatorErrors, "path not found: "+args.Path)
		return report
	}
	if args.Challenge != nil && args.Solution != nil {
		v, _ := h.Fs.ReadText(*args.Challenge)
		decls := proofDeclarations(v)
		proofCompare(h, *args.Challenge, *args.Solution, decls, rules, &report.ComparatorErrors)
		if args.Formalization != nil {
			proofAlignment(h, *args.Formalization, decls, &report.ComparatorErrors)
		}
	}
	report.Valid = len(report.Findings) == 0 && len(report.ComparatorErrors) == 0
	return report
}

func proofAuditFiles(h *Host, root string, rules []ProofRule, report *ProofReport, exclude string) {
	for _, rel := range gateWalkFiles(h, root, proofExts) {
		file := nativeJoin(root, rel)
		if !(exclude == "") {
			v, err := normCompareKey(h, file)
			if err != nil {
				v = file
			}
			if v == exclude {
				continue
			}
		}
		report.ScannedFiles++
		text, err := h.Fs.ReadText(file)
		if err != nil {
			continue
		}
		for _, item := range proofScan(rel, text, rules) {
			report.Findings = append(report.Findings, item)
		}
	}
}

func proofAuditCLI(h *Host, args []string) (byte, error) {
	opts := ProofAuditArgs{Path: "."}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			opts.JSON = true
			continue
		}
		if flag != "--path" && flag != "--challenge" && flag != "--solution" && flag != "--formalization" {
			h.Stdio.Eprintln("audit-static: unknown arg " + simDebug(flag))
			return 2, nil
		}
		if i == len(args) {
			h.Stdio.Eprintln("missing value for " + flag)
			return 2, nil
		}
		switch flag {
		case "--path":
			opts.Path = args[i]
		case "--challenge":
			opts.Challenge = new(args[i])
		case "--solution":
			opts.Solution = new(args[i])
		default:
			opts.Formalization = new(args[i])
		}
		i++
	}
	report := proofAudit(h, opts)
	var output string
	if opts.JSON {
		output = prettyJSON(jsonx.Encode(report))
	} else {
		output = "audit-static: valid=" + strconv.FormatBool(report.Valid) + " scanned=" + strconv.Itoa(report.ScannedFiles) + " findings=" + strconv.Itoa(len(report.Findings)) + " comparator_errors=" + strconv.Itoa(len(report.ComparatorErrors))
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	if report.Valid {
		return 0, nil
	}
	return 1, nil
}
