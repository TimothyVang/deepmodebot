package dmb

import (
	"slices"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CiShared struct {
	Jobs rt.Set[string]
	// The committed files, so a new commit of the same files keeps every result.
	Tree   string
	Common string
	Path   string
	Lock   *sys.File
}

// Only direct test commands can be reused in a second worktree. Build and
// setup steps may leave local files that a dependent step will need.
func ciSharedPortable(job CiJob) bool {
	if len(job.Inputs) == 0 || job.AllowSoftFail || len(job.Steps) == 0 {
		return false
	}
	for _, step := range job.Steps {
		if step.ContinueOnError || step.AllowZeroTests {
			return false
		}
		for _, b := range []byte(step.Run) {
			if !rt.IsASCIIAlnum(b) && b != 32 && b != 45 && b != 95 && b != 46 && b != 47 {
				return false
			}
		}
		words := rt.Fields(step.Run)
		for _, w := range words {
			if strings.HasPrefix(w, "/") || strings.Contains(w, "..") {
				return false
			}
		}
		if ciTestRunner(words) == nil {
			return false
		}
	}
	return true
}

func ciSharedJobs(wf CiWorkflow, waves [][]string) rt.Set[string] {
	var jobs rt.Set[string]
	if wf.AllowSoftFail {
		return jobs
	}
	for _, wave := range waves {
		for _, id := range wave {
			found := wf.Jobs.Lookup(id)
			if found == nil {
				continue
			}
			job := *found
			if !ciSharedPortable(job) {
				continue
			}
			var ready bool
			found2 := false
			for _, dep := range job.Needs {
				if !jobs.Has(dep) {
					ready = false
					found2 = true
					break
				}
			}
			if !found2 {
				ready = true
			}
			if ready {
				jobs.Insert(id)
			}
		}
	}
	return jobs
}

func ciSharedPath(path string) string {
	if sys.Target() == sys.Windows {
		return rt.Replace(path, "/", "\\")
	}
	return path
}

func ciSharedRepo(h *Host, root string) *rt.Tuple2[string, string] {
	for _, key := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		if h.Env.Var(key) != nil {
			return nil
		}
	}
	found := gitText(h, root, []string{"rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--absolute-git-dir", "HEAD^{tree}"})
	if found == nil {
		return nil
	}
	info := *found
	lines := rt.Split(rt.Replace(info, "\r\n", "\n"), "\n")
	if len(lines) != 4 {
		return nil
	}
	common := ciSharedPath(lines[1])
	admin := ciSharedPath(lines[2])
	tree := lines[3]
	v, _ := realPath(h, lines[0])
	ok := v != root
	if !ok {
		v2, _ := realPath(h, common)
		ok = v2 != common
	}
	if ok {
		return nil
	}
	v3, _ := rt.FileNameIn(rt.HostFlavor(), common)
	if v3 != ".git" {
		return nil
	}
	if len(tree) != 40 && len(tree) != 64 {
		return nil
	}
	for _, b := range []byte(tree) {
		if !rt.IsASCIIHexDigit(b) {
			return nil
		}
	}
	// Verify the administrative backlink before trusting a linked checkout.
	dotgit := nativeJoin(root, ".git")
	if admin == common {
		if common != dotgit {
			return nil
		}
	} else {
		v4, _ := rt.ParentPathIn(rt.HostFlavor(), admin)
		if v4 != nativeJoin(common, "worktrees") {
			return nil
		}
		v5, _ := realPath(h, admin)
		if v5 != admin {
			return nil
		}
		back, err := h.Fs.ReadText(nativeJoin(admin, "gitdir"))
		if err != nil {
			return nil
		}
		if ciSharedPath(rt.TrimEnd(back)) != dotgit {
			return nil
		}
	}
	if gitText(h, root, []string{"diff", "--cached", "--quiet", "--no-ext-diff", "HEAD", "--"}) == nil {
		return nil
	}
	return new(rt.Tuple2[string, string]{A: common, B: tree})
}

func ciSharedCurrent(h *Host, expected string, files, root string) bool {
	found := ciSharedRepo(h, root)
	if found == nil {
		return false
	}
	common, tree := (*found).A, (*found).B
	return common == expected && tree == files
}

