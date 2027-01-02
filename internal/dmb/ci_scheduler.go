package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func ciLinuxMemory(h *Host) *int {
	meminfo, err := h.Fs.ReadText("/proc/meminfo")
	if err != nil {
		return nil
	}
	for _, line := range rt.Lines(meminfo) {
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		parts := rt.Fields(line)
		if len(parts) < 2 {
			return nil
		}
		v, err := rt.ParseCount(parts[1])
		if err != nil {
			return nil
		}
		mb := v / 1024
		for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "memory.max", B: "memory.current"}, rt.Tuple2[string, string]{A: "memory/memory.limit_in_bytes", B: "memory/memory.usage_in_bytes"}} {
			total, err := h.Fs.ReadText("/sys/fs/cgroup/" + item.A)
			if err != nil {
				continue
			}
			current, err := h.Fs.ReadText("/sys/fs/cgroup/" + item.B)
			if err != nil {
				continue
			}
			maxBytes, err := rt.ParseCount(rt.Trim(total))
			if err != nil {
				continue
			}
			bytesValue, err := rt.ParseCount(rt.Trim(current))
			if err != nil {
				continue
			}
			var v2 int
			if maxBytes > bytesValue {
				v2 = (maxBytes - bytesValue) / 1048576
			} else {
				v2 = 0
			}
			mb = min(mb, v2)
		}
		return new(mb)
	}
	return nil
}

func ciAvailableMb(h *Host) *int {
	if sys.Target() == sys.Windows {
		// MEMORYSTATUSEX begins with the two DWORDs length and load.
		status := []int{64, 0, 0, 0, 0, 0, 0, 0}
		if CiMemoryWindows(&status) == 0 {
			return nil
		}
		return new(min(status[2], status[4]) / 1048576)
	}
	if sys.Target() == sys.MacOS {
		host := CiMemoryMach()
		size := []int{0}
		if CiMemoryPage(host, &size) != 0 || size[0] == 0 {
			return nil
		}
		// HOST_VM_INFO64 reports 38 words, free/inactive/speculative at 0/2/23.
		count := []uint32{38}
		info := rt.Filled[uint32](38, 0)
		if CiMemoryStats(host, 4, &info, &count) != 0 || count[0] < 24 {
			return nil
		}
		var free uint32
		if info[0] > info[23] {
			free = info[0] - info[23]
		} else {
			free = 0
		}
		return new((int(free) + int(info[2])) * size[0] / 1048576)
	}
	return ciLinuxMemory(h)
}

type CiAdaptive struct {
	Cap         int
	Limit       int
	Baseline    *float64
	Elapsed     float64
	Completions int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CiAdaptive) SetDefaults() {
	v.Limit = 1
}

func ciObserve(policy *CiAdaptive, seconds float64, saturated bool) {
	if !saturated {
		return
	}
	var v float64
	if seconds < 0.000001 {
		v = 0.000001
	} else {
		v = seconds
	}
	policy.Elapsed += v
	policy.Completions++
	if policy.Completions < policy.Limit {
		return
	}
	rate := float64(policy.Completions) / policy.Elapsed
	if rate < rt.Or(policy.Baseline, 0.0)*0.9 {
		if policy.Limit > 1 {
			policy.Limit--
		}
	} else if policy.Limit < policy.Cap {
		policy.Limit++
	}
	policy.Baseline = new(rate)
	policy.Elapsed = 0.0
	policy.Completions = 0
}

func ciMemoryCap(budget, available *int, perJob, active int) int {
	var configured int
	if budget != nil {
		configured = *budget / perJob
	} else {
		configured = math.MaxInt
	}
	var live int
	if available != nil {
		live = max(1, (*available-*available/4)/perJob+active)
	} else {
		live = 1
	}
	return min(configured, live)
}

func ciCargoJobsFor(available *int, cpus int) int {
	return min(cpus, max(1, rt.Or(available, 0)/12288))
}

