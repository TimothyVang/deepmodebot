package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowCapture_WorkflowCaptureVerifiesPreparedRequestsAndInputBytesBeforeStarting(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	here := nativeJoin(root, "evals/workflows")
	rel := ".scratch/workflows/demo"
	folder := nativeJoin(root, rel)
	project := nativeJoin(folder, "project")
	if err := h.Fs.MakeDirAll(project); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(here); err != nil {
		t.Fatal(err)
	}
	scenario, err := jsonx.Parse(`{"id":"demo","runner":"local","prompts":["work"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := wfWriteRecord(h, nativeJoin(here, "scenarios.json"), cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "scenarios", B: tourRows([]jsonx.Value{scenario})}})); err != nil {
		t.Fatal(err)
	}
	prompts, _, err := wfPreparePrompts(h, folder, rel, scenario, "demo")
	if err != nil {
		t.Fatal(err)
	}
	empty := wfSnapshotJSON(rt.Map[string, string]{})
	meta := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "scenario", B: cockpitStr("demo")}, rt.Tuple2[string, jsonx.Value]{A: "scenario_digest", B: cockpitStr(wfDigest(scenario))}, rt.Tuple2[string, jsonx.Value]{A: "skill_digest", B: cockpitStr(wfDigest(empty))}, rt.Tuple2[string, jsonx.Value]{A: "prompts", B: prompts}, rt.Tuple2[string, jsonx.Value]{A: "initial_files", B: empty}})
	if err := wfWriteRecord(h, nativeJoin(folder, "run.json"), meta); err != nil {
		t.Fatal(err)
	}
	spec := WfPhaseRequest{ID: "demo", Model: "example", Argv: []string{"run", "example"}, Phase: 1, Timeout: 1200}
	v, err := wfCheckedInputs(h, root, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Request) == 0 {
		t.Fatal("assert failed: (len(v.Request) == 0)")
	}
	if err := h.Fs.WriteText(nativeJoin(project, "extra"), "changed"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(wfCheckedInputs(h, root, spec))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "candidate input changed since prepare or preceding phase capture") {
		t.Fatal("assert failed: !(ok && failure.Message == \"candidate input changed since prepare or preceding phase capture\")")
	}
}
