package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func ghuPlan(h *Host, path, prefixValue string, source GhuSource, pending *GhuJournal, manifest jsonx.Value) (GhuPlan, error) {
	current, err := ghuInventory(h, path)
	if err != nil {
		return GhuPlan{}, err
	}
	var plan GhuPlan
	if pending != nil {
		v, err := ghuTree(h, source, pending.Base, prefixValue)
		if err != nil {
			return GhuPlan{}, err
		}
		v2, err := ghuTree(h, source, pending.Sha, prefixValue)
		if err != nil {
			return GhuPlan{}, err
		}
		plan = GhuPlan{Previous: v, Desired: v2, Base: pending.Base, Sha: pending.Sha}
	} else {
		base, previous, err := ghuHistory(h, source, prefixValue, current, manifest)
		if err != nil {
			return GhuPlan{}, err
		}
		var desired GhuTree
		if base == source.Sha {
			desired = rt.Clone(previous)
		} else {
			v, err := ghuTree(h, source, source.Sha, prefixValue)
			if err != nil {
				return GhuPlan{}, err
			}
			desired = v
		}
		plan = GhuPlan{Previous: previous, Desired: desired, Base: base, Sha: source.Sha}
	}
	if plan.Previous.Files.Len() == 0 || plan.Desired.Files.Len() == 0 {
		return GhuPlan{}, UsageError{Message: "copy no longer exists in canonical main; preserved"}
	}
	if err := ghuCollisions(current, plan, pending != nil); err != nil {
		return GhuPlan{}, err
	}
	for _, name := range ghuNames(plan.Desired) {
		if wsIsDir(h, nativeJoin(path, name)) {
			return GhuPlan{}, UsageError{Message: "canonical file collides with a local path: " + name}
		}
	}
	// A resumed file must still be in either the old or the committed new state.
	if pending != nil {
		for _, name2 := range ghuNames(plan.Previous) {
			v2, v3 := current.Files.Get(name2)
			v6 := rt.TryOK(v2, v3, rt.NotFound{})
			v4, v5 := plan.Previous.Files.Get(name2)
			if !rt.Equal(v6, rt.TryOK(v4, v5, rt.NotFound{})) {
				v7, v8 := current.Files.Get(name2)
				v11 := rt.TryOK(v7, v8, rt.NotFound{})
				v9, v10 := plan.Desired.Files.Get(name2)
				if !rt.Equal(v11, rt.TryOK(v9, v10, rt.NotFound{})) {
					return GhuPlan{}, UsageError{Message: "managed files were locally edited or removed; preserved"}
				}
			}
		}
	}
	return plan, nil
}

func ghuCheckDest(h *Host, dest, name string, plan GhuPlan) (bool, error) {
	errorValue := UsageError{Message: "copy changed during update: " + name + "; preserved"}
	if ghuLinked(h, dest) {
		return false, errorValue
	}
	stat, err := h.Fs.Lstat(dest)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			if !plan.Desired.Files.Has(name) {
				return false, nil
			}
			if plan.Previous.Files.Has(name) {
				return false, errorValue
			}
			return true, nil
		}
		return false, errorValue
	}
	if stat.Kind != sys.KindFile {
		return false, errorValue
	}
	v, v2, err := ghuSignature(h, dest)
	if err != nil {
		return false, err
	}
	actual := rt.Tuple2[string, string]{A: v, B: v2}
	v3, v4 := plan.Desired.Files.Get(name)
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil && result.Value == actual {
		return false, nil
	}
	pair, ok := plan.Previous.Files.Get(name)
	v5, v6 := pair.A, pair.B
	if !ok {
		return false, errorValue
	}
	if (rt.Tuple2[string, string]{A: v5, B: v6}) != actual {
		return false, errorValue
	}
	return true, nil
}