// `jobs` as Cargo reads it (a negative number leaves that many processors free), held to `cap`.
func ciCappedJobs(jobs string, cpus, capValue int) int {
	if strings.HasPrefix(jobs, "-") {
		spare, err := rt.ParseCount(jobs[1:len(jobs)])
		if err != nil {
			return capValue
		}
		if spare == 0 {
			return capValue
		}
		var v int
		if spare < cpus {
			v = cpus - spare
		} else {
			v = 1
		}
		return min(capValue, v)
	}
	count, err := rt.ParseCount(jobs)
	if err != nil {
		return capValue
	}
	if count == 0 {
		return capValue
	}
	return min(count, capValue)
}

// An even part of the free cores for the next of `waiting` jobs. Zero when none is free.
func ciCoreShare(total int, reserved, waiting int) int {
	free := total - reserved
	return (free + waiting - 1) / waiting
}

func ciCargoConfig(text string) *string {
	build := false
	for _, line := range rt.Lines(text) {
		raw := rt.Trim(rt.Split(line, "#")[0])
		key := rt.Replace(rt.Replace(rt.Replace(rt.Replace(raw, " ", ""), "\t", ""), "\"", ""), "'", "")
		if strings.HasPrefix(key, "[") {
			build = key == "[build]"
			continue
		}
		inline := strings.HasPrefix(key, "build={jobs=") || strings.HasPrefix(key, "build={") && strings.Contains(key, ",jobs=")
		if build && strings.HasPrefix(key, "jobs=") || strings.HasPrefix(key, "build.jobs=") || inline {
			at, ok := rt.Find(key, "jobs=")
			if !ok {
				continue
			}
			value := key[at+5 : len(key)]
			return new(rt.Split(rt.Split(value, ",")[0], "}")[0])
		}
	}
	return nil
}

func ciCargoSetting(h *Host, root string) *string {
	if found := h.Env.Var("CARGO_BUILD_JOBS"); found != nil {
		return new(*found)
	}
	for _, file := range []string{".cargo/config.toml", ".cargo/config"} {
		config, err := h.Fs.ReadText(nativeJoin(root, file))
		if err != nil {
			continue
		}
		if found2 := ciCargoConfig(config); found2 != nil {
			return new(*found2)
		}
	}
	return nil
}

// `share` is the job's part of the held cores, or `std.u64.MAX` when no cores are held.
func ciCargoJobs(h *Host, root string, cpus, share int) *int {
	found := ciCargoSetting(h, root)
	if found == nil {
		return new(ciCargoJobsFor(ciAvailableMb(h), min(cpus, share)))
	}
	jobs := *found
	if share == math.MaxInt {
		return nil
	}
	return new(ciCappedJobs(jobs, cpus, share))
}

// The variables of a held load for one job, with its thread pools cut to the job's share of cores.
func ciLoadEnv(load []string, share int) []string {
	var out []string
	for _, pair := range load {
		name := rt.Split(pair, "=")[0]
		if name == "CARGO_BUILD_JOBS" {
			continue
		}
		if share != math.MaxInt && ciIn([]string{"RUST_TEST_THREADS", "RAYON_NUM_THREADS"}, name) {
			out = append(out, name+"="+strconv.Itoa(share))
		} else {
			out = append(out, pair)
		}
	}
	return out
}

type CiShellStep struct {
	Step  CiStep
	Cmd   sys.Command
	Error *string
}

const ciMinuteNs int = 60000000000

type CiWork struct {
	Root           string
	ID             string
	Hash           *string
	TimeoutMinutes *int
	Steps          []CiShellStep
}

func ciJobEnv(inherited []string, folders *string, directSlop bool) []string {
	env := []string{"MIMALLOC_EAGER_COMMIT=0"}
	for _, pair := range inherited {
		key := childKey(rt.Split(pair, "=")[0])
		replaced := key == childKey("MIMALLOC_EAGER_COMMIT") || folders != nil && key == childKey("PATH") ||
			!directSlop && key == childKey(reviewedConfigEnv)
		if !replaced && !ciSessionEnv(key) {
			env = append(env, pair)
		}
	}
	if folders != nil {
		env = append(env, "PATH="+*folders)
	}
	return env
}