func ciSharedOpen(h *Host, root string, wf CiWorkflow, waves [][]string) *CiShared {
	jobs := ciSharedJobs(wf, waves)
	if jobs.Len() == 0 {
		return nil
	}
	found := ciSharedRepo(h, root)
	if found == nil {
		return nil
	}
	common, tree := (*found).A, (*found).B
	dir, err := ciPoolDirectory(h, common, "dmb-test-cache-v1")
	if err != nil {
		return nil
	}
	path := nativeJoin(dir, tree+".kv")
	lockPath := nativeJoin(dir, tree+".lock")
	if result := rt.Try(h.Fs.Lstat(lockPath)); result.Err == nil && result.Value.Kind != sys.KindFile {
		return nil
	}
	lock, err := h.Fs.Open(lockPath, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return nil
	}
	// Bound the wait for recursive CI and check the files again under the lock.
	start := h.Clock.Now()
	for {
		subject := rt.TryUnit(h.Fs.Lock(lock, sys.TryLockExclusive))
		if subject.Err == nil {
			break
		}
		errValue := subject.Err.(sys.IoError)
		if errValue.Kind != sys.WouldBlock || h.Clock.Now()-start >= 60000000000 {
			_ = h.Fs.Close(lock)
			return nil
		}
		h.Clock.Sleep(time.Duration(100) * time.Millisecond)
	}
	if ciSharedCurrent(h, common, tree, root) {
		return new(CiShared{Jobs: jobs, Tree: tree, Common: common, Path: path, Lock: lock})
	}
	_ = h.Fs.Close(lock)
	return nil
}

func ciSharedReplace(jobs rt.Set[string], src rt.Map[string, string], dest *rt.Map[string, string]) {
	for _, key := range slices.Clone(dest.Keys()) {
		if jobs.Has(key) {
			_ = rt.Or(dest.Remove(key), "")
		}
	}
	for _, key2 := range slices.Clone(src.Keys()) {
		if jobs.Has(key2) {
			v, ok := src.Get(key2)
			if !ok {
				continue
			}
			dest.Insert(key2, v)
		}
	}
}

func ciSharedLoad(h *Host, session CiShared, keys CiHashes, cache *rt.Map[string, string]) {
	ciSharedRestore(session.Jobs, ciLoadCache(h, session.Path), keys, cache)
}

func ciSharedRestore(jobs rt.Set[string], records rt.Map[string, string], keys CiHashes, cache *rt.Map[string, string]) {
	for _, id := range jobs.Items() {
		key, ok := keys.Portable.Get(id)
		if !ok {
			continue
		}
		v, _ := records.Get(id)
		if v == key {
			v2, ok3 := keys.Local.Get(id)
			if !ok3 {
				continue
			}
			cache.Insert(id, v2)
		}
	}
}

func ciSharedUpdates(jobs rt.Set[string], results []CiResult, before, after CiHashes) (rt.Set[string], rt.Map[string, string]) {
	var updates rt.Map[string, string]
	var changed rt.Set[string]
	for _, result := range results {
		if !jobs.Has(result.ID) || result.Status == "cached" {
			continue
		}
		changed.Insert(result.ID)
		key, ok := before.Portable.Get(result.ID)
		if !ok {
			continue
		}
		if result.Status == "passed" {
			v, _ := after.Portable.Get(result.ID)
			if v == key {
				updates.Insert(result.ID, key)
			}
		}
	}
	return changed, updates
}

func ciSharedWritable(h *Host, path string) bool {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return true
	}
	return info.Kind == sys.KindFile
}

func ciSharedFinish(h *Host, session CiShared, root string, results []CiResult, before, after CiHashes) {
	defer func() {
		_ = h.Fs.Close(session.Lock)
	}()
	if !ciSharedCurrent(h, session.Common, session.Tree, root) || !ciSharedWritable(h, session.Path) {
		return
	}
	changed, updates := ciSharedUpdates(session.Jobs, results, before, after)
	if changed.Len() == 0 {
		return
	}
	records := ciLoadCache(h, session.Path)
	ciSharedReplace(changed, updates, &records)
	ciSaveCache(h, session.Path, records)
}
