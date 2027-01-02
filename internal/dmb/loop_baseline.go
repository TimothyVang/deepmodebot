package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var loopOthers []string = []string{"ls-files", "--others", "--exclude-standard", "-z"}

var loopStaged []string = []string{"diff", "--cached", "--name-only", "--no-renames", "-z"}

func loopBasePaths(h *Host, root string, args []string) []string {
	return loopBaseNames(rt.Or(boardGit(h, root, args), ""))
}

func loopBaseNames(raw string) []string {
	var paths []string
	for _, path := range rt.Split(raw, "\x00") {
		if !(path == "") {
			paths = append(paths, path)
		}
	}
	return loopCheckpointPaths(paths)
}

func loopBaseOid(raw string) bool {
	if len(raw) != 40 && len(raw) != 64 {
		return false
	}
	for i := range len(raw) {
		if rt.HexNibble(raw[i]) == nil {
			return false
		}
	}
	return true
}

func loopBaseHead(h *Host, root string) *string {
	found := boardGit(h, root, []string{"rev-parse", "--verify", "HEAD"})
	if found == nil {
		return nil
	}
	raw := *found
	if loopBaseOid(rt.Trim(raw)) {
		return new(rt.Trim(raw))
	}
	return nil
}

func loopBasePath(h *Host, root, rel string) (string, error) {
	errorValue := DbError{Message: "refusing unsafe rollback path: " + rel}
	if rel == "" || strings.Contains(rel, "\\") || rel != rulesNorm(rel) {
		return "", errorValue
	}
	for _, part := range rt.Split(rel, "/") {
		if rt.AsciiLower(part) == ".git" || part == "" || part == "." || part == ".." {
			return "", errorValue
		}
	}
	if err := boardCheckLink(h, root, "workspace"); err != nil {
		return "", err
	}
	path, err := rulesSafeTarget(h, root, rel, false)
	if err != nil {
		return "", errorValue
	}
	if _, err := boardContained(h, root, rel); err != nil {
		return "", err
	}
	return path, nil
}

func loopBaseExact(h *Host, root, rel string) bool {
	probe := root
	for _, part := range rt.Split(rel, "/") {
		var found bool
		v, _ := h.Fs.List(probe)
		found2 := false
		for _, entry := range v {
			if entry.Name == part {
				found = true
				found2 = true
				break
			}
		}
		if !found2 {
			found = false
		}
		if !found {
			return false
		}
		probe = nativeJoin(probe, part)
	}
	return true
}

func loopBaseBlobs(h *Host, root string, staged []string) rt.Map[string, []string] {
	var blobs rt.Map[string, []string]
	if len(staged) == 0 {
		return blobs
	}
	for _, entry := range loopBasePaths(h, root, []string{"ls-files", "--stage", "-z"}) {
		tab, ok := rt.Find(entry, "\t")
		if !ok {
			continue
		}
		name := entry[tab+1 : len(entry)]
		if !slices.Contains(staged, name) {
			continue
		}
		parts := rt.Split(entry[:tab], " ")
		if len(parts) >= 2 {
			blobs.Insert(name, []string{parts[0], parts[1]})
		}
	}
	return blobs
}

func loopSnapshotDirty(h *Host, root string, candidates []string, state *LoopBaselineFields) {
	remaining := 33554432
	for _, rel := range candidates {
		if strings.HasPrefix(rel, ".scratch/") {
			continue
		}
		path, err := loopBasePath(h, root, rel)
		if err != nil {
			state.PreOversized = append(state.PreOversized, rel)
			continue
		}
		if !loopBaseExact(h, root, rel) {
			state.PreDirtyHex.Insert(rel, nil)
			continue
		}
		meta, err := h.Fs.Lstat(path)
		if err != nil {
			state.PreOversized = append(state.PreOversized, rel)
			continue
		}
		if meta.Kind != sys.KindFile || meta.Len > 16777216 || meta.Len > remaining {
			state.PreOversized = append(state.PreOversized, rel)
			continue
		}
		bytesValue, err := h.Fs.Read(path)
		if err != nil {
			state.PreOversized = append(state.PreOversized, rel)
			continue
		}
		if len(bytesValue) > remaining || len(bytesValue) > 16777216 {
			state.PreOversized = append(state.PreOversized, rel)
			continue
		}
		remaining -= len(bytesValue)
		state.PreDirtyHex.Insert(rel, new(hex.EncodeToString(bytesValue)))
	}
}

