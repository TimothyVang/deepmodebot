package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var promptCodeExts []string = []string{"py", "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "blood", "go", "java", "cs", "rb", "php", "c", "cc", "cpp", "h", "hpp", "lua", "luau"}

var promptJsExts []string = []string{"js", "jsx", "ts", "tsx", "mjs", "cjs", "vue", "svelte"}

type PromptComment struct {
	Path      string `json:"path,required"`
	Line      int    `json:"line,required"`
	Text      string `json:"text,required"`
	HighScent bool   `json:"high_scent,required"`
}

type PromptSmell struct {
	Path     string `json:"path,required"`
	Line     int    `json:"line,required"`
	Kind     string `json:"kind,required"`
	Critical bool   `json:"critical,required"`
	Text     string `json:"text,required"`
}

// Prompt upgrades and suggestions share the same changed-line analysis.
type PromptDiff struct {
	FileCount            int             `json:"file_count"`
	LinesAdded           int             `json:"lines_added"`
	LinesDeleted         int             `json:"lines_deleted"`
	SensitivePaths       []string        `json:"sensitive_paths"`
	ToyShortcutCount     int             `json:"toy_shortcut_count"`
	ToyShortcuts         []PromptSmell   `json:"toy_shortcuts"`
	TestPaths            []string        `json:"test_paths"`
	CodePaths            []string        `json:"code_paths"`
	AddedComments        []PromptComment `json:"added_comments"`
	WorkaroundSmells     []PromptSmell   `json:"workaround_smells"`
	MeasuredSize         string          `json:"measured_size"`
	AddedCommentCount    int             `json:"added_comment_count"`
	WorkaroundSmellCount int             `json:"workaround_smell_count"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PromptDiff) SetDefaults() {
	v.MeasuredSize = "none"
}

func promptDiffRules() rt.Map[string, Pattern] {
	rules := quotaRules()
	rules.Insert("test_path", compileRule(`(?i)(?:^|/)(?:tests?/|spec/|__tests__/|evals/)|(?:^|/)(?:test_[^/]+|[^/]+(?:_test|\.test|\.spec)\.[^/]+|(?:tests?|[^/]+(?:_tests|_spec))\.blood)$`))
	rules.Insert("luau_directive", compileRule("(?i)^!(?:strict|nonstrict|nocheck|native|optimize)\\b"))
	rules.Insert("comment_keep", compileRule("(?i)(?:spdx-license-identifier|copyright\\b|prettier-ignore|https?://\\S+)"))
	rules.Insert("comment_scent", compileRule(`(?i)(?:eslint-disable|@ts-ignore|@ts-expect-error|\bnoqa\b|type:\s*ignore|\btodo\b|\bfixme\b|\bimportant\b|\bdo\s+not\s+remove\b|\btoo\s+risky\b|\bfine\s+for\s+now\b|\bworkaround\b|\bhack\b)`))
	rules.Insert("string_literal", compileRule("\"(?:\\\\.|[^\"\\\\])*\"|'(?:\\\\.|[^'\\\\])*'|`(?:\\\\.|[^`\\\\])*`"))
	rules.Insert("smell_timer", compileRule(`\b(?:setTimeout|requestAnimationFrame|requestIdleCallback)\s*\(`))
	rules.Insert("smell_effect", compileRule(`\buseEffect\s*\(`))
	rules.Insert("smell_any", compileRule(`\bas\s+any\b|\bas\s+unknown\s+as\b`))
	rules.Insert("toy_not_impl", compileRule(`(?i)\b(?:NotImplementedError|unimplemented!\s*\(|todo!\s*\(|throw\s+new\s+Error\s*\(\s*['"]not\s+implemented)`))
	rules.Insert("toy_placeholder", compileRule(`(?i)\b(?:placeholder\s+(?:impl|implementation|stub|logic|value|return|data|code|solver|mesh|fallback)|stub\s+for\s+now|simplified\s+fallback|fake_data|mock_data|optional\s+hardcore)\b`))
	rules.Insert("toy_deferred", compileRule(`(?i)\b(?:TODO|FIXME)\b.{0,40}\b(?:later|hardcore|real\s+impl|future|upgrade|placeholder)\b`))
	rules.Insert("toy_comment_placeholder", compileRule(`(?i)\b(?:placeholder|stub|simplified\s+fallback|optional\s+hardcore)\b`))
	rules.Insert("hunk_header", compileRule("\\+(\\d+)"))
	rules.Insert("rename_brace", compileRule("\\{[^{}]* => ([^{}]*)\\}"))
	return rules
}

func promptRename(rules rt.Map[string, Pattern], raw string) string {
	var path strings.Builder
	start := 0
	for _, hit := range captures(rules, "rename_brace", raw) {
		path.WriteString(raw[start:hit.Start])
		path.WriteString(hit.Groups[1])
		start = hit.End
	}
	path.WriteString(raw[start:len(raw)])
	v, v2 := rt.Find(path.String(), " => ")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return path.String()[result.Value+4 : len(path.String())]
	}
	return path.String()
}

func promptNumstat(rules rt.Map[string, Pattern], raw string, stats *rt.Map[string, rt.Tuple2[int, int]]) {
	for _, line := range rt.Lines(raw) {
		parts := rt.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		var name string
		if strings.Contains(parts[2], " => ") {
			name = promptRename(rules, parts[2])
		} else {
			name = parts[2]
		}
		path := rt.Replace(mdTrim(rt.Trim(name), "\""), "\\", "/")
		if path == "" || strings.HasPrefix(path, ".scratch/") || strings.HasPrefix(path, ".worktrees/") {
			continue
		}
		pair, ok := stats.Get(path)
		added, deleted := pair.A, pair.B
		if !ok {
			added, deleted = 0, 0
		}
		v, _ := rt.ParseCount(parts[0])
		v2, _ := rt.ParseCount(parts[1])
		stats.Insert(path, rt.Tuple2[int, int]{A: added + v, B: deleted + v2})
	}
}

func promptUntracked(h *Host, root, raw string, stats *rt.Map[string, rt.Tuple2[int, int]]) {
	for _, line := range rt.Lines(raw) {
		path := rt.Replace(rt.Trim(line), "\\", "/")
		if path == "" || stats.Lookup(path) != nil {
			continue
		}
		var skip bool
		found := false
		for _, part := range rt.Split(path, "/") {
			if slices.Contains(gateSkipDirs, part) {
				skip = true
				found = true
				break
			}
		}
		if !found {
			skip = false
		}
		if !skip {
			stats.Insert(path, rt.Tuple2[int, int]{A: diffUntracked(h, root, path).Added, B: 0})
		}
	}
}

func promptDiffStats(h *Host, root string, rules rt.Map[string, Pattern], requested *string, staged bool, head *string) (rt.Map[string, rt.Tuple2[int, int]], *string) {
	var stats rt.Map[string, rt.Tuple2[int, int]]
	base := requested
	if requested != nil {
		found := quotaGit(h, root, []string{"diff", "--relative", "--numstat", *requested})
		if found == nil {
			found = new(rt.Or(quotaGit(h, root, []string{"diff", "--relative", "--numstat", *requested + "...HEAD"}), ""))
		}
		raw := *found
		promptNumstat(rules, raw, &stats)
	} else if staged {
		promptNumstat(rules, rt.Or(quotaGit(h, root, []string{"diff", "--relative", "--cached", "--numstat"}), ""), &stats)
	} else if head != nil {
		promptNumstat(rules, rt.Or(quotaGit(h, root, []string{"diff", "--relative", "--numstat", "HEAD"}), ""), &stats)
	} else {
		promptNumstat(rules, rt.Or(quotaGit(h, root, []string{"diff", "--relative", "--cached", "--numstat"}), ""), &stats)
		promptNumstat(rules, rt.Or(quotaGit(h, root, []string{"diff", "--relative", "--numstat"}), ""), &stats)
	}
	if !staged {
		promptUntracked(h, root, rt.Or(quotaGit(h, root, []string{"ls-files", "--others", "--exclude-standard"}), ""), &stats)
	}
	if stats.Len() == 0 && requested == nil && !staged && head != nil {
		ancestor := quotaMergeBase(h, root)
		if !(ancestor == "") {
			promptNumstat(rules, rt.Or(quotaGit(h, root, []string{"diff", "--relative", "--numstat", ancestor}), ""), &stats)
			base = new(ancestor)
		}
	}
	return stats, base
}

func promptDiffSummary(rules rt.Map[string, Pattern], stats rt.Map[string, rt.Tuple2[int, int]]) PromptDiff {
	paths := slices.Clone(stats.Keys())
	rt.Sort(paths)
	report := PromptDiff{FileCount: len(paths), MeasuredSize: "none"}
	for _, path := range paths {
		pair, ok := stats.Get(path)
		added, deleted := pair.A, pair.B
		if !ok {
			continue
		}
		report.LinesAdded += added
		report.LinesDeleted += deleted
		if matches(rules, "test_path", path) {
			report.TestPaths = append(report.TestPaths, path)
		} else {
			v, _ := rt.Extension(path)
			if slices.Contains(promptCodeExts, rt.AsciiLower(v)) {
				report.CodePaths = append(report.CodePaths, path)
			}
		}
		if matches(rules, "sensitive_path", path) {
			report.SensitivePaths = append(report.SensitivePaths, path)
		}
	}
	lines := report.LinesAdded + report.LinesDeleted
	if len(paths) == 0 {
		report.MeasuredSize = "none"
	} else if lines <= 30 && len(paths) <= 2 && len(report.SensitivePaths) == 0 {
		report.MeasuredSize = "S"
	} else if lines > 250 || len(paths) > 8 || len(report.SensitivePaths) >= 2 {
		report.MeasuredSize = "L"
	} else {
		report.MeasuredSize = "M"
	}
	return report
}

func promptCommentMarker(ext string) string {
	switch ext {
	case "py", "rb", "sh", "bash", "zsh", "ps1":
		return "#"
	case "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "blood", "go", "java", "cs", "php", "c", "cc", "cpp", "h", "hpp":
		return "//"
	case "lua", "luau", "sql":
		return "--"
	default:
		return ""
	}
}

func promptInline(text, marker string, rust bool) *string {
	var quote byte
	i := 0
	for i+len(marker) <= len(text) {
		b := text[i]
		if quote != 0 {
			if b == 92 {
				i += 2
				continue
			}
			if b == quote {
				quote = 0
			}
		} else if b == 39 && rust {
			if found := cqSingleQuote(text, i, true); found != nil {
				i = *found
				continue
			}
		} else if b == 39 || b == 34 {
			quote = b
		} else if b == marker[0] && strings.HasPrefix(text[i:len(text)], marker) && (marker != "//" || i == 0 || text[i-1] != 58) {
			return new(rt.Trim(text[i+len(marker) : len(text)]))
		}
		i++
	}
	return nil
}

func promptCommentBody(rules rt.Map[string, Pattern], ext, text string) *string {
	marker := promptCommentMarker(ext)
	stripped := rt.TrimStart(text)
	if marker == "" || marker == "#" && strings.HasPrefix(stripped, "#!") {
		return nil
	}
	if marker == "//" && strings.HasPrefix(stripped, "/*") && !strings.HasPrefix(stripped, "/**") {
		var end int
		if strings.HasSuffix(stripped, "*/") && len(stripped) >= 4 {
			end = len(stripped) - 2
		} else {
			end = len(stripped)
		}
		return new(mdTrim(stripped[2:end], " *"))
	}
	found := promptInline(text, marker, ext == "rs")
	if found == nil {
		return nil
	}
	body := *found
	if (ext == "lua" || ext == "luau") && matches(rules, "luau_directive", body) {
		return nil
	}
	return new(body)
}

func promptWorkaround(rules rt.Map[string, Pattern], text string) string {
	stripped := rt.TrimStart(text)
	for _, marker := range []string{"#", "//", "--", "/*", "*"} {
		if strings.HasPrefix(stripped, marker) {
			return ""
		}
	}
	if strings.Contains(text, "re.compile(") {
		return ""
	}
	code := replaceMatches(rules, "string_literal", text, "\"\"")
	if matches(rules, "smell_timer", code) {
		return "imperative-timer"
	}
	if matches(rules, "smell_effect", code) {
		return "raw-use-effect"
	}
	if matches(rules, "smell_any", code) {
		return "unsafe-type-escape"
	}
	return ""
}

type PromptScan struct {
	Path      string
	Ext       string
	Smells    bool
	Shortcuts bool
}

func promptScanTargets(paths []string, rules rt.Map[string, Pattern]) rt.Map[string, PromptScan] {
	var targets rt.Map[string, PromptScan]
	for _, path := range paths {
		v, _ := rt.Extension(path)
		ext := rt.AsciiLower(v)
		source := !matches(rules, "test_path", path)
		shortcuts := source && slices.Contains(promptCodeExts, ext)
		smells := source && slices.Contains(promptJsExts, ext) && !strings.HasPrefix(path, "docs/assets/")
		if smells || !(promptCommentMarker(ext) == "") {
			targets.Insert(path, PromptScan{Path: path, Ext: ext, Smells: smells, Shortcuts: shortcuts})
		}
	}
	return targets
}

func grillShortcut(rules rt.Map[string, Pattern], text, comment string) string {
	for _, skip := range []string{"re.compile(", "/deep ", "Hardcore Mode", "hardcore-craft-depth"} {
		if strings.Contains(text, skip) {
			return ""
		}
	}
	if !(comment == "") && matches(rules, "toy_comment_placeholder", comment) {
		return "comment-placeholder-shortcut"
	}
	if matches(rules, "toy_not_impl", text) {
		return "not-implemented-stub"
	}
	if matches(rules, "toy_placeholder", text) {
		return "placeholder-shortcut"
	}
	if matches(rules, "toy_deferred", text) {
		return "deferred-real-impl"
	}
	return ""
}

func grillRecord(hits *[]PromptSmell, target PromptScan, line int, kind string, critical bool, text string, limit int) {
	if len(*hits) < limit {
		*hits = append(*hits, PromptSmell{Path: target.Path, Line: line, Kind: kind, Critical: critical, Text: firstChars(rt.Trim(text), 120)})
	}
}

func promptScanLine(rules rt.Map[string, Pattern], target PromptScan, line int, text string, report *PromptDiff, limit int) {
	body := rt.Or(promptCommentBody(rules, target.Ext, text), "")
	if !(body == "") && (matches(rules, "comment_scent", body) || !matches(rules, "comment_keep", body)) {
		if len(report.AddedComments) < limit {
			report.AddedComments = append(report.AddedComments, PromptComment{Path: target.Path, Line: line, Text: firstChars(body, 120), HighScent: matches(rules, "comment_scent", body)})
		}
		report.AddedCommentCount++
	}
	if target.Shortcuts {
		shortcut := grillShortcut(rules, text, body)
		if !(shortcut == "") {
			grillRecord(&report.ToyShortcuts, target, line, shortcut, true, text, limit)
			report.ToyShortcutCount++
		}
	}
	if !target.Smells {
		return
	}
	kind := promptWorkaround(rules, text)
	if !(kind == "") {
		critical := kind == "unsafe-type-escape"
		grillRecord(&report.WorkaroundSmells, target, line, kind, critical, text, limit)
		report.WorkaroundSmellCount++
	}
}

type PromptDiffSeen struct {
	Paths rt.Set[string]
	Lines rt.Set[string]
}

func promptScanPatch(rules rt.Map[string, Pattern], targets rt.Map[string, PromptScan], patch string, seen *PromptDiffSeen, report *PromptDiff, limit int) {
	path := ""
	line := 0
	for _, raw := range rt.Lines(patch) {
		if strings.HasPrefix(raw, "diff --git ") {
			path = ""
		} else if strings.HasPrefix(raw, "+++ ") {
			path = rt.Replace(mdTrim(rt.Trim(raw[4:len(raw)]), "\""), "\\", "/")
			if path == "/dev/null" {
				path = ""
				continue
			}
			if strings.HasPrefix(path, "b/") {
				path = path[2:len(path)]
			}
			seen.Paths.Insert(path)
		} else if strings.HasPrefix(raw, "@@ ") {
			hits := captures(rules, "hunk_header", raw)
			if len(hits) == 0 {
				line = 0
			} else {
				v, _ := rt.ParseCount(hits[0].Groups[1])
				line = v
			}
		} else if strings.HasPrefix(raw, "+") && !strings.HasPrefix(raw, "+++") {
			found := targets.Lookup(path)
			if found == nil {
				continue
			}
			target := *found
			key := strconv.Itoa(line) + ":" + path
			line++
			if seen.Lines.Has(key) {
				continue
			}
			seen.Lines.Insert(key)
			promptScanLine(rules, target, line-1, raw[1:len(raw)], report, limit)
		}
	}
}

func promptScanAdded(h *Host, root string, rules rt.Map[string, Pattern], targets rt.Map[string, PromptScan], base string, staged bool, report *PromptDiff, limit int) {
	if targets.Len() == 0 {
		return
	}
	seen := PromptDiffSeen{}
	files := slices.Clone(targets.Keys())
	rt.Sort(files)
	var prefixes [][]string
	if !(base == "") {
		prefixes = [][]string{[]string{"diff", "--relative", "-U0", base}}
	} else if staged {
		prefixes = [][]string{[]string{"diff", "--relative", "--cached", "-U0"}}
	} else {
		prefixes = [][]string{[]string{"diff", "--relative", "--cached", "-U0"}, []string{"diff", "--relative", "-U0"}}
	}
	for _, prefixValue := range prefixes {
		args := slices.Clone(prefixValue)
		args = append(args, "--")
		for _, path := range files {
			args = append(args, path)
		}
		found := quotaGit(h, root, args)
		if found == nil {
			continue
		}
		patch := *found
		promptScanPatch(rules, targets, patch, &seen, report, limit)
	}
	if staged {
		return
	}
	for _, path := range files {
		if seen.Paths.Has(path) {
			continue
		}
		full := nativeJoin(root, path)
		info, err := h.Fs.Lstat(full)
		if err != nil {
			continue
		}
		if info.Kind != sys.KindFile {
			continue
		}
		text, err := h.Fs.ReadText(full)
		if err != nil {
			continue
		}
		found := targets.Lookup(path)
		if found == nil {
			continue
		}
		target := *found
		line := 0
		for _, raw := range rt.Lines(text) {
			line++
			promptScanLine(rules, target, line, raw, report, limit)
		}
	}
}

func grillValidateBase(raw string) error {
	if rt.Trim(raw) == "" {
		return DbError{Message: "--base cannot be empty"}
	}
	if strings.HasPrefix(rt.Trim(raw), "-") {
		return DbError{Message: "invalid --base " + jsonx.Encode(raw) + ": git ref must not start with '-'"}
	}
	return nil
}

func grillInspect(h *Host, root string, requested *string, gitOnly bool) (jsonx.Value, error) {
	safe, err := proofRoot(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if requested != nil {
		if err := grillValidateBase(*requested); err != nil {
			return jsonx.Value{}, err
		}
	}
	git := proofGitRoot(h, safe)
	if !git && gitOnly {
		return jsonx.Value{}, nil
	}
	rules := promptDiffRules()
	report, _, _, _, err := grillMeasure(h, safe, rules, requested, git, false, nil, 25)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "cannot encode prompt diff"}
	}
	return v, nil
}

func promptDiff(h *Host, root string) (jsonx.Value, error) {
	v, err := grillInspect(h, root, nil, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func grillDiff(h *Host, root string, base *string) (jsonx.Value, error) {
	v, err := grillReport(h, root, base, false, nil)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func suggestDiff(h *Host, root string) (jsonx.Value, error) {
	v, err := grillInspect(h, root, nil, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
