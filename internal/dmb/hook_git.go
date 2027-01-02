package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func hookWithoutSubshells(text string) string {
	var result strings.Builder
	var opens []int
	var quote byte
	i := 0
	for i < len(text) {
		b := text[i]
		end := i + rt.DecodeChar(text, i).Len
		if quote != 0 {
			if b == quote {
				quote = 0
			}
		} else if b == 39 || b == 34 {
			quote = b
		} else if b == 40 {
			opens = append(opens, len(result.String()))
		} else if b == 41 && !(len(opens) == 0) {
			start, _ := rt.Pop(&opens)
			text2 := result.String()[:start]
			result.Reset()
			result.WriteString(text2)
			i = end
			continue
		}
		result.WriteString(text[i:end])
		i = end
	}
	return result.String()
}

func hookCommandContext(earlier []string, head string) string {
	prior := hookWithoutSubshells(strings.Join(earlier, "\n"))
	own := hookWithoutSubshells(head)
	cd := hookCdPattern()
	for _, line := range rt.Lines(prior) {
		start := 0
		for start < len(line) {
			found := findRule(cd, line, start)
			if found == nil {
				break
			}
			hit := *found
			lead := line[:hit.Start]
			var from int
			v, v2 := rt.FindLast(lead, ";")
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				from = result.Value + 1
			} else {
				from = 0
			}
			stmt := lead[from:len(lead)]
			if strings.Contains(stmt, "&&") || strings.Contains(stmt, "||") {
				return own
			}
			start = hit.End
		}
	}
	return prior + "\n" + own
}

func hookBlockReason(merged bool, matched string) string {
	if merged {
		return "Blocked by the git guard: \"" + rt.Trim(matched) + "\" deletes a branch that is not provably merged. Each named local branch must exist and have every change it made already on origin's default branch (origin/HEAD, origin/main or origin/master; run `git fetch` first). Delete unmerged branches yourself."
	}
	git := compileRule("^ *git +(reset|clean|checkout|restore|stash|worktree|branch|filter|update-ref|reflog|gc|push)\\b")
	reward := compileRule("--|jest|vitest|playwright|insta|SNAPSHOT|go +test|reward-guard|contract-lock|judge_verdicts|record-judge| -n(?: |$)")
	if findRule(git, matched, 0) == nil && findRule(reward, matched, 0) != nil {
		return "Blocked by anti-reward-hacking guard: \"" + rt.Trim(matched) + "\" weakens a test/fidelity gate, skips verification, or tampers with provenance ledgers."
	}
	return "Blocked by the git guard: \"" + matched + "\" can destroy work or rewrite shared history. Use a safe form instead (git stash, a new branch, git push --force-with-lease to your own feature branch, a PR for the default branch), or ask the user to run it themselves."
}

func hookFirstBlock(h *Host, rule HookGitRule, lines []string, cwd string, cache *rt.Map[string, string]) *string {
	for i := range len(lines) {
		line := lines[i]
		pos := 0
		for pos <= len(line) {
			found := findRule(rule.Command, line, pos)
			if found == nil {
				break
			}
			hit := *found
			matched := hit.Groups[0]
			if !rule.Merged && rule.Branch == nil {
				return new(matched)
			}
			before := hookCommandContext(slices.Clone(lines[0:i]), line[:hit.Start])
			var blocks bool
			if rule.Merged {
				blocks = !hookDeletesOnlyMergedBranches(h, before, line, hit, cwd)
			} else {
				blocks = hookBranchRuleApplies(h, rule.Branch, before, matched, cwd, cache)
			}
			if blocks {
				return new(matched)
			}
			if hit.End == len(line) {
				break
			}
			if hit.Start == hit.End {
				pos = hit.End + rt.DecodeChar(line, hit.End).Len
			} else {
				pos = hit.End
			}
		}
	}
	return nil
}

func hookGitEvent(h *Host, command, cwd string, payload jsonx.Value) *string {
	var rules []HookGitRule
	var builtin bool
	subject := rt.Try2(hookGitRules(h))
	if subject.Err == nil {
		rules, builtin = subject.Value.A, subject.Value.B
	} else {
		e := subject.Err.(DbError)
		return new(e.Message)
	}
	if command == "" {
		return nil
	}
	var normal []string
	var git []string
	subject2 := rt.Try2(hookGuardLines(command))
	if subject2.Err == nil {
		normal, git = subject2.Value.A, subject2.Value.B
	} else {
		e2 := subject2.Err.(DbError)
		return new(e2.Message)
	}
	var cache rt.Map[string, string]
	for _, rule := range rules {
		var blocked *string
		if rule.Git {
			blocked = hookFirstBlock(h, rule, git, cwd, &cache)
		} else {
			blocked = hookFirstBlock(h, rule, normal, cwd, &cache)
		}
		if blocked != nil {
			if builtin && rule.Requested && hookRequestedGitPush(h, payload, cwd, command) {
				continue
			}
			return new(hookBlockReason(rule.Merged, *blocked))
		}
	}
	return nil
}

func hookCheckGitCommand(h *Host, command, cwd string) *string {
	return hookGitEvent(h, command, cwd, jsonx.Value{})
}
