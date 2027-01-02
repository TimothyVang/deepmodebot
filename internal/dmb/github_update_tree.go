package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhuTree struct {
	Files rt.Map[string, rt.Tuple2[string, string]]
}

type GhuPlan struct {
	Previous GhuTree
	Desired  GhuTree
	Base     string
	Sha      string
}

func ghuNames(tree GhuTree) []string {
	names := slices.Clone(tree.Files.Keys())
	rt.Sort(names)
	return names
}

func ghuMatches(tree, current GhuTree) bool {
	if tree.Files.Len() == 0 {
		return false
	}
	for _, name := range slices.Clone(tree.Files.Keys()) {
		pair, ok := tree.Files.Get(name)
		v, v2 := pair.A, pair.B
		if !ok {
			return false
		}
		expected := rt.Tuple2[string, string]{A: v, B: v2}
		pair2, ok2 := current.Files.Get(name)
		v3, v4 := pair2.A, pair2.B
		if !ok2 {
			return false
		}
		if expected != (rt.Tuple2[string, string]{A: v3, B: v4}) {
			return false
		}
	}
	return true
}

func ghuSignature(h *Host, path string) (string, string, error) {
	invalid := UsageError{Message: "not an unlinked regular file: " + path}
	if ghuLinked(h, path) {
		return "", "", invalid
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return "", "", invalid
	}
	if info.Kind != sys.KindFile {
		return "", "", invalid
	}
	data, err := h.Fs.ReadRegularBounded(path, info.Len)
	if err != nil {
		failure := err.(sys.IoError)
		return "", "", UsageError{Message: "cannot read " + path + ": " + gateMapError(failure.Kind)}
	}
	var mode string
	if sys.Target() != sys.Windows && info.Mode&64 != 0 {
		mode = "100755"
	} else {
		mode = "100644"
	}
	return ghuBlob(data), mode, nil
}

func ghuInventory(h *Host, root string) (GhuTree, error) {
	tree := GhuTree{}
	stack := []string{""}
	for !(len(stack) == 0) {
		rel, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		dir := nativeJoin(root, rel)
		entries, err := h.Fs.List(dir)
		if err != nil {
			failure := err.(sys.IoError)
			return GhuTree{}, UsageError{Message: "cannot read dir " + dir + ": " + gateMapError(failure.Kind)}
		}
		for _, entry := range entries {
			child := nativeJoin(dir, entry.Name)
			var name string
			if rel == "" {
				name = entry.Name
			} else {
				name = rel + "/" + entry.Name
			}
			if ghuLinked(h, child) {
				return GhuTree{}, UsageError{Message: "linked file or directory: " + child}
			}
			if entry.Kind == sys.KindDir {
				if !slices.Contains(ghuCaches, entry.Name) {
					stack = append(stack, name)
				}
			} else if entry.Kind == sys.KindFile {
				v, v2, err := ghuSignature(h, child)
				if err != nil {
					return GhuTree{}, err
				}
				tree.Files.Insert(name, rt.Tuple2[string, string]{A: v, B: v2})
			} else {
				return GhuTree{}, UsageError{Message: "not a regular file: " + child}
			}
		}
	}
	return tree, nil
}

func ghuParseTree(listing, prefixValue string) (GhuTree, error) {
	tree := GhuTree{}
	target := prefixValue + "/"
	var folded rt.Set[string]
	invalid := UsageError{Message: "invalid canonical Git tree; preserved"}
	for _, row := range rt.Split(listing, "\x00") {
		if row == "" {
			continue
		}
		tab, ok := rt.Find(row, "\t")
		if !ok {
			return GhuTree{}, invalid
		}
		fields := rt.Fields(row[:tab])
		if len(fields) != 3 {
			return GhuTree{}, invalid
		}
		raw := row[tab+1:]
		if !ciIn([]string{"100644", "100755"}, fields[0]) || fields[1] != "blob" {
			return GhuTree{}, UsageError{Message: "unsupported canonical entry " + fields[0] + " " + fields[1] + " " + raw}
		}
		if !strings.HasPrefix(raw, target) || !rvHexID(cockpitStr(fields[2]), []int32{40}) {
			return GhuTree{}, invalid
		}
		name, err := rvPortable(raw[len(target):])
		if err != nil {
			return GhuTree{}, err
		}
		if !folded.Insert(httpCatalogLower(name)) {
			return GhuTree{}, UsageError{Message: "case-colliding canonical entries: " + name}
		}
		var mode string
		if sys.Target() == sys.Windows {
			mode = "100644"
		} else {
			mode = fields[0]
		}
		tree.Files.Insert(name, rt.Tuple2[string, string]{A: fields[2], B: mode})
	}
	return tree, nil
}

