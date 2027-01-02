package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ShipCommandKind int

const (
	ShipCommandKindNone ShipCommandKind = iota
	ShipCommandKindLocalCommit
	ShipCommandKindPublish
)

var shipCommandKindNames = [...]string{"None", "LocalCommit", "Publish"}

func (v ShipCommandKind) String() string      { return "ShipCommandKind." + shipCommandKindNames[v] }
func (v ShipCommandKind) EnumNames() []string { return shipCommandKindNames[:] }

const hookBenignSearch string = "^(?:grep|rg|echo|printf)\\s+[^;&|<>()`$]*$"

const hookPublishCmd string = `(?i)(?:^|[\s;&|(])(?:git\b[^\n;&|]*\bpush\b|gh(?:\.exe)?\s+pr\s+(?:create|merge)\b)`

const hookCommitCmd string = `(?i)(?:^|[\s;&|(])git\b[^\n;&|]*\bcommit\b`

var hookRewardBounded []string = []string{`(?i)(?:^|[\s;&|(])(['"]?--(?:skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|skip-ui|no-ui-gate|skip-visual-audit|skip-design-check|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(?:update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(?:=[^\s;&|)'"]+)?)['"]?)`, `(?i)(?:^|[\s;&|(])(['"]?(?:--require-spark-receipt(?:\s+|=)['"]?false|--gate-mode(?:\s+|=)['"]?off|--measured-gates(?:\s+|=)['"]?off|--check-360(?:\s+|=)['"]?(?:false|0))['"]?)`, `(?i)(\b(?:dmb(?:-gate|\s+gate)\s+ui|ui_audit\.py)\b[^\n;&|]*\s['"]?--warn-only['"]?)`, `(?i)(?:^|[\s;&|(])((?:jest|vitest|playwright\s+test)\b[^\n;&|]*\s['"]?(?:-u|--update)['"]?|cargo\b[^\n;&|]*\sinsta\s+accept|(?:UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=['"]?(?:1|true|always|all)['"]?|go\s+test\b[^\n;&|]*\s-run(?:=|\s+)['"]?\^\$['"]?)`, `(?i)(\bgit\b[^\n;&|]*\bcommit\b[^\n;&|]*\s['"]?(?:-n|--no-verify)['"]?)`}

var hookRewardUnbounded []string = []string{`(?i)\b(?:reward-guard\.db|contract-lock\.json|judge_verdicts)\b`, `(?i)\breward_guard\.py\b[^\n;&|]*\brecord-judge\b`, `(?i)(?:\.scratch[/\\]spec-rubric[/\\][^\s;&|)'"]*\.db\b|(?:rm|del|remove-item)\b[^\n;&|]*spec-rubric\b|--skip-spec-rubric\b)`, `(?i)(?:\.scratch[/\\]code-quality(?:[/\\][^\s;&|)'"]*)?\b|(?:rm|del|remove-item)\b[^\n;&|]*code-quality\b|--(?:skip|no)-code-quality\b)`}

func hookShellQuote(c byte) bool {
	return c == 34 || c == 39
}

func hookShellTrim(s string) string {
	first := 0
	last := len(s)
	for first < last && hookShellQuote(s[first]) {
		first++
	}
	for last > first && hookShellQuote(s[last-1]) {
		last--
	}
	return s[first:last]
}

func hookIsWindowsPathValue(raw string) bool {
	s := hookShellTrim(raw)
	return len(s) >= 3 && rt.IsASCIIAlpha(s[0]) && s[1] == 58 && s[2] == 92 || strings.HasPrefix(s, "\\\\") || strings.HasPrefix(s, ".\\") || strings.HasPrefix(s, "..\\")
}

func hookIsWindowsPathToken(raw string) bool {
	if hookIsWindowsPathValue(raw) {
		return true
	}
	eq, ok := rt.Find(raw, "=")
	if !ok {
		return false
	}
	return hookIsWindowsPathValue(raw[eq+1 : len(raw)])
}

func hookUnescape(s string) string {
	out := []byte(nil)
	var quote byte
	i := 0
	for i < len(s) {
		b := s[i]
		i++
		if b == 92 && quote != 39 {
			if quote == 34 {
				out = append(out, b)
			}
			if i < len(s) {
				out = append(out, s[i])
				i++
			}
			continue
		}
		if quote == 0 && hookShellQuote(b) {
			quote = b
		} else if b == quote {
			quote = 0
		}
		out = append(out, b)
	}
	return rt.Lossy(out)
}

