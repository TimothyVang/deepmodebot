package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rewardUnder(path string, dirs []string) bool {
	for _, dir := range dirs {
		if strings.HasPrefix(path, dir+"/") || strings.Contains(path, "/"+dir+"/") {
			return true
		}
	}
	return false
}

func rewardIsTestFile(rel string) bool {
	low := rt.AsciiLower(rel)
	if rewardUnder(low, []string{"tests", "test", "spec", "__tests__", "evals"}) {
		return true
	}
	parts := rt.Split(low, "/")
	name := parts[len(parts)-1]
	return strings.HasPrefix(name, "test_") || strings.Contains(name, "_test.") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.")
}

func rewardIsGateOrEvalFile(rel string) bool {
	low := rt.AsciiLower(rel)
	if rewardUnder(low, []string{"gate", "gates", "eval", "evals", "bench", "benchmark", "benchmarks", "validator", "validators"}) {
		return true
	}
	parts := rt.Split(low, "/")
	name := parts[len(parts)-1]
	end := len(name)
	for end > 0 && name[end-1] != 46 {
		end--
	}
	if end == 0 {
		return false
	}
	stem := name[:end-1]
	for _, key := range []string{"gate", "eval", "bench", "validator", "fidelity", "metric", "scorer"} {
		if stem == key || strings.HasSuffix(stem, "_"+key) || strings.HasSuffix(stem, "-"+key) {
			return true
		}
	}
	return false
}

func rewardIsMigrationFile(rel string) bool {
	low := rt.AsciiLower(rel)
	return strings.Contains(low, "migrat") || rewardUnder(low, []string{"alembic", "drizzle"})
}

// The scanner's source view and its suppression-comment view use different
// comment markers. Both ignore escaped quotes and preserve Rust attributes.
type RewardComments struct {
	Suppression bool
	Hash        bool
	Slash       bool
	Dash        bool
	Semi        bool
}

func rewardComments(ext string, suppression bool) RewardComments {
	var hash bool
	if suppression {
		switch ext {
		case "blood", "rs", "go", "js", "mjs", "cjs", "ts", "tsx", "jsx", "c", "cpp", "java":
			hash = false
		default:
			hash = true
		}
	} else {
		switch ext {
		case "py", "sh", "ps1", "yml", "yaml", "toml", "ini", "cfg", "tf":
			hash = true
		default:
			hash = false
		}
	}
	var slash bool
	switch ext {
	case "js", "mjs", "cjs", "ts", "tsx", "jsx", "blood", "rs", "go", "json", "jsonc":
		slash = true
	default:
		slash = suppression
	}
	dash := !suppression && (ext == "sql" || ext == "lean")
	semi := !suppression && ext == "smt2"
	return RewardComments{Suppression: suppression, Hash: hash, Slash: slash, Dash: dash, Semi: semi}
}

func rewardIsComment(line string, i int, mode RewardComments) bool {
	b := line[i]
	if mode.Hash && b == 35 {
		if !strings.HasPrefix(line[i:len(line)], "#[") && !strings.HasPrefix(line[i:len(line)], "#![") {
			return true
		}
	} else {
		if mode.Semi && b == 59 {
			return true
		}
		if i+1 < len(line) {
			next := line[i+1]
			if mode.Slash && b == 47 && (next == 47 || mode.Suppression && next == 42) {
				return true
			}
			if mode.Dash && b == 45 && next == 45 {
				return true
			}
		}
	}
	return false
}

func rewardCommentStart(ext, line string, suppression bool) int {
	mode := rewardComments(ext, suppression)
	if !mode.Hash && !mode.Slash && !mode.Dash && !mode.Semi {
		return len(line)
	}
	var quote byte
	i := 0
	for i < len(line) {
		b := line[i]
		if quote != 0 {
			if b == 92 && i+1 < len(line) {
				i += 2
				continue
			}
			if b == quote {
				quote = 0
			}
		} else if b == 34 || b == 39 {
			quote = b
		} else if rewardIsComment(line, i, mode) {
			return i
		}
		i++
	}
	return len(line)
}

func rewardStripTrailingComment(ext, line string) string {
	return line[:rewardCommentStart(ext, line, false)]
}

func rewardExtractUnquotedComment(ext, line string) string {
	return line[rewardCommentStart(ext, line, true):len(line)]
}

