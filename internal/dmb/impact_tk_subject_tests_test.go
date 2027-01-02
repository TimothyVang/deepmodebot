package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactTkSubjectTests_WorkflowWorkersRetainExplicitDriversAndIsolateTemporaryFiles(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("DMB_PLAYWRIGHT_DRIVER", "/local/driver")
	h.Env.Set("TMP", "/old")
	h.Env.Set("TEMP", "/old")
	h.Env.Set("TMPDIR", "/old")
	env := appEnvironment(h, "/worker")
	if !slices.Contains(env, "DMB_PLAYWRIGHT_DRIVER=/local/driver") {
		t.Fatal("assert failed: !slices.Contains(env, \"DMB_PLAYWRIGHT_DRIVER=/local/driver\")")
	}
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		if !slices.Contains(env, name+"=/worker") {
			t.Fatal("assert failed: !slices.Contains(env, name + \"=/worker\")")
		}
		if slices.Contains(env, name+"=/old") {
			t.Fatal("assert failed: slices.Contains(env, name + \"=/old\")")
		}
	}
}

func Test_ImpactTkSubjectTests_WorkflowSeedsReproduceAllFiveMutationsAndRejectOutsideTargets(t *testing.T) {
	plan, err := appGenerate(cockpitNum(17), 120, nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := appGenerate(cockpitNum(17), 120, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(plan, v) {
		t.Fatal("assert failed: !evalJSONEqual(plan, v)")
	}
	v2, err := appGenerate(cockpitNum(18), 120, nil)
	if err != nil {
		t.Fatal(err)
	}
	if evalJSONEqual(plan, v2) {
		t.Fatal("assert failed: evalJSONEqual(plan, v2)")
	}
	var seen rt.Set[string]
	for _, action := range rulesRows(plan, "actions") {
		seen.Insert(boardDisplay(action, "op", ""))
	}
	for _, name := range []string{"add", "toggle", "delete", "undo", "clear"} {
		if !seen.Has(name) {
			t.Fatal("assert failed: !seen.Has(name)")
		}
	}
	if seen.Len() != 5 {
		t.Fatal("assert failed: seen.Len() != 5")
	}
	if rt.Try(appFlags([]string{"fuzz", "--target", "browser"})).Err == nil {
		t.Fatal("assert failed: rt.Try(appFlags([]string{\"fuzz\", \"--target\", \"browser\"})).Err == nil")
	}
	for _, name2 := range []string{"https://example.com", "cdp", "user-profile"} {
		if rt.Try(appFlags([]string{"fuzz", "--target", name2, "--allow-disposable-targets"})).Err == nil {
			t.Fatal("assert failed: rt.Try(appFlags([]string{\"fuzz\", \"--target\", name2, \"--allow-disposable-targets\"})).Err == nil")
		}
	}
	for _, timeout := range []string{"0", "-1", "nan", "inf", "true"} {
		if rt.Try(appDuration(timeout, 1000000000.0)).Err == nil {
			t.Fatal("assert failed: rt.Try(appDuration(timeout, 1000000000.0)).Err == nil")
		}
	}
}

func Test_ImpactTkSubjectTests_WorkflowPlansRejectInvalidActionsAndMalformedIdentifiersBeforeLaunching(t *testing.T) {
	invalid, err := jsonx.Parse(`{"cases":[{"op":[]},{"op":"navigate","url":"https://example.com"},{"op":"delete","index":0},{"op":"clear","target":"user"},{"op":"add","text":"\u0000"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	cases := rulesRows(invalid, "cases")
	cases = append(cases, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("add")}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(strings.Repeat("x", 257))}}))
	for _, action := range cases {
		model := AppCounts{Undo: []int{}}
		if rt.TryUnit(appApply(&model, action)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(appApply(&model, action)).Err == nil")
		}
	}
}

func Test_ImpactTkSubjectTests_TheWorkflowJudgeRejectsIncorrectVisibleCountOrUndoEvenWithAPassEvent(t *testing.T) {
	action, err := jsonx.Parse(`{"op":"add","text":"task"}`)
	if err != nil {
		t.Fatal(err)
	}
	plan := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "actions", B: tourRows([]jsonx.Value{action})}})
	initial, err := jsonx.Parse(`{"event":"initial","observed":{"tasks":[],"count":0,"undo":false,"input":""}}`)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("dispatch")}, rt.Tuple2[string, jsonx.Value]{A: "action", B: action}, rt.Tuple2[string, jsonx.Value]{A: "index", B: cockpitNum(0)}})
	state, err := jsonx.Parse(`{"tasks":[["task",false]],"count":1,"undo":true,"input":""}`)
	if err != nil {
		t.Fatal(err)
	}
	passed := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("passed")}})
	for _, visible := range []jsonx.Value{state, tourPut(state, "count", cockpitNum(0)), tourPut(state, "undo", jsonx.Bool(false))} {
		observed := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: cockpitStr("observed")}, rt.Tuple2[string, jsonx.Value]{A: "index", B: cockpitNum(0)}, rt.Tuple2[string, jsonx.Value]{A: "observed", B: visible}})
		if appJournalOK(plan, []jsonx.Value{initial, dispatch, observed, passed}) != evalJSONEqual(visible, state) {
			t.Fatal("assert failed: appJournalOK(plan, []jsonx.Value{initial, dispatch, observed, passed}) != evalJSONEqual(visible, state)")
		}
	}
}
