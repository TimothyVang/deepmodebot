package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type SimPolicy struct {
	Required bool
	Include  []string
	Exclude  []string
}

type SimReport struct {
	Enforced            bool
	HarnessFilesChanged []string
	Findings            []SlopFinding
}

var simSkip []string = []string{".git", ".scratch", ".worktrees", "node_modules", "__pycache__"}

var simNames []string = []string{"agents.md", "agents.override.md", "agents.local.md", "agent.md", "claude.md", "claude.local.md", "gemini.md", ".cursorrules", ".windsurfrules", ".clinerules", ".roorules", ".rules"}

var simFiles []string = []string{".github/copilot-instructions.md", ".deepmodebot/policy.xml", ".deepmodebot/ci.yml"}

var simDirs []string = []string{".omp/", ".claude/", ".agents/", ".agent/", ".codex/", ".gemini/", ".cursor/rules/", ".windsurf/rules/", ".devin/", ".roo/rules/", ".kiro/steering/", ".continue/rules/", ".amazonq/rules/", ".github/instructions/"}

func simTruthy(value jsonx.Value) bool {
	if value.IsNull() {
		return false
	}
	if value.IsBool() {
		b := value.Truth()
		return b
	}
	if value.IsString() {
		text := value.Text()
		return !(text == "")
	}
	if value.IsList() {
		items := value.Items()
		return len(items) != 0
	}
	if value.IsObject() {
		keys := value.Keys()
		return len(keys) != 0
	}
	return rt.Or(value.AsFloat(), 0.0) != 0.0
}

func simStr(value jsonx.Value) string {
	if value.IsNull() {
		return "None"
	}
	if value.IsBool() {
		b := value.Truth()
		if b {
			return "True"
		}
		return "False"
	}
	if value.IsString() {
		text := value.Text()
		return text
	}
	return simJSON(value)
}

func simText(obj jsonx.Value, key string) string {
	value, ok := obj.Get(key)
	if !ok {
		return ""
	}
	if simTruthy(value) {
		return simStr(value)
	}
	return ""
}

func simGet(obj jsonx.Value, key, defaultValue string) string {
	v, ok := obj.Get(key)
	if !ok {
		return defaultValue
	}
	return simStr(v)
}

func simPushUnicode(out *string, c uint32) {
	hexValue := "0123456789abcdef"
	var div uint32 = 1
	for c/div >= 16 {
		div *= 16
	}
	*out += "\\u{"
	for div > 0 {
		n := int(c / div % 16)
		*out += hexValue[n : n+1]
		div /= 16
	}
	*out += "}"
}

func simEscapeUnicode(c uint32) bool {
	return c < 32 || c >= 127 && c <= 160 || c >= 0x200b && c <= 0x200f || c >= 0x2028 && c <= 0x202e || c >= 0x2066 && c <= 0x2069 || c == 0xfeff
}

func simDebug(text string) string {
	out := "\""
	for c := range rt.Chars(text) {
		switch c {
		case 0:
			out += "\\0"
		case 9:
			out += "\\t"
		case 10:
			out += "\\n"
		case 13:
			out += "\\r"
		case 34:
			out += "\\\""
		case 92:
			out += "\\\\"
		default:
			if simEscapeUnicode(c) {
				simPushUnicode(&out, c)
			} else {
				out += string(rune(c))
			}
		}
	}
	out += "\""
	return out
}

func simNorm(raw string) string {
	path := rt.Replace(rt.Trim(raw), "\\", "/")
	start := 0
	for strings.HasPrefix(path[start:len(path)], "./") {
		start += 2
	}
	for start < len(path) && path[start] == 47 {
		start++
	}
	return path[start:len(path)]
}

func simWs(text string) string {
	return strings.Join(rt.Fields(text), " ")
}

func simCause(text string) string {
	return httpCatalogLower(simWs(text))
}

// fnmatchcase treats '^' literally and '!' as class negation. Like Python,
// '*' can match a slash and '?' consumes a whole Unicode scalar.
func simClass(pat string, start int, ch uint32) (bool, int) {
	i := start + 1
	negate := i < len(pat) && pat[i] == 33
	if negate {
		i++
	}
	first := i
	hit := false
	for i < len(pat) {
		if i > first && pat[i] == 93 {
			return hit != negate, i + 1
		}
		low := rt.DecodeChar(pat, i)
		i += low.Len
		if i+1 < len(pat) && pat[i] == 45 && pat[i+1] != 93 {
			high := rt.DecodeChar(pat, i+1)
			if low.C <= ch && ch <= high.C {
				hit = true
			}
			i += 1 + high.Len
		} else if low.C == ch {
			hit = true
		}
	}
	return ch == 91, start + 1
}