func hookStripPosixUnquotedEscapesToken(tok string) string {
	if !strings.Contains(tok, "\\") || hookIsWindowsPathValue(tok) {
		return tok
	}
	v, v2 := rt.Find(tok, "=")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		rhs := tok[result.Value+1 : len(tok)]
		if hookIsWindowsPathValue(rhs) {
			return hookUnescape(tok[:result.Value]) + "=" + rhs
		}
	}
	return hookUnescape(tok)
}

func hookShellDelimiter(b byte) bool {
	return b == 59 || b == 38 || b == 124 || b == 40 || b == 41
}

func hookStripPosixUnquotedEscapesLine(line string) string {
	if !strings.Contains(line, "\\") {
		return line
	}
	var out strings.Builder
	start := 0
	i := 0
	var quote byte
	for i < len(line) {
		b := line[i]
		if quote != 0 {
			if quote == 34 && b == 92 && i+1 < len(line) {
				i++
			} else if b == quote {
				quote = 0
			}
		} else if rewardAsciiSpace(b) || hookShellDelimiter(b) {
			if start < i {
				out.WriteString(hookStripPosixUnquotedEscapesToken(line[start:i]))
			}
			out.WriteString(line[i : i+1])
			start = i + 1
		} else if b == 92 && !hookIsWindowsPathToken(line[start:i]) {
			if i+1 < len(line) && !rewardAsciiSpace(line[i+1]) && !hookShellDelimiter(line[i+1]) {
				i++
			}
		} else if hookShellQuote(b) {
			quote = b
		}
		i++
	}
	if start < len(line) {
		out.WriteString(hookStripPosixUnquotedEscapesToken(line[start:len(line)]))
	}
	return out.String()
}

// The scanner retains raw offsets so quoted text can be masked byte for byte.
type HookSegment struct {
	Spans   []rt.Tuple2[int, int]
	Words   []string
	Lead    int
	Command string
}

func hookSegmentByte(b byte, i, length int, escaped *bool, quote *byte, start *int) bool {
	if *escaped {
		*escaped = false
		return true
	}
	if *quote != 0 {
		if *quote == b {
			*quote = 0
		} else if *quote == 34 && b == 92 {
			*escaped = true
		}
		return true
	}
	if !hookShellDelimiter(b) && b != 96 && !rewardAsciiSpace(b) {
		if *start == length {
			*start = i
		}
		if b == 92 {
			*escaped = true
		} else if hookShellQuote(b) {
			*quote = b
		}
		return true
	}
	return false
}

func hookSegments(s string) []HookSegment {
	var segments []HookSegment
	seg := HookSegment{}
	var quote byte
	escaped := false
	start := len(s)
	for i := range len(s) + 1 {
		var b byte
		if i == len(s) {
			b = 10
		} else {
			b = s[i]
		}
		if i < len(s) && hookSegmentByte(b, i, len(s), &escaped, &quote, &start) {
			continue
		}
		if start < i {
			seg.Spans = append(seg.Spans, rt.Tuple2[int, int]{A: start, B: i})
			seg.Words = append(seg.Words, s[start:i])
			start = len(s)
		}
		if !(len(seg.Words) == 0) && (hookShellDelimiter(b) || b == 96 || b == 10 || b == 13) {
			seg.Lead = hookLeadIndex(seg.Words)
			if seg.Lead < len(seg.Words) {
				seg.Command = hookWordBase(hookShellTrim(seg.Words[seg.Lead]))
			}
			segments = append(segments, seg)
			seg = HookSegment{}
		}
	}
	return segments
}

func hookShellQuoted(s string) bool {
	return len(s) >= 2 && hookShellQuote(s[0]) && s[0] == s[len(s)-1]
}

func hookHasSubstitution(s string) bool {
	var quote byte
	escaped := false
	for i := range len(s) {
		b := s[i]
		if escaped {
			escaped = false
			continue
		}
		if b == 92 && quote != 39 {
			escaped = true
		} else if quote == 0 && hookShellQuote(b) {
			quote = b
		} else if quote == b {
			quote = 0
		} else if quote != 39 && (b == 36 || b == 96) {
			return true
		}
	}
	return false
}

func hookMaskSegment(s string, seg HookSegment, listing bool, out *[]byte, cursor *int) {
	end := len(seg.Words)
	for j := seg.Lead + 1; j < end; j++ {
		word := seg.Words[j]
		if !listing && !hookShellQuoted(word) || hookHasSubstitution(word) {
			continue
		}
		pair := seg.Spans[j]
		a, b := pair.A, pair.B
		var first int
		if listing {
			first = a
		} else {
			first = a + 1
		}
		var end2 int
		if listing {
			end2 = b
		} else {
			end2 = b - 1
		}
		*out = append(*out, []byte(s[*cursor:first])...)
		for k := first; k < end2; k++ {
			ch := s[k]
			var v byte
			if ch == 10 || ch == 13 {
				v = ch
			} else {
				v = 32
			}
			*out = append(*out, v)
		}
		*cursor = end2
	}
}

