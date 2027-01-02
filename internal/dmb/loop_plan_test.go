package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopPlan_AGoalInheritsOnlyBudgetsCommittedInItsContract(t *testing.T) {
	candidate, err := jsonx.Parse(`{"goal":"deliver","check":"build","protect":"tests","criteria":[{"text":"build passes","anti_gaming":"no skips"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	free, err := jsonx.Parse(`{"goal":"deliver","constraints":"preserve APIs"}`)
	if err != nil {
		t.Fatal(err)
	}
	capped, err := jsonx.Parse(`{"goal":"deliver","constraints":"preserve APIs","budget":{"max_iterations":11,"max_cost_usd":4}}`)
	if err != nil {
		t.Fatal(err)
	}
	text, err := planCompile(candidate, free, jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if !(!strings.Contains(text, "max_iterations:") && !strings.Contains(text, "max_cost_usd:")) {
		t.Fatal("assert failed: !(!strings.Contains(text, \"max_iterations:\") && !strings.Contains(text, \"max_cost_usd:\"))")
	}
	bounded, err := planCompile(candidate, capped, jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bounded, "max_iterations: 11\nmax_cost_usd: 4\n") {
		t.Fatal("assert failed: !strings.Contains(bounded, \"max_iterations: 11\\nmax_cost_usd: 4\\n\")")
	}
}

func Test_LoopPlan_LoopPlanRejectsInvalidBudgetsFrontmatterInjectionAndQuantitativeClaimsWithoutEvidence(t *testing.T) {
	contract, err := jsonx.Parse(`{"goal":"deliver","constraints":"keep APIs","budget":{"max_iterations":2,"max_cost_usd":3}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := planContract(contract); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"true", "0", "1.5", "-1", "null"} {
		raw := `{"goal":"x","constraints":"y","budget":{"max_iterations":N}}`
		v, err := jsonx.Parse(rt.Replace(raw, "N", bad))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(planContract(v)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(planContract(v)).Err == nil")
		}
	}
	for _, bad2 := range []string{"a\rcheck: b", "a\nb", "a\x01b", "a --- b", "---", "x ---"} {
		if rt.TryUnit(planScalar("goal", bad2)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(planScalar(\"goal\", bad2)).Err == nil")
		}
	}
	raw := `{"goal":"deliver","check":"test","protect":"tests","max_iterations":2,"max_cost_usd":3,"criteria":[{"description":"P95 latency","anti_gaming":"fixed inputs","sample_count":20,"denominator":"request","workload":"fixtures"}]}`
	candidate, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := planCandidate(candidate, contract); err != nil {
		t.Fatal(err)
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "iterations\":2", B: "iterations\":3"}, rt.Tuple2[string, string]{A: "iterations\":2", B: "iterations\":0"}, rt.Tuple2[string, string]{A: "usd\":3", B: "usd\":4"}, rt.Tuple2[string, string]{A: "usd\":3", B: "usd\":-1"}, rt.Tuple2[string, string]{A: "usd\":3", B: "usd\":null"}, rt.Tuple2[string, string]{A: "20", B: "true"}, rt.Tuple2[string, string]{A: "workload", B: "other"}, rt.Tuple2[string, string]{A: "anti_gaming", B: "other"}} {
		invalid, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(planCandidate(invalid, contract)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(planCandidate(invalid, contract)).Err == nil")
		}
	}
}

func Test_LoopPlan_LoopPlanPreservesOperatorRequirementsEvenIfTheCandidateOmitsAnItem(t *testing.T) {
	contract, err := jsonx.Parse(`{"goal":"deliver","constraints":"keep APIs","requirements":"title, body"}`)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"goal":"deliver","check":"cargo test","protect":"tests","requirements":"title","criteria":[{"text":"build passes","anti_gaming":"no skips"}]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(planCompile(v, contract, jsonx.Value{})).Err == nil {
		t.Fatal("assert failed: rt.Try(planCompile(v, contract, jsonx.Value{})).Err == nil")
	}
	candidate, err := jsonx.Parse(rt.Replace(raw, "\"goal\"", `"manifest":"scope.json","goal"`))
	if err != nil {
		t.Fatal(err)
	}
	v2, err := planCompile(candidate, contract, jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := loopParseGoalText(v2, "goal")
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := goal.Fields.Get("requirements")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "title, body" {
		t.Fatal("assert failed: v3 != \"title, body\"")
	}
}

func Test_LoopPlan_LoopPlanVerifiesMilestoneDependenciesAndAQuantitativeBaseline(t *testing.T) {
	for _, raw := range []string{`[{"id":"a"},{"id":"a"}]`, `[{"id":"a","after":["z"]}]`, `[{"id":"a","after":["b"]},{"id":"b","after":["a"]}]`} {
		invalid, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(planMilestones(invalid, false)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(planMilestones(invalid, false)).Err == nil")
		}
	}
	independent, err := jsonx.Parse(`[{"id":"baseline"},{"id":"post"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(planMilestones(independent, true)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(planMilestones(independent, true)).Err == nil")
	}
	valid, err := jsonx.Parse(`[{"id":"pre","kind":"baseline"},{"id":"post","after":["pre"]},{"id":"final","after":["pre","post"]}]`)
	if err != nil {
		t.Fatal(err)
	}
	if err := planMilestones(valid, true); err != nil {
		t.Fatal(err)
	}
}

func Test_LoopPlan_LoopPlanHonorsEvidenceRequestsBeforeApprovalAndWritesMinorityNotesAfterConsensus(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var paths rt.Map[string, string]
	paths.Insert("--contract", "/contract")
	paths.Insert("--candidate", "/candidate")
	paths.Insert("--reviews", "/reviews")
	paths.Insert("--output", "/goals/active.md")
	if err := h.Fs.WriteText("/contract", `{"goal":"deliver","constraints":"keep APIs"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/candidate", `{"goal":"deliver","check":"cargo test","protect":"tests/","max_iterations":2,"criteria":[{"text":"build passes","anti_gaming":"no skips"}],"milestones":[{"id":"ship"}]}`); err != nil {
		t.Fatal(err)
	}
	raw := `[{"lens":"intent_fidelity","verdict":"approve"},{"lens":"measurement_validity","verdict":"approve"},{"lens":"feasibility_safety","verdict":"revise","summary":"audit","evidence_requests":[null]}]`
	if err := h.Fs.WriteText("/reviews", rt.Replace(raw, "null", "1")); err != nil {
		t.Fatal(err)
	}
	code, body, err := planExecute(h, paths, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(code == 1 && body == "plan outcome: needs_context\n") {
		t.Fatal("assert failed: !(code == 1 && body == \"plan outcome: needs_context\\n\")")
	}
	v, err := h.Fs.Exists("/goals/active.md")
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	if err := h.Fs.WriteText("/reviews", rt.Replace(raw, "intent_fidelity", "measurement_validity")); err != nil {
		t.Fatal(err)
	}
	if rt.Try2(planExecute(h, paths, false)).Err == nil {
		t.Fatal("assert failed: rt.Try2(planExecute(h, paths, false)).Err == nil")
	}
	if err := h.Fs.WriteText("/reviews", raw); err != nil {
		t.Fatal(err)
	}
	ok, result, err := planExecute(h, paths, true)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jsonx.Parse(result)
	if err != nil {
		t.Fatal(err)
	}
	if !(ok == 0 && boardDisplay(out, "status", "") == "approved") {
		t.Fatal("assert failed: !(ok == 0 && boardDisplay(out, \"status\", \"\") == \"approved\")")
	}
	md, err := h.Fs.ReadText("/goals/active.md")
	if err != nil {
		t.Fatal(err)
	}
	if md != boardDisplay(out, "goal_markdown", "") {
		t.Fatal("assert failed: md != boardDisplay(out, \"goal_markdown\", \"\")")
	}
	if !strings.Contains(md, `protect_configs: true
forbid_slop: true
max_iterations: 2
constraints: keep APIs
---
# Working Plan`) {
		t.Fatal("assert failed: !strings.Contains(md, `protect_configs: true\nforbid_slop: true\nmax_iterations: 2\nconstraints: keep APIs\n---\n# Working Plan`)")
	}
	if !strings.Contains(md, "1. build passes (anti-gaming: no skips)") {
		t.Fatal("assert failed: !strings.Contains(md, \"1. build passes (anti-gaming: no skips)\")")
	}
	if !strings.HasSuffix(md, "## Minority Review Notes\n- [feasibility_safety / revise]: audit\n") {
		t.Fatal("assert failed: !strings.HasSuffix(md, \"## Minority Review Notes\\n- [feasibility_safety / revise]: audit\\n\")")
	}
}
