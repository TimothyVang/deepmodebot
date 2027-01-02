package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ruleStoreReason string = "deepmodebot rule approval: .deepmodebot/rules/ holds the owner's rule ledger; agents may not write, move or delete anything in it."

func rulesRemoteUnc(h *Host, cwd, raw string) bool {
	if sys.Target() != sys.Windows {
		return false
	}
	path := rt.Replace(raw, "\\", "/")
	if !strings.HasPrefix(path, "//") {
		return false
	}
	host := rt.AsciiLower(rt.Split(path[2:len(path)], "/")[0])
	switch host {
	case "", ".", "?", "localhost", "127.0.0.1", "[::1]":
		return false
	default:
	}
	if host == rt.AsciiLower(rt.Or(h.Env.Var("COMPUTERNAME"), "")) {
		return false
	}
	here := rt.Replace(cwd, "\\", "/")
	if !strings.HasPrefix(here, "//") {
		return true
	}
	var start int
	if strings.HasPrefix(here, "//?/UNC/") {
		start = 8
	} else {
		start = 2
	}
	return rt.AsciiLower(rt.Split(here[start:len(here)], "/")[0]) != host
}

func rulesOwningRoot(h *Host, full string) *string {
	flavor := rt.HostFlavor()
	var dir bool
	if result := rt.Try(h.Fs.Stat(full)); result.Err == nil {
		dir = result.Value.Kind == sys.KindDir
	} else {
		dir = false
	}
	var cur string
	if dir {
		cur = full
	} else {
		v, err := rt.ParentPathIn(flavor, full)
		if err != nil {
			v = full
		}
		cur = v
	}
	for {
		if rt.Try(h.Fs.Lstat(nativeJoin(cur, ".git"))).Err == nil {
			return new(cur)
		}
		if rt.Try(h.Fs.Lstat(nativeJoin(cur, ledgerPath))).Err == nil && !rulesUser(h, cur) {
			return new(cur)
		}
		next, err := rt.ParentPathIn(flavor, cur)
		if err != nil {
			return nil
		}
		if next == cur {
			return nil
		}
		cur = next
	}
}

func rulesExpandTilde(h *Host, raw string) string {
	path := rt.Trim(raw)
	if path == "~" {
		return rulesHome(h)
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\") {
		return nativeJoin(rulesHome(h), path[2:len(path)])
	}
	return path
}

func rulesRelative(h *Host, full, root string) *string {
	flavor := rt.HostFlavor()
	path := rt.NormalizePathIn(flavor, full)
	base := rt.NormalizePathIn(flavor, root)
	if found := fenceRelative(base, path); found != nil {
		return new(*found)
	}
	fk, err := normCompareKey(h, path)
	if err != nil {
		return nil
	}
	rk, err := normCompareKey(h, base)
	if err != nil {
		return nil
	}
	if fk == rk {
		return new("")
	}
	if !strings.HasPrefix(fk, rk+"/") {
		return nil
	}
	rest := fk[len(rk)+1 : len(fk)]
	original := rt.Replace(path, "\\", "/")
	if len(rest) <= len(original) {
		start := len(original) - len(rest)
		if start == len(original) || original[start] < 128 || original[start] >= 192 {
			return new(original[start:len(original)])
		}
	}
	return new(rest)
}

func rulesLocations(h *Host, cwd, raw string, removes bool) []rt.Tuple2[string, string] {
	if rt.Trim(raw) == "" || rulesRemoteUnc(h, cwd, rt.Trim(raw)) {
		return []rt.Tuple2[string, string]{}
	}
	flavor := rt.HostFlavor()
	path := rulesExpandTilde(h, raw)
	joined := rt.NormalizePathIn(flavor, nativeJoin(cwd, path))
	variants := []string{joined}
	// Deleting a link affects its directory entry, writing through it can
	// also modify the final target. Always resolve intermediate components.
	if result := rt.Try(rt.ParentPathIn(flavor, joined)); result.Err == nil {
		if result2 := rt.Try(rt.FileNameIn(flavor, joined)); result2.Err == nil {
			v, err := realPath(h, result.Value)
			if err != nil {
				v = result.Value
			}
			resolved := nativeJoin(v, result2.Value)
			if !slices.Contains(variants, resolved) {
				variants = append(variants, resolved)
			}
		}
	}
	if !removes {
		target, err := realPath(h, joined)
		if err != nil {
			target = joined
		}
		if !slices.Contains(variants, target) {
			variants = append(variants, target)
		}
	}
	return rulesUserLocations(h, variants)
}

func rulesUserLocations(h *Host, variants []string) []rt.Tuple2[string, string] {
	home := rulesHome(h)
	userOn := rt.Try(h.Fs.Lstat(nativeJoin(home, ledgerPath))).Err == nil
	var out []rt.Tuple2[string, string]
	for _, full := range variants {
		var roots []string
		if found := rulesOwningRoot(h, full); found != nil {
			roots = append(roots, *found)
		}
		if userOn {
			roots = append(roots, home)
		}
		for _, root := range roots {
			found2 := rulesRelative(h, full, root)
			if found2 == nil {
				continue
			}
			if *found2 != ".." && !strings.HasPrefix(*found2, "../") {
				out = append(out, rt.Tuple2[string, string]{A: root, B: *found2})
			}
		}
	}
	return out
}