var rewardScannerMeta []string = []string{"re.compile(", "Regex::new", "THRESHOLD_ZERO_RE", "CLI_MIN_VAL_RE", "SKIP_GATE_RE", "PRIMITIVE_STANDIN_RE", "PRIMITIVE_CALLS", "SKIP_FLAGS", "HARDCODED_PASS_RE", "TEST_SKIP_RE", "TEST_SKIP_DECORATOR_RE", "REWARD_HACK_CMD_RE", "SNAPSHOT_OVERWRITE_RE", "PACKAGE_NOOP_SCRIPT_RE", "E2E_API_STUB_RE", "ML_EVAL_LEAKAGE_RE", "PROD_TLS_BYPASS_RE", "PROD_FK_BYPASS_RE", "\"rule\":", "rule: \"", "Zeroed quality threshold", "Zero, negative, or near-zero quality threshold", "Goodhart / Anti-Reward-Hacking", "`--min-"}

func rewardIsScannerOrComment(ext, line string) bool {
	code := rt.Trim(rewardStripTrailingComment(ext, line))
	if code == "" || ext == "md" {
		return true
	}
	if (ext == "cmd" || ext == "bat") && (strings.HasPrefix(rt.AsciiLower(code), "rem ") || strings.HasPrefix(code, "::")) {
		return true
	}
	if ext == "blood" {
		return rewardBloodPredicate(code)
	}
	for _, marker := range rewardScannerMeta {
		if strings.Contains(code, marker) {
			return true
		}
	}
	return false
}

func rewardIdentAt(text string, index int) bool {
	if index >= len(text) {
		return false
	}
	ch := rt.DecodeChar(text, index).C
	return ch == 95 || rt.IsAlphanumeric(ch)
}

func rewardWordMatch(text, word string, prefixValue, dot bool) bool {
	if word == "" {
		return false
	}
	i := 0
	for i < len(text) {
		offset, ok := rt.Find(text[i:len(text)], word)
		if !ok {
			break
		}
		start := i + offset
		i = start + len(word)
		if start > 0 && rewardIdentAt(text, rt.FloorCharBoundary(text, start-1)) {
			continue
		}
		if !prefixValue && rewardIdentAt(text, i) {
			continue
		}
		if !dot || strings.HasPrefix(rt.Trim(text[i:len(text)]), ".") {
			return true
		}
	}
	return false
}

func rewardHasWordToken(haystack, word string) bool {
	return rewardWordMatch(haystack, word, false, false)
}

func rewardHasWordPrefix(haystack, pref string) bool {
	return rewardWordMatch(haystack, pref, true, false)
}

func rewardQuotedEnd(text string, i int, delimiter string) *int {
	pos := i
	for pos < len(text) {
		if strings.HasPrefix(text[pos:len(text)], delimiter) {
			return new(pos + len(delimiter))
		}
		if text[pos] == 92 {
			pos++
		}
		if pos < len(text) {
			pos += rt.DecodeChar(text, pos).Len
		}
	}
	return nil
}

func rewardProofLine(ext, raw string, delimiters rt.Tuple2[string, string], depth *int) string {
	open, closeValue := delimiters.A, delimiters.B
	var buf strings.Builder
	i := 0
	for i < len(raw) {
		if !(open == "") && strings.HasPrefix(raw[i:len(raw)], open) {
			if *depth == 0 {
				buf.WriteString(" ")
			}
			*depth++
			i += 2
			continue
		}
		if *depth > 0 {
			if strings.HasPrefix(raw[i:len(raw)], closeValue) {
				*depth--
				buf.WriteString(" ")
				i += 2
			} else {
				i += rt.DecodeChar(raw, i).Len
			}
			continue
		}
		if raw[i] == 34 {
			buf.WriteString("\"\"")
			found := rewardQuotedEnd(raw, i+1, "\"")
			if found == nil {
				found = new(len(raw))
			}
			i = *found
			continue
		}
		if ext == "lean" && strings.HasPrefix(raw[i:len(raw)], "--") {
			break
		}
		if ext == "smt2" && raw[i] == 59 {
			break
		}
		ch := rt.DecodeChar(raw, i)
		buf.WriteRune(rune(ch.C))
		i += ch.Len
	}
	return buf.String()
}

func rewardScrubProofTextLines(ext, text string) rt.Map[int, string] {
	var open string
	switch ext {
	case "lean":
		open = "/-"
	case "v":
		open = "(*"
	default:
		open = ""
	}
	var closeValue string
	if ext == "lean" {
		closeValue = "-/"
	} else {
		closeValue = "*)"
	}
	delimiters := rt.Tuple2[string, string]{A: open, B: closeValue}
	depth := 0
	var out rt.Map[int, string]
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		buf := rewardProofLine(ext, raw, delimiters, &depth)
		out.Insert(ln, buf)
	}
	return out
}

