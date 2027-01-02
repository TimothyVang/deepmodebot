package dmb

import (
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_CiScheduler_CIProbesTheHostSMemory(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	if ciAvailableMb(h) == nil {
		t.Fatal("assert failed: ciAvailableMb(h) == nil")
	}
}

func Test_CiScheduler_CIMemoryReservesAQuarterRespectsBothCgroupsAndRefusesUndersizedBudgets(t *testing.T) {
	if ciMemoryCap(new(2048), new(4096), 512, 0) != 4 {
		t.Fatal("assert failed: ciMemoryCap(new(2048), new(4096), 512, 0) != 4")
	}
	if ciMemoryCap(nil, new(256), 512, 0) != 1 {
		t.Fatal("assert failed: ciMemoryCap(nil, new(256), 512, 0) != 1")
	}
	if ciMemoryCap(nil, new(256), 512, 1) != 1 {
		t.Fatal("assert failed: ciMemoryCap(nil, new(256), 512, 1) != 1")
	}
	if ciMemoryCap(new(256), new(8192), 512, 0) != 0 {
		t.Fatal("assert failed: ciMemoryCap(new(256), new(8192), 512, 0) != 0")
	}
	if ciMemoryCap(nil, nil, 512, 0) != 1 {
		t.Fatal("assert failed: ciMemoryCap(nil, nil, 512, 0) != 1")
	}
	if ciMemoryCap(nil, new(4096), 512, 2) != 8 {
		t.Fatal("assert failed: ciMemoryCap(nil, new(4096), 512, 2) != 8")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/proc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/sys/fs/cgroup/memory"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/proc/meminfo", "MemTotal: 3000 kB\nMemAvailable: 2048 kB\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/sys/fs/cgroup/memory.max", "max\n"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(ciLinuxMemory(h), new(2)) {
		t.Fatal("assert failed: !rt.Equal(ciLinuxMemory(h), new(2))")
	}
	if err := h.Fs.WriteText("/sys/fs/cgroup/memory.max", "3145728\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/sys/fs/cgroup/memory.current", "2097152\n"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(ciLinuxMemory(h), new(1)) {
		t.Fatal("assert failed: !rt.Equal(ciLinuxMemory(h), new(1))")
	}
	if err := h.Fs.WriteText("/sys/fs/cgroup/memory/memory.limit_in_bytes", "1"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/sys/fs/cgroup/memory/memory.usage_in_bytes", "2"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(ciLinuxMemory(h), new(0)) {
		t.Fatal("assert failed: !rt.Equal(ciLinuxMemory(h), new(0))")
	}
}

func Test_CiScheduler_CIAdjustsTheLimitOnlyAtSaturatedCompletionWindows(t *testing.T) {
	policy := CiAdaptive{Cap: 4, Limit: 1}
	ciObserve(&policy, 4.0, false)
	if policy.Limit != 1 {
		t.Fatal("assert failed: policy.Limit != 1")
	}
	ciObserve(&policy, 1.0, true)
	if policy.Limit != 2 {
		t.Fatal("assert failed: policy.Limit != 2")
	}
	ciObserve(&policy, 0.4, true)
	ciObserve(&policy, 0.4, true)
	if policy.Limit != 3 {
		t.Fatal("assert failed: policy.Limit != 3")
	}
	for range 3 {
		ciObserve(&policy, 2.0, true)
	}
	if policy.Limit != 2 {
		t.Fatal("assert failed: policy.Limit != 2")
	}
	for range 20 {
		ciObserve(&policy, 0.01, true)
	}
	if policy.Limit != 4 {
		t.Fatal("assert failed: policy.Limit != 4")
	}
}

func Test_CiScheduler_CICargoJobsYieldToProjectSettingsAndRespectAvailableMemory(t *testing.T) {
	if ciCargoJobsFor(new(900), 32) != 1 {
		t.Fatal("assert failed: ciCargoJobsFor(new(900), 32) != 1")
	}
	if ciCargoJobsFor(new(20480), 32) != 1 {
		t.Fatal("assert failed: ciCargoJobsFor(new(20480), 32) != 1")
	}
	if ciCargoJobsFor(new(49152), 32) != 4 {
		t.Fatal("assert failed: ciCargoJobsFor(new(49152), 32) != 4")
	}
	if ciCargoJobsFor(new(524288), 8) != 8 {
		t.Fatal("assert failed: ciCargoJobsFor(new(524288), 8) != 8")
	}
	if ciCargoJobsFor(nil, 32) != 1 {
		t.Fatal("assert failed: ciCargoJobsFor(nil, 32) != 1")
	}
	if !rt.Equal(ciCargoConfig("[build]\njobs = 3\n"), new("3")) {
		t.Fatal("assert failed: !rt.Equal(ciCargoConfig(\"[build]\\njobs = 3\\n\"), new(\"3\"))")
	}
	if !rt.Equal(ciCargoConfig("build.jobs = \"default\""), new("default")) {
		t.Fatal("assert failed: !rt.Equal(ciCargoConfig(\"build.jobs = \\\"default\\\"\"), new(\"default\"))")
	}
	if !rt.Equal(ciCargoConfig("build = { jobs = 2 }"), new("2")) {
		t.Fatal("assert failed: !rt.Equal(ciCargoConfig(\"build = { jobs = 2 }\"), new(\"2\"))")
	}
	if !rt.Equal(ciCargoConfig("build = { target = \"x\", jobs = -2 }"), new("-2")) {
		t.Fatal("assert failed: !rt.Equal(ciCargoConfig(\"build = { target = \\\"x\\\", jobs = -2 }\"), new(\"-2\"))")
	}
	if ciCargoConfig("[env]\njobs = 4\n[build]\n# jobs = 1") != nil {
		t.Fatal("assert failed: ciCargoConfig(\"[env]\\njobs = 4\\n[build]\\n# jobs = 1\") != nil")
	}
}

func Test_CiScheduler_CIJobsThatRunTogetherDivideTheHeldCores(t *testing.T) {
	reserved := 0
	var shares []int
	for _, waiting := range []int{3, 2, 1} {
		share := ciCoreShare(8, reserved, waiting)
		reserved += share
		shares = append(shares, share)
	}
	if !(rt.Equal(shares, []int{3, 3, 2}) && ciCoreShare(8, reserved, 1) == 0) {
		t.Fatal("assert failed: !(rt.Equal(shares, []int{3, 3, 2}) && ciCoreShare(8, reserved, 1) == 0)")
	}
	if !(ciCappedJobs("6", 16, 4) == 4 && ciCappedJobs("2", 16, 4) == 2) {
		t.Fatal("assert failed: !(ciCappedJobs(\"6\", 16, 4) == 4 && ciCappedJobs(\"2\", 16, 4) == 2)")
	}
	if !(ciCappedJobs("-14", 16, 4) == 2 && ciCappedJobs("-20", 16, 4) == 1) {
		t.Fatal("assert failed: !(ciCappedJobs(\"-14\", 16, 4) == 2 && ciCappedJobs(\"-20\", 16, 4) == 1)")
	}
	if !(ciCappedJobs("default", 16, 4) == 4 && ciCappedJobs("0", 16, 4) == 4) {
		t.Fatal("assert failed: !(ciCappedJobs(\"default\", 16, 4) == 4 && ciCappedJobs(\"0\", 16, 4) == 4)")
	}
	load := []string{"CARGO_BUILD_JOBS=8", "RUST_TEST_THREADS=8", "RAYON_NUM_THREADS=8", "DMB_OTHER=8"}
	if !rt.Equal(ciLoadEnv(load, 2), []string{"RUST_TEST_THREADS=2", "RAYON_NUM_THREADS=2", "DMB_OTHER=8"}) {
		t.Fatal("assert failed: !rt.Equal(ciLoadEnv(load, 2), []string{\"RUST_TEST_THREADS=2\", \"RAYON_NUM_THREADS=2\", \"DMB_OTHER=8\"})")
	}
	if !rt.Equal(ciLoadEnv(load, math.MaxInt), []string{"RUST_TEST_THREADS=8", "RAYON_NUM_THREADS=8", "DMB_OTHER=8"}) {
		t.Fatal("assert failed: !rt.Equal(ciLoadEnv(load, math.MaxInt), []string{\"RUST_TEST_THREADS=8\", \"RAYON_NUM_THREADS=8\", \"DMB_OTHER=8\"})")
	}
}

func Test_CiScheduler_CIFinishesEveryJobWhenFewerCoresAreHeldThanJobsAreReady(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Tasks = rt.PoolTasks()
	var jobs rt.Map[string, CiJob]
	for _, id := range []string{"a", "b", "c", "d"} {
		jobs.Insert(id, CiJob{})
	}
	opts := CiOptions{Jobs: rt.Set[string]{}, Parallelism: 4, JobMemoryMb: 1, Load: []string{"CARGO_BUILD_JOBS=1"}, Root: ".", Action: "run"}
	results := ciDispatch(h, "/", CiWorkflow{Jobs: jobs}, rt.Map[string, string]{}, rt.Map[string, string]{}, opts, nil)
	if len(results) != 4 {
		t.Fatal("assert failed: len(results) != 4")
	}
	for _, result := range results {
		if result.Status != "passed" {
			t.Fatal("assert failed: result.Status != \"passed\"")
		}
	}
}

func Test_CiScheduler_CICachesOnlyAfterCachedDependenciesAndRefusesPendingWorkWhenMemoryIsLow(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Clock = sys.FixedClock()
	h.Tasks = rt.Tasks(1)
	var jobs rt.Map[string, CiJob]
	jobs.Insert("last", CiJob{Needs: []string{"first"}})
	jobs.Insert("first", CiJob{})
	wf := CiWorkflow{Jobs: jobs}
	var hashes rt.Map[string, string]
	hashes.Insert("first", "one")
	hashes.Insert("last", "two")
	cache := rt.Clone(hashes)
	opts := CiOptions{Jobs: rt.Set[string]{}, Parallelism: 1, Root: ".", Action: "run", JobMemoryMb: 512}
	cached := ciDispatch(h, "/", wf, hashes, cache, opts, nil)
	if len(cached) != 2 {
		t.Fatal("assert failed: len(cached) != 2")
	}
	if !(cached[0].ID == "first" && cached[0].Status == "cached") {
		t.Fatal("assert failed: !(cached[0].ID == \"first\" && cached[0].Status == \"cached\")")
	}
	if !(cached[1].ID == "last" && cached[1].Status == "cached") {
		t.Fatal("assert failed: !(cached[1].ID == \"last\" && cached[1].Status == \"cached\")")
	}
	cache.Insert("first", "outdated")
	fresh := ciDispatch(h, "/", wf, hashes, cache, opts, nil)
	if !(fresh[0].Status == "passed" && fresh[1].Status == "passed") {
		t.Fatal("assert failed: !(fresh[0].Status == \"passed\" && fresh[1].Status == \"passed\")")
	}
	opts.MemoryMb = new(1)
	refused := ciDispatch(h, "/", wf, hashes, cache, opts, nil)
	if !(refused[0].Status == "failed" && refused[1].Status == "failed") {
		t.Fatal("assert failed: !(refused[0].Status == \"failed\" && refused[1].Status == \"failed\")")
	}
	var done rt.Map[string, CiResult]
	done.Insert("first", refused[0])
	v, ok := wf.Jobs.GetClone("last")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	found := ciSettled("last", v, hashes, cache, done)
	if found == nil {
		t.Fatal(rt.NotFound{})
	}
	skipped := *found
	if skipped.Status != "skipped" {
		t.Fatal("assert failed: skipped.Status != \"skipped\"")
	}
}

func Test_CiScheduler_CIPoolDrainsIndependentJobsBeforeTheirDependent(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Tasks = rt.PoolTasks()
	var jobs rt.Map[string, CiJob]
	jobs.Insert("a", CiJob{})
	jobs.Insert("b", CiJob{})
	jobs.Insert("c", CiJob{})
	jobs.Insert("d", CiJob{Needs: []string{"a", "b", "c"}})
	opts := CiOptions{Jobs: rt.Set[string]{}, Parallelism: 3, JobMemoryMb: 1, Root: ".", Action: "run"}
	results := ciDispatch(h, "/", CiWorkflow{Jobs: jobs}, rt.Map[string, string]{}, rt.Map[string, string]{}, opts, nil)
	if !(len(results) == 4 && results[3].ID == "d") {
		t.Fatal("assert failed: !(len(results) == 4 && results[3].ID == \"d\")")
	}
	for _, result := range results {
		if result.Status != "passed" {
			t.Fatal("assert failed: result.Status != \"passed\"")
		}
	}
}