func simFnmatch(name, pat string) bool {
	i := 0
	j := 0
	star := 0
	retry := 0
	for i < len(name) {
		ch := rt.DecodeChar(name, i)
		if j < len(pat) {
			token := rt.DecodeChar(pat, j)
			if token.C == 42 {
				j++
				star = j
				retry = i
				continue
			}
			if token.C == 91 {
				hit, next := simClass(pat, j, ch.C)
				if hit {
					j = next
					i += ch.Len
					continue
				}
			} else if token.C == 63 || token.C == ch.C {
				j += token.Len
				i += ch.Len
				continue
			}
		}
		if star == 0 {
			return false
		}
		retry += rt.DecodeChar(name, retry).Len
		i = retry
		j = star
	}
	for j < len(pat) && pat[j] == 42 {
		j++
	}
	return j == len(pat)
}

func simTestPath(path string) bool {
	parts := rt.Split(path, "/")
	if len(parts) == 0 {
		return false
	}
	for i := range len(parts) - 1 {
		dir := parts[i]
		if dir == "test" || dir == "tests" || dir == "spec" || dir == "__tests__" {
			return true
		}
	}
	name := parts[len(parts)-1]
	if strings.HasPrefix(name, "test_") && len(name) >= 8 {
		end := len(name) - 1
		for i := 6; i < end; i++ {
			if name[i] == 46 {
				return true
			}
		}
	}
	for _, mark := range []string{"_test.", ".test.", ".spec."} {
		offset := 0
		for offset < len(name) {
			at, ok := rt.FindFrom(name, mark, offset)
			if !ok {
				break
			}
			offset = at + len(mark)
			if at > 0 && offset < len(name) {
				return true
			}
		}
	}
	return false
}

func simAttr(tag, key string) string {
	needle := key + "=\""
	i := 0
	boundary := true
	for i < len(tag) {
		if boundary && strings.HasPrefix(tag[i:len(tag)], needle) {
			start := i + len(needle)
			end, ok := rt.FindFrom(tag, "\"", start)
			if !ok {
				return ""
			}
			return tag[start:end]
		}
		ch := rt.DecodeChar(tag, i)
		boundary = rt.IsSpace(ch.C)
		i += ch.Len
	}
	return ""
}

func simPatterns(tag, key string) []string {
	var out []string
	for _, raw := range rt.Split(simAttr(tag, key), ",") {
		path := simNorm(raw)
		if !(path == "") {
			out = append(out, path)
		}
	}
	return out
}

func simPolicy(h *Host, root string) SimPolicy {
	cfg := SimPolicy{}
	path := nativeJoin(root, ".deepmodebot/policy.xml")
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return cfg
	}
	if meta.Kind != sys.KindFile {
		return cfg
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		return cfg
	}
	xml := slopStripComments(v)
	pos := 0
	for pos < len(xml) {
		at, ok := rt.FindFrom(xml, "<sim", pos)
		if !ok {
			break
		}
		pos = at + 4
		if pos == len(xml) {
			break
		}
		ch := rt.DecodeChar(xml, pos).C
		if !rt.IsSpace(ch) && ch != 47 && ch != 62 {
			continue
		}
		end, ok2 := rt.FindFrom(xml, ">", pos)
		if !ok2 {
			end = len(xml)
		}
		tag := xml[at:end]
		required := rt.AsciiLower(rt.Trim(simAttr(tag, "required")))
		cfg.Required = required == "true" || required == "1" || required == "yes"
		cfg.Include = simPatterns(tag, "paths")
		cfg.Exclude = simPatterns(tag, "exclude")
		break
	}
	return cfg
}

func simHarness(raw string, cfg SimPolicy) bool {
	path := simNorm(raw)
	if path == "" || path == simRel {
		return false
	}
	for _, part := range rt.Split(path, "/") {
		if slices.Contains(simSkip, part) {
			return false
		}
	}
	low := httpCatalogLower(path)
	if simTestPath(low) {
		return false
	}
	for _, pattern := range cfg.Exclude {
		if simFnmatch(low, httpCatalogLower(pattern)) {
			return false
		}
	}
	for _, pattern2 := range cfg.Include {
		if simFnmatch(low, httpCatalogLower(pattern2)) {
			return true
		}
	}
	parts := rt.Split(low, "/")
	if slices.Contains(simNames, parts[len(parts)-1]) || slices.Contains(simFiles, low) {
		return true
	}
	slashed := "/" + low
	for _, dir := range simDirs {
		if strings.Contains(slashed, "/"+dir) {
			return true
		}
	}
	return false
}

func simChanged(h *Host, root string, staged bool, base *string) []string {
	reference := rt.Or(base, "HEAD")
	args := []string{"diff", "--cached", "--name-only", "--diff-filter=ACMRD", "-z"}
	if !staged && !strings.HasPrefix(reference, "-") && gitText(h, root, []string{"rev-parse", "--verify", reference}) != nil {
		args[1] = reference
	}
	paths := rulesGitList(h, root, args)
	if !staged {
		for _, raw := range rulesGitList(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"}) {
			paths = append(paths, raw)
		}
	}
	var found rt.Set[string]
	for _, raw := range paths {
		path := simNorm(raw)
		if !(path == "") {
			found.Insert(path)
		}
	}
	return slopUnique(found)
}