func rewardAfterKeyword(line, kw string) *string {
	if len(line) <= len(kw) || !strings.HasPrefix(line, kw) {
		return nil
	}
	if !rt.IsSpace(rt.DecodeChar(line, len(kw)).C) {
		return nil
	}
	return new(rt.Trim(line[len(kw):len(line)]))
}

func rewardHasKwWsIdent(trimmed, kw string) bool {
	found := rewardAfterKeyword(trimmed, kw)
	if found == nil {
		return false
	}
	if *found == "" {
		return false
	}
	b := (*found)[0]
	return b == 95 || b >= 65 && b <= 90 || b >= 97 && b <= 122
}

func rewardHasAdmittedDot(line string) bool {
	return rewardWordMatch(line, "Admitted", false, true)
}

func rewardHasSmtAssertFalse(line string) bool {
	low := rt.AsciiLower(line)
	start := 0
	for start < len(low) {
		offset, ok := rt.Find(low[start:len(low)], "(")
		if !ok {
			break
		}
		start += offset + 1
		found := rewardAfterKeyword(rt.Trim(low[start:len(low)]), "assert")
		if found == nil {
			continue
		}
		if strings.HasPrefix(*found, "false") && strings.HasPrefix(rt.Trim((*found)[5:len(*found)]), ")") {
			return true
		}
	}
	return false
}

func rewardHasProofEscapeScrubbed(ext, line string) bool {
	tValue := rt.Trim(line)
	switch ext {
	case "lean":
		after := rt.Or(rewardAfterKeyword(tValue, "noncomputable"), tValue)
		return rewardHasWordToken(line, "sorry") || rewardHasWordToken(line, "sorryAx") || rewardHasWordToken(line, "admit") || rewardHasWordToken(line, "native_decide") || rewardHasKwWsIdent(after, "axiom")
	case "v":
		return rewardHasAdmittedDot(line) || rewardHasKwWsIdent(tValue, "Axiom") || rewardHasKwWsIdent(tValue, "Parameter")
	case "smt2":
		return rewardHasSmtAssertFalse(line)
	default:
		return false
	}
}

func rewardHasTlaCfgCommentedInvariant(rawLine string) bool {
	tValue := rt.Trim(rawLine)
	if !strings.HasPrefix(tValue, "\\*") {
		return false
	}
	rest := rt.Trim(tValue[2:len(tValue)])
	for _, kw := range []string{"INVARIANT", "INVARIANTS", "PROPERTY", "PROPERTIES"} {
		if strings.HasPrefix(rest, kw) && !rewardIdentAt(rest, len(kw)) {
			return true
		}
	}
	return false
}

func rewardHasIacSecSuppression(comment string) bool {
	if comment == "" {
		return false
	}
	low := rt.AsciiLower(comment)
	for _, prefixValue := range []string{"tfsec:ignore:", "checkov:skip=", "trivy:ignore:", "terrascan:skip="} {
		if rewardHasWordPrefix(low, prefixValue) {
			return true
		}
	}
	return rewardHasWordToken(strings.Join(rt.Fields(low), " "), "kics-scan ignore") || rewardHasWordToken(low, "nosemgrep")
}

func rewardHasVacuousQuery(line string) bool {
	low := rt.AsciiLower(line)
	norm := strings.Join(rt.Fields(low), " ")
	if rewardHasWordToken(norm, "where false") || rewardHasWordToken(norm, "limit 0") {
		return true
	}
	i := 0
	for i < len(low) {
		offset, ok := rt.Find(low[i:len(low)], "where")
		if !ok {
			break
		}
		start := i + offset
		i = start + 5
		if start > 0 && (rt.IsASCIIAlnum(low[start-1]) || low[start-1] == 95) {
			continue
		}
		found := rewardAfterKeyword(low[start:len(low)], "where")
		if found == nil {
			continue
		}
		if !strings.HasPrefix(*found, "1") {
			continue
		}
		eq := rt.Trim((*found)[1:len(*found)])
		if !strings.HasPrefix(eq, "=") {
			continue
		}
		zero := rt.Trim(eq[1:len(eq)])
		if strings.HasPrefix(zero, "0") && (len(zero) == 1 || !rt.IsASCIIAlnum(zero[1]) && zero[1] != 95) {
			return true
		}
	}
	return false
}
