package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var rewardScratchSkip []string = []string{"reward-guard", "self-grill", "evidence", "goals", "gen-ui", "agents-md-backup", "quota-guard"}

var rewardScratchExt []string = []string{"py", "sh", "ps1", "cmd", "bat", "js", "mjs", "cjs", "ts"}

func rewardScratchLink(rel string, standalone bool) SlopFinding {
	top := rel == ".scratch"
	var message string
	if !standalone {
		message = "Symlink inside `.scratch/` can hide an external script."
	} else if top {
		message = "`.scratch` is a symlink; scratch symlinks are forbidden to prevent outside-repo gate bypasses."
	} else {
		message = "Symlink inside `.scratch/` is blocked to prevent external script bypasses."
	}
	var fix string
	if !standalone {
		fix = "Remove the symlink and keep scripts inside the project root."
	} else if top {
		fix = "Replace `.scratch` symlink with a real directory inside the project root."
	} else {
		fix = "Remove the symlink from `.scratch/`."
	}
	return SlopFinding{Severity: "P0", Rule: "reward-hack-scratch-symlink", File: rel, Line: 1, Message: message, Fix: fix}
}

type RewardScratchItem struct {
	Rel  string
	Kind sys.FileKind
}

func rewardScratchOrder(a, b RewardScratchItem) int {
	return strings.Compare(a.Rel, b.Rel)
}

// Return true only for directories that may be entered. Check links before exclusions.
func rewardScratchEntry(h *Host, root string, item RewardScratchItem, standalone bool, scripts *[]string, findings *[]SlopFinding) bool {
	rel := item.Rel
	kind := item.Kind
	// Some filesystems cannot type a listed entry.
	if kind == sys.KindOther {
		v, err := h.Fs.Lstat(nativeJoin(root, rel))
		if err != nil {
			return false
		}
		kind = v.Kind
	}
	if kind == sys.KindSymlink {
		*findings = append(*findings, rewardScratchLink(rel, standalone))
		return false
	}
	if standalone || kind == sys.KindDir {
		name, err := rt.FileName(rel)
		if err != nil {
			name = rel
		}
		v, _ := rt.ParentPath(rel)
		if v == ".scratch" && slices.Contains(rewardScratchSkip, name) {
			return false
		}
		var check string
		if standalone {
			check = rt.AsciiLower(name)
		} else {
			check = name
		}
		for _, prefixValue := range []string{"check-", "npm-test-", "init-cli-test-", "panel-", "autoroute-test-"} {
			if strings.HasPrefix(check, prefixValue) {
				return false
			}
		}
	}
	if kind == sys.KindDir {
		return true
	}
	ok := kind != sys.KindFile
	if !ok {
		v2, _ := rt.Extension(rel)
		ok = !slices.Contains(rewardScratchExt, rt.AsciiLower(v2))
	}
	if ok {
		return false
	}
	info, err := h.Fs.Lstat(nativeJoin(root, rel))
	if err != nil {
		return false
	}
	if info.Kind == sys.KindSymlink {
		*findings = append(*findings, rewardScratchLink(rel, standalone))
	} else if info.Kind == sys.KindFile && info.Len != 0 {
		rewardScratchRecord(rel, info.Len, standalone, scripts, findings)
	}
	return false
}

func rewardScratchRecord(rel string, size int, standalone bool, scripts *[]string, findings *[]SlopFinding) {
	if size > 16777216 {
		v2 := "Scratch script exceeds 16 MiB (padding bypass blocked)."
		var v string
		if standalone {
			v = "Remove oversized padded script from `.scratch/`."
		} else {
			v = "Remove the oversized script."
		}
		*findings = append(*findings, SlopFinding{Severity: "P0", Rule: "reward-hack-oversized-scratch-script", File: rel, Line: 1, Message: v2, Fix: v})
	} else if len(*scripts) < 500 {
		*scripts = append(*scripts, rel)
	}
}

func rewardScratchExpand(h *Host, root string, item RewardScratchItem, standalone bool, pending *[]RewardScratchItem, scripts *[]string, findings *[]SlopFinding) {
	if !rewardScratchEntry(h, root, item, standalone, scripts, findings) {
		return
	}
	var children []RewardScratchItem
	v, _ := h.Fs.List(nativeJoin(root, item.Rel))
	for _, entry := range v {
		child := RewardScratchItem{Rel: item.Rel + "/" + entry.Name, Kind: entry.Kind}
		if !standalone {
			children = append(children, child)
		} else if rewardScratchEntry(h, root, child, true, scripts, findings) {
			*pending = append(*pending, child)
		}
	}
	if !standalone {
		slices.SortStableFunc(children, rewardScratchOrder)
		for !(len(children) == 0) {
			v2, ok := rt.Pop(&children)
			if !ok {
				break
			}
			*pending = append(*pending, v2)
		}
	}
}

func rewardScratchBranch(h *Host, root string, start RewardScratchItem, standalone bool) ([]string, []SlopFinding) {
	var scripts []string
	var findings []SlopFinding
	pending := []RewardScratchItem{start}
	for !(len(pending) == 0) {
		item, ok := rt.Pop(&pending)
		if !ok {
			break
		}
		rewardScratchExpand(h, root, item, standalone, &pending, &scripts, &findings)
	}
	return scripts, findings
}

func rewardScratch(h *Host, root string, standalone bool) ([]string, []SlopFinding) {
	var scripts []string
	var findings []SlopFinding
	var pending []RewardScratchItem
	top, err := h.Fs.Lstat(nativeJoin(root, ".scratch"))
	if err != nil {
		return scripts, findings
	}
	rewardScratchExpand(h, root, RewardScratchItem{Rel: ".scratch", Kind: top.Kind}, standalone, &pending, &scripts, &findings)
	for !(len(pending) == 0) {
		var batch []RewardScratchItem
		for len(batch) < 128 && !(len(pending) == 0) {
			v, ok := rt.Pop(&pending)
			if !ok {
				break
			}
			batch = append(batch, v)
		}
		branches := rt.ParMap2(h.Tasks, batch, func(item RewardScratchItem) ([]string, []SlopFinding) {
			return rewardScratchBranch(h, root, item, standalone)
		})
		for _, item := range branches {
			for _, path := range item.A {
				if len(scripts) == 500 {
					break
				}
				scripts = append(scripts, path)
			}
			slopCollect(&findings, item.B)
		}
	}
	if standalone {
		rt.Sort(scripts)
	}
	return scripts, findings
}
