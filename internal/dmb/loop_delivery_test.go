package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopDelivery_LoopDeliveryValidatesRepositoryNamesAndContractFields(t *testing.T) {
	for _, remote := range []string{"git@github.com:Acme/tool.git", "https://github.com/acme/tool", "ssh://git@github.com/acme/tool.git"} {
		if !loopDeliveryRemote(remote, "acme/tool") {
			t.Fatal("assert failed: !loopDeliveryRemote(remote, \"acme/tool\")")
		}
	}
	for _, remote2 := range []string{"https://github.com.invalid/acme/tool", "git@github.com:other/tool.git", "https://github.com/acme/tool?x"} {
		if loopDeliveryRemote(remote2, "acme/tool") {
			t.Fatal("assert failed: loopDeliveryRemote(remote2, \"acme/tool\")")
		}
	}
	var fields rt.Map[string, string]
	if value := loopDeliveryStatus(fields); !value.IsNull() {
		t.Fatal("assert failed: !value.IsNull()")
	}
	fields.Insert("delivery_repo", "acme/tool")
	if rt.Try(loopDeliveryTarget(fields)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopDeliveryTarget(fields)).Err == nil")
	}
	fields.Insert("delivery_head", "topic")
	fields.Insert("delivery_base", "main")
	fields.Insert("delivery_workflow", "ci.yml")
	if boardDisplay(loopDeliveryStatus(fields), "head", "") != "topic" {
		t.Fatal("assert failed: boardDisplay(loopDeliveryStatus(fields), \"head\", \"\") != \"topic\"")
	}
	if !strings.Contains(loopDeliveryGuidance(fields), "wait for ci.yml") {
		t.Fatal("assert failed: !strings.Contains(loopDeliveryGuidance(fields), \"wait for ci.yml\")")
	}
}

func Test_LoopDelivery_LoopDeliveryMatchesExactlyOnePullAndRechecksTheAuthoritativeMerge(t *testing.T) {
	target := LoopDelivery{Repo: "acme/tool", Head: "topic", Base: "main", Workflow: "ci.yml"}
	local := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	raw := `{"number":42,"head":{"ref":"topic","repo":{"full_name":"ACME/tool"},"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"ref":"main","repo":{"full_name":"acme/tool"}},"merged":true,"merged_at":"2026-01-01","state":"closed","merge_commit_sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`
	pulls, err := jsonx.Parse("[" + raw + "]")
	if err != nil {
		t.Fatal(err)
	}
	v, err := loopDeliveryPull(target, pulls, local)
	if err != nil {
		t.Fatal(err)
	}
	if v != 42 {
		t.Fatal("assert failed: v != 42")
	}
	if rt.Try(loopDeliveryPull(target, pulls, "wrong")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopDeliveryPull(target, pulls, \"wrong\")).Err == nil")
	}
	duplicate, err := jsonx.Parse("[" + raw + "," + raw + "]")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(loopDeliveryPull(target, duplicate, local)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopDeliveryPull(target, duplicate, local)).Err == nil")
	}
	fork, err := jsonx.Parse(rt.Replace("["+raw+"]", "ACME/tool", "fork/tool"))
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(loopDeliveryPull(target, fork, local)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopDeliveryPull(target, fork, local)).Err == nil")
	}
	detail, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := loopDeliveryMerge(target, detail, 42, local)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatal("assert failed: v2 != \"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\"")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "closed", B: "open"}, rt.Tuple2[string, string]{A: "true", B: "false"}, rt.Tuple2[string, string]{A: "42", B: "43"}, rt.Tuple2[string, string]{A: "merge_commit_sha", B: "missing"}} {
		stale, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(loopDeliveryMerge(target, stale, 42, local)).Err == nil {
			t.Fatal("assert failed: rt.Try(loopDeliveryMerge(target, stale, 42, local)).Err == nil")
		}
	}
}

func Test_LoopDelivery_LoopDeliveryRequiresLatestSuccessfulExactPushAndRejectsDuplicateRunIds(t *testing.T) {
	target := LoopDelivery{Repo: "acme/tool", Head: "topic", Base: "main", Workflow: "ci.yml"}
	run := `{"id":10,"event":"push","head_branch":"main","head_sha":"merged","path":".github/workflows/ci.yml","status":"completed","conclusion":"success"}`
	good, err := jsonx.Parse("{\"workflow_runs\":[" + run + "]}")
	if err != nil {
		t.Fatal(err)
	}
	v, err := loopDeliveryRuns(target, good, "merged")
	if err != nil {
		t.Fatal(err)
	}
	if v != 10 {
		t.Fatal("assert failed: v != 10")
	}
	if rt.Try(loopDeliveryRuns(target, good, "other")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopDeliveryRuns(target, good, \"other\")).Err == nil")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "push", B: "pull_request"}, rt.Tuple2[string, string]{A: "main", B: "other"}, rt.Tuple2[string, string]{A: "ci.yml", B: "other.yml"}} {
		changed := rt.Replace(run, item.A, item.B)
		data, err := jsonx.Parse("{\"workflow_runs\":[" + changed + "]}")
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(loopDeliveryRuns(target, data, "merged")).Err == nil {
			t.Fatal("assert failed: rt.Try(loopDeliveryRuns(target, data, \"merged\")).Err == nil")
		}
	}
	for _, newer := range []string{run, rt.Replace(rt.Replace(run, "10", "11"), "completed", "pending"), rt.Replace(rt.Replace(run, "10", "11"), "success", "failure")} {
		data, err := jsonx.Parse("{\"workflow_runs\":[" + newer + "," + run + "]}")
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(loopDeliveryRuns(target, data, "merged")).Err == nil {
			t.Fatal("assert failed: rt.Try(loopDeliveryRuns(target, data, \"merged\")).Err == nil")
		}
	}
}

func Test_LoopDelivery_LoopFirstTimeoutStopsOnlyBeforeIterationOneAndPreservesExplicitGateReasons(t *testing.T) {
	gate := LoopGate{ExitCode: nil, Stage: "check", Output: ""}
	if !rt.Equal(loopFirstStopReason(gate, 0), new(rt.Tuple2[string, byte]{A: "check_timeout", B: 5})) {
		t.Fatal("assert failed: !rt.Equal(loopFirstStopReason(gate, 0), new(rt.Tuple2[string, byte]{A: \"check_timeout\", B: 5}))")
	}
	if loopFirstStopReason(gate, 1) != nil {
		t.Fatal("assert failed: loopFirstStopReason(gate, 1) != nil")
	}
	gate.Stage = "sme_gate"
	if !rt.Equal(loopFirstStopReason(gate, 0), new(rt.Tuple2[string, byte]{A: "sme_gate_required", B: 6})) {
		t.Fatal("assert failed: !rt.Equal(loopFirstStopReason(gate, 0), new(rt.Tuple2[string, byte]{A: \"sme_gate_required\", B: 6}))")
	}
	if !rt.Equal(loopStopReason("tampered_holdout"), new(rt.Tuple2[string, byte]{A: "tampered_holdout", B: 4})) {
		t.Fatal("assert failed: !rt.Equal(loopStopReason(\"tampered_holdout\"), new(rt.Tuple2[string, byte]{A: \"tampered_holdout\", B: 4}))")
	}
	if loopStopReason("delivery") != nil {
		t.Fatal("assert failed: loopStopReason(\"delivery\") != nil")
	}
}
