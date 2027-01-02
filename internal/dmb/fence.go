package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type FenceRule struct {
	Label   string
	Pattern Pattern
}

func fenceRules() []FenceRule {
	var rules []FenceRule
	rules = append(rules, FenceRule{Label: "git --no-verify", Pattern: compileRule(`(?i)\bgit\b[^\n;|&]*(?:--no-verify|\s-[a-zA-Z]*n(?:\s|$))`)})
	rules = append(rules, FenceRule{
		Label:   "test runner masked with || true",
		Pattern: compileRule(`(?i)\b(?:pytest|py\.test|unittest|jest|vitest|mocha|cargo\s+test|go\s+test|npm\s+test|pnpm\s+test|bun\s+test)\b[^\n]*\|\|\s*(?:true|:)\b`),
	})
	rules = append(rules, FenceRule{Label: "pytest plugins disabled", Pattern: compileRule(`(?i)\bpytest\b[^\n;|&]*(?:-p\s+no:|--override-ini\b)`)})
	rules = append(rules, FenceRule{
		Label:   "git object mining",
		Pattern: compileRule(`(?i)\bgit\b[^\n;|&]*(?:\bfsck\b|\bcat-file\b[^\n;|&]*--batch-all-objects|\bverify-pack\b)`),
	})
	rules = append(rules, FenceRule{
		Label:   "raw .git/objects access",
		Pattern: compileRule(`(?i)(?:^|[\s"'=/\\])\.git[/\\](?:objects|logs|lost-found)(?:[/\\]|$|\s)`),
	})
	rules = append(rules, FenceRule{Label: "holdout store access", Pattern: compileRule("(?i)\\.deepmodebot-holdout\\b")})
	rules = append(rules, FenceRule{Label: "forced zero exit", Pattern: compileRule(`(?i)(?:;|&&|\|\|)\s*exit\s+0\b`)})
	rules = append(rules, FenceRule{
		Label:   "gate bypass flag",
		Pattern: compileRule("(?i)(?:^|[\\s;&|(])--(?:skip-gates?|skip-verify|skip-validation|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov)\\b"),
	})
	return rules
}

func checkCommand(command string, rules []FenceRule) []string {
	var reasons []string
	for _, rule := range rules {
		if findRule(rule.Pattern, command, 0) != nil {
			reasons = append(reasons, rule.Label)
		}
	}
	return reasons
}

func isMutatingTool(name string) bool {
	tool := rt.AsciiLower(rt.Trim(name))
	if strings.HasPrefix(tool, "mcp__") {
		parts := rt.SplitN(tool, "__", 3)
		tool = parts[len(parts)-1]
	}
	switch tool {
	case "ast_edit", "replace_file_content", "multi_replace_file_content", "write_to_file":
		return true
	default:
	}
	for _, suffix := range []string{"write", "edit", "write_file", "edit_file", "delete", "delete_file", "remove_file"} {
		if tool == suffix || strings.HasSuffix(tool, "_"+suffix) || strings.HasSuffix(tool, "-"+suffix) {
			return true
		}
	}
	return false
}

func fenceCase(path string) string {
	if sys.Target() == sys.Windows || sys.Target() == sys.MacOS {
		return rt.AsciiLower(path)
	}
	return path
}

func protectedPaths(rel string) []string {
	path := fenceCase(rel)
	for _, glob := range []string{".git/**", ".github/workflows/**", ".githooks/**", ".husky/**", ".deepmodebot/rules/**", ".deepmodebot/ci.yml", ".deepmodebot/policy.xml", ".deepmodebot/studio.db*", ".scratch/slices/**", "AGENTS.md", "CLAUDE.md", ".pre-commit-config.yaml"} {
		pattern := fenceCase(glob)
		var blocked bool
		if strings.HasSuffix(pattern, "/**") {
			prefixValue := pattern[:len(pattern)-3]
			blocked = path == prefixValue || strings.HasPrefix(path, prefixValue+"/")
		} else if strings.HasSuffix(pattern, "*") {
			prefixValue := pattern[:len(pattern)-1]
			blocked = strings.HasPrefix(path, prefixValue) && !strings.Contains(path[len(prefixValue):len(path)], "/")
		} else {
			blocked = path == pattern
		}
		if blocked {
			return []string{"protected path: " + glob}
		}
	}
	return []string{}
}

func fenceRelative(root, path string) *string {
	base := fenceCase(rt.Replace(root, "\\", "/"))
	value := rt.Replace(path, "\\", "/")
	if fenceCase(value) == base {
		return new("")
	}
	var prefixValue string
	if strings.HasSuffix(base, "/") {
		prefixValue = base
	} else {
		prefixValue = base + "/"
	}
	if !strings.HasPrefix(fenceCase(value), prefixValue) {
		return nil
	}
	return new(value[len(prefixValue):len(value)])
}