func simMissing(harness []string, attemptsValue []jsonx.Value) *SlopFinding {
	var patterns []string
	for _, attempt := range attemptsValue {
		for _, value := range rulesRows(attempt, "files") {
			pattern := simNorm(simStr(value))
			if !simWildcard(pattern) {
				patterns = append(patterns, pattern)
			}
		}
	}
	var shown []string
	count := 0
	for _, path := range harness {
		var covered bool
		found := false
		for _, pattern := range patterns {
			if path == pattern || simFnmatch(path, pattern) {
				covered = true
				found = true
				break
			}
		}
		if !found {
			covered = false
		}
		if !covered {
			count++
			if len(shown) < 5 {
				shown = append(shown, path)
			}
		}
	}
	if len(shown) == 0 {
		return nil
	}
	message := "Harness edit not recorded in SIM (" + strconv.Itoa(count) + " file(s): " + strings.Join(shown, ", ") + ")."
	return new(simFinding("sim-missing-update", RuleSeverityP1, shown[0], message, simRecordValue))
}

func simHoldouts(h *Host, root string, findings *[]SlopFinding) {
	dir := nativeJoin(simMain(h, root), ".scratch/sim/proposals")
	var names []string
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		if len(entry.Name) > 5 && strings.HasSuffix(entry.Name, ".json") {
			names = append(names, entry.Name)
		}
	}
	rt.Sort(names)
	for _, name := range names {
		text, err := h.Fs.ReadText(nativeJoin(dir, name))
		if err != nil {
			continue
		}
		prop, err := jsonx.Parse(text)
		if err != nil {
			continue
		}
		raw := simText(prop, "split")
		if raw == "" {
			continue
		}
		split := httpCatalogLower(rt.Trim(raw))
		if split != "evolve" {
			*findings = append(*findings, simFinding("sim-holdout-leakage", RuleSeverityP0, ".scratch/sim/proposals/"+name, "Staged proposal uses split "+simDebug(split)+".", "Delete it and stage from evolve-set feedback."))
		}
	}
}

// A merged base may consist only of shards. A live gate still requires
// the primary SIM file, so a deletion cannot be masked by surviving shards.
func simCheckedStore(h *Host, root string, source SimSource) (*SimStore, error) {
	raw, err := simGitRaw(h, root, source)
	if err != nil {
		return nil, err
	}
	if raw.Sim == nil {
		return nil, nil
	}
	v, err := simFoldRaw(raw)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func simCheck(h *Host, root string, changed *[]string, staged bool, base *string) SimReport {
	cfg := simPolicy(h, root)
	reference := rt.Or(base, "HEAD")
	previous, err := simLoad(h, root, SimSourceCommit{reference})
	if err != nil {
		failure := err.(SimError)
		finding := simFinding("sim-schema-invalid", RuleSeverityP0, simRel, "Base `"+reference+"` SIM invalid: "+failure.Message, failure.Fix)
		return SimReport{Enforced: true, Findings: []SlopFinding{finding}}
	}
	if !simPresent(h, root) && !cfg.Required && previous == nil {
		return SimReport{Enforced: false}
	}
	var source SimSource
	if staged {
		source = SimSourceIndex{}
	} else {
		source = SimSourceDisk{}
	}
	loaded, err := simCheckedStore(h, root, source)
	if err != nil {
		failure := err.(SimError)
		return SimReport{
			Enforced: true,
			Findings: []SlopFinding{simFinding("sim-schema-invalid", RuleSeverityP0, simRel, failure.Message, failure.Fix)},
		}
	}
	if loaded == nil {
		msg := "`" + simRel + "` is missing."
		var finding SlopFinding
		if previous != nil {
			finding = simFinding("sim-history-tamper", RuleSeverityP0, simRel, msg, simInitValue)
		} else {
			finding = simFinding("sim-missing-store", RuleSeverityP1, simRel, msg, simInitValue)
		}
		return SimReport{Enforced: true, Findings: []SlopFinding{finding}}
	}
	report := SimReport{Enforced: true, Findings: simValidate(loaded.Value)}
	found := changed
	if found == nil {
		found = new(simChanged(h, root, staged, base))
	}
	paths := *found
	for _, raw := range paths {
		path := simNorm(raw)
		if simHarness(path, cfg) {
			report.HarnessFilesChanged = append(report.HarnessFilesChanged, path)
		}
	}
	if previous != nil {
		history, added := simCompare(previous.Value, loaded.Value)
		for _, finding2 := range history {
			report.Findings = append(report.Findings, finding2)
		}
		if found2 := simMissing(report.HarnessFilesChanged, added); found2 != nil {
			report.Findings = append(report.Findings, *found2)
		}
	}
	if !staged {
		simHoldouts(h, root, &report.Findings)
	}
	return report
}
