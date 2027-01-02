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

func ciWorkflow(h *Host, root string, run bool) (CiWorkflow, error) {
	path := nativeJoin(root, ".deepmodebot/ci.yml")
	text, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case rt.Malformed:
			if run {
				return CiWorkflow{}, UsageError{Message: "cannot read workflow: stream did not contain valid UTF-8"}
			}
			return CiWorkflow{}, UsageError{Message: "missing " + nativeJoin(root, ".deepmodebot") + "/ci.yml"}
		case sys.IoError:
			if run {
				return CiWorkflow{}, UsageError{Message: "cannot read workflow: " + gateMapError(failure.Kind)}
			}
			return CiWorkflow{}, UsageError{Message: "missing " + nativeJoin(root, ".deepmodebot") + "/ci.yml"}
		default:
			panic("unreachable")
		}
	}
	wf := ciParse(text)
	if err := ciValidate(wf); err != nil {
		return CiWorkflow{}, err
	}
	if _, err := ciWaves(wf.Jobs); err != nil {
		return CiWorkflow{}, err
	}
	return wf, nil
}

func ciSubset(wf CiWorkflow, requested rt.Set[string]) (CiWorkflow, error) {
	if requested.Len() == 0 {
		return rt.Clone(wf), nil
	}
	stack := slopUnique(requested)
	var missing []string
	for _, id := range stack {
		if !wf.Jobs.Has(id) {
			missing = append(missing, id)
		}
	}
	if !(len(missing) == 0) {
		return CiWorkflow{}, UsageError{Message: "unknown --jobs entry: " + strings.Join(missing, ", ")}
	}
	var selected rt.Map[string, CiJob]
	for !(len(stack) == 0) {
		id2, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		if selected.Has(id2) {
			continue
		}
		job, ok2 := wf.Jobs.GetClone(id2)
		if !ok2 {
			return CiWorkflow{}, UsageError{Message: "unknown job " + id2}
		}
		for _, dep := range job.Needs {
			stack = append(stack, dep)
		}
		selected.Insert(id2, job)
	}
	return CiWorkflow{Name: wf.Name, Jobs: selected, AllowSoftFail: wf.AllowSoftFail}, nil
}

func ciDuration(seconds float64, json bool) string {
	var factor int
	if json {
		factor = 1000
	} else {
		factor = 100
	}
	scaled := int(math.Round(seconds * float64(factor)))
	tail := strconv.Itoa(factor + scaled%factor)
	return strconv.Itoa(scaled/factor) + "." + tail[1:len(tail)]
}

func ciResults(h *Host, name string, results []CiResult, elapsed float64, ok, json bool) {
	if json {
		var rows []string
		for _, r := range results {
			rows = append(rows, "{\"id\":"+jsonx.Encode(r.ID)+",\"status\":"+jsonx.Encode(r.Status)+",\"seconds\":"+ciDuration(r.Seconds, true)+",\"tail\":"+jsonx.Encode(r.Tail)+"}")
		}
		rulesPrint(h, "{\"ok\":"+strconv.FormatBool(ok)+`,"engine":"rust-adaptive","workflow":`+jsonx.Encode(name)+",\"seconds\":"+ciDuration(elapsed, true)+",\"jobs\":["+strings.Join(rows, ",")+"]}")
		return
	}
	var state string
	if ok {
		state = "OK"
	} else {
		state = "FAIL"
	}
	rulesPrint(h, "dmb-gate ci ["+name+"]: "+state+" ("+ciDuration(elapsed, false)+"s)")
	for _, row := range results {
		rulesPrint(h, "  - "+row.ID+": "+row.Status+" ("+ciDuration(row.Seconds, false)+"s)")
		if !(row.Tail == "") {
			for _, line := range rt.Lines(row.Tail) {
				rulesPrint(h, "      "+line)
			}
		}
	}
}

func ciMergeCache(h *Host, root, path string, results *[]CiResult, after rt.Map[string, string]) {
	scratch := nativeJoin(root, ".scratch")
	lock := path + ".lock"
	var updates rt.Map[string, string]
	ciCacheUpdate(&updates, results, after)
	if cqSymlink(h, scratch) || cqSymlink(h, lock) {
		return
	}
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		return
	}
	fd, err := h.Fs.Open(lock, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.Lock(fd, sys.LockExclusive); err != nil {
		return
	}
	cache := ciLoadCache(h, path)
	for _, result := range *results {
		_ = rt.Or(cache.Remove(result.ID), "")
		v, v2 := updates.Get(result.ID)
		if result2 := rt.TryOK(v, v2, rt.NotFound{}); result2.Err == nil {
			cache.Insert(result.ID, result2.Value)
		}
	}
	ciSaveCache(h, path, cache)
}

