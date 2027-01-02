package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func wsTruncate(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	var suffix string
	if maxBytes >= 8 {
		suffix = "\n..."
	} else {
		suffix = "..."
	}
	var end int
	if maxBytes <= len(suffix) {
		end = maxBytes
	} else {
		end = maxBytes - len(suffix)
	}
	for end > 0 && text[end] >= 128 && text[end] < 192 {
		end--
	}
	if maxBytes <= len(suffix) {
		return text[:end]
	}
	return rt.TrimEnd(text[:end]) + suffix
}

func wsOverviewList(bits *[]string, label string, paths []string, limit int) {
	if len(paths) == 0 {
		return
	}
	var shown []string
	for i := range min(len(paths), limit) {
		shown = append(shown, paths[i])
	}
	*bits = append(*bits, label+": "+strings.Join(shown, ", "))
}

func wsOverviewInt(item jsonx.Value, name string) int64 {
	v, _ := item.Get(name)
	return rt.Or(v.AsInt64(), 0)
}

func wsOverviewPr(pr jsonx.Value) string {
	var meta []string
	if wsOverviewInt(pr, "is_draft") != 0 {
		meta = append(meta, "draft")
	}
	for _, key := range []string{"merge_state", "checks_summary"} {
		value := wsStateText(pr, key)
		if !(value == "") {
			meta = append(meta, value)
		}
	}
	var suffix string
	if len(meta) == 0 {
		suffix = ""
	} else {
		suffix = " (" + strings.Join(meta, ", ") + ")"
	}
	number := wsOverviewInt(pr, "number")
	head := wsStateText(pr, "head_branch")
	title := capSignature(wsStateText(pr, "title"), 42)
	return "#" + strconv.FormatInt(number, 10) + "[" + head + "] " + title + suffix
}

type WsOverviewTree struct {
	Priority int
	Name     string
	Index    int
}

func wsOverviewOrder(a, b WsOverviewTree) int {
	if a.Priority != b.Priority {
		if a.Priority < b.Priority {
			return -1
		}
		return 1
	}
	if a.Name != b.Name {
		if a.Name < b.Name {
			return -1
		}
		return 1
	}
	if a.Index < b.Index {
		return -1
	}
	if a.Index > b.Index {
		return 1
	}
	return 0
}

func wsTreeLine(wt jsonx.Value, current string) string {
	var tag string
	if wsStateText(wt, "worktree_key") == current {
		tag = "*"
	} else {
		tag = " "
	}
	var dirty string
	if wsOverviewInt(wt, "is_dirty") != 0 {
		dirty = " dirty(" + strconv.FormatInt(wsOverviewInt(wt, "dirty_count"), 10) + ")"
	} else {
		dirty = ""
	}
	label := wsStateText(wt, "branch")
	if label == "" {
		label = "detached@" + wsStateText(wt, "head_sha")
	}
	v, _ := wt.Get("source")
	source := rt.Or(v.AsString(), "git")
	var src string
	if source != "git" {
		src = " [" + source + "]"
	} else {
		src = ""
	}
	pr, _ := wt.Get("pr")
	var note string
	v2, _ := pr.Get("number")
	if found := v2.AsInt64(); found != nil {
		note = " PR#" + strconv.FormatInt(*found, 10)
	} else {
		note = ""
	}
	path := wsStateText(wt, "path")
	end := len(path)
	for end > 0 && path[end-1] == 47 {
		end--
	}
	start := end
	for start > 0 && path[start-1] != 47 {
		start--
	}
	var short string
	if end == 0 {
		short = path
	} else {
		short = path[start:end]
	}
	return "  " + tag + " " + short + " (" + label + ")" + dirty + src + note
}

func wsOverviewTrees(lines *[]string, trees []jsonx.Value, current string) {
	if len(trees) == 0 {
		return
	}
	var interesting []WsOverviewTree
	for i := range len(trees) {
		var wt jsonx.Value = trees[i]
		priority := 0
		if wsStateText(wt, "worktree_key") != current {
			priority += 8
		}
		v, _ := wt.Get("pr")
		if v.IsNull() {
			priority += 4
		}
		v2, _ := wt.Get("source")
		if rt.Or(v2.AsString(), "git") == "git" {
			priority += 2
		}
		if wsOverviewInt(wt, "is_main") == 0 {
			priority++
		}
		if priority == 15 && wsOverviewInt(wt, "is_detached") != 0 {
			continue
		}
		name := wsStateText(wt, "branch")
		if name == "" {
			name = wsStateText(wt, "path")
		}
		interesting = append(interesting, WsOverviewTree{Priority: priority, Name: name, Index: i})
	}
	slices.SortStableFunc(interesting, wsOverviewOrder)
	shown := min(len(interesting), 6)
	header := "worktrees (" + strconv.Itoa(len(trees)) + "):"
	if shown < len(trees) {
		header += (" (+" + strconv.Itoa(len(trees)-shown) + " more)")
	}
	*lines = append(*lines, header)
	for i := range shown {
		*lines = append(*lines, wsTreeLine(trees[interesting[i].Index], current))
	}
}

func wsRender(repo WsRepo, stats WsStats, kb float64, docs []string, entrypoints, verifySkills []string, workspaces []jsonx.Value, prs, states []jsonx.Value, maxBytes int) string {
	var branch string
	if repo.CurrentBranch == "" {
		branch = "detached"
	} else {
		branch = repo.CurrentBranch
	}
	lines := []string{"repo: " + repo.Name + " [" + branch + "] | files:" + strconv.Itoa(stats.TotalFiles) + " syms:" + strconv.Itoa(stats.TotalSymbols) + " | db:" + wsOne(kb) + "KB"}
	mainValue := wsDisplay(repo.MainCheckout)
	if wsKey(repo.CheckoutRoot) != repo.RepoKey {
		lines = append(lines, "cwd: "+wsDisplay(repo.CheckoutRoot)+" (main: "+mainValue+")")
	} else {
		lines = append(lines, "root: "+mainValue)
	}
	var keys []string
	wsOverviewList(&keys, "docs", docs, 5)
	wsOverviewList(&keys, "entry", entrypoints, 5)
	wsOverviewList(&keys, "verify", verifySkills, 4)
	if !(len(keys) == 0) {
		lines = append(lines, strings.Join(keys, " | "))
	}
	if !(len(states) == 0) {
		var bits []string
		for i := range min(len(states), 3) {
			bits = append(bits, wsCompactState(states[i]))
		}
		var extra string
		if len(states) > 3 {
			extra = " (+" + strconv.Itoa(len(states)-3) + ")"
		} else {
			extra = ""
		}
		lines = append(lines, "state: "+strings.Join(bits, "; ")+extra)
	}
	if !(len(prs) == 0) {
		var bits2 []string
		for i := range min(len(prs), 4) {
			bits2 = append(bits2, wsOverviewPr(prs[i]))
		}
		var extra2 string
		if len(prs) > 4 {
			extra2 = " (+" + strconv.Itoa(len(prs)-4) + ")"
		} else {
			extra2 = ""
		}
		lines = append(lines, "prs: "+strings.Join(bits2, "; ")+extra2)
	}
	wsOverviewTrees(&lines, workspaces, repo.WorktreeKey)
	return wsTruncate(strings.Join(lines, "\n"), maxBytes)
}
