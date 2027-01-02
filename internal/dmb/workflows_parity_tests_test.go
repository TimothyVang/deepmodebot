package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// These fixtures exercise the evidence protocol. They never count as agent runs.
const wftRun string = ".scratch/workflows/synthetic"

func wftWrite(h *Host, root string, name, text string) error {
	path, err := workflowInside(h, root, name)
	if err != nil {
		return err
	}
	v, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		v = root
	}
	if err := h.Fs.MakeDirAll(v); err != nil {
		return err
	}
	if err := h.Fs.WriteText(path, text); err != nil {
		return err
	}
	return nil
}

func wftInventory(h *Host, repo, root string) error {
	here := nativeJoin(root, "evals/workflows")
	source := nativeJoin(repo, "evals/workflows")
	for _, name := range []string{"matrix.json", "scenarios.json"} {
		v, err := h.Fs.ReadText(nativeJoin(source, name))
		if err != nil {
			return UsageError{Message: "invalid " + name}
		}
		if err := wftWrite(h, here, name, v); err != nil {
			return err
		}
	}
	for _, name2 := range []string{"sources", "seeds"} {
		if _, err := wfSnapshot(h, nativeJoin(source, name2), new(nativeJoin(here, name2))); err != nil {
			return err
		}
	}
	v, err := wfLoad(h, nativeJoin(here, "matrix.json"))
	if err != nil {
		return err
	}
	for _, row := range rulesRows(v, "entries") {
		for _, route := range cockpitStrings(row, "routes") {
			if err := wftWrite(h, root, route, "Local route fixture\n"); err != nil {
				return err
			}
		}
	}
	v2, err := wfLoad(h, nativeJoin(here, "scenarios.json"))
	if err != nil {
		return err
	}
	for _, item := range rulesRows(v2, "scenarios") {
		if boardDisplay(item, "runner", "") == "outcome" {
			if err := wftWrite(h, root, boardDisplay(item, "manifest", ""), "Organic request\n"); err != nil {
				return err
			}
		}
	}
	return nil
}

func wftRoot(h *Host) (_ string, err error) {
	repo, err := localRepoRoot(h, "")
	if err != nil {
		return "", err
	}
	nonce, err := h.Random.Bytes(12)
	if err != nil {
		return "", UsageError{Message: "missing workflow fixture nonce"}
	}
	root, err := workflowInside(h, repo, ".scratch/workflow-tests-"+hex.EncodeToString(nonce))
	if err != nil {
		return "", err
	}
	if err := h.Fs.MakeDirAll(nativeJoin(repo, ".scratch")); err != nil {
		return "", err
	}
	if err := h.Fs.CreateDir(root); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.RemoveTree(root)
		}
	}()
	if err := wftInventory(h, repo, root); err != nil {
		return "", err
	}
	return root, nil
}

func wftPrepare(h *Host, root, id string) (string, error) {
	here := nativeJoin(root, "evals/workflows")
	v, err := wfSuite(h, here)
	if err != nil {
		return "", err
	}
	scenario, ok := v.Get(id)
	if !ok {
		return "", UsageError{Message: "missing scenario " + id}
	}
	seed, err := wfLoad(h, nativeJoin(here, "seeds/"+boardDisplay(scenario, "seed", "")+".json"))
	if err != nil {
		return "", err
	}
	folder, err := workflowInside(h, root, wftRun)
	if err != nil {
		return "", err
	}
	project, err := workflowInside(h, folder, "project")
	if err != nil {
		return "", err
	}
	if err := f2pMkdir(h, project); err != nil {
		return "", err
	}
	hashes, err := wfPrepareSeed(h, project, seed)
	if err != nil {
		return "", err
	}
	prompts, _, err := wfPreparePrompts(h, folder, wftRun, scenario, "synthetic")
	if err != nil {
		return "", err
	}
	meta := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "scenario", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "scenario_digest", B: cockpitStr(wfDigest(scenario))}, rt.Tuple2[string, jsonx.Value]{A: "seed_digest", B: cockpitStr(wfDigest(seed))}, rt.Tuple2[string, jsonx.Value]{A: "skill_commit", B: cockpitStr(strings.Repeat("1", 40))}, rt.Tuple2[string, jsonx.Value]{A: "skill_digest", B: cockpitStr(wfDigest(cockpitObject([]rt.Tuple2[string, jsonx.Value]{})))}, rt.Tuple2[string, jsonx.Value]{A: "prompts", B: prompts}, rt.Tuple2[string, jsonx.Value]{A: "initial_files", B: wfSnapshotJSON(hashes)}})
	if err := wfWriteRecord(h, nativeJoin(folder, "run.json"), meta); err != nil {
		return "", err
	}
	return folder, nil
}