func loopBaseline(h *Host, root string) jsonx.Value {
	state := LoopBaselineFields{HeadSha: loopBaseHead(h, root), Metrics: new(loopMeasure(h, root)), PreUntracked: []string{}, PreOversized: []string{}}
	untracked := boardGit(h, root, loopOthers)
	staged := boardGit(h, root, loopStaged)
	changed := boardGit(h, root, []string{"diff", "--name-only", "--no-renames", "-z", "HEAD"})
	// Empty is never a Git path. Preserve a failed snapshot across the legacy checkpoint format.
	if untracked == nil || staged == nil || state.HeadSha != nil && changed == nil {
		state.PreOversized = append(state.PreOversized, "")
	}
	state.PreUntracked = loopBaseNames(rt.Or(untracked, ""))
	state.PreStaged = loopBaseNames(rt.Or(staged, ""))
	state.PreStagedBlobs = loopBaseBlobs(h, root, state.PreStaged)
	candidates := loopBaseNames(rt.Or(changed, ""))
	for _, rel := range state.PreUntracked {
		candidates = append(candidates, rel)
	}
	for _, rel2 := range state.PreStaged {
		candidates = append(candidates, rel2)
	}
	loopSnapshotDirty(h, root, loopCheckpointPaths(candidates), &state)
	v, err := jsonx.Parse(jsonx.Encode(state))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func loopBaseSkip(rel string, protected []string, state LoopBaselineFields) bool {
	key := rt.AsciiLower(rel)
	if key == ".deepmodebot/ratchet.json" || strings.HasPrefix(key, ".scratch/") || slices.Contains(state.PreOversized, rel) {
		return true
	}
	for _, path := range protected {
		lower := rt.AsciiLower(rulesNorm(path))
		if key == lower || strings.HasPrefix(key, lower+"/") {
			return true
		}
	}
	return false
}

func loopBaseRestoreBytes(h *Host, root string, rel, encoded string) (bool, error) {
	path, err := loopBasePath(h, root, rel)
	if err != nil {
		return false, err
	}
	bytesValue := []byte(nil)
	if _, err := rt.AppendHex(&bytesValue, encoded); err != nil {
		return false, DbError{Message: "invalid saved bytes for " + rel}
	}
	if loopBaseExact(h, root, rel) {
		if result := rt.Try(h.Fs.Read(path)); result.Err == nil && hex.EncodeToString(result.Value) == encoded {
			return false, nil
		}
	} else if fileExists(h, path) {
		if err := h.Fs.Remove(path); err != nil {
			return false, DbError{Message: "cannot correct filename case for " + rel}
		}
	}
	if err := rulesSafeWrite(h, root, rel, bytesValue); err != nil {
		failure := err.(UsageError)
		return false, DbError{Message: failure.Message}
	}
	return true, nil
}

func loopBaseRemove(h *Host, root, rel string) (bool, error) {
	path, err := loopBasePath(h, root, rel)
	if err != nil {
		return false, err
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return false, nil
	}
	if info.Kind != sys.KindFile {
		return false, nil
	}
	if err := h.Fs.Remove(path); err != nil {
		return false, DbError{Message: "cannot remove " + rel + " during rollback"}
	}
	parent := path
	end := len(rt.Split(rel, "/"))
	for i := 1; i < end; i++ {
		next, err := rt.ParentPathIn(rt.HostFlavor(), parent)
		if err != nil {
			break
		}
		if next == root || next == "" {
			break
		}
		entries, err := h.Fs.List(next)
		if err != nil {
			break
		}
		if !(len(entries) == 0) {
			break
		}
		if err := h.Fs.Remove(next); err != nil {
			break
		}
		parent = next
	}
	return true, nil
}

func loopBaseIndex(h *Host, root, rel string, state LoopBaselineFields, exists bool) error {
	if !slices.Contains(state.PreStaged, rel) {
		return nil
	}
	if !exists {
		boardGit(h, root, []string{"--literal-pathspecs", "rm", "-f", "--cached", "-q", "--", rel})
		return nil
	}
	if found := state.PreStagedBlobs.Lookup(rel); found != nil {
		spec := (*found)[0] + "," + (*found)[1] + "," + rel
		if boardGit(h, root, []string{"update-index", "--add", "--cacheinfo", spec}) != nil {
			return nil
		}
	}
	found2 := boardGit(h, root, []string{"--literal-pathspecs", "add", "-f", "--", rel})
	if found2 == nil {
		return DbError{Message: "cannot restore index for " + rel}
	}
	return nil
}

func loopBaseCheck(h *Host, root string, state LoopBaselineFields) error {
	if slices.Contains(state.PreOversized, "") {
		return DbError{Message: "incomplete Git snapshot; cannot safely roll back"}
	}
	if state.HeadSha != nil && !loopBaseOid(*state.HeadSha) {
		return DbError{Message: "invalid saved commit"}
	}
	for _, name := range slices.Clone(state.PreStagedBlobs.Keys()) {
		if _, err := loopBasePath(h, root, name); err != nil {
			return err
		}
		blob, _ := state.PreStagedBlobs.GetClone(name)
		if len(blob) != 2 || !loopBaseOid(blob[1]) || !ciIn([]string{"100644", "100755", "120000", "160000"}, blob[0]) {
			return DbError{Message: "invalid saved index entry for " + name}
		}
	}
	for _, name2 := range slices.Clone(state.PreDirtyHex.Keys()) {
		if _, err := loopBasePath(h, root, name2); err != nil {
			return err
		}
		v, _ := state.PreDirtyHex.Get(name2)
		if v != nil && (len(*v) > 33554432 || rt.Try(rt.HexDecode(*v)).Err != nil) {
			return DbError{Message: "invalid saved file for " + name2}
		}
	}
	return nil
}

func loopBaseTracked(h *Host, root, refSha string, state LoopBaselineFields, protected []string) ([]string, error) {
	candidates := loopBasePaths(h, root, []string{"diff", "--name-only", "--no-renames", "-z", refSha})
	for _, name := range loopBasePaths(h, root, loopStaged) {
		candidates = append(candidates, name)
	}
	for _, name2 := range slices.Clone(state.PreDirtyHex.Keys()) {
		candidates = append(candidates, name2)
	}
	for _, name3 := range loopBasePaths(h, root, []string{"ls-files", "-z"}) {
		if loopBaseSkip(name3, protected, state) {
			continue
		}
		path, err := loopBasePath(h, root, name3)
		if err != nil {
			continue
		}
		if fileExists(h, path) && !loopBaseExact(h, root, name3) {
			candidates = append(candidates, name3)
		}
	}
	var tracked []string
	for _, name4 := range loopCheckpointPaths(candidates) {
		if loopBaseSkip(name4, protected, state) {
			continue
		}
		if _, err := loopBasePath(h, root, name4); err != nil {
			return nil, err
		}
		tracked = append(tracked, name4)
	}
	return tracked, nil
}

func loopBaseReset(h *Host, root string, refSha, rel string, inTree bool) {
	if inTree {
		boardGit(h, root, []string{"--literal-pathspecs", "reset", "-q", refSha, "--", rel})
	} else {
		boardGit(h, root, []string{"--literal-pathspecs", "rm", "-f", "--cached", "-q", "--", rel})
	}
}

func loopBaselineRef(h *Host, root string, state LoopBaselineFields) (string, error) {
	for _, key := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		if h.Env.Var(key) != nil {
			return "", DbError{Message: "cannot roll back with " + key + " set"}
		}
	}
	if err := boardCheckLink(h, root, "workspace"); err != nil {
		return "", err
	}
	found := boardGit(h, root, []string{"rev-parse", "--show-toplevel"})
	if found == nil {
		return "", DbError{Message: "rollback requires a Git workspace"}
	}
	top := *found
	v, err := boardReal(h, rt.Trim(top))
	if err != nil {
		return "", err
	}
	v2, err := boardReal(h, root)
	if err != nil {
		return "", err
	}
	if v != v2 {
		return "", DbError{Message: "rollback must run from the repository root"}
	}
	if err := loopBaseCheck(h, root, state); err != nil {
		return "", err
	}
	refSha := rt.Or(state.HeadSha, "HEAD")
	if state.HeadSha != nil && boardGit(h, root, []string{"cat-file", "-e", refSha + "^{commit}"}) == nil {
		return "", DbError{Message: "saved commit " + refSha + " is unavailable"}
	}
	return refSha, nil
}

