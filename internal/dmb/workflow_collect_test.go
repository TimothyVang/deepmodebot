package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowCollect_WorkflowCollectionRejectsDuplicateChecksAndMissingReviewer(t *testing.T) {
	scenario, err := jsonx.Parse(`{"checks":[{"id":"one"},{"id":"two"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	assessment := WfcAssessment{Reviewer: "reviewer", Checks: rulesRows(scenario, "checks")}
	if !wfcCompleteAssessment(assessment, scenario) {
		t.Fatal("assert failed: !wfcCompleteAssessment(assessment, scenario)")
	}
	assessment.Reviewer = "  "
	if wfcCompleteAssessment(assessment, scenario) {
		t.Fatal("assert failed: wfcCompleteAssessment(assessment, scenario)")
	}
	assessment.Reviewer = "reviewer"
	v, err := jsonx.Parse(`{"id":"one"}`)
	if err != nil {
		t.Fatal(err)
	}
	assessment.Checks[1] = v
	if wfcCompleteAssessment(assessment, scenario) {
		t.Fatal("assert failed: wfcCompleteAssessment(assessment, scenario)")
	}
}

func Test_WorkflowCollect_WorkflowCollectionPreservesAFailedAttemptWithMissingPhaseAndEvidence(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	root := "/repo"
	here := nativeJoin(root, "evals/workflows")
	folder := nativeJoin(root, ".scratch/workflows/example")
	if err := h.Fs.MakeDirAll(nativeJoin(here, "seeds")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(folder); err != nil {
		t.Fatal(err)
	}
	scenario, err := jsonx.Parse(`{"id":"demo","runner":"local","seed":"seed","immutable":["fixed"],"artifacts":["docs/*.md"],"prompts":["one"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(here, "scenarios.json"), "{\"scenarios\":["+scenario.Encode()+"]}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(here, "seeds/seed.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	var files rt.Map[string, string]
	files.Insert("fixed", "hash")
	v2 := wfDigest(scenario)
	v, err := jsonx.Parse("{}")
	if err != nil {
		t.Fatal(err)
	}
	meta := WfcMeta{
		Scenario:       "demo",
		ScenarioDigest: v2,
		SeedDigest:     wfDigest(v),
		SkillDigest:    "skill",
		SkillCommit:    "commit",
		Prompts:        []WfcFile{},
		InitialFiles:   files,
	}
	if err := h.Fs.WriteText(nativeJoin(folder, "run.json"), jsonx.Encode(meta)); err != nil {
		t.Fatal(err)
	}
	passed, result, err := workflowCollect(h, root, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	if passed {
		t.Fatal("assert failed: passed")
	}
	errorsValue := visualStrings(result, "errors")
	if len(errorsValue) != 5 {
		t.Fatal("assert failed: len(errorsValue) != 5")
	}
	if errorsValue[0] != "missing phase 1" {
		t.Fatal("assert failed: errorsValue[0] != \"missing phase 1\"")
	}
	if errorsValue[1] != "protected input changed: fixed" {
		t.Fatal("assert failed: errorsValue[1] != \"protected input changed: fixed\"")
	}
	if errorsValue[2] != "missing artifact: docs/*.md" {
		t.Fatal("assert failed: errorsValue[2] != \"missing artifact: docs/*.md\"")
	}
	if errorsValue[3] != "independent artifact checks not supplied" {
		t.Fatal("assert failed: errorsValue[3] != \"independent artifact checks not supplied\"")
	}
	if errorsValue[4] != "independent assessment not supplied" {
		t.Fatal("assert failed: errorsValue[4] != \"independent assessment not supplied\"")
	}
	if rt.Try2(workflowCollect(h, root, "example", nil)).Err == nil {
		t.Fatal("assert failed: rt.Try2(workflowCollect(h, root, \"example\", nil)).Err == nil")
	}
	v3, err := wfLoad(h, nativeJoin(folder, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(v3) != orderedJSON(result) {
		t.Fatal("assert failed: orderedJSON(v3) != orderedJSON(result)")
	}
}

func Test_WorkflowCollect_WorkflowPhaseCollectionBindsRawOutputToRecordedDigest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	dir := nativeJoin(root, "phase-1")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	output := nativeJoin(dir, "out")
	if err := h.Fs.WriteText(output, "original"); err != nil {
		t.Fatal(err)
	}
	v, err := wfRecord(h, root, output)
	if err != nil {
		t.Fatal(err)
	}
	name, digest, err := wfInventoryRef(v)
	if err != nil {
		t.Fatal(err)
	}
	file := WfcFile{Path: name, Sha256: digest}
	meta := WfcMeta{
		Scenario:       "demo",
		ScenarioDigest: "scenario",
		SeedDigest:     "seed",
		SkillDigest:    "skill",
		SkillCommit:    "commit",
		Prompts:        []WfcFile{file},
		InitialFiles:   rt.Map[string, string]{},
	}
	state := WfcState{Root: root, Folder: dir, Meta: meta}
	phase := WfcPhase{
		Phase:          1,
		ScenarioDigest: "scenario",
		InputSnapshot:  rt.Map[string, string]{},
		Snapshot:       rt.Map[string, string]{},
		Model:          "local",
		Command:        []string{"local"},
		Status:         "completed",
		ExitCode:       new(int32(0)),
		Prompt:         file,
		Stdout:         file,
		Stderr:         file,
	}
	if err := wfcValidatePhase(h, &state, dir, 1, rt.Map[string, string]{}, phase); err != nil {
		t.Fatal(err)
	}
	if !(len(state.Errors) == 0 && len(state.Records) == 3) {
		t.Fatal("assert failed: !(len(state.Errors) == 0 && len(state.Records) == 3)")
	}
	if err := h.Fs.WriteText(output, "changed"); err != nil {
		t.Fatal(err)
	}
	if err := wfcValidatePhase(h, &state, dir, 1, rt.Map[string, string]{}, phase); err != nil {
		t.Fatal(err)
	}
	if !(len(state.Errors) == 3 && state.Errors[0] == "changed/missing stdout in phase 1") {
		t.Fatal("assert failed: !(len(state.Errors) == 3 && state.Errors[0] == \"changed/missing stdout in phase 1\")")
	}
}