// Environment access stays on the dispatch thread. Workers own their commands.
func ciPrepare(h *Host, root, id string, job CiJob, hash *string, pool *CiPool, cpus int, load []string, share int) CiWork {
	work := CiWork{Root: root, ID: id, Hash: hash, TimeoutMinutes: job.TimeoutMinutes}
	jobs := ciCargoJobs(h, root, cpus, share)
	folders := ciProgramFolders(h)
	for _, step := range job.Steps {
		cmd := boardShell(h, root, step.Run)
		found := cmd.Env
		if found == nil {
			found = new([]string{})
		}
		env := ciJobEnv(*found, folders, ciLocalSlop(step.Run))
		if jobs != nil {
			env = append(env, "CARGO_BUILD_JOBS="+strconv.Itoa(*jobs))
		}
		env = append(env, rt.Clone(ciLoadEnv(load, share))...)
		cmd.Env = new(env)
		var errorValue *string
		if pool != nil {
			if err := ciPoolConfigure(h, *pool, root, &cmd); err != nil {
				switch failure := err.(type) {
				case UsageError:
					errorValue = new(failure.Message)
				}
			}
		}
		work.Steps = append(work.Steps, CiShellStep{Step: step, Cmd: cmd, Error: errorValue})
	}
	return work
}

func ciDeadline(start int, minutes *int) int {
	if minutes == nil {
		return math.MaxInt
	}
	return start + min(math.MaxInt-start, *minutes*ciMinuteNs)
}

func ciTimedShell(h *Host, cmd sys.Command, deadline int) (bool, string) {
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return false, "spawn failed: " + gateMapError(failure.Kind)
	}
	stdout := []byte(nil)
	stderr := []byte(nil)
	pump := rt.TryUnit(routePump(h, child, "", deadline, &stdout, &stderr, false, math.MaxInt))
	var join string
	if len(stdout) == 0 || len(stderr) == 0 {
		join = ""
	} else {
		join = "\n"
	}
	output := rt.Lossy(stdout) + join + rt.Lossy(stderr)
	if pump.Err != nil {
		errValue := pump.Err.(sys.IoError)
		child.Abort()
		return false, gateMapError(errValue.Kind) + "\n" + output
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return false, gateMapError(failure.Kind) + "\n" + output
	}
	return status == sys.ExitCode(0), output
}

func ciRunShell(h *Host, shell CiShellStep, deadline int) (bool, string) {
	if shell.Error != nil {
		return false, *shell.Error
	}
	if h.Clock.Now() >= deadline {
		return false, ""
	}
	if deadline != math.MaxInt {
		return ciTimedShell(h, shell.Cmd, deadline)
	}
	out, err := h.Process.Run(shell.Cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			out = failure.Output
		case sys.IoError:
			return false, "spawn failed: " + gateMapError(failure.Kind)
		}
	}
	var join string
	if out.Stdout == "" || out.Stderr == "" {
		join = ""
	} else {
		join = "\n"
	}
	return out.Status == sys.ExitCode(0), out.Stdout + join + out.Stderr
}

func ciExecute(h *Host, work CiWork) CiResult {
	start := h.Clock.Now()
	deadline := ciDeadline(start, work.TimeoutMinutes)
	for _, shell := range work.Steps {
		ok, output := ciRunShell(h, shell, deadline)
		var failure *string
		if h.Clock.Now() >= deadline {
			failure = new("job timed out after " + strconv.Itoa(rt.Or(work.TimeoutMinutes, 0)) + " minute(s)")
		} else if ok && !shell.Step.AllowZeroTests {
			failure = ciCountFailure(shell.Step.Run, output)
		} else {
			failure = nil
		}
		if failure != nil || !ok && !shell.Step.ContinueOnError {
			report := ciFailureReport(h, work.Root, work.ID, output)
			var tail string
			if failure != nil {
				tail = *failure + "\n" + report
			} else {
				tail = report
			}
			return CiResult{ID: work.ID, Status: "failed", Tail: tail, Seconds: float64(h.Clock.Now()-start) / 1000000000.0}
		}
	}
	return CiResult{ID: work.ID, Status: "passed", Hash: work.Hash, Seconds: float64(h.Clock.Now()-start) / 1000000000.0}
}

func ciWorker(h *Host, commands *rt.Channel[CiWork], results *rt.Channel[CiResult]) int {
	n := 0
	for {
		work, err := commands.Recv()
		if err != nil {
			break
		}
		result := ciExecute(h, work)
		results.Send(result)
		n++
	}
	return n
}