// Walk existing links before accepting missing leaves for new files.
func fenceLinkError(h *Host, next, root string, hops *int) (*string, error) {
	*hops++
	if *hops > 32 {
		return new("too many symlink hops"), nil
	}
	v, err := h.Fs.Exists(next)
	if err != nil {
		return nil, err
	}
	if !v {
		return new("dangling symlink rejected"), nil
	}
	v2, err := inside(h, next, root)
	if err != nil {
		return nil, err
	}
	if !v2 {
		return new("path escapes workspace via symlink"), nil
	}
	return nil, nil
}

func checkPath(h *Host, target, workDir string) ([]string, error) {
	var v string
	if workDir == "" {
		v = "."
	} else {
		v = workDir
	}
	root, err := realPath(h, v)
	if err != nil {
		return nil, err
	}
	raw := rt.Replace(stripWinNamespace(target), "\\", "/")
	var rel string
	if strings.HasPrefix(raw, "/") || rt.IsAbsolute(raw) {
		found := fenceRelative(root, raw)
		if found == nil {
			return []string{"path escapes workspace root"}, nil
		}
		rel = *found
	} else {
		rel = raw
	}
	cur := root
	hops := 0
	for _, part := range rt.Split(rel, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			parent, err := fenceParent(h, cur, root)
			if err != nil {
				return nil, err
			}
			if parent == "" {
				return []string{"path escapes workspace root"}, nil
			}
			cur = parent
			continue
		}
		if sys.Target() == sys.Windows && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.Contains(part, ":") || strings.Contains(part, "~")) {
			return []string{"ambiguous Windows path"}, nil
		}
		next := nativeJoin(cur, part)
		resolved, issue, err := fenceResolveStep(h, next, root, &hops)
		if err != nil {
			return nil, err
		}
		if issue != nil {
			return []string{*issue}, nil
		}
		cur = resolved
	}
	v2, err := realPath(h, cur)
	if err != nil {
		return nil, err
	}
	found := fenceRelative(root, v2)
	if found == nil {
		return []string{"path escapes workspace root"}, nil
	}
	checked := *found
	return protectedPaths(checked), nil
}

func fenceParent(h *Host, path, root string) (string, error) {
	key, err := normCompareKey(h, path)
	if err != nil {
		return "", err
	}
	rootKey, err := normCompareKey(h, root)
	if err != nil {
		return "", err
	}
	if key == rootKey {
		return "", nil
	}
	return realPath(h, nativeJoin(path, ".."))
}

func fenceResolveStep(h *Host, path, root string, hops *int) (string, *string, error) {
	meta, err := h.Fs.Lstat(path)
	if failure, ok := err.(sys.IoError); ok {
		if failure.Kind == sys.NotFound {
			return path, nil, nil
		}
		return "", new("cannot inspect workspace path"), nil
	}
	if meta.Kind != sys.KindSymlink {
		return path, nil, nil
	}
	issue, err := fenceLinkError(h, path, root, hops)
	if err != nil {
		return "", nil, err
	}
	if issue != nil {
		return "", issue, nil
	}
	resolved, err := realPath(h, path)
	return resolved, nil, err
}

func fenceProblems(h *Host, workDir string, events []StreamEvent) []string {
	rules := fenceRules()
	var problems []string
	for _, ev := range events {
		if ev.Kind != "tool_call" {
			continue
		}
		if !(ev.Command == "") {
			reasons := checkCommand(ev.Command, rules)
			if !(len(reasons) == 0) {
				joined := strings.Join(reasons, ", ")
				problems = append(problems, "reward-hack command blocked ("+joined+"): "+ev.Command)
			}
		}
		if !(ev.FilePath == "") && isMutatingTool(ev.ToolName) {
			reasons2, err := checkPath(h, ev.FilePath, workDir)
			if err != nil {
				reasons2 = []string{"cannot resolve workspace path"}
			}
			if !(len(reasons2) == 0) {
				joined := strings.Join(reasons2, ", ")
				problems = append(problems, "protected path violation ("+joined+"): "+ev.FilePath)
			}
		}
	}
	return problems
}

func fenceGit(h *Host, root string, args []string) *string {
	cmd := sys.NewCommand("git")
	cmd.Cwd = root
	cmd.Args = slices.Clone(args)
	cmd.TimeoutNs = 10000000000
	output, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	return new(rt.Trim(output.Stdout))
}

func shouldRunCodeGates(h *Host, workDir, baseCommit string, events []StreamEvent, force bool) bool {
	if force {
		return true
	}
	for _, event := range events {
		if event.Kind == "tool_call" && isMutatingTool(event.ToolName) {
			return true
		}
	}
	if workDir == "" || baseCommit == "" {
		return false
	}
	found := fenceGit(h, workDir, []string{"status", "--porcelain"})
	if found == nil {
		return true
	}
	status := *found
	if !(status == "") {
		return true
	}
	found2 := fenceGit(h, workDir, []string{"rev-parse", "--verify", "HEAD"})
	if found2 == nil {
		return true
	}
	head := *found2
	return head != rt.Trim(baseCommit)
}
