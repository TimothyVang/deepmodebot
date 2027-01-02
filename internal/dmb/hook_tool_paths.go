package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var hookToolPathKeys []string = []string{"path", "paths", "filepath", "file", "files", "notebookpath", "directory", "dir", "cwd", "root", "targetfile", "searchpath", "searchdirectory", "directorypath", "absolutepath", "abspath", "workdir", "filename"}

const hookHeaderTag string = "^\\[(.+)#[0-9A-Za-z]+\\]$"

func hookGitRaw(raw string) bool {
	re := compileRule("(?i)(?:^|/)[^/]*\\.git/(?:objects|logs|lost-found)(?:/|$)|(?:^|/)objects/(?:pack|info|[0-9a-f]{2})(?:/|$)")
	return findRule(re, rt.Replace(raw, "\\", "/"), 0) != nil
}

func hookToolVariants(value string) []string {
	var out []string
	if value == "" {
		return out
	}
	out = append(out, value)
	for _, source := range []string{"#[0-9A-Za-z]{4}$", ":\\d+(?:-\\d+)?(?:,.*)?$"} {
		if found := findRule(compileRule(source), value, 0); found != nil {
			path := value[:found.Start]
			if !(path == "") && !slices.Contains(out, path) {
				out = append(out, path)
			}
		}
	}
	for _, source2 := range []string{hookHeaderTag, "^(.{2,}?):[^/\\\\]"} {
		if found := findRule(compileRule(source2), value, 0); found != nil {
			path := found.Groups[1]
			if !(path == "") && !slices.Contains(out, path) {
				out = append(out, path)
			}
		}
	}
	return out
}

func hookMvDestination(rest string) string {
	text := rt.Trim(rest)
	if text == "" {
		return ""
	}
	quote := text[0]
	if !hookShellQuote(quote) {
		words := rt.Fields(text)
		return words[0]
	}
	i := 1
	for i < len(text) {
		if text[i] == quote {
			return rt.Trim(text[1:i])
		}
		if text[i] == 92 && quote != 39 {
			i++
		}
		i++
	}
	return rt.Trim(text[1:len(text)])
}

func hookOmpEditLine(line string, allowMv bool, tag Pattern) (string, bool) {
	if strings.HasPrefix(line, "+") {
		return "", false
	}
	if strings.HasPrefix(line, "@@:open") {
		if len(line) == 7 || !rt.IsSpace(rt.DecodeChar(line, 7).C) {
			return "", false
		}
		return rt.Trim(hookGitUnquote(rt.Trim(line[7:len(line)]))), true
	}
	trimmed := rt.Trim(line)
	if found := findRule(tag, trimmed, 0); found != nil {
		return rt.Trim(hookGitUnquote(rt.Trim(found.Groups[1]))), true
	}
	if allowMv && len(trimmed) >= 3 && rewardAsciiSpace(trimmed[2]) && (trimmed[0] == 77 || trimmed[0] == 109) && (trimmed[1] == 86 || trimmed[1] == 118) {
		return hookMvDestination(trimmed[2:len(trimmed)]), false
	}
	return "", false
}

func hookExtractOmpEditTargets(raw string, allowBareMv bool) []string {
	tag := compileRule(hookHeaderTag)
	var out []string
	allowMv := allowBareMv
	for _, line := range rt.Lines(raw) {
		path, header := hookOmpEditLine(line, allowMv, tag)
		if path == "" {
			continue
		}
		if header {
			allowMv = true
		}
		if !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	return out
}

func hookToolPathsAndPatterns(toolName string, input jsonx.Value, search bool) ([]string, []string) {
	tool := rt.AsciiLower(toolName)
	allowPattern := search && !strings.Contains(tool, "grep")
	var bases []string
	var patterns []string
	names := slices.Clone(decisionFields(input).Keys())
	rt.Sort(names)
	for _, key := range names {
		norm := rt.Replace(rt.Replace(rt.AsciiLower(strings.Join(rt.Fields(key), "")), "_", ""), "-", "")
		pattern := norm == "glob" || norm == "include" || norm == "pattern" && allowPattern
		if !pattern && !slices.Contains(hookToolPathKeys, norm) {
			continue
		}
		var values []string
		if found := hookString(input, key); found != nil {
			values = []string{*found}
		} else {
			values = visualStrings(input, key)
		}
		for _, item := range values {
			if pattern {
				patterns = append(patterns, item)
			} else {
				bases = append(bases, item)
			}
		}
	}
	if found := hookString(input, "input"); found != nil {
		for _, target := range hookExtractOmpEditTargets(*found, tool == "edit" || strings.HasSuffix(tool, "_edit")) {
			bases = append(bases, target)
		}
	}
	return bases, patterns
}

func hookToolCheckText(h *Host, scan *HookHoldoutScan, cwd []string, text string, search bool) *string {
	for _, variant := range hookToolVariants(rt.Trim(text)) {
		paths := hookCandidates(h, scan, variant, cwd)
		if scan.BudgetExhausted || hookGitRaw(variant) || hookHasWinGlobalroot(variant) || hookReaches(*scan, paths) || hookHasHoldoutSegment(paths) || search && hookAbove(*scan, paths, true) {
			return new(variant)
		}
	}
	return nil
}

func hookToolTerms(h *Host, scan *HookHoldoutScan, dir, group []string, search bool) *string {
	for _, value := range group {
		for _, part := range rt.Split(value, ";") {
			if found := hookToolCheckText(h, scan, dir, part, search); found != nil {
				return new(*found)
			}
		}
	}
	return nil
}

func hookHoldoutToolHit(h *Host, toolName string, input jsonx.Value, cwd string) *string {
	if !input.IsObject() {
		return nil
	}
	search := findRule(compileRule("(?i)grep|glob|find|^ls$|list|tree|walk|^dir$|^rg$"), toolName, 0) != nil
	bases, patterns := hookToolPathsAndPatterns(toolName, input, search)
	if !search && len(bases) == 0 && len(patterns) == 0 {
		return nil
	}
	scan := hookHoldoutScan(h, cwd)
	dir := slices.Clone(scan.Cwd)
	// Check the unjoined terms first, then stream the base/pattern cross product.
	if found := hookToolTerms(h, &scan, dir, bases, search); found != nil {
		return new(*found)
	}
	if found2 := hookToolTerms(h, &scan, dir, patterns, search); found2 != nil {
		return new(*found2)
	}
	implicit := len(bases) == 0
	if implicit {
		bases = append(bases, hookJoinSegs(dir))
	}
	for _, base := range bases {
		end := len(base)
		for end > 0 && (base[end-1] == 47 || base[end-1] == 92) {
			end--
		}
		for _, pattern := range patterns {
			joined := base[:end] + "/" + pattern
			if found3 := hookToolCheckText(h, &scan, dir, joined, search); found3 != nil {
				return new(*found3)
			}
		}
	}
	if search && implicit && hookAbove(scan, [][]string{slices.Clone(dir)}, false) {
		return new(hookJoinSegs(dir))
	}
	return nil
}