func ghuTree(h *Host, source GhuSource, sha, prefixValue string) (GhuTree, error) {
	if !rvHexID(cockpitStr(sha), []int32{40}) {
		return GhuTree{}, UsageError{Message: "invalid canonical source revision"}
	}
	raw, err := ghuGit(h, source.Path, []string{"ls-tree", "-rz", sha, "--", prefixValue + "/"}, true, false)
	if err != nil {
		return GhuTree{}, err
	}
	v, err := rt.Text(raw.Stdout)
	if err != nil {
		return GhuTree{}, UsageError{Message: "invalid canonical Git tree; preserved"}
	}
	v2, err := ghuParseTree(v, prefixValue)
	if err != nil {
		return GhuTree{}, err
	}
	return v2, nil
}

func ghuHistory(h *Host, source GhuSource, prefixValue string, current GhuTree, manifest jsonx.Value) (string, GhuTree, error) {
	if !manifest.IsNull() {
		sha := boardDisplay(manifest, "sha", "")
		if boardDisplay(manifest, "origin", "") != ghuCanonicalValue || boardDisplay(manifest, "prefix", "") != prefixValue || !ghuAncestor(h, source, sha) {
			return "", GhuTree{}, UsageError{Message: "provenance manifest is not a canonical historical snapshot"}
		}
		previous, err := ghuTree(h, source, sha, prefixValue)
		if err != nil {
			return "", GhuTree{}, err
		}
		if !ghuMatches(previous, current) {
			return "", GhuTree{}, UsageError{Message: "managed files were locally edited or removed; preserved"}
		}
		return sha, previous, nil
	}
	log, err := ghuText(h, source.Path, []string{"rev-list", "--first-parent", "-2000", source.Sha, "--", prefixValue})
	if err != nil {
		return "", GhuTree{}, err
	}
	for _, line := range rt.Lines(log) {
		sha := rt.Trim(line)
		if sha == "" {
			continue
		}
		tree, err := ghuTree(h, source, sha, prefixValue)
		if err != nil {
			return "", GhuTree{}, err
		}
		if ghuMatches(tree, current) {
			return sha, tree, nil
		}
	}
	return "", GhuTree{}, UsageError{Message: "copy does not match any canonical historical snapshot; preserved"}
}

func ghuCollisions(current GhuTree, plan GhuPlan, resume bool) error {
	var unknown rt.Set[string]
	var removed rt.Set[string]
	if sys.Target() == sys.Windows || sys.Target() == sys.MacOS {
		for _, name := range slices.Clone(plan.Previous.Files.Keys()) {
			if !plan.Desired.Files.Has(name) {
				removed.Insert(httpCatalogLower(name))
			}
		}
	}
	for _, name := range slices.Clone(current.Files.Keys()) {
		if plan.Previous.Files.Has(name) {
			continue
		}
		v, v2 := plan.Desired.Files.Get(name)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			if resume {
				v3, v4 := current.Files.Get(name)
				if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil && result2.Value == result.Value {
					continue
				}
			}
			return UsageError{Message: "new canonical files collide with unknown local files; preserved"}
		}
		unknown.Insert(httpCatalogLower(name))
	}
	for _, name2 := range ghuNames(plan.Desired) {
		if unknown.Has(httpCatalogLower(name2)) || removed.Has(httpCatalogLower(name2)) {
			return UsageError{Message: "canonical file differs only in letter case from a local file: " + name2 + "; preserved"}
		}
	}
	return nil
}

func ghuCopyGuard(h *Host, path string) error {
	if ghuLinked(h, path) {
		return UsageError{Message: "linked copy is not managed"}
	}
	result, err := ghuGit(h, path, []string{"rev-parse", "--show-toplevel"}, false, true)
	if err != nil {
		return err
	}
	if result.Status == sys.ExitCode(0) {
		return UsageError{Message: "copy belongs to a Git checkout; register its repository root instead"}
	}
	reason := rt.Lossy(result.Stderr)
	if !strings.Contains(reason, "not a git repository") {
		return UsageError{Message: "cannot verify standalone copy: " + rt.Trim(reason)}
	}
	return nil
}
