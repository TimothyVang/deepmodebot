package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HookGitTarget struct {
	Cwd    string
	GitDir string
}

func hookCdPattern() Pattern {
	return compileRule(`(?:^|[;&|(\s])cd +(?:(?:-L|-P) +)*("[^"]*"|'[^']*'|[^\s;&|)]+)`)
}

func hookGitUnquote(text string) string {
	if len(text) >= 2 && (text[0] == 34 || text[0] == 39) && text[0] == text[len(text)-1] {
		return text[1 : len(text)-1]
	}
	return text
}

// Resolve only literal paths. A shell expansion leaves the target unknown.
func hookGitPaths(target *HookGitTarget, text string, pat Pattern, gitDir, cd bool) bool {
	pos := 0
	for pos < len(text) {
		found := findRule(pat, text, pos)
		if found == nil {
			break
		}
		pos = found.End
		part := hookGitUnquote(found.Groups[1])
		if strings.Contains(part, "$") || strings.Contains(part, "%") || strings.Contains(part, "`") {
			return false
		}
		if part == "" || cd && part == "-" {
			continue
		}
		var path string
		if rt.IsAbsolute(part) {
			path = part
		} else {
			path = rt.JoinPathIn(rt.HostFlavor(), target.Cwd, part)
		}
		resolved := rt.NormalizePathIn(rt.HostFlavor(), path)
		if gitDir {
			target.GitDir = resolved
		} else {
			target.Cwd = resolved
		}
	}
	return true
}

func hookGitTarget(h *Host, before string, matched, cwd string) *HookGitTarget {
	target := HookGitTarget{Cwd: wsAbsolute(h, cwd)}
	if !hookGitPaths(&target, before, hookCdPattern(), false, true) {
		return nil
	}
	env := compileRule(`(?:^|[;&|(\s])(?:export +)?GIT_DIR=("[^"]*"|'[^']*'|[^\s;&|)]+)`)
	if !hookGitPaths(&target, before, env, true, false) {
		return nil
	}
	change := compileRule(` +-C +("[^"]*"|'[^']*'|[^ ;&|]+)`)
	if !hookGitPaths(&target, matched, change, false, false) {
		return nil
	}
	dir := compileRule(` +--git-dir(?:=| +)("[^"]*"|'[^']*'|[^ ;&|]+)`)
	if !hookGitPaths(&target, matched, dir, true, false) {
		return nil
	}
	return new(target)
}

// Keep the inspected command out of the subprocess. Only fixed read operations,
// validated branch references and commit IDs reach Git.
func hookGitRead(h *Host, target HookGitTarget, args []string) *string {
	flags := []string{"-c", "protocol.allow=never"}
	cwd := target.Cwd
	if !(target.GitDir == "") {
		flags = append(flags, "--git-dir")
		flags = append(flags, target.GitDir)
		if !wsIsDir(h, cwd) {
			cwd = "."
		}
	} else if !wsIsDir(h, cwd) {
		return nil
	}
	for _, arg := range args {
		flags = append(flags, arg)
	}
	return boardGit(h, cwd, flags)
}

func hookGitHead(h *Host, target HookGitTarget) string {
	return rt.Trim(rt.Or(hookGitRead(h, target, []string{"symbolic-ref", "--short", "-q", "HEAD"}), ""))
}

func hookGitKey(target HookGitTarget) string {
	return target.Cwd + "\x00" + target.GitDir
}

func hookBranchRuleApplies(h *Host, branch *Pattern, before string, matched, cwd string, cache *rt.Map[string, string]) bool {
	if branch == nil {
		return true
	}
	pat := *branch
	found := hookGitTarget(h, before, matched, cwd)
	if found == nil {
		return true
	}
	target := *found
	if target.GitDir == "" && !wsIsDir(h, target.Cwd) {
		return true
	}
	key := hookGitKey(target)
	name, ok := cache.Get(key)
	if !ok {
		found2 := hookGitHead(h, target)
		if found2 == "" {
			found2 = hookGitHead(h, HookGitTarget{Cwd: cwd})
		}
		cache.Insert(key, found2)
		name = found2
	}
	return !(name == "") && findRule(pat, name, 0) != nil
}

