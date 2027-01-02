package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var ghbMutableGit []string = []string{"objects", "refs", "logs", "worktrees", "HEAD", "index", "packed-refs", "FETCH_HEAD", "ORIG_HEAD", "COMMIT_EDITMSG", "shallow"}

var ghbOperations []string = []string{"MERGE_HEAD", "REBASE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"}

func ghbKey(h *Host, path string) (string, error) {
	v, err := normCompareKey(h, path)
	if err != nil {
		return "", UsageError{Message: "cannot resolve " + path}
	}
	return v, nil
}

func ghbPlainDir(h *Host, path string) (bool, error) {
	stat, err := h.Fs.Lstat(path)
	if err != nil {
		failure := err.(sys.IoError)
		return false, UsageError{Message: "cannot stat " + path + ": " + gateMapError(failure.Kind)}
	}
	invalid := UsageError{Message: "linked/reparse path: " + path}
	if stat.Kind != sys.KindDir && stat.Kind != sys.KindFile {
		return false, invalid
	}
	if sys.Target() == sys.Windows {
		attrs := CiVolumesAttributes(ciWide(path))
		if attrs == uint32(math.MaxUint32) || attrs/1024%2 != 0 {
			return false, invalid
		}
	}
	return stat.Kind == sys.KindDir, nil
}

func ghbCheckPlain(h *Host, path string) error {
	current := path
	for !(current == "") {
		if _, err := ghbPlainDir(h, current); err != nil {
			return err
		}
		next, err := rt.ParentPathIn(rt.HostFlavor(), current)
		if err != nil {
			break
		}
		if next == current {
			break
		}
		current = next
	}
	return nil
}

func ghbFingerprint(h *Host, path string) (jsonx.Value, error) {
	if err := ghbCheckPlain(h, path); err != nil {
		return jsonx.Value{}, err
	}
	unavailable := UsageError{Message: "cannot identify " + path}
	stat, err := h.Fs.Lstat(path)
	if err != nil {
		return jsonx.Value{}, unavailable
	}
	if sys.Target() != sys.Windows {
		if stat.Inode == 0 {
			return jsonx.Value{}, unavailable
		}
		return tourRows([]jsonx.Value{cockpitNum(stat.Dev), cockpitNum(stat.Inode)}), nil
	}
	// FILE_BASIC_INFO creation time is in 100 ns ticks from 1601. The
	// creation receipt stores decimal nanoseconds since the Unix epoch.
	fd := CiVolumesOpen(ciWide(path), 128, 7, 0, 3, 0x02200000, 0)
	if fd == math.MaxInt {
		return jsonx.Value{}, unavailable
	}
	defer func() {
		CiVolumesClose(fd)
	}()
	basic := rt.Filled[int](5, 0)
	if CiVolumesBasic(fd, 0, &basic, 40) == 0 || basic[0] <= 116444736000000000 || basic[4]/1024%2 != 0 {
		return jsonx.Value{}, unavailable
	}
	created := strconv.Itoa(basic[0]-116444736000000000) + "00"
	v, err := ghbKey(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourRows([]jsonx.Value{cockpitStr(v), jsonx.Bool(stat.Kind == sys.KindDir), cockpitStr(created)}), nil
}

func ghbValidateEntry(name, path string, locks bool) error {
	if strings.Contains(name, "\\") || strings.Contains(name, "/") {
		return UsageError{Message: "ambiguous path: " + path}
	}
	if locks && (strings.HasSuffix(name, ".lock") || slices.Contains(ghbOperations, name)) {
		return UsageError{Message: "Git operation/lock present: " + path}
	}
	return nil
}

func ghbWalk(h *Host, root string, locks, metadata bool) (jsonx.Value, error) {
	if err := ghbCheckPlain(h, root); err != nil {
		return jsonx.Value{}, err
	}
	var fields rt.Map[string, jsonx.Value]
	pending := []string{""}
	for !(len(pending) == 0) {
		rel, ok := rt.Pop(&pending)
		if !ok {
			break
		}
		dir := nativeJoin(root, rel)
		entries, err := h.Fs.List(dir)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "cannot read dir " + dir}
		}
		for _, entry := range entries {
			name := entry.Name
			if metadata && rel == "" && slices.Contains(ghbMutableGit, name) {
				continue
			}
			var key string
			if rel == "" {
				key = name
			} else {
				key = rel + "/" + name
			}
			path := nativeJoin(dir, name)
			if err := ghbValidateEntry(name, path, locks); err != nil {
				return jsonx.Value{}, err
			}
			v, err := ghbPlainDir(h, path)
			if err != nil {
				return jsonx.Value{}, err
			}
			if v {
				if metadata {
					fields.Insert(key, cockpitStr("directory"))
				}
				pending = append(pending, key)
			} else if metadata {
				v2, err := wfFileHash(h, path)
				if err != nil {
					return jsonx.Value{}, err
				}
				fields.Insert(key, cockpitStr(v2))
			}
		}
	}
	return rulesObj(fields), nil
}

