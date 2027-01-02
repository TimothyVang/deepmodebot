package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func schedulerParityArgs(attemptsValue, budget string) []string {
	return []string{"--id", "test-run", "--request", "request.json", "--count", "2", "--interval", "1", "--delay", "0", "--max-attempts", attemptsValue, "--wall-seconds", "120", "--budget", budget, "--min-free-mib", "1"}
}

func Test_ImpactSchedulerParityTests_SchedulerPreparationRejectsOverbookedControlsAndModelCostsWithoutCreatingLeases(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	controls := `{"mode":"controls","limit":3}`
	models := `{"model":["org/one","org/two"],"max_cost":0.1,"max_time":"5m","baseline":"HEAD~1","candidate":"HEAD","pool":"request.json","history":"history.db"}`
	for _, item := range []rt.Tuple2[string, []string]{rt.Tuple2[string, []string]{A: controls, B: schedulerParityArgs("4", "0")}, rt.Tuple2[string, []string]{A: models, B: schedulerParityArgs("720", "71.99")}} {
		if err := h.Fs.WriteText("/repo/request.json", item.A); err != nil {
			t.Fatal(err)
		}
		result := rt.Try(schedulerPrepare(h, root, item.B))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		errValue := result.Err.(UsageError)
		if !strings.Contains(errValue.Message, "reserved") {
			t.Fatal("assert failed: !strings.Contains(errValue.Message, \"reserved\")")
		}
		if wsIsDir(h, "/repo/.scratch/impact/schedules/test-run") {
			t.Fatal("assert failed: wsIsDir(h, \"/repo/.scratch/impact/schedules/test-run\")")
		}
		if fileExists(h, "/repo/history.db") {
			t.Fatal("assert failed: fileExists(h, \"/repo/history.db\")")
		}
	}
}

// The scheduler launches a fresh copy of its own executable for each job.
// Set DMB_SCHEDULER_BIN to the built Blood CLI on a host with Docker and node:24-slim.
func Test_ImpactSchedulerParityTests_LiveDockerSchedulerExecutesTwoRealControlsOnceAndPreservesTheFirstClaim(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	repo, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	root, err := freezeWork(h, repo, "scheduler-parity")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	corpus := "evals/impact/corpus.json"
	v, err := freezeRead(h, nativeJoin(repo, corpus), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, corpus, v); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "request.json", `{"mode":"controls","limit":2}`); err != nil {
		t.Fatal(err)
	}
	// Budget validation precedes image resolution, including on hosts without Docker.
	request, err := impactReadCorpus(h, nativeJoin(root, "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	limits := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "max_attempts", B: cockpitNum(4)}, rt.Tuple2[string, jsonx.Value]{A: "budget", B: cockpitNum(0)}})
	_, attemptsValue, cost, err := schedulerRequest(request, 2, limits)
	if err != nil {
		t.Fatal(err)
	}
	if !(attemptsValue == 4 && cost == "0") {
		t.Fatal("assert failed: !(attemptsValue == 4 && cost == \"0\")")
	}
	found := h.Env.Var("DMB_SCHEDULER_BIN")
	if found == nil {
		return
	}
	prepared, err := schedulerPrepare(h, root, schedulerParityArgs("4", "0"))
	if err != nil {
		t.Fatal(err)
	}
	approval := boardDisplay(prepared, "approve", "")
	if !e2eHex64(approval) {
		t.Fatal("assert failed: !e2eHex64(approval)")
	}
	cmd := sys.NewCommand(*found)
	cmd.Cwd = root
	cmd.Args = []string{"verify-control", "run", "--root", root, "--id", "dispatch", "impact", "--", "scheduler", "run", "--id", "test-run", "--approve", approval}
	output, err := f2pCapture(h, cmd)
	if err != nil {
		t.Fatal(err)
	}
	evidence := nativeJoin(root, ".scratch/evidence/dispatch")
	if !(output.Status.Exited() && output.Status.Number == 0) {
		t.Fatal("assert failed: !(output.Status.Exited() && output.Status.Number == 0)")
	}
	v2, err := h.Fs.ReadText(nativeJoin(evidence, "stderr.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	actual, err := scheduleResult(h, evidence, "stdout.txt")
	if err != nil {
		t.Fatal(err)
	}
	jobs := rulesRows(actual, "completed")
	if len(jobs) != 2 {
		t.Fatal("assert failed: len(jobs) != 2")
	}
	for i := range len(jobs) {
		id := boardDisplay(jobs[i], "id", "")
		if id != "test-run-job-"+strconv.Itoa(i+1) {
			t.Fatal("assert failed: id != \"test-run-job-\" + strconv.Itoa(i + 1)")
		}
		v3, err := impactFrozen(h, root, id)
		if err != nil {
			t.Fatal(err)
		}
		report, err := isumFrozenReport(h, root, v3)
		if err != nil {
			t.Fatal(err)
		}
		arms, ok := report.Get("arms")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		v4, ok2 := arms.Get("candidate")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		v5, ok3 := v4.Get("statuses")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		v6, err := isumCount(v5, "passed")
		if err != nil {
			t.Fatal(err)
		}
		if v6 != 1 {
			t.Fatal("assert failed: v6 != 1")
		}
		v7, ok4 := arms.Get("baseline")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		v8, ok5 := v7.Get("statuses")
		if !ok5 {
			t.Fatal(rt.NotFound{})
		}
		v9, err := isumCount(v8, "failed")
		if err != nil {
			t.Fatal(err)
		}
		if v9 != 1 {
			t.Fatal("assert failed: v9 != 1")
		}
	}
	folder, data, err := impactSchedulePlan(h, root, "test-run")
	if err != nil {
		t.Fatal(err)
	}
	claim := nativeJoin(folder, "claimed.json")
	first, err := h.Fs.ReadText(claim)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := jsonx.Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v3, "snapshot", "") != hex.EncodeToString(rt.SHA256(data)) {
		t.Fatal("assert failed: boardDisplay(v3, \"snapshot\", \"\") != hex.EncodeToString(rt.SHA256(data))")
	}
	result := rt.Try(scheduleLaunch(h, root, []string{"--id", "test-run", "--approve", approval}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "schedule already claimed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"schedule already claimed\")")
	}
	v4, err := h.Fs.ReadText(claim)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != first {
		t.Fatal("assert failed: v4 != first")
	}
	v5, err := impactScheduleControl(h, root, "status", "test-run")
	if err != nil {
		t.Fatal(err)
	}
	v6, err := isumCount(v5, "results")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 2 {
		t.Fatal("assert failed: v6 != 2")
	}
}
