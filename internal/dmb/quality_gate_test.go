package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QualityGate_QualityGateRequiresFreshAcknowledgementForEveryMetricAndNeverExcusesWrappers(t *testing.T) {
	base := cqFunction("file.js", "changed", 1, 2, 1, 2, CqMeasure{Cognitive: 5, Cyclomatic: 1, Npath: 1})
	changed := base
	changed.Cognitive = 10
	hot := cqFunction("file.js", "added", 3, 5, 2, 3, CqMeasure{Cognitive: 25, Cyclomatic: 1, Npath: 1})
	diff := cqCompare([]CqFunction{base}, []CqFunction{changed, hot})
	var acks rt.Map[string, CqAckEntry]
	result := CqGateVerdict{StagedChecked: true, Passed: true, ReceiptFresh: true}
	if err := cqGateDecide(&result, diff, acks, "missing receipt"); err != nil {
		t.Fatal(err)
	}
	if !(result.Block && !result.ReceiptFresh && result.Verdict == "UNACKED_COMPLEXITY") {
		t.Fatal("assert failed: !(result.Block && !result.ReceiptFresh && result.Verdict == \"UNACKED_COMPLEXITY\")")
	}
	if !(strings.Contains(result.Reason, "cognitive 5->10") && strings.Contains(result.Reason, "--staged --fn \"file.js::changed\"")) {
		t.Fatal("assert failed: !(strings.Contains(result.Reason, \"cognitive 5->10\") && strings.Contains(result.Reason, \"--staged --fn \\\"file.js::changed\\\"\"))")
	}
	for _, f := range []CqFunction{changed, hot} {
		acks.Insert(cqKey(f), CqAckEntry{
			FnKey:     cqKey(f),
			File:      f.File,
			Name:      f.Name,
			Line:      f.Line,
			Metrics:   cqDiffMetrics(f),
			Reason:    "a documented tradeoff",
			AckedUtc:  "",
			AckSha256: "",
		})
	}
	covered := CqGateVerdict{Passed: true, ReceiptFresh: true}
	if err := cqGateDecide(&covered, diff, acks, ""); err != nil {
		t.Fatal(err)
	}
	if !(covered.Passed && len(covered.Acked) == 2 && covered.Verdict == "CODE_QUALITY_PASSED") {
		t.Fatal("assert failed: !(covered.Passed && len(covered.Acked) == 2 && covered.Verdict == \"CODE_QUALITY_PASSED\")")
	}
	changed.Exits++
	hot.Npath++
	stale := CqGateVerdict{Passed: true, ReceiptFresh: true}
	worse := cqCompare([]CqFunction{base}, []CqFunction{changed, hot})
	if err := cqGateDecide(&stale, worse, acks, ""); err != nil {
		t.Fatal(err)
	}
	if !(len(stale.StaleAcks) == 2 && stale.Verdict == "UNACKED_COMPLEXITY") {
		t.Fatal("assert failed: !(len(stale.StaleAcks) == 2 && stale.Verdict == \"UNACKED_COMPLEXITY\")")
	}
	v, ok := stale.StaleAcks[0].Get("key")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new("file.js::changed")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"file.js::changed\"))")
	}
	if !strings.Contains(stale.Reason, "`file.js::added` (file.js:3)") {
		t.Fatal("assert failed: !strings.Contains(stale.Reason, \"`file.js::added` (file.js:3)\")")
	}
	wrapper := cqFunction("file.js", "forward", 6, 7, 1, 2, CqMeasure{TrivialWrapper: true, Cyclomatic: 1, Npath: 1})
	blocked := CqGateVerdict{Passed: true, ReceiptFresh: true}
	if err := cqGateDecide(&blocked, cqCompare([]CqFunction{base}, []CqFunction{changed, hot, wrapper}), acks, "missing receipt"); err != nil {
		t.Fatal(err)
	}
	if !(blocked.Verdict == "TRIVIAL_WRAPPER_BLOCKED" && strings.Contains(blocked.Reason, "cannot be acknowledged")) {
		t.Fatal("assert failed: !(blocked.Verdict == \"TRIVIAL_WRAPPER_BLOCKED\" && strings.Contains(blocked.Reason, \"cannot be acknowledged\"))")
	}
}

func Test_QualityGate_QualityGateEmitsACompactHookResultEvenWhenTheVerdictCommandFails(t *testing.T) {
	h := &Host{}
	h.Stdio = sys.CaptureStdio()
	result := CqGateVerdict{AcksTampered: true, Passed: true, ReceiptFresh: true}
	if err := cqGateDecide(&result, cqCompare([]CqFunction{}, []CqFunction{}), rt.Map[string, CqAckEntry]{}, ""); err != nil {
		t.Fatal(err)
	}
	if !(result.Verdict == "RECEIPT_REQUIRED" && strings.Contains(result.Reason, "acks.json")) {
		t.Fatal("assert failed: !(result.Verdict == \"RECEIPT_REQUIRED\" && strings.Contains(result.Reason, \"acks.json\"))")
	}
	v, err := cqGateEmit(h, result, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v2 != result.Reason+"\n" {
		t.Fatal("assert failed: v2 != result.Reason + \"\\n\"")
	}
	h.Stdio.ClearStdout()
	v3, err := cqGateEmit(h, result, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	hook, err := jsonx.Parse(v4)
	if err != nil {
		t.Fatal(err)
	}
	v5, ok := hook.Get("block")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(rt.Equal(v5.AsBool(), new(true)) && hook.Len() == 4) {
		t.Fatal("assert failed: !(rt.Equal(v5.AsBool(), new(true)) && hook.Len() == 4)")
	}
	if strings.Contains(jsonx.Encode(CqGateVerdict{Verdict: "NOT_GIT_REPO", Passed: true, ReceiptFresh: true}), "\"diff\"") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(CqGateVerdict{Verdict: \"NOT_GIT_REPO\", Passed: true, ReceiptFresh: true}), \"\\\"diff\\\"\")")
	}
}