func hookPlainBranch(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	if name == "main" || name == "master" || name == "trunk" || name == "HEAD" {
		return false
	}
	for c := range rt.Chars(name) {
		if c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 {
			continue
		}
		if c != 45 && c != 95 && c != 46 && c != 47 {
			return false
		}
	}
	return true
}

func hookDeleteOption(token string) bool {
	if strings.HasPrefix(token, "--") {
		return token == "--delete" || token == "--force" || token == "--quiet"
	}
	if !strings.HasPrefix(token, "-") || len(token) == 1 {
		return false
	}
	end := len(token)
	for i := 1; i < end; i++ {
		c := token[i]
		if c != 100 && c != 68 && c != 102 && c != 113 {
			return false
		}
	}
	return true
}

func hookBranchDeleteNames(command string) []string {
	end := 0
	for end < len(command) {
		c := command[end]
		if c == 59 || c == 38 || c == 124 || c == 41 || c == 60 || c == 62 {
			break
		}
		end++
	}
	var names []string
	seen := false
	for _, token := range rt.Fields(command[:end]) {
		if !seen {
			seen = token == "branch"
			continue
		}
		if strings.HasPrefix(token, "-") {
			if !hookDeleteOption(token) {
				return []string{}
			}
		} else {
			if !hookPlainBranch(token) {
				return []string{}
			}
			names = append(names, token)
		}
	}
	return names
}

func hookGitCommit(h *Host, target HookGitTarget, name string) string {
	return rt.Trim(rt.Or(hookGitRead(h, target, []string{"rev-parse", "--verify", "-q", name + "^{commit}"}), ""))
}

func hookGitDiff(h *Host, target HookGitTarget, from, to string) *string {
	return hookGitRead(h, target, []string{"diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", from, to, "--"})
}

func hookChangesAbsorbed(changes, differs string) bool {
	var different rt.Set[string]
	for _, path := range rt.Split(differs, "\x00") {
		if !(path == "") {
			different.Insert(path)
		}
	}
	for _, path2 := range rt.Split(changes, "\x00") {
		if different.Has(path2) {
			return false
		}
	}
	return true
}

func hookMergedInto(h *Host, target HookGitTarget, tip, base string) bool {
	if hookGitRead(h, target, []string{"merge-base", "--is-ancestor", tip, base}) != nil {
		return true
	}
	fork := rt.Trim(rt.Or(hookGitRead(h, target, []string{"merge-base", tip, base}), ""))
	if fork == "" {
		return false
	}
	// A squash merge has no ancestry edge. Every path changed since the fork
	// must still have exactly the same content on the remote default branch.
	found := hookGitDiff(h, target, fork, tip)
	if found == nil {
		return false
	}
	changes := *found
	found2 := hookGitDiff(h, target, base, tip)
	if found2 == nil {
		return false
	}
	differs := *found2
	return hookChangesAbsorbed(changes, differs)
}

func hookDeletesOnlyMergedBranches(h *Host, before, line string, hit Hit, cwd string) bool {
	matched := hit.Groups[0]
	names := hookBranchDeleteNames(line[hit.Start:len(line)])
	if len(names) == 0 {
		return false
	}
	found := hookGitTarget(h, before, matched, cwd)
	if found == nil {
		return false
	}
	target := *found
	var bases []string
	for _, name := range []string{"HEAD", "main", "master"} {
		sha := hookGitCommit(h, target, "refs/remotes/origin/"+name)
		if !(sha == "") && !slices.Contains(bases, sha) {
			bases = append(bases, sha)
		}
	}
	if len(bases) == 0 {
		return false
	}
	for _, name2 := range names {
		tip := hookGitCommit(h, target, "refs/heads/"+name2)
		if tip == "" {
			return false
		}
		var merged bool
		found2 := false
		for _, base := range bases {
			if hookMergedInto(h, target, tip, base) {
				merged = true
				found2 = true
				break
			}
		}
		if !found2 {
			merged = false
		}
		if !merged {
			return false
		}
	}
	return true
}