func ciUncached(h *Host, root string, all, wf CiWorkflow, waves [][]string, opts CiOptions, pool *CiPool) []CiResult {
	work := rt.Clone(opts)
	work.Load = loadHoldForProcess(h, "gate ci")
	if !opts.Full {
		return ciDispatch(h, root, wf, rt.Map[string, string]{}, rt.Map[string, string]{}, work, pool)
	}
	var shared *CiShared
	keys := ciHashes(h, root, all, waves, shared).Local
	results := ciDispatch(h, root, wf, rt.Map[string, string]{}, rt.Map[string, string]{}, work, pool)
	for i := range len(results) {
		v, v2 := keys.Get(results[i].ID)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			results[i].Hash = new(result.Value)
		}
	}
	after := ciHashes(h, root, all, waves, shared).Local
	ciSharedRelease(h, shared)
	ciMergeCache(h, root, nativeJoin(root, ".scratch/dmb-ci-cache.kv"), &results, after)
	return results
}

func ciReuseKnown(wf CiWorkflow, keys rt.Map[string, string], cache *rt.Map[string, string]) bool {
	var known rt.Set[string]
	for _, id := range cache.Keys() {
		v, ok := cache.Get(id)
		if !ok {
			continue
		}
		known.Insert(v)
	}
	complete := true
	for _, id2 := range wf.Jobs.Keys() {
		key, ok := keys.Get(id2)
		if !ok {
			complete = false
			continue
		}
		if known.Has(key) {
			cache.Insert(id2, key)
		} else {
			complete = false
		}
	}
	return complete
}

func ciSharedRelease(h *Host, shared *CiShared) {
	if shared != nil {
		_ = h.Fs.Close(shared.Lock)
	}
}

func ciCached(h *Host, root string, all, wf CiWorkflow, waves [][]string, opts CiOptions, pool *CiPool) []CiResult {
	path := nativeJoin(root, ".scratch/dmb-ci-cache.kv")
	shared := ciSharedOpen(h, root, wf, waves)
	cache := ciLoadCache(h, path)
	before := ciHashes(h, root, all, waves, shared)
	if shared != nil {
		ciSharedLoad(h, *shared, before, &cache)
	}
	work := rt.Clone(opts)
	if ciReuseKnown(wf, before.Local, &cache) {
		results := ciDispatch(h, root, wf, before.Local, cache, work, pool)
		ciMergeCache(h, root, path, &results, before.Local)
		ciSharedRelease(h, shared)
		return results
	}
	work.Load = loadHoldForProcess(h, "gate ci")
	results2 := ciDispatch(h, root, wf, before.Local, cache, work, pool)
	after := ciHashes(h, root, all, waves, shared)
	ciMergeCache(h, root, path, &results2, after.Local)
	if shared != nil {
		ciSharedFinish(h, *shared, root, results2, before, after)
	}
	return results2
}

func ciPrintWaves(h *Host, waves [][]string, json bool) {
	if json {
		rulesPrint(h, `{"ok":true,"waves":`+jsonx.Encode(waves)+"}")
	} else {
		for i := range len(waves) {
			rulesPrint(h, "wave "+strconv.Itoa(i+1)+": "+strings.Join(waves[i], ", "))
		}
	}
}

func ciLocalSlop(run string) bool {
	if strings.Contains(run, "\n") || strings.Contains(run, "\r") {
		return false
	}
	words := rt.Fields(run)
	if len(words) < 3 || words[0] != "dmb" || words[1] != "gate" || words[2] != "slop" {
		return false
	}
	i := 3
	for i < len(words) {
		subject := words[i]
		switch subject {
		case "--root":
			i++
			if i == len(words) || words[i] != "." {
				return false
			}
		case "--no-linters", "--json", "--prompt", "--staged":
		default:
			return false
		}
		i++
	}
	return true
}

func ciApproveWorkflow(wf *CiWorkflow) {
	for _, id := range slices.Clone(wf.Jobs.Keys()) {
		job, ok := wf.Jobs.GetClone(id)
		if !ok {
			continue
		}
		for i := range len(job.Steps) {
			if ciLocalSlop(job.Steps[i].Run) {
				job.Steps[i].Run += " --allow-workflow-change"
			}
		}
		wf.Jobs.Insert(id, job)
	}
}

