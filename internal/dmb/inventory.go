package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type IntelInventory struct {
	Files     rt.Map[string, string]
	Truncated bool
}

type GitEvidence struct {
	Dirty    []string
	Churn    rt.Map[string, int]
	Complete bool
}

func intelReadable(path string) bool {
	lower := rt.Replace(rt.AsciiLower(path), "\\", "/")
	parts := rt.Split(lower, "/")
	for _, part := range parts {
		switch part {
		case ".git", ".scratch", ".worktrees", "node_modules", "__pycache__", ".venv", "venv", ".tox", ".mypy_cache", ".pytest_cache", ".ruff_cache", ".env", "secrets", "credentials", ".ssh":
			return false
		default:
		}
		if strings.HasPrefix(part, ".env.") || strings.HasPrefix(part, "secrets.") || strings.HasPrefix(part, "credentials.") || strings.HasPrefix(part, "id_rsa") || strings.HasPrefix(part, "id_ed25519") {
			return false
		}
	}
	// Lockfiles, media and key files are already excluded by the language allowlist.
	for _, suffix := range []string{".min.js", ".min.mjs", ".min.cjs", ".bundle.js"} {
		if strings.HasSuffix(lower, suffix) {
			return false
		}
	}
	subject := intelLang(path)
	switch subject {
	case "python", "rust", "javascript", "typescript", "markdown", "go":
		return true
	default:
		return strings.HasSuffix(lower, "codeowners")
	}
}

func inventoryPriority(path, task string) int {
	if strings.Contains(task, path) || strings.HasSuffix(path, "CODEOWNERS") {
		return 0
	}
	if strings.Contains(path, "invariants") || strings.Contains(path, "/adr/") || strings.Contains(path, "decisions") {
		return 1
	}
	if intelLang(path) == "markdown" {
		return 3
	}
	return 2
}

func inventoryPaths(raw, task string) []string {
	buckets := [][]string{[]string{}, []string{}, []string{}, []string{}}
	for _, path := range rt.Split(raw, "\x00") {
		if !(path == "") && intelReadable(path) {
			buckets[inventoryPriority(path, task)] = append(buckets[inventoryPriority(path, task)], path)
		}
	}
	var paths []string
	for _, bucket := range buckets {
		for _, path2 := range bucket {
			paths = append(paths, path2)
		}
	}
	return paths
}

func intelGit(h *Host, root string, args []string) *string {
	cmd := sys.NewCommand("git")
	cmd.Cwd = root
	cmd.Args = slices.Clone(args)
	result, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	return new(result.Stdout)
}

func collectInventory(h *Host, root string, paths []string) (IntelInventory, error) {
	var files rt.Map[string, string]
	canonical, err := h.Fs.Resolve(root)
	if err != nil {
		return IntelInventory{}, err
	}
	base := rt.Replace(canonical, "\\", "/")
	var prefixValue string
	if strings.HasSuffix(base, "/") {
		prefixValue = base
	} else {
		prefixValue = base + "/"
	}
	total := 0
	var truncated bool
	found := false
	for _, rel := range paths {
		if files.Len() >= 4000 {
			truncated = true
			found = true
			break
		}
		path := nativeJoin(root, rel)
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if meta.Kind != sys.KindFile || meta.Len > 262144 {
			continue
		}
		resolved, err := h.Fs.Resolve(path)
		if err != nil {
			continue
		}
		if !strings.HasPrefix(rt.Replace(resolved, "\\", "/"), prefixValue) {
			continue
		}
		if total+meta.Len > 8388608 {
			truncated = true
			found = true
			break
		}
		content, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		total += len(content)
		files.Insert(rt.Replace(rel, "\\", "/"), content)
	}
	if !found {
		truncated = false
	}
	return IntelInventory{Files: files, Truncated: truncated}, nil
}

func intelInventory(h *Host, root, task string) (IntelInventory, error) {
	found := intelGit(h, root, []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"})
	if found == nil {
		return IntelInventory{}, sys.IoError{Kind: sys.Invalid, Path: root}
	}
	raw := *found
	v, err := collectInventory(h, root, inventoryPaths(raw, task))
	if err != nil {
		return IntelInventory{}, err
	}
	return v, nil
}

func parseGitEvidence(status, history *string) GitEvidence {
	var dirty []string
	rename := false
	for _, row := range rt.Split(rt.Or(status, ""), "\x00") {
		if rename {
			dirty = append(dirty, row)
			rename = false
		} else if len(row) >= 3 {
			dirty = append(dirty, row[3:len(row)])
			code := row[:2]
			rename = strings.Contains(code, "R") || strings.Contains(code, "C")
		}
	}
	var churn rt.Map[string, int]
	for _, path := range rt.Lines(rt.Or(history, "")) {
		if !(path == "") {
			n, _ := churn.Get(path)
			churn.Insert(path, n+1)
		}
	}
	return GitEvidence{Dirty: dirty, Churn: churn, Complete: status != nil && history != nil}
}

func gitEvidence(h *Host, root string) GitEvidence {
	status := intelGit(h, root, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"})
	history := intelGit(h, root, []string{"log", "-30", "--format=", "--name-only"})
	return parseGitEvidence(status, history)
}
