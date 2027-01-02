package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func evalImpactCases() []jsonx.Value {
	var tasks []jsonx.Value
	for _, lane := range []string{"bugfix", "feature", "review", "ui", "workflow"} {
		for i := range 6 {
			id := lane + "-" + strconv.Itoa(i)
			files := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "sample.mjs", B: cockpitStr("source " + id)}})
			ref := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "sample.mjs", B: cockpitStr("solution " + id)}})
			tasks = append(tasks, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "lane", B: cockpitStr(lane)}, rt.Tuple2[string, jsonx.Value]{A: "prompt", B: cockpitStr("task " + id)}, rt.Tuple2[string, jsonx.Value]{A: "oracle", B: cockpitStr("verify " + id)}, rt.Tuple2[string, jsonx.Value]{A: "files", B: files}, rt.Tuple2[string, jsonx.Value]{A: "reference", B: ref}}))
		}
	}
	return tasks
}

func Test_ImpactEvalPlanTests_ImpactEvalAssignmentOrderIsSeededAndBindsTheOracleAndRuntime(t *testing.T) {
	tasks := evalImpactCases()
	cases, err := impactCases(tourRows(tasks), []jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	base, err := isumManifest(cases, cockpitNum(8))
	if err != nil {
		t.Fatal(err)
	}
	jobs := rulesRows(base, "assignments")
	if len(jobs) != 180 {
		t.Fatal("assert failed: len(jobs) != 180")
	}
	v, err := isumPairs(jobs)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 30 {
		t.Fatal("assert failed: len(v) != 30")
	}
	v2, ok := base.Get("assignments")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3, err := isumManifest(cases, cockpitNum(42))
	if err != nil {
		t.Fatal(err)
	}
	v4, ok2 := v3.Get("assignments")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if rt.Equal(v2, v4) {
		t.Fatal("assert failed: rt.Equal(v2, v4)")
	}
	var first rt.Set[string]
	for i := range 90 {
		first.Insert(boardDisplay(jobs[2*i], "arm", ""))
		if boardDisplay(jobs[2*i], "task", "") != boardDisplay(jobs[2*i+1], "task", "") {
			t.Fatal("assert failed: boardDisplay(jobs[2 * i], \"task\", \"\") != boardDisplay(jobs[2 * i + 1], \"task\", \"\")")
		}
		v5, ok3 := jobs[2*i].Get("trial")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		v6, ok4 := jobs[2*i+1].Get("trial")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v5, v6) {
			t.Fatal("assert failed: !rt.Equal(v5, v6)")
		}
	}
	if !(first.Has("baseline") && first.Has("candidate")) {
		t.Fatal("assert failed: !(first.Has(\"baseline\") && first.Has(\"candidate\"))")
	}
	settings, err := jsonx.Parse(`{"mode":"agent","model":"p/agent"}`)
	if err != nil {
		t.Fatal(err)
	}
	plan := tourPut(base, "settings", settings)
	pin := cockpitStr(reviewScoreDigest(plan))
	raw := cockpitStr(impactCanonical(plan, false, false))
	if _, err := isumValidate(raw, cases, pin); err != nil {
		t.Fatal(err)
	}
	changed := tourPut(plan, "settings", tourPut(settings, "model", cockpitStr("other")))
	if rt.Try(isumValidate(cockpitStr(impactCanonical(changed, false, false)), cases, pin)).Err == nil {
		t.Fatal("assert failed: rt.Try(isumValidate(cockpitStr(impactCanonical(changed, false, false)), cases, pin)).Err == nil")
	}
	tasks[0] = tourPut(tasks[0], "oracle", cockpitStr("changed"))
	changedCases, err := impactCases(tourRows(tasks), []jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(isumValidate(raw, changedCases, pin)).Err == nil {
		t.Fatal("assert failed: rt.Try(isumValidate(raw, changedCases, pin)).Err == nil")
	}
}

func Test_ImpactEvalPlanTests_ImpactEvalManifestBindsRawDecimalAndOversizedIntegerDigits(t *testing.T) {
	integer := "179769313486231590772930519078902473361797697894230657273430081157732675805500963132708477322407536021120113879871393357658789768814416622492847430639474124377767893424865485276302219601246094119453082952085005768838150682342462881473913110540827237163350510684586298239947245938479716304835356329624224137216"
	raw := `{"float":1000000000000000.25,"integer":18446744073709551616}`
	cases := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "one", B: cockpitStr(raw)}})
	manifest, err := isumManifest(cases, cockpitNum(7))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := manifest.Get("cases")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "one", "") != hex.EncodeToString(rt.SHA256([]byte(raw))) {
		t.Fatal("assert failed: boardDisplay(v, \"one\", \"\") != hex.EncodeToString(rt.SHA256([]byte(raw)))")
	}
	settings, err := jsonx.Parse(rt.Replace(raw, "18446744073709551616", integer))
	if err != nil {
		t.Fatal(err)
	}
	plan := tourPut(manifest, "settings", settings).Encode()
	pin := cockpitStr(hex.EncodeToString(rt.SHA256([]byte(plan))))
	verified, err := isumValidate(cockpitStr(plan), cases, pin)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok2 := verified.Get("settings")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := v2.Get("integer")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != integer {
		t.Fatal("assert failed: v3.Encode() != integer")
	}
	v4, ok4 := verified.Get("settings")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok5 := v4.Get("float")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v5.Encode() != "1000000000000000.25" {
		t.Fatal("assert failed: v5.Encode() != \"1000000000000000.25\"")
	}
	changed := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "one", B: cockpitStr(rt.Replace(raw, "51616", "51617"))}})
	if rt.Try(isumValidate(cockpitStr(plan), changed, pin)).Err == nil {
		t.Fatal("assert failed: rt.Try(isumValidate(cockpitStr(plan), changed, pin)).Err == nil")
	}
	if rt.Try(isumValidate(cockpitStr(rt.Replace(plan, "137216", "137217")), cases, pin)).Err == nil {
		t.Fatal("assert failed: rt.Try(isumValidate(cockpitStr(rt.Replace(plan, \"137216\", \"137217\")), cases, pin)).Err == nil")
	}
}