func ciWorktree(h *Host, root string, opts CiOptions, pool *CiPool) (byte, error) {
	all, err := ciWorkflow(h, root, false)
	if err != nil {
		return 0, err
	}
	if opts.AllowWorkflowChange {
		ciApproveWorkflow(&all)
	}
	wf, err := ciSubset(all, opts.Jobs)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate ci: " + failure.Message)
		return 2, nil
	}
	waves, err := ciWaves(wf.Jobs)
	if err != nil {
		return 0, err
	}
	if opts.Action == "validate" {
		var v string
		if opts.JSON {
			v = "{\"ok\":true}"
		} else {
			v = "ok"
		}
		rulesPrint(h, v)
		return 0, nil
	}
	if opts.Action == "plan" {
		ciPrintWaves(h, waves, opts.JSON)
		return 0, nil
	}
	before := ""
	if opts.Full {
		if !opts.Rerun && ciCurrent(h, root, wf) {
			var v2 string
			if opts.JSON {
				v2 = `{"ok":true,"reused":true}`
			} else {
				v2 = "full CI already passed for this exact tree; reusing its receipt (--rerun to run again)"
			}
			rulesPrint(h, v2)
			return 0, nil
		}
		if err := ciInvalidate(h, root); err != nil {
			return 0, err
		}
		v3, err := ciFingerprint(h, root, wf)
		if err != nil {
			return 0, err
		}
		before = v3
	}
	start := h.Clock.Now()
	var results []CiResult
	if opts.Cached {
		results = ciCached(h, root, all, wf, waves, opts, pool)
	} else {
		results = ciUncached(h, root, all, wf, waves, opts, pool)
	}
	var passed bool
	passed = ciResultsPassed(results, passed)
	if passed && opts.Full {
		if err := ciRecord(h, root, wf, before); err != nil {
			switch failure := err.(type) {
			case UsageError:
				h.Stdio.Eprintln("dmb-gate ci: " + failure.Message)
				passed = false
			}
		}
	}
	ciResults(h, wf.Name, results, float64(h.Clock.Now()-start)/1000000000.0, passed, opts.JSON)
	if passed {
		return 0, nil
	}
	return 1, nil
}

func ciResultsPassed(results []CiResult, passed bool) bool {
	found := false
	for _, result := range results {
		if result.Status != "failed" {
			continue
		}
		passed = false
		found = true
		break

	}
	if !found {
		passed = true
	}
	return passed
}

func ciRun(h *Host, opts CiOptions) (byte, error) {
	root, err := realPath(h, opts.Root)
	if err != nil {
		root = opts.Root
	}
	if opts.Action != "run" {
		v, err := ciWorktree(h, root, opts, nil)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if pin := h.Env.Var(reviewedConfigEnv); pin != nil {
		if opts.Full || opts.BuildWorktree != nil {
			return 0, UsageError{Message: reviewedConfigEnv + " cannot be used with --full or --build-worktree"}
		}
		if !reviewedConfigMatches(h, root, "HEAD", *pin) {
			return 0, UsageError{Message: "config-tamper: " + reviewedConfigEnv + " does not match the .deepmodebot/ci.yml and .deepmodebot/policy.xml transition"}
		}
	}
	var dirs []string
	dirs = append(dirs, root)
	if opts.BuildWorktree != nil {
		other, err := realPath(h, *opts.BuildWorktree)
		if err != nil {
			other = *opts.BuildWorktree
		}
		if root == other {
			h.Stdio.Eprintln("dmb-gate ci: --build-worktree must name a different worktree")
			return 2, nil
		}
		dirs = append(dirs, other)
	}
	for _, dir := range dirs {
		if opts.Full && opts.Rerun {
			if err := ciInvalidate(h, dir); err != nil {
				return 0, err
			}
		}
		if _, err := ciWorkflow(h, dir, true); err != nil {
			return 0, err
		}
	}
	pool, err := ciPoolStart(h, root, opts.BuildWorktree)
	if err != nil {
		return 0, err
	}
	defer func() {
		if pool != nil {
			ciPoolStop(h, *pool)
		}
	}()
	var code byte
	for _, dir2 := range dirs {
		result, err := ciWorktree(h, dir2, opts, pool)
		if err != nil {
			switch failure := err.(type) {
			case UsageError:
				h.Stdio.Eprintln("dmb-gate ci: " + failure.Message)
				result = 1
			}
		}
		if result != 0 {
			code = result
		}
	}
	return code, nil
}

func ciCLI(h *Host, args []string) byte {
	opts, err := ciOptions(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate ci: " + failure.Message + "\n" + ciHelp)
		return 2
	}
	if opts == nil {
		_ = h.Stdio.Write([]byte(ciHelp))
		return 0
	}
	v, err := ciRun(h, *opts)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("dmb-gate ci: " + failure.Message)
			v = 1
		}
	}
	return v
}