func loopRestoreTracked(h *Host, root string, state LoopBaselineFields, refSha string, tracked []string, present rt.Set[string], reverted *[]string) error {
	for _, name := range tracked {
		path, err := loopBasePath(h, root, name)
		if err != nil {
			return err
		}
		if found := state.PreDirtyHex.Lookup(name); found != nil {
			found2 := *found
			if found2 == nil {
				continue
			}
			loopBaseReset(h, root, refSha, name, present.Has(name))
			v, err := loopBaseRestoreBytes(h, root, name, *found2)
			if err != nil {
				return err
			}
			if v {
				*reverted = append(*reverted, name)
			}
			if err := loopBaseIndex(h, root, name, state, true); err != nil {
				return err
			}
		} else if present.Has(name) {
			if fileExists(h, path) && !loopBaseExact(h, root, name) {
				_ = h.Fs.Remove(path)
			}
			found2 := boardGit(h, root, []string{"--literal-pathspecs", "-c", "core.autocrlf=false", "checkout", "-q", refSha, "--", name})
			if found2 == nil {
				return DbError{Message: "cannot restore " + name + " from " + refSha}
			}
			*reverted = append(*reverted, name)
		}
	}
	return nil
}

func loopRevertToBaseline(h *Host, root string, baseline jsonx.Value, protected []string) ([]string, error) {
	state, err := jsonx.Decode[LoopBaselineFields](baseline.Encode())
	if err != nil {
		return nil, DbError{Message: "invalid rollback baseline"}
	}
	refSha, err := loopBaselineRef(h, root, state)
	if err != nil {
		return nil, err
	}
	tracked, err := loopBaseTracked(h, root, refSha, state, protected)
	if err != nil {
		return nil, err
	}
	if state.HeadSha != nil {
		if err := loopResetTo(h, root, refSha); err != nil {
			return nil, err
		}
	}
	var reverted []string
	var present rt.Set[string]
	for _, name := range tracked {
		inTree := boardGit(h, root, []string{"cat-file", "-e", refSha + ":" + name}) != nil
		if inTree {
			present.Insert(name)
		}
		if found3 := state.PreDirtyHex.Lookup(name); found3 != nil {
			if *found3 != nil {
				continue
			}
			loopBaseReset(h, root, refSha, name, inTree)
			if err := loopBaseIndex(h, root, name, state, false); err != nil {
				return nil, err
			}
		} else {
			if inTree {
				continue
			}
			loopBaseReset(h, root, refSha, name, false)
		}
		v, err := loopBaseRemove(h, root, name)
		if err != nil {
			return nil, err
		}
		if v {
			reverted = append(reverted, name)
		}
	}
	for _, name2 := range loopBasePaths(h, root, loopOthers) {
		if loopBaseSkip(name2, protected, state) || slices.Contains(state.PreUntracked, name2) {
			continue
		}
		v, _ := state.PreDirtyHex.Get(name2)
		if v != nil {
			continue
		}
		v2, err := loopBaseRemove(h, root, name2)
		if err != nil {
			return nil, err
		}
		if v2 {
			reverted = append(reverted, name2)
		}
	}
	if err := loopRestoreTracked(h, root, state, refSha, tracked, present, &reverted); err != nil {
		return nil, err
	}
	return reverted, nil
}

func loopResetTo(h *Host, root, refSha string) error {
	if found := loopBaseHead(h, root); found != nil && *found != refSha {
		found2 := boardGit(h, root, []string{"reset", "--mixed", "-q", refSha})
		if found2 == nil {
			return DbError{Message: "cannot reset to " + refSha}
		}
	}
	return nil
}
