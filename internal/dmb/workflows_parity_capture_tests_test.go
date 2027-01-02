package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRejectsApprovalOfAFailedProcess(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "fail", "1") != 1 {
		t.Fatal("assert failed: wftCapture(h, root, \"fail\", \"1\") != 1")
	}
	v, err := wftCollect(h, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wfLoad(h, nativeJoin(folder, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "status", "") != "failed" {
		t.Fatal("assert failed: boardDisplay(v2, \"status\", \"\") != \"failed\"")
	}
	v3, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v3, "phase 1: failed") {
		t.Fatal("assert failed: !slices.Contains(v3, \"phase 1: failed\")")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRequiresArtifactsFromASuccessfulProcess(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "plain", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"plain\", \"1\") != 0")
	}
	v, err := wftCollect(h, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v2, "missing artifact: review.md") {
		t.Fatal("assert failed: !slices.Contains(v2, \"missing artifact: review.md\")")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRejectsChangedInputBeforeCapture(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if err := wftWrite(h, folder, "project/ledger.go", "changed before run"); err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "plain", "1") != 2 {
		t.Fatal("assert failed: wftCapture(h, root, \"plain\", \"1\") != 2")
	}
	v, err := h.Fs.Exists(nativeJoin(folder, "phase-1"))
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRejectsChangedOutputAfterCapture(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "review", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"review\", \"1\") != 0")
	}
	if err := wftWrite(h, folder, "project/review.md", "changed after run"); err != nil {
		t.Fatal(err)
	}
	v, err := wftCollect(h, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v2, "project changed after last capture") {
		t.Fatal("assert failed: !slices.Contains(v2, \"project changed after last capture\")")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRecordsMalformedCaptureAndRefusesRecollection(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "plain", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"plain\", \"1\") != 0")
	}
	path := nativeJoin(folder, "phase-1/capture.json")
	v, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(path, tourPut(v, "input_snapshot", jsonx.Value{}).Encode()); err != nil {
		t.Fatal(err)
	}
	v2, err := wftCollect(h, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := wfLoad(h, nativeJoin(folder, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v3, "status", "") != "failed" {
		t.Fatal("assert failed: boardDisplay(v3, \"status\", \"\") != \"failed\"")
	}
	v4, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(v4, "|"), "invalid capture record") {
		t.Fatal("assert failed: !strings.Contains(strings.Join(v4, \"|\"), \"invalid capture record\")")
	}
	v5, err := wftCollect(h, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 2 {
		t.Fatal("assert failed: v5 != 2")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRequiresAnIndependentAssessment(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "review", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"review\", \"1\") != 0")
	}
	v, err := wftCollect(h, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := wftErrors(h, folder)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v2, "independent assessment not supplied") {
		t.Fatal("assert failed: !slices.Contains(v2, \"independent assessment not supplied\")")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolInvalidatesPassedJourneysWhenRawStdoutDisappears(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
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
	v2, err := wftReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := v2.Get("outcomes")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != "{\"passed\":1}" {
		t.Fatal("assert failed: v3.Encode() != \"{\\\"passed\\\":1}\"")
	}
	if err := h.Fs.Remove(nativeJoin(folder, "phase-1/stdout.txt")); err != nil {
		t.Fatal(err)
	}
	journeys, err := wftReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v4, ok2 := journeys.Get("outcomes")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Encode() != "{\"invalid\":1}" {
		t.Fatal("assert failed: v4.Encode() != \"{\\\"invalid\\\":1}\"")
	}
	if !strings.Contains(boardDisplay(rulesRows(journeys, "invalid_evidence")[0], "error", ""), "stdout.txt") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(rulesRows(journeys, \"invalid_evidence\")[0], \"error\", \"\"), \"stdout.txt\")")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolPreservesTheFirstCaptureByteForByte(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "plain", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"plain\", \"1\") != 0")
	}
	path := nativeJoin(folder, "phase-1/capture.json")
	before, err := wfRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "review", "1") != 2 {
		t.Fatal("assert failed: wftCapture(h, root, \"review\", \"1\") != 2")
	}
	v, err := wfRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, before) {
		t.Fatal("assert failed: !rt.Equal(v, before)")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRequiresTheExplicitModelArgument(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "no-model", "1") != 2 {
		t.Fatal("assert failed: wftCapture(h, root, \"no-model\", \"1\") != 2")
	}
	v, err := h.Fs.Exists(nativeJoin(folder, "phase-1"))
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRetainsPendingAttemptsInTheDenominator(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if !fileExists(h, nativeJoin(folder, "run.json")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(folder, \"run.json\"))")
	}
	result, err := wftReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := result.Get("attempts_including_pending")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(1))")
	}
	v2, ok2 := result.Get("outcomes")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != "{\"pending\":1}" {
		t.Fatal("assert failed: v2.Encode() != \"{\\\"pending\\\":1}\"")
	}
	v3, ok3 := result.Get("passed_per_attempt")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsFloat(), new(float64(0.0))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(0.0)))")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolInvalidatesStalePassesWithoutHidingTheAttempt(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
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
	if !fileExists(h, nativeJoin(folder, "result.json")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(folder, \"result.json\"))")
	}
	path := nativeJoin(root, "evals/workflows/scenarios.json")
	manifest, err := wfLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(manifest, "scenarios")
	for i := range len(rows) {
		if boardDisplay(rows[i], "id", "") != "review" {
			continue
		}
		checks := rulesRows(rows[i], "checks")
		v2, err := jsonx.Parse(`{"id":"new-obligation","requirement":"A newly required observation"}`)
		if err != nil {
			t.Fatal(err)
		}
		checks = append(checks, v2)
		rows[i] = tourPut(rows[i], "checks", tourRows(checks))
	}
	if err := h.Fs.WriteText(path, tourPut(manifest, "scenarios", tourRows(rows)).Encode()); err != nil {
		t.Fatal(err)
	}
	result, err := wftReport(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := result.Get("outcomes")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != "{\"invalid\":1}" {
		t.Fatal("assert failed: v2.Encode() != \"{\\\"invalid\\\":1}\"")
	}
	v3, ok2 := result.Get("attempts_including_pending")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsInt(), new(1))")
	}
	v4, ok3 := result.Get("passed_per_attempt")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsFloat(), new(float64(0.0))) {
		t.Fatal("assert failed: !rt.Equal(v4.AsFloat(), new(float64(0.0)))")
	}
	if !strings.Contains(boardDisplay(rulesRows(result, "invalid_evidence")[0], "error", ""), "stale or incomplete") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(rulesRows(result, \"invalid_evidence\")[0], \"error\", \"\"), \"stale or incomplete\")")
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolScrubsCandidateCredentialsAndContainsTemp(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "review")
	if err != nil {
		t.Fatal(err)
	}
	vars := h.Env.Entries()
	{
		h := h.Clone()
		h.Env = sys.NewEnv()
		for _, pair := range vars {
			key, err := rt.Text(pair.Key)
			if err != nil {
				continue
			}
			if err := h.Env.SetBytes(key, pair.Value); err != nil {
				t.Fatal(err)
			}
		}
		h.Env.Set("GH_TOKEN", "synthetic-token")
		h.Env.Set("OPENAI_API_KEY", "synthetic-key")
		if wftCapture(h, root, "env", "1") != 0 {
			t.Fatal("assert failed: wftCapture(h, root, \"env\", \"1\") != 0")
		}
		lines, err := h.Fs.ReadText(nativeJoin(folder, "phase-1/stdout.txt"))
		if err != nil {
			t.Fatal(err)
		}
		tmp := rt.Trim(rt.Split(lines, "\n")[0])
		v, err := realPath(h, tmp)
		if err != nil {
			t.Fatal(err)
		}
		v2, err := realPath(h, nativeJoin(folder, "project/.scratch/tmp"))
		if err != nil {
			t.Fatal(err)
		}
		if v != v2 {
			t.Fatal("assert failed: v != v2")
		}
	}
}

func Test_WorkflowsParityCaptureTests_WorkflowProtocolRejectsInterveningEditsBeforeASecondPhase(t *testing.T) {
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
	folder, err := wftPrepare(h, root, "handoff")
	if err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "plain", "1") != 0 {
		t.Fatal("assert failed: wftCapture(h, root, \"plain\", \"1\") != 0")
	}
	if err := wftWrite(h, folder, "project/reservations.go", "external edit"); err != nil {
		t.Fatal(err)
	}
	if wftCapture(h, root, "plain", "2") != 2 {
		t.Fatal("assert failed: wftCapture(h, root, \"plain\", \"2\") != 2")
	}
	v, err := h.Fs.Exists(nativeJoin(folder, "phase-2"))
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
}
