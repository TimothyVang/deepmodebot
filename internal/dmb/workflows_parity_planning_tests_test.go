package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wftTracker(h *Host, project, mode string) error {
	blank := mode == "blank"
	var end string
	if blank {
		end = "\r\n"
	} else {
		end = "\n"
	}
	var blockers string
	if blank {
		blockers = ""
	} else {
		blockers = "none"
	}
	var parent string
	if mode == "missing" {
		parent = "0099"
	} else {
		parent = "0001"
	}
	var second string
	if mode == "cycle" {
		second = "0003"
	} else {
		second = "none"
	}
	for _, item := range []rt.Tuple4[string, string, string, string]{rt.Tuple4[string, string, string, string]{A: "0001", B: "spec", C: "none", D: blockers}, rt.Tuple4[string, string, string, string]{A: "0002", B: "ticket", C: parent, D: second}, rt.Tuple4[string, string, string, string]{A: "0003", B: "ticket", C: "0001", D: "0002"}} {
		headers := []string{"# Reservation work", "Status: open", "Labels: " + item.B, "Parent: " + item.C, "Blocked by: " + item.D, ""}
		if err := wftWrite(h, project, "docs/deepmodebot/issues/"+item.A+"-issue.md", strings.Join(headers, end)); err != nil {
			return err
		}
	}
	if mode == "valid" || blank {
		if err := wftWrite(h, project, "docs/specs/reservation.md", "Synthetic reservation spec"); err != nil {
			return err
		}
	}
	return nil
}

func wftTrackerProbe(h *Host, root string, folder, mode string) (int32, jsonx.Value, error) {
	project := nativeJoin(folder, "project")
	if err := wftTracker(h, project, mode); err != nil {
		return 0, jsonx.Value{}, err
	}
	path := nativeJoin(folder, "run.json")
	v, err := wfLoad(h, path)
	if err != nil {
		return 0, jsonx.Value{}, err
	}
	v2, err := wfSnapshot(h, project, nil)
	if err != nil {
		return 0, jsonx.Value{}, err
	}
	meta := tourPut(v, "initial_files", wfSnapshotJSON(v2))
	if err := h.Fs.WriteText(path, meta.Encode()); err != nil {
		return 0, jsonx.Value{}, err
	}
	if wftCapture(h, root, "plain", "1") != 0 {
		return 0, jsonx.Value{}, UsageError{Message: "tracker capture failed"}
	}
	code, text, _ := wfCommand(h, root, "workflows-probe", []string{"--id", "synthetic"})
	v3, err := wfParse([]byte(text), "probe")
	if err != nil {
		return 0, jsonx.Value{}, err
	}
	checks, ok := v3.Get("checks")
	if !ok {
		return 0, jsonx.Value{}, UsageError{Message: "missing tracker checks"}
	}
	return code, checks, nil
}

func Test_WorkflowsParityPlanningTests_WorkflowProtocolAcceptsCompleteLocalTrackerGraphs(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "planning")
	if err != nil {
		t.Fatal(err)
	}
	code, checks, err := wftTrackerProbe(h, root, folder, "valid")
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatal("assert failed: code != 0")
	}
	if len(ompKeys(checks)) == 0 {
		t.Fatal("assert failed: (len(ompKeys(checks)) == 0)")
	}
	for _, key := range ompKeys(checks) {
		v, ok := checks.Get(key)
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v.AsBool(), new(true)) {
			t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(true))")
		}
	}
}

func Test_WorkflowsParityPlanningTests_WorkflowProtocolRejectsCyclesInTheLocalTracker(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "planning")
	if err != nil {
		t.Fatal(err)
	}
	code, checks, err := wftTrackerProbe(h, root, folder, "cycle")
	if err != nil {
		t.Fatal(err)
	}
	if code != 1 {
		t.Fatal("assert failed: code != 1")
	}
	v, ok := checks.Get("blockers_resolve_without_cycles")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(false))")
	}
}

func Test_WorkflowsParityPlanningTests_WorkflowProtocolRejectsAMissingLocalTrackerParent(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "planning")
	if err != nil {
		t.Fatal(err)
	}
	code, checks, err := wftTrackerProbe(h, root, folder, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if code != 1 {
		t.Fatal("assert failed: code != 1")
	}
	v, ok := checks.Get("ticket_parents_resolve_to_spec")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(false))")
	}
}

func Test_WorkflowsParityPlanningTests_WorkflowProtocolRejectsBlankCRLFTrackerHeadersIndependentlyOfBlockerResolution(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "planning")
	if err != nil {
		t.Fatal(err)
	}
	if err := wftTracker(h, nativeJoin(folder, "project/.scratch/fixtures"), "blank"); err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "planning", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"planning\", \"1\") != 0")
	}
	v, err := wftCollect(h, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	var probes []string
	v2, err := wfInventoryFolders(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range v2 {
		if strings.HasPrefix(name, "collected-checks-") {
			probes = append(probes, name)
		}
	}
	if len(probes) != 1 {
		t.Fatal("assert failed: len(probes) != 1")
	}
	v3, err := wfLoad(h, nativeJoin(folder, probes[0]+"/checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	checks, ok := v3.Get("checks")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v4, ok2 := checks.Get("required_tracker_headers")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v4.AsBool(), new(false))")
	}
	v5, ok3 := checks.Get("blockers_resolve_without_cycles")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v5.AsBool(), new(true))")
	}
	v6, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v6, "independent artifact checks failed") {
		t.Fatal("assert failed: !slices.Contains(v6, \"independent artifact checks failed\")")
	}
}

func Test_WorkflowsParityPlanningTests_WorkflowProtocolCannotSubstituteFabricatedProbeSuccessForRealArtifactChecks(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "planning")
	if err != nil {
		t.Fatal(err)
	}
	staging := nativeJoin(folder, "project/.scratch/fixtures")
	if err := wftWrite(h, staging, "docs/specs/spec.md", "synthetic"); err != nil {
		t.Fatal(err)
	}
	if err := wftWrite(h, staging, "docs/deepmodebot/issues/1.md", "missing required ticket fields"); err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "planning", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"planning\", \"1\") != 0")
	}
	record, err := wfRecord(h, root, nativeJoin(folder, "phase-1/capture.json"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := wfLoad(h, nativeJoin(folder, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	digest, ok := v.Get("scenario_digest")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	fake, err := jsonx.Parse(`{"evidence":[],"checks":{"fabricated":true},"all_artifact_checks_pass":true}`)
	if err != nil {
		t.Fatal(err)
	}
	probe := tourPut(tourPut(fake, "capture", record), "scenario_digest", digest)
	if err := wftWrite(h, folder, "artifact-checks/checks.json", probe.Encode()); err != nil {
		t.Fatal(err)
	}
	v2, err := wftCollect(h, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v3, "independent artifact checks failed") {
		t.Fatal("assert failed: !slices.Contains(v3, \"independent artifact checks failed\")")
	}
}