func hookMaskArguments(s string, listing bool) string {
	segments := hookSegments(s)
	if !listing && strings.Contains(s, "|") {
		for _, seg := range segments {
			if ciIn([]string{"bash", "sh", "zsh", "dash", "ksh", "fish", "pwsh", "powershell", "cmd", "xargs", "eval", "source", ".", "parallel"}, seg.Command) {
				return s
			}
		}
	}
	var commands []string
	if listing {
		commands = []string{"ls", "dir", "stat", "du", "wc", "file"}
	} else {
		commands = []string{"echo", "printf", "grep", "egrep", "fgrep", "jq"}
	}
	out := []byte(nil)
	cursor := 0
	for _, seg := range segments {
		if !slices.Contains(commands, seg.Command) {
			continue
		}
		part := s[seg.Spans[0].A:seg.Spans[len(seg.Spans)-1].B]
		if strings.Contains(part, "<") || strings.Contains(part, ">") {
			continue
		}
		hookMaskSegment(s, seg, listing, &out, &cursor)
	}
	out = append(out, []byte(s[cursor:len(s)])...)
	return rt.Lossy(out)
}

func hookBlankQuotedTextArgs(s string) string {
	return hookMaskArguments(s, false)
}

func hookShortMessage(token string) bool {
	if len(token) < 2 || !strings.HasPrefix(token, "-") || !strings.HasSuffix(token, "m") {
		return false
	}
	end := len(token)
	for i := 1; i < end; i++ {
		if !rt.IsASCIIAlpha(token[i]) {
			return false
		}
	}
	return true
}

func hookSafeMessage(s string) bool {
	if !hookShellQuoted(s) {
		return false
	}
	quote := s[0]
	end := len(s) - 1
	for i := 1; i < end; i++ {
		b := s[i]
		if b == quote || b == 10 || b == 13 || quote == 34 && (b == 36 || b == 96 || b == 92) {
			return false
		}
	}
	return true
}

func hookGitSegment(seg HookSegment) *rt.Tuple2[string, int] {
	if seg.Command != "git" {
		return nil
	}
	k := seg.Lead + 1
	for k < len(seg.Words) {
		token := seg.Words[k]
		if !strings.HasPrefix(token, "-") {
			return new(rt.Tuple2[string, int]{A: rt.AsciiLower(token), B: k})
		}
		var v int
		if slices.Contains(hookGitGlobalArgFlags, token) {
			v = 2
		} else {
			v = 1
		}
		k += v
	}
	return nil
}

func hookMessageSpans(seg HookSegment, sub int) []rt.Tuple2[int, int] {
	var spans []rt.Tuple2[int, int]
	i := sub + 1
	for i < len(seg.Words) {
		token := seg.Words[i]
		pair := seg.Spans[i]
		a, b := pair.A, pair.B
		if token == "--" {
			break
		}
		if token == "--message" || hookShortMessage(token) {
			if i+1 < len(seg.Words) {
				spans = append(spans, seg.Spans[i+1])
				i++
			}
		} else if strings.HasPrefix(token, "--message=") {
			spans = append(spans, rt.Tuple2[int, int]{A: a + 10, B: b})
		} else if strings.HasPrefix(token, "-m=") {
			spans = append(spans, rt.Tuple2[int, int]{A: a + 3, B: b})
		} else if strings.HasPrefix(token, "-m") && len(token) > 2 && hookShellQuote(token[2]) {
			spans = append(spans, rt.Tuple2[int, int]{A: a + 2, B: b})
		}
		i++
	}
	return spans
}

func hookScrubCommitMessages(raw string) string {
	var out strings.Builder
	cursor := 0
	for _, seg := range hookSegments(raw) {
		found := hookGitSegment(seg)
		if found == nil {
			continue
		}
		if found.A != "commit" && found.A != "tag" {
			continue
		}
		for _, item := range hookMessageSpans(seg, found.B) {
			if !hookSafeMessage(raw[item.A:item.B]) {
				continue
			}
			out.WriteString(raw[cursor:item.A])
			out.WriteString("\"\"")
			cursor = item.B
		}
	}
	out.WriteString(raw[cursor:len(raw)])
	return out.String()
}

