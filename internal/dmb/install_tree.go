package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type InstallTree struct {
	Files rt.Set[string]
	Dirs  []string
}

func installIgnored(name string) bool {
	return ciIn([]string{"__pycache__", ".pytest_cache", "node_modules", "bun.lock"}, name) || strings.HasSuffix(name, ".pyc") || strings.Contains(name, ".bak") || strings.HasSuffix(name, ".py") && (strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py"))
}

// Check parents too, including cache paths beneath a linked client directory.
func installPlain(h *Host, path string) bool {
	if path == "" {
		return false
	}
	base, err := h.Fs.Resolve(".")
	if err != nil {
		return false
	}
	walk := rt.StartResolve(rt.HostFlavor(), base, path)
	for {
		found := walk.Next()
		if found == nil {
			break
		}
		info, err := h.Fs.Lstat(*found)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if _, ok := err.(sys.IoError); ok {
				return false
			}
		}
		if info.Kind == sys.KindSymlink {
			return false
		}
	}
	return true
}

func installListing(h *Host, root string, all bool) (InstallTree, error) {
	tree := InstallTree{}
	stack := []string{""}
	for !(len(stack) == 0) {
		dir, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		path := nativeJoin(root, dir)
		entries, err := h.Fs.List(path)
		if err != nil {
			failure := err.(sys.IoError)
			return InstallTree{}, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
		for _, entry := range entries {
			name := entry.Name
			if name == "node_modules" || !all && installIgnored(name) || entry.Kind == sys.KindSymlink {
				continue
			}
			if name == "." || name == ".." || strings.Contains(name, "\\") || strings.Contains(name, ":") || strings.Contains(name, "/") {
				return InstallTree{}, UsageError{Message: "invalid plugin filename: " + name}
			}
			var rel string
			if dir == "" {
				rel = name
			} else {
				rel = dir + "/" + name
			}
			if entry.Kind == sys.KindDir {
				tree.Dirs = append(tree.Dirs, rel)
				stack = append(stack, rel)
			} else if entry.Kind == sys.KindFile {
				tree.Files.Insert(rel)
			}
		}
	}
	return tree, nil
}

func installChunk(h *Host, fd *sys.File, chunk *[]byte) bool {
	*chunk = (*chunk)[:0]
	for len(*chunk) < 65536 {
		count, err := h.Fs.ReadSomeMax(fd, chunk, 65536-len(*chunk))
		if err != nil {
			return false
		}
		if count == 0 {
			break
		}
	}
	return true
}

func installEqual(h *Host, src, dst string) bool {
	a, err := h.Fs.Lstat(src)
	if err != nil {
		return false
	}
	b, err := h.Fs.Lstat(dst)
	if err != nil {
		return false
	}
	if a.Kind != sys.KindFile || b.Kind != sys.KindFile || a.Len != b.Len {
		return false
	}
	if a.Len == 0 {
		return true
	}
	left, err := h.Fs.Open(src, sys.OpenRead)
	if err != nil {
		return false
	}
	defer func() {
		_ = h.Fs.Close(left)
	}()
	right, err := h.Fs.Open(dst, sys.OpenRead)
	if err != nil {
		return false
	}
	defer func() {
		_ = h.Fs.Close(right)
	}()
	x := []byte(nil)
	y := []byte(nil)
	for {
		if !installChunk(h, left, &x) || !installChunk(h, right, &y) || !rt.Equal(x, y) {
			return false
		}
		if len(x) < 65536 {
			return true
		}
	}
}

func installTreeDiffs(h *Host, src, dst string, limit int) []string {
	v, _ := h.Fs.Exists(dst)
	if !v {
		return []string{"<not installed>"}
	}
	left, err := installListing(h, src, false)
	if err != nil {
		failure := err.(UsageError)
		return []string{failure.Message}
	}
	right, err := installListing(h, dst, false)
	if err != nil {
		failure := err.(UsageError)
		return []string{failure.Message}
	}
	var keys []string
	for _, key := range left.Files.Items() {
		keys = append(keys, key)
	}
	for _, key2 := range right.Files.Items() {
		if !left.Files.Has(key2) {
			keys = append(keys, key2)
		}
	}
	rt.Sort(keys)
	var diffs []string
	for _, key3 := range keys {
		if !left.Files.Has(key3) || !right.Files.Has(key3) || !installEqual(h, nativeJoin(src, key3), nativeJoin(dst, key3)) {
			diffs = append(diffs, key3)
		}
		if len(diffs) >= limit {
			break
		}
	}
	return diffs
}

func installMirror(h *Host, src, dst string) error {
	if !installPlain(h, dst) || installInsideOrUnknown(h, src, dst) || installInsideOrUnknown(h, dst, src) {
		return UsageError{Message: "refusing linked or overlapping plugin cache: " + dst}
	}
	keep, err := installListing(h, src, false)
	if err != nil {
		return err
	}
	err = installSyncMirror(h, src, dst, keep.Files)
	if failure, ok := err.(sys.IoError); ok {
		return UsageError{Message: failure.Path + ": " + gateMapError(failure.Kind)}
	}
	return err
}

func installInsideOrUnknown(h *Host, path, root string) bool {
	overlap, err := inside(h, path, root)
	return err != nil || overlap
}

func installSyncMirror(h *Host, src, dst string, keep rt.Set[string]) error {
	if err := h.Fs.MakeDirAll(dst); err != nil {
		return err
	}
	for _, rel := range keep.Items() {
		if err := installMirrorFile(h, src, dst, rel); err != nil {
			return err
		}
	}
	before, err := installListing(h, dst, true)
	if err != nil {
		return err
	}
	return installPruneMirror(h, dst, keep, before)
}

func installMirrorFile(h *Host, src, dst, rel string) error {
	target, err := agentsSafeTarget(h, dst, rel)
	if err != nil {
		return err
	}
	source := nativeJoin(src, rel)
	parent, err := rt.ParentPathIn(rt.HostFlavor(), target)
	if err != nil {
		return UsageError{Message: "missing mirror directory"}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return err
	}
	// Replace the directory entry instead of modifying potential hard-link peers.
	staged := nativeJoin(parent, ".dmb-mirror-"+hex.EncodeToString(rt.SHA256([]byte(rel))))
	if _, err := h.Fs.CopyFileWith(source, staged, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
		return err
	}
	if err := h.Fs.Rename(staged, target); err != nil {
		_ = h.Fs.Remove(staged)
		return err
	}
	return nil
}

func installPruneMirror(h *Host, dst string, keep rt.Set[string], before InstallTree) error {
	for _, rel := range before.Files.Items() {
		if keep.Has(rel) {
			continue
		}
		path, err := agentsSafeTarget(h, dst, rel)
		if err != nil {
			return err
		}
		if err := h.Fs.Remove(path); err != nil {
			return err
		}
	}
	for i := len(before.Dirs) - 1; i >= 0; i-- {
		path, err := agentsSafeTarget(h, dst, before.Dirs[i])
		if err != nil {
			return err
		}
		entries, err := h.Fs.List(path)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			continue
		}
		if err := h.Fs.RemoveTree(path); err != nil {
			return err
		}
	}
	return nil
}