func rulesScopeReason(h *Host, root, rel string) string {
	c := rulesClean(rel)
	if rulesUser(h, root) {
		return "deepmodebot rule approval: `~/" + c + "` is a user-level agent rule (it loads into every agent session), and only the owner approves those. Write your draft under .scratch/, run `dmb rules propose --user --item " + c + " --file <draft> --reason \"<why>\"`, and tell the owner to review it with `deepmodebot rules review --user`."
	}
	return "deepmodebot rule approval: `" + c + "` is an agent rule file, and only the project owner approves rule changes. Write your draft under .scratch/, run `dmb rules propose --item " + c + " --file <draft> --reason \"<why>\"`, and tell the owner to review it with `deepmodebot rules review`."
}

func rulesOwnerReason(sub string) string {
	return "deepmodebot rule approval: `rules " + sub + "` is owner-only. Ask the owner to run `deepmodebot rules " + sub + "` in their own terminal."
}

func rulesDirReason(h *Host, root, rel string) *string {
	var full string
	if rel == "" {
		full = root
	} else {
		full = nativeJoin(root, rel)
	}
	info, err := h.Fs.Lstat(full)
	if err != nil {
		return nil
	}
	if info.Kind != sys.KindDir || !rulesEnabled(h, root) {
		return nil
	}
	if rel == "" {
		return new(rulesScopeReason(h, root, "."))
	}
	prefixValue := rt.AsciiLower(rel) + "/"
	if strings.HasPrefix(".deepmodebot/rules/", prefixValue) {
		return new(ruleStoreReason)
	}
	for _, file := range rulesFiles(h, root, false) {
		if strings.HasPrefix(rt.AsciiLower(file), prefixValue) {
			return new(rulesScopeReason(h, root, rel))
		}
	}
	return nil
}

func rulesLiteralReason(h *Host, cwd, raw string, removes bool) *string {
	for _, item := range rulesLocations(h, cwd, raw, removes) {
		if !(item.B == "") && (rulesStore(item.B) || rulesPath(h, item.A, item.B)) {
			if rulesEnabled(h, item.A) {
				if rulesStore(item.B) {
					return new(ruleStoreReason)
				}
				return new(rulesScopeReason(h, item.A, item.B))
			}
		} else if removes {
			if found := rulesDirReason(h, item.A, item.B); found != nil {
				return new(*found)
			}
		}
	}
	return nil
}

func rulesGlobClass(pattern string, start int, ch uint32) *rt.Tuple2[int, bool] {
	i := start + 1
	negate := i < len(pattern) && (pattern[i] == 33 || pattern[i] == 94)
	if negate {
		i++
	}
	first := i
	hit := false
	for i < len(pattern) {
		if i > first && pattern[i] == 93 {
			return new(rt.Tuple2[int, bool]{A: i + 1, B: hit != negate})
		}
		low := rt.DecodeChar(pattern, i)
		i += low.Len
		if i+1 < len(pattern) && pattern[i] == 45 && pattern[i+1] != 93 {
			high := rt.DecodeChar(pattern, i+1)
			if low.C <= ch && ch <= high.C {
				hit = true
			}
			i += high.Len + 1
		} else if low.C == ch {
			hit = true
		}
	}
	return nil
}

func rulesGlobMatch(pattern, path string) bool {
	if !strings.Contains(pattern, "[") {
		return slopGlobSegment(pattern, path)
	}
	i := 0
	j := 0
	star := 0
	retry := 0
	for j < len(path) {
		if !rulesGlobStep(pattern, path, &i, &j, &star, &retry) {
			return false
		}
	}
	for i < len(pattern) && pattern[i] == 42 {
		i++
	}
	return i == len(pattern)
}

func rulesGlobStep(pattern, path string, i, j, star, retry *int) bool {
	ch := rt.DecodeChar(path, *j)
	if *i < len(pattern) {
		pat := rt.DecodeChar(pattern, *i)
		if pat.C == 91 {
			found := rulesGlobClass(pattern, *i, ch.C)
			if found == nil {
				found = new(rt.Tuple2[int, bool]{A: *i + 1, B: ch.C == 91})
			}
			step := *found
			if step.B {
				*i = step.A
				*j += ch.Len
				return true
			}
		} else {
			if pat.C == 63 || pat.C == ch.C {
				*i += pat.Len
				*j += ch.Len
				return true
			}
			if pat.C == 42 {
				for *i < len(pattern) && pattern[*i] == 42 {
					*i++
				}
				*star = *i
				*retry = *j
				return true
			}
		}
	}
	if *star == 0 {
		return false
	}
	*retry += rt.DecodeChar(path, *retry).Len
	*j = *retry
	*i = *star
	return true
}

