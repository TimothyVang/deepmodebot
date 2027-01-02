package dmb

import (
	"encoding/hex"
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactSummaryTests_ImpactEffortsBindExactlyOnePinnedAssignmentAndPreserveAnExistingNote(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	root := "/repo"
	run := nativeJoin(root, ".scratch/impact/run")
	folder := nativeJoin(run, "a001")
	if err := h.Fs.MakeDirAll(folder); err != nil {
		t.Fatal(err)
	}
	raw := `{"assignments":[{"attempt":"a001","arm":"baseline"}]}`
	digest := hex.EncodeToString(rt.SHA256([]byte(raw)))
	if err := h.Fs.WriteText(nativeJoin(run, "digest.json"), jsonx.Encode(digest)); err != nil {
		t.Fatal(err)
	}
	started := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr("a001")}, rt.Tuple2[string, jsonx.Value]{A: "arm", B: cockpitStr("candidate")}, rt.Tuple2[string, jsonx.Value]{A: "manifest", B: cockpitStr(digest)}})
	path := nativeJoin(folder, "started.json")
	if err := h.Fs.WriteText(path, started.Encode()); err != nil {
		t.Fatal(err)
	}
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr("a001")}, rt.Tuple2[string, jsonx.Value]{A: "run_id", B: cockpitStr("run")}, rt.Tuple2[string, jsonx.Value]{A: "expected_plan_json", B: cockpitStr(raw)}})
	note, err := jsonx.Parse(`{"active_seconds":0.5,"review_seconds":0,"rework_seconds":0,"correction_turns":2,"interventions":0}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.TryUnit(isumWriteEffort(h, root, packet, note))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "started attempt does not match the pinned assignment") {
		t.Fatal("assert failed: !(ok && failure.Message == \"started attempt does not match the pinned assignment\")")
	}
	if fileExists(h, nativeJoin(folder, "effort.json")) {
		t.Fatal("assert failed: fileExists(h, nativeJoin(folder, \"effort.json\"))")
	}
	if err := h.Fs.WriteText(path, tourPut(started, "arm", cockpitStr("baseline")).Encode()); err != nil {
		t.Fatal(err)
	}
	if err := isumWriteEffort(h, root, packet, note); err != nil {
		t.Fatal(err)
	}
	v, err := impactReadObject(h, folder, "effort.json")
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(jsonx.Value{})
	}
	var original jsonx.Value = *found
	if boardDisplay(original, "manifest", "") != digest {
		t.Fatal("assert failed: boardDisplay(original, \"manifest\", \"\") != digest")
	}
	if boardDisplay(original, "attempt", "") != "a001" {
		t.Fatal("assert failed: boardDisplay(original, \"attempt\", \"\") != \"a001\"")
	}
	v2, err := isumNumber(original, "active_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0.5 {
		t.Fatal("assert failed: v2 != 0.5")
	}
	changed := tourPut(note, "active_seconds", cockpitNum(1))
	if rt.TryUnit(isumWriteEffort(h, root, packet, changed)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(isumWriteEffort(h, root, packet, changed)).Err == nil")
	}
	v3, err := impactReadObject(h, folder, "effort.json")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v3, new(original)) {
		t.Fatal("assert failed: !rt.Equal(v3, new(original))")
	}
	v4, err := h.Fs.List(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(v4) != 2 {
		t.Fatal("assert failed: len(v4) != 2")
	}
	ambiguous := `{"assignments":[{"attempt":"a001","arm":"baseline"},{"attempt":"a001","arm":"candidate"}]}`
	pin := hex.EncodeToString(rt.SHA256([]byte(ambiguous)))
	result2 := rt.Try(isumBoundNote(ambiguous, pin, "a001", started, note))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "duplicate pinned attempt ID") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"duplicate pinned attempt ID\")")
	}
}

func Test_ImpactSummaryTests_ImpactEffortRequiresExplicitSecondsAndIntegerInterventions(t *testing.T) {
	note, err := jsonx.Parse(`{"active_seconds":0.5,"review_seconds":0,"rework_seconds":0,"correction_turns":2,"interventions":0}`)
	if err != nil {
		t.Fatal(err)
	}
	n, err := isumNote(note)
	if err != nil {
		t.Fatal(err)
	}
	if !(n.Active == 0.5 && n.Review == 0.0 && n.Rework == 0.0 && n.Turns == 2 && n.Manual == 0) {
		t.Fatal("assert failed: !(n.Active == 0.5 && n.Review == 0.0 && n.Rework == 0.0 && n.Turns == 2 && n.Manual == 0)")
	}
	typo, err := jsonx.Parse(rt.Replace(note.Encode(), "interventions", "intervention"))
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(isumNote(typo))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "record every effort field, using explicit zero for no intervention") {
		t.Fatal("assert failed: !(ok && failure.Message == \"record every effort field, using explicit zero for no intervention\")")
	}
	result2 := rt.Try(isumNote(tourPut(note, "correction_turns", dlReal(1.5))))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "invalid measurement: correction_turns") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"invalid measurement: correction_turns\")")
	}
	result3 := rt.Try(isumNote(tourPut(note, "active_seconds", jsonx.Bool(false))))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "invalid measurement: active_seconds") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"invalid measurement: active_seconds\")")
	}
}

func Test_ImpactSummaryTests_ImpactPairsRetainTaskOrderAndRejectRepeatedOrMissingTrials(t *testing.T) {
	var rows []jsonx.Value
	for _, task := range []string{"z", "a"} {
		for _, arm := range []string{"baseline", "candidate"} {
			for i := 1; i < 4; i++ {
				var status string
				if task == "z" && arm == "candidate" {
					status = "passed"
				} else {
					status = "failed"
				}
				rows = append(rows, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(task)}, rt.Tuple2[string, jsonx.Value]{A: "arm", B: cockpitStr(arm)}, rt.Tuple2[string, jsonx.Value]{A: "trial", B: cockpitNum(i)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(status)}}))
			}
		}
	}
	pairs, err := isumPairs(rows)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(pairs) == 2 && pairs[0] == 3 && pairs[1] == 0) {
		t.Fatal("assert failed: !(len(pairs) == 2 && pairs[0] == 3 && pairs[1] == 0)")
	}
	last, ok := rt.Pop(&rows)
	if !ok {
		last = jsonx.Value{}
	}
	result := rt.Try(isumPairs(rows))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "impact bootstrap requires three trials per task and arm") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"impact bootstrap requires three trials per task and arm\")")
	}
	rows = append(rows, tourPut(last, "trial", cockpitNum(1)))
	result2 := rt.Try(isumPairs(rows))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok3 := result2.Err.(UsageError)
	if !(ok3 && failure2.Message == "duplicate paired trial for a") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"duplicate paired trial for a\")")
	}
}

func Test_ImpactSummaryTests_ImpactPlanAdmissionChecksTheModelAndMode(t *testing.T) {
	plan, err := jsonx.Parse(`{"settings":{},"assignments":[{"attempt":"a"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	record, err := jsonx.Parse(`{"attempt":"a","manifest":"pin","status":"passed","exit":0,"contaminated":false,"oracle_passed":true,"wall_seconds":1}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(isumIndexes(plan, []jsonx.Value{record}, "pin"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "invalid impact plan mode") {
		t.Fatal("assert failed: !(ok && failure.Message == \"invalid impact plan mode\")")
	}
	v, err := jsonx.Parse(`{"mode":"agent","model":"provider/model"}`)
	if err != nil {
		t.Fatal(err)
	}
	agent := tourPut(plan, "settings", v)
	result2 := rt.Try(isumIndexes(agent, []jsonx.Value{record}, "pin"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "model drift in successful attempt: a") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"model drift in successful attempt: a\")")
	}
	bound := tourPut(record, "models", modelList([]string{"provider/model"}))
	v2, err := isumIndexes(agent, []jsonx.Value{bound}, "pin")
	if err != nil {
		t.Fatal(err)
	}
	v3, ok3 := v2.Get("a")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
}

func Test_ImpactSummaryTests_ImpactSummaryPreservesIntegerTotalsAndSubnormalMedians(t *testing.T) {
	first, err := jsonx.Parse(`{"attempt":"a","task":"t","trial":1,"status":"failed","wall_seconds":5e-324,"cost":9007199254740993}`)
	if err != nil {
		t.Fatal(err)
	}
	second, err := jsonx.Parse(`{"attempt":"b","task":"t","trial":2,"status":"missing","cost":1}`)
	if err != nil {
		t.Fatal(err)
	}
	var notes rt.Map[string, jsonx.Value]
	result, err := isumArm([]jsonx.Value{first, second}, notes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumCount(result, "cost_estimate")
	if err != nil {
		t.Fatal(err)
	}
	if v != 9007199254740994 {
		t.Fatal("assert failed: v != 9007199254740994")
	}
	v2, err := isumNumber(result, "p50_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != math.Float64frombits(uint64(1)) {
		t.Fatal("assert failed: v2 != math.Float64frombits(uint64(1))")
	}
	v3, ok := result.Get("accepted_per_worker_hour")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	passed := tourPut(first, "status", cockpitStr("passed"))
	result2 := rt.Try(isumArm([]jsonx.Value{passed}, notes))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure.Message == "measurement overflow: hourly rate") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"measurement overflow: hourly rate\")")
	}
}

func Test_ImpactSummaryTests_ImpactTokenCompletenessDistinguishesZeroAndMissingMeasurements(t *testing.T) {
	v, err := jsonx.Parse("[{\"tokens\":0}]")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := isumTokens(v)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, cockpitNum(0)) {
		t.Fatal("assert failed: !rt.Equal(v2, cockpitNum(0))")
	}
	v3, err := jsonx.Parse("[{\"tokens\":5},{}]")
	if err != nil {
		t.Fatal(err)
	}
	v4, err := isumTokens(v3)
	if err != nil {
		t.Fatal(err)
	}
	if !v4.IsNull() {
		t.Fatal("assert failed: !v4.IsNull()")
	}
	group, err := jsonx.Parse(`[{"tokens":18446744073709551615},{"tokens":1}]`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(isumTokens(group))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "measurement overflow: tokens") {
		t.Fatal("assert failed: !(ok && failure.Message == \"measurement overflow: tokens\")")
	}
}

func Test_ImpactSummaryTests_ImpactPinnedReportCountsUnobservedAssignmentsAndBindsEveryCase(t *testing.T) {
	cases := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr("{}")}})
	manifest, err := isumManifest(cases, cockpitNum(42))
	if err != nil {
		t.Fatal(err)
	}
	plan := tourPut(manifest, "settings", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr("controls")}}))
	raw := orderedJSON(plan)
	digest := hex.EncodeToString(rt.SHA256([]byte(raw)))
	validated, err := isumValidate(cockpitStr(raw), cases, cockpitStr(digest))
	if err != nil {
		t.Fatal(err)
	}
	summary, err := isumReport(validated, []jsonx.Value{}, rt.Map[string, jsonx.Value]{}, digest)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumCount(summary, "assigned")
	if err != nil {
		t.Fatal(err)
	}
	if v != 6 {
		t.Fatal("assert failed: v != 6")
	}
	v2, ok := summary.Get("complete")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsBool(), new(false))")
	}
	v3, ok2 := summary.Get("paired")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	v4, ok3 := summary.Get("arms")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok4 := v4.Get("baseline")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	statuses, ok5 := v5.Get("statuses")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	v6, err := isumCount(statuses, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 3 {
		t.Fatal("assert failed: v6 != 3")
	}
	changed := tourPut(cases, "task", cockpitStr("[]"))
	if rt.Try(isumValidate(cockpitStr(raw), changed, cockpitStr(digest))).Err == nil {
		t.Fatal("assert failed: rt.Try(isumValidate(cockpitStr(raw), changed, cockpitStr(digest))).Err == nil")
	}
}
