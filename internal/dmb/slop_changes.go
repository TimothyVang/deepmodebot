package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Immutable per-scan Git snapshot shared by the parallel file checks.
type SlopChanges struct {
	Root     string
	Staged   bool
	Changed  []string
	Baseline string
	Tracked  []string
	HasHead  bool
	InBase   rt.Set[string]
	Diffs    *rt.Map[string, string]
}

func slopGitPaths(h *Host, root string, args []string) []string {
	found := quotaGit(h, root, args)
	if found == nil {
		return []string{}
	}
	raw := *found
	var paths []string
	for _, path := range rt.Split(raw, "\x00") {
		if !(path == "") {
			paths = append(paths, path)
		}
	}
	return paths
}

func slopUnique(paths rt.Set[string]) []string {
	var sorted []string
	for _, path := range paths.Items() {
		sorted = append(sorted, path)
	}
	rt.Sort(sorted)
	return sorted
}

func slopExplicit(paths []string) []string {
	var seen rt.Set[string]
	for _, raw := range paths {
		for _, part := range rt.Split(raw, ",") {
			path := rt.Replace(rt.Trim(part), "\\", "/")
			start := 0
			for strings.HasPrefix(path[start:len(path)], "./") {
				start += 2
			}
			for start < len(path) && path[start] == 47 {
				start++
			}
			if start < len(path) {
				seen.Insert(path[start:len(path)])
			}
		}
	}
	return slopUnique(seen)
}

func slopMergeBase(h *Host, root, base string) *string {
	if strings.HasPrefix(base, "-") {
		return nil
	}
	found := quotaGit(h, root, []string{"merge-base", "HEAD", base})
	if found == nil {
		return nil
	}
	return new(rt.Trim(*found))
}

func slopScope(h *Host, root string, staged bool, explicitFiles []string, head, base string) ([]string, string, error) {
	if !(len(explicitFiles) == 0) {
		return slopExplicit(explicitFiles), head, nil
	}
	if staged {
		return slopGitPaths(h, root, []string{"diff", "--cached", "--name-only", "-z", "--diff-filter=ACMR"}), head, nil
	}
	var seen rt.Set[string]
	for _, path := range slopGitPaths(h, root, []string{"ls-files", "--others", "--exclude-standard", "-z"}) {
		seen.Insert(path)
	}
	baseline := head
	if !(base == "") {
		found := slopMergeBase(h, root, base)
		if found == nil {
			return nil, "", UsageError{Message: "cannot resolve a merge base for " + jsonx.Encode(base)}
		}
		baseline = *found
	} else if !(head == "") && seen.Len() == 0 && len(slopGitPaths(h, root, []string{"diff", head, "--name-only", "-z"})) == 0 {
		for _, branch := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
			found := slopMergeBase(h, root, branch)
			if found == nil {
				continue
			}
			if *found != head {
				baseline = *found
				break
			}
		}
	}
	if baseline != head {
		for _, path2 := range slopGitPaths(h, root, []string{"diff", baseline + "..HEAD", "--name-only", "-z", "--diff-filter=ACMR"}) {
			seen.Insert(path2)
		}
	}
	var against string
	if baseline == "" {
		against = "--cached"
	} else {
		against = baseline
	}
	for _, path2 := range slopGitPaths(h, root, []string{"diff", against, "--name-only", "-z", "--diff-filter=ACMR"}) {
		seen.Insert(path2)
	}
	return slopUnique(seen), baseline, nil
}

// Pair the exact zero-context patch bytes with the NUL-separated path list.
// A quoted path, type change or unexpected header triggers literal per-file diffs.
func slopSplitDiff(raw string, names []string) *rt.Map[string, string] {
	var starts []int
	offset := 0
	for _, line := range rt.Split(raw, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			if len(starts) >= len(names) {
				return nil
			}
			suffix := "/" + names[len(starts)]
			if !strings.HasSuffix(line, suffix) && !strings.HasSuffix(line, suffix+"\r") {
				return nil
			}
			starts = append(starts, offset)
		}
		offset += len(line) + 1
	}
	if len(starts) != len(names) || !(len(starts) == 0) && starts[0] != 0 {
		return nil
	}
	starts = append(starts, len(raw))
	var diffs rt.Map[string, string]
	for i := range len(names) {
		diffs.Insert(names[i], raw[starts[i]:starts[i+1]])
	}
	return new(diffs)
}