func ghuReplace(h *Host, source GhuSource, journal GhuJournal, name string, plan GhuPlan) error {
	dest := nativeJoin(journal.Path, name)
	v, err := ghuCheckDest(h, dest, name, plan)
	if err != nil {
		return err
	}
	if !v {
		return nil
	}
	pair, ok := plan.Desired.Files.Get(name)
	oid, mode := pair.A, pair.B
	if !ok {
		return UsageError{Message: "missing update entry " + name}
	}
	blob, err := ghuGit(h, source.Path, []string{"cat-file", "blob", oid}, true, false)
	if err != nil {
		return err
	}
	if ghuBlob(blob.Stdout) != oid {
		return UsageError{Message: "invalid source blob for " + name}
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), dest)
	if err != nil {
		return UsageError{Message: "missing parent for " + name}
	}
	file, err := rt.FileNameIn(rt.HostFlavor(), dest)
	if err != nil {
		file = "file"
	}
	tmp := nativeJoin(parent, "."+file+".update-"+journal.Token)
	if ghuLinked(h, tmp) {
		return UsageError{Message: "linked temporary path for " + name + "; preserved"}
	}
	var bits uint16
	if mode == "100755" {
		bits = 493
	} else {
		bits = 420
	}
	if rt.Try(h.Fs.Lstat(tmp)).Err == nil {
		v2, v3, err := ghuSignature(h, tmp)
		if err != nil {
			return err
		}
		if (rt.Tuple2[string, string]{A: v2, B: v3}) != (rt.Tuple2[string, string]{A: oid, B: mode}) {
			return UsageError{Message: "unexpected temporary file for " + name + "; preserved"}
		}
	} else if err := rvBlobWrite(h, tmp, bits, blob.Stdout); err != nil {
		return err
	}
	v2, err := ghuCheckDest(h, dest, name, plan)
	if err != nil {
		return err
	}
	if !v2 {
		return nil
	}
	if err := h.Fs.Rename(tmp, dest); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "replace failed for " + name + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func ghuRemove(h *Host, path string) error {
	if err := h.Fs.Remove(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "remove failed for " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func ghuCopy(h *Host, path, prefixValue string, source GhuSource, cache string, dry bool) (GhuResult, error) {
	if _, err := rvPortable(prefixValue); err != nil {
		return GhuResult{}, err
	}
	if err := ghuCopyGuard(h, path); err != nil {
		return GhuResult{}, err
	}
	v, err := inside(h, cache, path)
	if err != nil {
		v = true
	}
	if v {
		return GhuResult{}, UsageError{Message: "update cache must be outside the managed copy"}
	}
	file, err := ghuJournalPath(h, cache, path)
	if err != nil {
		return GhuResult{}, err
	}
	pending, err := ghuReadJournal(h, file, path, prefixValue, source)
	if err != nil {
		return GhuResult{}, err
	}
	plan, err := ghuPlan(h, path, prefixValue, source, pending, jsonx.Value{})
	if err != nil {
		return GhuResult{}, err
	}
	record := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("copy")}, rt.Tuple2[string, jsonx.Value]{A: "origin", B: cockpitStr(ghuCanonicalValue)}, rt.Tuple2[string, jsonx.Value]{A: "sha", B: cockpitStr(plan.Sha)}, rt.Tuple2[string, jsonx.Value]{A: "prefix", B: cockpitStr(prefixValue)}})
	if plan.Previous.Files.Len() == plan.Desired.Files.Len() && ghuMatches(plan.Previous, plan.Desired) {
		if !dry && pending != nil {
			if err := ghuRemove(h, file); err != nil {
				return GhuResult{}, err
			}
		}
		return GhuResult{Action: "current", Record: record}, nil
	}
	if dry {
		return GhuResult{Action: "would update", Record: record}, nil
	}
	found := pending
	if found == nil {
		v2, err := ghuNewJournal(h, file, plan, path, prefixValue, cache)
		if err != nil {
			return GhuResult{}, err
		}
		found = new(v2)
	}
	journal := *found
	v3, _ := inside(h, journal.Backup, nativeJoin(cache, "backups"))
	ok := !v3 || ghuLinked(h, journal.Backup)
	if !ok {
		v4, err := ghuInventory(h, journal.Backup)
		if err != nil {
			return GhuResult{}, err
		}
		ok = !ghuMatches(plan.Previous, v4)
	}
	if ok {
		return GhuResult{}, UsageError{Message: "pending backup does not match previous snapshot; preserved"}
	}
	for _, name := range ghuNames(plan.Desired) {
		if err := ghuReplace(h, source, journal, name, plan); err != nil {
			return GhuResult{}, err
		}
	}
	for _, name2 := range ghuNames(plan.Previous) {
		if plan.Desired.Files.Has(name2) {
			continue
		}
		dest := nativeJoin(journal.Path, name2)
		v5, err := ghuCheckDest(h, dest, name2, plan)
		if err != nil {
			return GhuResult{}, err
		}
		if v5 {
			if err := ghuRemove(h, dest); err != nil {
				return GhuResult{}, err
			}
		}
	}
	v5, err := ghuInventory(h, journal.Path)
	if err != nil {
		return GhuResult{}, err
	}
	if !ghuMatches(plan.Desired, v5) {
		return GhuResult{}, UsageError{Message: "update verification failed; pending journal preserved"}
	}
	if err := ghuRemove(h, file); err != nil {
		return GhuResult{}, err
	}
	return GhuResult{Action: "updated", Record: record}, nil
}
