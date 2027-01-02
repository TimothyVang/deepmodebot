package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactEvalSandboxTests_ImpactEvalSandboxAcceptsARepairAndRejectsAnAlreadyGreenOriginal(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	if rt.Or(h.Env.Var("DMB_IMPACT_DOCKER"), "") != "1" {
		return
	}
	repo, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := impactReadCorpus(h, nativeJoin(repo, "evals/impact/corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	task, ok := v.At(0)
	if !ok {
		t.Fatal(UsageError{Message: "missing task"})
	}
	id := boardDisplay(task, "id", "")
	v2, err := outcomeLocalImage(h, repo, []string{"node:24-slim"})
	if err != nil {
		t.Fatal(err)
	}
	image := rt.Trim(v2)
	v3, err := installNonce(h)
	if err != nil {
		t.Fatal(err)
	}
	root, err := workflowInside(h, repo, ".scratch/impact-eval-"+v3)
	if err != nil {
		t.Fatal(err)
	}
	folder := nativeJoin(root, ".scratch/trial")
	if err := h.Fs.MakeDirAll(folder); err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	frozen := ImpactFrozen{
		Relative: ".scratch/trial",
		Folder:   folder,
		Plan:     jsonx.Value{},
		Digest:   "test",
		Cases:    cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: id, B: cockpitStr(task.Encode())}}),
	}
	evidence, err := impactPreflight(h, root, frozen, image)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := impactReadObject(h, boardDisplay(evidence, "evidence", ""), "summary.json")
	if err != nil {
		t.Fatal(err)
	}
	found := v4
	if found == nil {
		found = new(jsonx.Value{})
	}
	var summary jsonx.Value = *found
	v5, _ := summary.Get("tasks")
	v6, _ := v5.Get(id)
	if boardDisplay(v6, "status", "") != "passed" {
		t.Fatal("assert failed: boardDisplay(v6, \"status\", \"\") != \"passed\"")
	}
	v7, err := isumNumber(summary, "wall_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if !(v7 >= 0.0) {
		t.Fatal("assert failed: !(v7 >= 0.0)")
	}
	v8, _ := task.Get("reference")
	green := tourPut(task, "files", v8)
	frozen.Cases = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: id, B: cockpitStr(green.Encode())}})
	result := rt.Try(impactPreflight(h, root, frozen, image))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok5 := result.Err.(UsageError)
	if !ok5 {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !strings.Contains(failure.Message, "preflight failed") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"preflight failed\")")
	}
}