func wftApprove(h *Host, root, folder string) error {
	v, err := wfLoad(h, nativeJoin(folder, "run.json"))
	if err != nil {
		return err
	}
	id := boardDisplay(v, "scenario", "")
	v2, err := wfSuite(h, nativeJoin(root, "evals/workflows"))
	if err != nil {
		return err
	}
	scenario, ok := v2.Get(id)
	if !ok {
		return UsageError{Message: "missing scenario"}
	}
	var checks []jsonx.Value
	for _, check := range rulesRows(scenario, "checks") {
		v3, _ := check.Get("id")
		checks = append(checks, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: v3}, rt.Tuple2[string, jsonx.Value]{A: "passed", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "rationale", B: cockpitStr("Synthetic collector test only.")}, rt.Tuple2[string, jsonx.Value]{A: "evidence", B: modelList([]string{wftRun + "/phase-1/stdout.txt"})}}))
	}
	assessment := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "reviewer", B: cockpitStr("Synthetic protocol fixture")}, rt.Tuple2[string, jsonx.Value]{A: "checks", B: tourRows(checks)}})
	if err := wfWriteRecord(h, nativeJoin(folder, "assessment.json"), assessment); err != nil {
		return err
	}
	return nil
}

func wftCode(h *Host, root, action string, args []string) int32 {
	code, _, _ := wfCommand(h, root, "workflows-"+action, args)
	return code
}

func wftCapture(h *Host, root string, kind, phase string) int32 {
	args := []string{"--id", "synthetic", "--phase", phase, "--timeout", "10", "--model", "synthetic-not-agent", "--"}
	win := sys.Target() == sys.Windows
	if win {
		args = append(args, "powershell.exe")
		args = append(args, "-NoProfile")
		args = append(args, "-NonInteractive")
		args = append(args, "-Command")
	} else {
		args = append(args, "/bin/sh")
		args = append(args, "-c")
	}
	var body string
	if win {
		body = "Write-Output synthetic; "
	} else {
		body = "echo synthetic; "
	}
	if kind == "review" || kind == "fail" {
		body += "echo synthetic > review.md; "
	}
	if kind == "planning" {
		var v string
		if win {
			v = "Copy-Item .scratch/fixtures/docs/* docs -Recurse -Force; "
		} else {
			v = "cp -R .scratch/fixtures/docs/. docs/; "
		}
		body += v
	}
	if kind == "fail" {
		body += "exit 3; "
	}
	if kind == "env" {
		if win {
			body = "if ((Test-Path Env:GH_TOKEN) -or (Test-Path Env:OPENAI_API_KEY)) { exit 4 }; Write-Output $env:TMP; "
		} else {
			body = `test -z "${GH_TOKEN+x}${OPENAI_API_KEY+x}" || exit 4; echo "$TMP"; `
		}
	}
	if win {
		body += "Write-Output"
	}
	args = append(args, body)
	if kind != "no-model" {
		args = append(args, "synthetic-not-agent")
	}
	return wftCode(h, root, "capture", args)
}

func wftCollect(h *Host, root string, approved bool) (int32, error) {
	args := []string{"--id", "synthetic"}
	if approved {
		if err := wftApprove(h, root, nativeJoin(root, wftRun)); err != nil {
			return 0, err
		}
		args = append(args, "--assessment")
		args = append(args, wftRun+"/assessment.json")
	}
	return wftCode(h, root, "collect", args), nil
}

func wftReport(h *Host, root string) (jsonx.Value, error) {
	code, text, errValue := wfCommand(h, root, "workflows-report", []string{})
	if code != 0 {
		return jsonx.Value{}, UsageError{Message: errValue}
	}
	v, err := wfParse([]byte(text), "report")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, ok := v.Get("local_journeys")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "missing report"}
	}
	return v2, nil
}

func wftErrors(h *Host, folder string) ([]string, error) {
	v, err := wfLoad(h, nativeJoin(folder, "result.json"))
	if err != nil {
		return nil, err
	}
	return cockpitStrings(v, "errors"), nil
}

func Test_WorkflowsParityTests_WorkflowProtocolAcceptsASharedCaptureWithoutDoubleCounting(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := wftRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	if _, err := wftPrepare(h, root, "review"); err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "review", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"review\", \"1\") != 0")
	}
	v, err := wftCollect(h, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	result, err := wftReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := result.Get("outcomes")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != "{\"passed\":1}" {
		t.Fatal("assert failed: v2.Encode() != \"{\\\"passed\\\":1}\"")
	}
	v3, ok2 := result.Get("passed_per_attempt")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsFloat(), new(float64(1.0))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(1.0)))")
	}
}