func ciSettled(id string, job CiJob, hashes, cache rt.Map[string, string], done rt.Map[string, CiResult]) *CiResult {
	allCached := true
	for _, dep := range job.Needs {
		found := done.Lookup(dep)
		if found == nil {
			return nil
		}
		result := *found
		if result.Status == "passed" {
			allCached = false
		} else if result.Status != "cached" {
			return new(CiResult{ID: id, Status: "skipped", Tail: "prerequisite did not pass"})
		}
	}
	hash, ok := hashes.Get(id)
	if !ok {
		return nil
	}
	ok3 := !allCached
	if !ok3 {
		v, ok2 := cache.Get(id)
		if !ok2 {
			return nil
		}
		ok3 = v != hash
	}
	if ok3 {
		return nil
	}
	return new(CiResult{ID: id, Status: "cached", Hash: new(hash)})
}

func ciAliases(ids []string, hashes rt.Map[string, string]) rt.Map[string, string] {
	var leaders rt.Map[string, string]
	var aliases rt.Map[string, string]
	for _, id := range ids {
		key, ok := hashes.Get(id)
		if !ok {
			continue
		}
		v, v2 := leaders.Get(key)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			aliases.Insert(id, result.Value)
		} else {
			leaders.Insert(key, id)
		}
	}
	return aliases
}

func ciLeaderPending(aliases rt.Map[string, string], done rt.Map[string, CiResult], id string) bool {
	leader, ok := aliases.Get(id)
	if !ok {
		return false
	}
	return !done.Has(leader)
}

func ciFinished(id string, job CiJob, hashes rt.Map[string, string], cache, aliases rt.Map[string, string], done rt.Map[string, CiResult]) *CiResult {
	leader, ok := aliases.Get(id)
	if !ok {
		return ciSettled(id, job, hashes, cache, done)
	}
	result, ok2 := done.Get(leader)
	if !ok2 {
		return nil
	}
	result.ID = id
	result.Seconds = 0.0
	result.Tail = "same test as " + leader + ": " + result.Tail
	return new(result)
}

func ciReady(wf CiWorkflow, ids []string, pending rt.Set[string], done rt.Map[string, CiResult], aliases rt.Map[string, string]) []string {
	var ready []string
	for _, id := range ids {
		if !pending.Has(id) || ciLeaderPending(aliases, done, id) {
			continue
		}
		found := wf.Jobs.Lookup(id)
		if found == nil {
			continue
		}
		job := *found
		var waiting bool
		found2 := false
		for _, dep := range job.Needs {
			if !done.Has(dep) {
				waiting = true
				found2 = true
				break
			}
		}
		if !found2 {
			waiting = false
		}
		if !waiting {
			ready = append(ready, id)
		}
	}
	return ready
}

func ciFailPending(ids []string, pending rt.Set[string], done *rt.Map[string, CiResult]) {
	for _, id := range ids {
		if pending.Has(id) {
			done.Insert(id, CiResult{ID: id, Status: "failed", Tail: "insufficient available memory for job reservation"})
		}
	}
}

func ciSubmit(h *Host, work CiWork, capValue int, commands *rt.Channel[CiWork], results *rt.Channel[CiResult]) {
	if capValue == 1 {
		result := ciExecute(h, work)
		results.Send(result)
	} else {
		commands.Send(work)
	}
}

func ciTakeQueue(wf CiWorkflow, ids []string, hashes rt.Map[string, string], cache, aliases rt.Map[string, string], pending *rt.Set[string], done *rt.Map[string, CiResult]) []string {
	var queue []string
	for _, id := range ciReady(wf, ids, *pending, *done, aliases) {
		found := wf.Jobs.Lookup(id)
		if found == nil {
			continue
		}
		job := *found
		if found2 := ciFinished(id, job, hashes, cache, aliases, *done); found2 != nil {
			pending.Remove(id)
			done.Insert(id, *found2)
		} else {
			queue = append(queue, id)
		}
	}
	return queue
}