func hookWipText(s string) bool {
	text := rt.AsciiLower(rt.Trim(s))
	if text == "wip" || text == "checkpoint" {
		return true
	}
	for _, prefixValue := range []string{"wip:", "wip ", "wip(", "checkpoint:", "checkpoint ", "checkpoint(", "test(repro):", "test(repro) "} {
		if strings.HasPrefix(text, prefixValue) {
			return true
		}
	}
	return false
}

func hookWipSegment(s string, seg HookSegment, sub int) bool {
	spans := hookMessageSpans(seg, sub)
	if len(spans) == 0 {
		return false
	}
	for _, item := range spans {
		if hookSafeMessage(s[item.A:item.B]) {
			continue
		}
		for j := item.A; j < item.B; j++ {
			ch := s[j]
			if hookShellQuote(ch) || ch == 36 || ch == 96 || ch == 92 || ch == 10 || ch == 13 {
				return false
			}
		}
	}
	pair := spans[0]
	a, b := pair.A, pair.B
	if hookShellQuoted(s[a:b]) {
		return hookWipText(s[a+1 : b-1])
	}
	return hookWipText(s[a:b])
}

func hookNonWip(line string) bool {
	if strings.Contains(line, "$") || strings.Contains(line, "`") {
		return true
	}
	found := false
	for _, seg := range hookSegments(line) {
		found2 := hookGitSegment(seg)
		if found2 == nil {
			continue
		}
		if found2.A != "commit" {
			continue
		}
		if !hookWipSegment(line, seg, found2.B) {
			return true
		}
		found = true
	}
	return !found
}

func hookShellRewardLine(line string, benign Pattern, bounded, unbounded []Pattern) *string {
	if line == "" || findRule(benign, line, 0) != nil {
		return nil
	}
	if found := hookFindSubFloorMinFlag(line); found != nil {
		return new(*found)
	}
	for _, pattern := range bounded {
		if found2 := hookFindBoundedMatch(pattern, line); found2 != nil {
			return new(*found2)
		}
	}
	for _, pattern2 := range unbounded {
		if found2 := findRule(pattern2, line, 0); found2 != nil {
			return new(rt.Trim(found2.Groups[0]))
		}
	}
	return nil
}

func hookFindShellRewardHack(raw string) *string {
	cleaned := hookMaskArguments(hookScrubCommitMessages(raw), true)
	joined := rt.Replace(rt.Replace(cleaned, "\\\r\n", " "), "\\\n", " ")
	benign := compileRule(hookBenignSearch)
	var bounded []Pattern
	var unbounded []Pattern
	for _, source := range hookRewardBounded {
		bounded = append(bounded, compileRule(source))
	}
	for _, source2 := range hookRewardUnbounded {
		unbounded = append(unbounded, compileRule(source2))
	}
	for _, rawLine := range rt.Lines(joined) {
		line := rt.Trim(rawLine)
		if found := hookShellRewardLine(line, benign, bounded, unbounded); found != nil {
			return new(*found)
		}
		unescaped := rt.Trim(hookStripPosixUnquotedEscapesLine(line))
		if unescaped != line {
			if found2 := hookShellRewardLine(unescaped, benign, bounded, unbounded); found2 != nil {
				return new(*found2)
			}
		}
	}
	return nil
}

func hookClassifyShipCommand(raw string) ShipCommandKind {
	joined := rt.Replace(rt.Replace(raw, "\\\r\n", " "), "\\\n", " ")
	cleaned := hookBlankQuotedTextArgs(hookScrubCommitMessages(joined))
	benign := compileRule(hookBenignSearch)
	publish := compileRule(hookPublishCmd)
	commit := compileRule(hookCommitCmd)
	lines := rt.Lines(joined)
	clean := rt.Lines(cleaned)
	var kind ShipCommandKind
	for i := range min(len(lines), len(clean)) {
		line := rt.Trim(clean[i])
		plain := rt.Trim(hookStripPosixUnquotedEscapesLine(line))
		if line == "" || findRule(benign, line, 0) != nil || findRule(benign, plain, 0) != nil {
			continue
		}
		if findRule(publish, line, 0) != nil || findRule(publish, plain, 0) != nil {
			return ShipCommandKindPublish
		}
		if findRule(commit, line, 0) != nil {
			if hookNonWip(lines[i]) {
				kind = ShipCommandKindLocalCommit
			}
		} else if findRule(commit, plain, 0) != nil && hookNonWip(hookStripPosixUnquotedEscapesLine(lines[i])) {
			kind = ShipCommandKindLocalCommit
		}
	}
	return kind
}

func hookIsShipCommand(raw string) bool {
	return hookClassifyShipCommand(raw) != ShipCommandKindNone
}