func Test_ImpactEvalPlanTests_ImpactEvalCorpusChecksOverlapLaneBalanceAndTraversal(t *testing.T) {
	tasks := evalImpactCases()
	data := tourRows(tasks)
	for _, change := range []string{"id", "prompt"} {
		alias := tourPut(tasks[0], change, cockpitStr("renamed"))
		result := rt.Try(impactCases(data, []jsonx.Value{alias}))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		failure, ok := result.Err.(UsageError)
		if !ok {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		if !strings.Contains(failure.Message, "overlap") {
			t.Fatal("assert failed: !strings.Contains(failure.Message, \"overlap\")")
		}
	}
	last, ok := rt.Pop(&tasks)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	result := rt.Try(impactCases(tourRows(tasks), []jsonx.Value{}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "require six tasks in each of the five lanes") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"require six tasks in each of the five lanes\")")
	}
	tasks = append(tasks, last)
	tasks[0] = tourPut(tasks[0], "files", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "../escape", B: cockpitStr("wrong")}}))
	result2 := rt.Try(impactCases(tourRows(tasks), []jsonx.Value{}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok3 := result2.Err.(UsageError)
	if !(ok3 && failure2.Message == "unsafe task path: ../escape") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"unsafe task path: ../escape\")")
	}
}

func Test_ImpactEvalPlanTests_ImpactEvalCampaignAdmissionRejectsRePinnedPublicControlsAndModelDrift(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	folder := "/repo/.scratch/impact/demo"
	if err := h.Fs.MakeDirAll(folder); err != nil {
		t.Fatal(err)
	}
	tasks := tourRows(evalImpactCases())
	if err := h.Fs.WriteText(folder+"/tasks.json", tasks.Encode()); err != nil {
		t.Fatal(err)
	}
	v, err := impactCases(tasks, []jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := isumManifest(v, cockpitNum(8))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"mode":"controls","public_controls":false}`, `{"mode":"agent","public_controls":true}`} {
		v2, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		plan := tourPut(manifest, "settings", v2)
		if err := h.Fs.WriteText(folder+"/plan.json", plan.Encode()); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(folder+"/digest.json", jsonx.Encode(reviewScoreDigest(plan))); err != nil {
			t.Fatal(err)
		}
		result := rt.Try(strategyTrial(h, "/repo", "demo"))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "model evidence requires private agent trials") {
			t.Fatal("assert failed: !(ok && failure.Message == \"model evidence requires private agent trials\")")
		}
	}
	trial, err := campaignTrialFixture("provider/one", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	trial.Rows[0] = tourPut(trial.Rows[0], "status", cockpitStr("model_drift"))
	result := rt.Try(campaignEvaluate([]ImpactTrial{trial}, 0.05))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(UsageError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !strings.Contains(failure.Message, "clean") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"clean\")")
	}
}

func Test_ImpactEvalPlanTests_ImpactEvalContractCasesCoverBothSidesOfEachBoundaryAndTypedInvalidInputs(t *testing.T) {
	spec, err := jsonx.Parse(`{"command":["subject"],"examples":[{"input":2,"output":true}],"assumptions":[{"input":"bad","output":false}],"properties":[{"kind":"integer_range","min":1,"max":3,"invalid":[null,"3",true]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	_, cases, err := contractCases(spec)
	if err != nil {
		t.Fatal(err)
	}
	incomplete, err := jsonx.Parse(`{"ok":true,"mutants":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(contractCheckResult(incomplete, 0)).Err == nil {
		t.Fatal("assert failed: rt.Try(contractCheckResult(incomplete, 0)).Err == nil")
	}
	expected := []bool{true, false, false, true, true, true, false, false, false, false}
	if len(cases) != len(expected) {
		t.Fatal("assert failed: len(cases) != len(expected)")
	}
	for i := range len(cases) {
		if !rt.Equal(cases[i].Expected.AsBool(), new(expected[i])) {
			t.Fatal("assert failed: !rt.Equal(cases[i].Expected.AsBool(), new(expected[i]))")
		}
	}
	repeat, err := jsonx.Parse(`{"command":["subject"],"examples":[],"assumptions":[],"properties":[{"kind":"idempotent","inputs":[0,3]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	_, again, err := contractCases(repeat)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(again) == 2 && again[0].Repeat && again[1].Repeat) {
		t.Fatal("assert failed: !(len(again) == 2 && again[0].Repeat && again[1].Repeat)")
	}
	tooMany, err := jsonx.Parse(`[{"kind":"integer_range","min":0,"max":1000,"invalid":[]}]`)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []jsonx.Value{cockpitObject([]rt.Tuple2[string, jsonx.Value]{}), tourPut(repeat, "unknown", jsonx.Bool(true)), tourPut(repeat, "properties", tourRows([]jsonx.Value{})), tourPut(repeat, "properties", tooMany)} {
		if rt.Try2(contractCases(invalid)).Err == nil {
			t.Fatal("assert failed: rt.Try2(contractCases(invalid)).Err == nil")
		}
	}
}