func ciReserve(id string, cores, left int, reserved *int, shares *rt.Map[string, int]) int {
	if cores == math.MaxInt {
		return cores
	}
	share := ciCoreShare(cores, *reserved, left)
	if share > 0 {
		*reserved += share
		shares.Insert(id, share)
	}
	return share
}

func ciInOrder(ids []string, done rt.Map[string, CiResult]) []CiResult {
	var ordered []CiResult
	for _, id := range ids {
		v, ok := done.Get(id)
		if !ok {
			v = CiResult{ID: id, Status: "failed", Tail: "worker thread panicked"}
		}
		ordered = append(ordered, v)
	}
	return ordered
}

func ciSchedule(h *Host, root string, wf CiWorkflow, hashes, cache rt.Map[string, string], opts CiOptions, pool *CiPool, cpus, capValue int, commands *rt.Channel[CiWork], results *rt.Channel[CiResult]) []CiResult {
	ids := slices.Clone(wf.Jobs.Keys())
	rt.Sort(ids)
	aliases := ciAliases(ids, hashes)
	var pending rt.Set[string]
	for _, id := range ids {
		pending.Insert(id)
	}
	var done rt.Map[string, CiResult]
	policy := CiAdaptive{Cap: capValue, Limit: min(2, capValue)}
	active := 0
	cores := loadCores(opts.Load)
	var shares rt.Map[string, int]
	reserved := 0
	last := h.Clock.Now()
	for !(pending.Len() == 0) || active > 0 {
		limit := min(policy.Limit, ciMemoryCap(opts.MemoryMb, ciAvailableMb(h), opts.JobMemoryMb, active))
		queue := ciTakeQueue(wf, ids, hashes, cache, aliases, &pending, &done)
		v2 := len(queue)
		var v int
		if active < limit {
			v = limit - active
		} else {
			v = 0
		}
		count := min(v2, v)
		for index := range count {
			id2 := queue[index]
			found := wf.Jobs.Lookup(id2)
			if found == nil {
				continue
			}
			job := *found
			share := ciReserve(id2, cores, count-index, &reserved, &shares)
			if share == 0 {
				limit = active
				break
			}
			pending.Remove(id2)
			active++
			var hash *string
			hash = ciKnownHash(hashes, id2, hash)
			work := ciPrepare(h, root, id2, job, hash, pool, cpus, opts.Load, share)
			ciSubmit(h, work, capValue, commands, results)
		}
		ready := !(len(ciReady(wf, ids, pending, done, aliases)) == 0)
		if active == 0 && (limit == 0 || !ready) {
			ciFailPending(ids, pending, &done)
			break
		}
		if active < limit && ready {
			continue
		}
		result, err := results.Recv()
		if err != nil {
			break
		}
		now := h.Clock.Now()
		ciObserve(&policy, float64(now-last)/1000000000.0, active >= policy.Limit && !(pending.Len() == 0))
		last = now
		active--
		v3, _ := shares.Get(result.ID)
		reserved -= v3
		done.Insert(result.ID, result)
	}
	return ciInOrder(ids, done)
}

func ciKnownHash(hashes rt.Map[string, string], id2 string, hash *string) *string {
	v3, v4 := hashes.Get(id2)
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		hash = new(result.Value)
	} else {
		hash = nil
	}
	return hash
}

func ciDispatch(h *Host, root string, wf CiWorkflow, hashes, cache rt.Map[string, string], opts CiOptions, pool *CiPool) []CiResult {
	cpus := h.Tasks.Width()
	capValue := max(1, min(cpus, min(opts.Parallelism, wf.Jobs.Len())))
	commands := rt.NewChannel[CiWork](0)
	results := rt.NewChannel[CiResult](0)
	var output []CiResult
	if capValue == 1 {
		output = ciSchedule(h, root, wf, hashes, cache, opts, pool, cpus, capValue, commands, results)
	} else {
		workers := rt.Fork(func() []int {
			return rt.ForN(h.Tasks, capValue, capValue, func(_ int) int { return ciWorker(h, commands, results) })
		})
		rows := ciSchedule(h, root, wf, hashes, cache, opts, pool, cpus, capValue, commands, results)
		commands.Close()
		workers.Join()
		output = rows
	}
	commands.Release()
	results.Release()
	return output
}