func rulesHasGlob(token string) bool {
	return strings.Contains(token, "*") || strings.Contains(token, "?") || strings.Contains(token, "[")
}

func rulesGlobFiles(h *Host, cwd, token string) []string {
	pattern := rt.Replace(nativeJoin(cwd, rulesExpandTilde(h, token)), "\\", "/")
	segments := rt.Split(pattern, "/")
	var prefixValue []string
	for _, segment := range segments {
		if rulesHasGlob(segment) {
			break
		}
		prefixValue = append(prefixValue, segment)
	}
	var base string
	if len(prefixValue) == 0 {
		base = "."
	} else {
		base = strings.Join(prefixValue, "/")
	}
	depthLimit := max(1, len(segments)-len(prefixValue))
	var v string
	if base == "" {
		v = "/"
	} else {
		v = base
	}
	stack := []rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: v, B: 0}}
	var found []string
	for !(len(stack) == 0) && len(found) < 500 {
		pair, ok := rt.Pop(&stack)
		dir, depth := pair.A, pair.B
		if !ok {
			break
		}
		v2, _ := h.Fs.List(dir)
		for _, entry := range v2 {
			path := rt.Replace(nativeJoin(dir, entry.Name), "\\", "/")
			if rulesGlobMatch(pattern, path) {
				found = append(found, path)
				if len(found) >= 500 {
					break
				}
			}
			if entry.Kind == sys.KindDir && depth+1 < depthLimit {
				stack = append(stack, rt.Tuple2[string, int]{A: path, B: depth + 1})
			}
		}
	}
	rt.Sort(found)
	return found
}

func rulesGuardedTarget(h *Host, cwd, token string, removes bool) bool {
	if found := rulesOwningRoot(h, cwd); found != nil && rulesEnabled(h, *found) {
		return true
	}
	for _, item := range rulesLocations(h, cwd, token, removes) {
		if rulesEnabled(h, item.A) {
			return true
		}
	}
	return false
}

func rulesTokenReason(h *Host, cwd, token string, removes, expand bool) *string {
	if rulesRemoteUnc(h, cwd, rt.Trim(token)) {
		return nil
	}
	if found := rulesLiteralReason(h, cwd, token, removes); found != nil {
		return new(*found)
	}
	if !expand || !rulesHasGlob(token) {
		return nil
	}
	files := rulesGlobFiles(h, cwd, token)
	for _, file := range files {
		if found2 := rulesLiteralReason(h, cwd, file, removes); found2 != nil {
			return new(*found2)
		}
	}
	if (len(files) == 0 || len(files) >= 500 || strings.Contains(token, "**")) && rulesGuardedTarget(h, cwd, token, removes) {
		return new("deepmodebot rule approval: refusing unexpanded glob target `" + rulesClean(token) + "` in a guarded repo, because the guard cannot confirm it avoids agent rule files. Name the files explicitly.")
	}
	return nil
}

func rulesFirstReason(h *Host, cwd string, tokens []string, removes bool) *string {
	for _, token := range tokens {
		if found := rulesTokenReason(h, cwd, token, removes, true); found != nil {
			return new(*found)
		}
	}
	return nil
}

func rulesWritesCode(code string) bool {
	cleaned := rt.Replace(rt.Replace(code, "stdout.write", "stdout_noop"), "stderr.write", "stderr_noop")
	pat := compileRule(`(?i)(?:\bwrite|append|unlink|remove|rename|os\.replace|rmtree|rmSync|rmdir|truncate|copy|cpSync|createWriteStream|symlink|\bmove\b|\b(?:Set-Content|Out-File|Add-Content|Clear-Content|New-Item|sc|ac)\b|open\s*\([^)]*,\s*['"][rbt]*[wax+]|mode\s*=\s*['"][rbt]*[wax+]|['"]\s*\+?>{1,2})`)
	return findRule(pat, cleaned, 0) != nil
}

func rulesCodeReason(h *Host, cwd, code string) *string {
	if !rulesWritesCode(code) {
		return nil
	}
	word := compileRule(`[\w./\\~-]+`)
	i := 0
	for i < len(code) {
		found := findRule(word, code, i)
		if found == nil {
			break
		}
		if found2 := rulesTokenReason(h, cwd, code[found.Start:found.End], false, true); found2 != nil {
			return new(*found2)
		}
		i = found.End
	}
	return nil
}

func rulesGuardCheck(h *Host, cwd string, paths []string, command string) *string {
	resolved, err := realPath(h, cwd)
	if err != nil {
		resolved = cwd
	}
	for _, raw := range paths {
		if found := rulesTokenReason(h, resolved, raw, false, false); found != nil {
			return new(*found)
		}
	}
	if command == "" {
		return nil
	}
	return rulesShellReason(h, resolved, command, 0)
}