type GhbPaths struct {
	Repo    string
	Clone   string
	Git     string
	Trees   string
	Receipt string
}

func ghbPaths(h *Host, work, repo string) (GhbPaths, error) {
	if !ghbValidRepo(repo) {
		return GhbPaths{}, UsageError{Message: "invalid repository identity"}
	}
	root, err := realPath(h, work)
	if err != nil {
		return GhbPaths{}, UsageError{Message: "cannot resolve workspace directory"}
	}
	slug := rt.Replace(repo, "/", "-")
	repos := nativeJoin(root, "repos")
	clone := nativeJoin(repos, slug)
	return GhbPaths{
		Repo:    repo,
		Clone:   clone,
		Git:     nativeJoin(clone, ".git"),
		Trees:   nativeJoin(nativeJoin(root, "worktrees"), slug),
		Receipt: nativeJoin(repos, "."+slug+".cleanup.json"),
	}, nil
}

func ghbClaimClone(h *Host, work, repo string) error {
	p, err := ghbPaths(h, work, repo)
	if err != nil {
		return err
	}
	identity, err := ghbFingerprint(h, p.Git)
	if err != nil {
		return err
	}
	meta, err := ghbWalk(h, p.Git, false, true)
	if err != nil {
		return err
	}
	receipt := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "repo", B: cockpitStr(repo)}, rt.Tuple2[string, jsonx.Value]{A: "clone", B: cockpitStr(p.Clone)}, rt.Tuple2[string, jsonx.Value]{A: "identity", B: identity}, rt.Tuple2[string, jsonx.Value]{A: "metadata", B: meta}})
	if err := workflowWriteNew(h, p.Receipt, []byte(orderedJSON(receipt))); err != nil {
		return err
	}
	return nil
}

func ghbAssertClaim(h *Host, p GhbPaths) error {
	v, _ := h.Fs.Exists(p.Receipt)
	if !v {
		return UsageError{Message: "preexisting clone has no creation-ownership receipt; preserving local Git metadata"}
	}
	if err := ghbCheckPlain(h, p.Receipt); err != nil {
		return err
	}
	raw, err := h.Fs.ReadText(p.Receipt)
	if err != nil {
		return UsageError{Message: "failed reading receipt"}
	}
	receipt, err := jsonx.Parse(raw)
	if err != nil {
		return UsageError{Message: "invalid receipt JSON"}
	}
	ok2 := boardDisplay(receipt, "repo", "") != p.Repo || boardDisplay(receipt, "clone", "") != p.Clone
	if !ok2 {
		v2, _ := receipt.Get("identity")
		v3, err := ghbFingerprint(h, p.Git)
		if err != nil {
			return err
		}
		ok2 = !rt.Equal(v2, v3)
	}
	if ok2 {
		return UsageError{Message: "clone ownership receipt does not match this repository/directory"}
	}
	meta, err := ghbWalk(h, p.Git, false, true)
	if err != nil {
		return err
	}
	ok4 := meta.IsNull()
	if !ok4 {
		v4, _ := receipt.Get("metadata")
		ok4 = orderedJSON(v4) != orderedJSON(meta)
	}
	if ok4 {
		return UsageError{Message: "Git configuration, hooks or other protected metadata changed since creation"}
	}
	return nil
}

func ghbTreeIdentity(h *Host, path string) (jsonx.Value, error) {
	v, err := ghbFingerprint(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := ghbFingerprint(h, nativeJoin(path, ".git"))
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourRows([]jsonx.Value{v, v2}), nil
}

func ghbRecordWorktree(h *Host, path string, item *jsonx.Value) error {
	name, err := rt.FileNameIn(rt.HostFlavor(), path)
	if err != nil {
		return UsageError{Message: "worktree has no filename"}
	}
	if !item.IsObject() {
		return UsageError{Message: "item must be a JSON object"}
	}
	v, _ := item.Get("workspaceOwnership")
	owned := decisionFields(v)
	identity, err := ghbTreeIdentity(h, path)
	if err != nil {
		return err
	}
	ignored, err := ghbIgnored(h, path)
	if err != nil {
		return err
	}
	owned.Insert(name, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "identity", B: identity}, rt.Tuple2[string, jsonx.Value]{A: "initialIgnored", B: modelList(ignored)}}))
	*item = tourPut(*item, "workspaceOwnership", rulesObj(owned))
	return nil
}