func slopDiffs(h *Host, root, against string) *rt.Map[string, string] {
	found := quotaGit(h, root, []string{"diff", against, "--no-renames", "--name-only", "-z"})
	if found == nil {
		return nil
	}
	var names []string
	for _, path := range rt.Split(*found, "\x00") {
		if !(path == "") {
			names = append(names, path)
		}
	}
	found2 := quotaGit(h, root, []string{"diff", against, "--no-renames", "-U0"})
	if found2 == nil {
		return nil
	}
	split := slopSplitDiff(*found2, names)
	if split != nil {
		return split
	}
	var diffs rt.Map[string, string]
	for _, name := range names {
		found3 := quotaGit(h, root, []string{"--literal-pathspecs", "diff", against, "-U0", "--", name})
		if found3 == nil {
			return nil
		}
		diffs.Insert(name, *found3)
	}
	return new(diffs)
}

func slopChanges(h *Host, root string, staged bool, explicitFiles []string, base string) (SlopChanges, error) {
	head := rt.Trim(rt.Or(quotaGit(h, root, []string{"rev-parse", "--verify", "HEAD"}), ""))
	changed, baseline, err := slopScope(h, root, staged, explicitFiles, head, base)
	if err != nil {
		return SlopChanges{}, err
	}
	return slopSnapshot(h, root, staged, changed, baseline, !(head == "")), nil
}

func slopSnapshot(h *Host, root string, staged bool, changed []string, baseline string, hasHead bool) SlopChanges {
	tracked := slopGitPaths(h, root, []string{"ls-files", "-z"})
	var inBase rt.Set[string]
	if !(baseline == "") {
		for _, path := range slopGitPaths(h, root, []string{"ls-tree", "-r", "-z", "--name-only", "--full-tree", baseline}) {
			inBase.Insert(path)
		}
	}
	var against string
	if staged {
		against = "--cached"
	} else if baseline == "" {
		against = "HEAD"
	} else {
		against = baseline
	}
	diffs := slopDiffs(h, root, against)
	return SlopChanges{
		Root:     root,
		Staged:   staged,
		Changed:  slices.Clone(changed),
		Baseline: baseline,
		Tracked:  tracked,
		HasHead:  hasHead,
		InBase:   inBase,
		Diffs:    diffs,
	}
}

func slopSource(h *Host, root, rel string, staged bool, maxBytes int) *string {
	if staged {
		found := quotaGit(h, root, []string{"show", ":" + rel})
		if found == nil {
			return nil
		}
		if len(*found) > maxBytes {
			return nil
		}
		return new(*found)
	}
	path := nativeJoin(root, rel)
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return nil
	}
	if meta.Kind != sys.KindFile || meta.Len > maxBytes {
		return nil
	}
	raw, err := h.Fs.Read(path)
	if err != nil {
		return nil
	}
	return new(rt.Lossy(raw))
}

func slopDiff(changes SlopChanges, rel string) *string {
	if changes.Diffs == nil {
		return nil
	}
	v, _ := changes.Diffs.Get(rel)
	return new(v)
}

func slopPatchLines(diff string) []SlopLine {
	var added []SlopLine
	number := 0
	for _, line := range rt.Lines(diff) {
		if strings.HasPrefix(line, "@@ ") {
			i, ok := rt.Find(line, "+")
			if !ok {
				continue
			}
			end := i + 1
			for end < len(line) && line[end] >= 48 && line[end] <= 57 {
				end++
			}
			v, err := rt.ParseCount(line[i+1 : end])
			if err != nil {
				v = number
			}
			number = v
		} else if number > 0 && strings.HasPrefix(line, "+") {
			added = append(added, SlopLine{Number: number, Text: line[1:len(line)]})
			number++
		}
	}
	return added
}

func slopAdded(h *Host, changes SlopChanges, rel, text string) []SlopLine {
	if !changes.Staged {
		meta, err := h.Fs.Lstat(nativeJoin(changes.Root, rel))
		if err != nil {
			return []SlopLine{}
		}
		if meta.Kind != sys.KindFile || meta.Len > 1048576 {
			return []SlopLine{}
		}
		if changes.Baseline == "" || !slices.Contains(changes.Tracked, rel) {
			var lines []SlopLine
			for _, line := range rt.Lines(text) {
				lines = append(lines, SlopLine{Number: len(lines) + 1, Text: line})
			}
			return lines
		}
	}
	found := slopDiff(changes, rel)
	if found == nil {
		return []SlopLine{}
	}
	return slopPatchLines(*found)
}
