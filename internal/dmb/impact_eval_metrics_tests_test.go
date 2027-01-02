package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactEvalMetricsTests_ImpactEvalPartialAndAbandonedTrialsRetainDenominatorsAndConfidenceCoverage(t *testing.T) {
	tValue, err := campaignTrialFixture("p/agent", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var rows []jsonx.Value
	for _, item := range tValue.Rows {
		if !ciIn([]string{"29-2", "29-5"}, boardDisplay(item, "attempt", "")) {
			rows = append(rows, item)
		}
	}
	rows[0] = tourPut(rows[0], "status", cockpitStr("abandoned"))
	result, err := isumReport(tValue.Frozen.Plan, rows, tValue.Notes, tValue.Frozen.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(result, "complete") {
		t.Fatal("assert failed: mcpBool(result, \"complete\")")
	}
	v, ok := result.Get("paired")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	v2, ok2 := result.Get("arms")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	base, ok3 := v2.Get("baseline")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	statuses, ok4 := base.Get("statuses")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v3, err := isumCount(statuses, "passed")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 88 {
		t.Fatal("assert failed: v3 != 88")
	}
	v4, err := isumCount(statuses, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	v5, err := isumCount(statuses, "abandoned")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 1 {
		t.Fatal("assert failed: v5 != 1")
	}
	v6, err := isumNumber(base, "pass_rate")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 88.0/90.0 {
		t.Fatal("assert failed: v6 != 88.0 / 90.0")
	}
	v7, ok5 := base.Get("accepted_per_worker_hour")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !v7.IsNull() {
		t.Fatal("assert failed: !v7.IsNull()")
	}
	v8, ok6 := base.Get("effort")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	v9, ok7 := v8.Get("accepted_per_operator_hour")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !v9.IsNull() {
		t.Fatal("assert failed: !v9.IsNull()")
	}
	if base.Lookup("calibration") != nil {
		t.Fatal("assert failed: base.Lookup(\"calibration\") != nil")
	}
	plan := tourPut(tValue.Frozen.Plan, "settings", tourPut(tValue.Settings, "confidence_protocol", cockpitNum(1)))
	pin := reviewScoreDigest(plan)
	row := tourPut(tourPut(tValue.Rows[0], "manifest", cockpitStr(pin)), "confidence", dlReal(0.5))
	v10, err := isumReport(plan, []jsonx.Value{row}, tValue.Notes, pin)
	if err != nil {
		t.Fatal(err)
	}
	calibrated, ok8 := v10.Get("arms")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	v11, ok9 := calibrated.Get("baseline")
	if !ok9 {
		t.Fatal(rt.NotFound{})
	}
	observed, ok10 := v11.Get("calibration")
	if !ok10 {
		t.Fatal(rt.NotFound{})
	}
	v12, err := isumCount(observed, "covered")
	if err != nil {
		t.Fatal(err)
	}
	if v12 != 1 {
		t.Fatal("assert failed: v12 != 1")
	}
	v13, err := isumCount(observed, "assigned")
	if err != nil {
		t.Fatal(err)
	}
	if v13 != 90 {
		t.Fatal("assert failed: v13 != 90")
	}
	v14, err := isumNumber(observed, "brier")
	if err != nil {
		t.Fatal(err)
	}
	if v14 != 0.25 {
		t.Fatal("assert failed: v14 != 0.25")
	}
	v15, ok11 := calibrated.Get("candidate")
	if !ok11 {
		t.Fatal(rt.NotFound{})
	}
	missing, ok12 := v15.Get("calibration")
	if !ok12 {
		t.Fatal(rt.NotFound{})
	}
	v16, err := isumCount(missing, "covered")
	if err != nil {
		t.Fatal(err)
	}
	if v16 != 0 {
		t.Fatal("assert failed: v16 != 0")
	}
	v17, err := isumCount(missing, "assigned")
	if err != nil {
		t.Fatal(err)
	}
	if v17 != 90 {
		t.Fatal("assert failed: v17 != 90")
	}
	v18, ok13 := missing.Get("brier")
	if !ok13 {
		t.Fatal(rt.NotFound{})
	}
	if !v18.IsNull() {
		t.Fatal("assert failed: !v18.IsNull()")
	}
}

func Test_ImpactEvalMetricsTests_ImpactEvalOperatorEffortAndWorkerCostsIncludeErrorsAndPairedReliability(t *testing.T) {
	tValue, err := campaignTrialFixture("p/agent", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	note, err := jsonx.Parse(`{"active_seconds":10,"review_seconds":20,"rework_seconds":10,"correction_turns":1,"interventions":2}`)
	if err != nil {
		t.Fatal(err)
	}
	for i := range len(tValue.Rows) {
		var row jsonx.Value = tValue.Rows[i]
		tValue.Notes.Insert(boardDisplay(row, "attempt", ""), note)
		ok2 := boardDisplay(row, "arm", "") == "baseline"
		if ok2 {
			v, ok := row.Get("trial")
			if !ok {
				t.Fatal(rt.NotFound{})
			}
			ok2 = rt.Equal(v, cockpitNum(2))
		}
		errorValue := ok2
		row = tourPut(row, "started", cockpitNum(10))
		var v2 int
		if errorValue {
			v2 = 18
		} else {
			v2 = 12
		}
		row = tourPut(row, "ended", cockpitNum(v2))
		if errorValue {
			row = tourPut(row, "status", cockpitStr("error"))
			row = tourPut(row, "exit", cockpitNum(9))
			row = tourPut(row, "wall_seconds", cockpitNum(8))
			row = tourPut(row, "retries", cockpitNum(2))
		}
		tValue.Rows[i] = row
	}
	plan := tourPut(tValue.Frozen.Plan, "seed", cockpitNum(8))
	pin := reviewScoreDigest(plan)
	for i := range len(tValue.Rows) {
		tValue.Rows[i] = tourPut(tValue.Rows[i], "manifest", cockpitStr(pin))
	}
	report, err := isumReport(plan, tValue.Rows, tValue.Notes, pin)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := report.Get("arms")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	base, ok2 := v.Get("baseline")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v2, err := isumNumber(base, "first_run")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1.0 {
		t.Fatal("assert failed: v2 != 1.0")
	}
	v3, err := isumNumber(base, "all_three")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0.0 {
		t.Fatal("assert failed: v3 != 0.0")
	}
	v4, err := isumNumber(base, "p95_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 8.0 {
		t.Fatal("assert failed: v4 != 8.0")
	}
	v5, err := isumNumber(base, "worker_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 360.0 {
		t.Fatal("assert failed: v5 != 360.0")
	}
	v6, err := isumNumber(base, "accepted_per_worker_hour")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 600.0 {
		t.Fatal("assert failed: v6 != 600.0")
	}
	v7, err := isumCount(base, "retries")
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 60 {
		t.Fatal("assert failed: v7 != 60")
	}
	effort, ok3 := base.Get("effort")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v8, err := isumNumber(effort, "accepted_per_operator_hour")
	if err != nil {
		t.Fatal(err)
	}
	if v8 != 60.0 {
		t.Fatal("assert failed: v8 != 60.0")
	}
	v9, err := isumCount(effort, "correction_turns")
	if err != nil {
		t.Fatal(err)
	}
	if v9 != 90 {
		t.Fatal("assert failed: v9 != 90")
	}
	v10, err := isumNumber(report, "elapsed_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if v10 != 8.0 {
		t.Fatal("assert failed: v10 != 8.0")
	}
	v11, ok4 := report.Get("paired")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	bounds := rulesRows(v11, "task_bootstrap_95")
	if !(len(bounds) == 2 && rt.Equal(bounds[0].AsFloat(), new(float64(1.0/3.0))) && rt.Equal(bounds[1], bounds[0])) {
		t.Fatal("assert failed: !(len(bounds) == 2 && rt.Equal(bounds[0].AsFloat(), new(float64(1.0 / 3.0))) && rt.Equal(bounds[1], bounds[0]))")
	}
	tValue.Notes.Insert("0-0", tourPut(note, "active_seconds", dlReal(-1.0)))
	result := rt.Try(isumReport(plan, tValue.Rows, tValue.Notes, pin))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok5 := result.Err.(UsageError)
	if !ok5 {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !strings.Contains(failure.Message, "active_seconds") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"active_seconds\")")
	}
}

func Test_ImpactEvalMetricsTests_ImpactEvalRejectsMismatchedTaintedUnmeasuredAndDuplicateAttempts(t *testing.T) {
	tValue, err := campaignTrialFixture("p/agent", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	mutations, err := jsonx.Parse(`{"oracle_passed":false,"contaminated":true,"exit":1,"models":["other"],"arm":"foreign","wall_seconds":1e999,"manifest":"stale"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range ompKeys(mutations) {
		v2 := tValue.Rows[0]
		v, ok := mutations.Get(key)
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		row := tourPut(v2, key, v)
		if rt.Try(isumReport(tValue.Frozen.Plan, []jsonx.Value{row}, tValue.Notes, tValue.Frozen.Digest)).Err == nil {
			t.Fatal("assert failed: rt.Try(isumReport(tValue.Frozen.Plan, []jsonx.Value{row}, tValue.Notes, tValue.Frozen.Digest)).Err == nil")
		}
	}
	tValue.Rows = append(tValue.Rows, tValue.Rows[0])
	result := rt.Try(isumReport(tValue.Frozen.Plan, tValue.Rows, tValue.Notes, tValue.Frozen.Digest))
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
	if !strings.Contains(failure.Message, "duplicate") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"duplicate\")")
	}
}

func Test_ImpactEvalMetricsTests_ImpactEvalFailedAttemptsCostTokensAndUnknownCorrectionsStayUnknown(t *testing.T) {
	tValue, err := campaignTrialFixture("p/agent", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var notes rt.Map[string, jsonx.Value]
	note, err := jsonx.Parse(`{"active_seconds":1,"review_seconds":1,"rework_seconds":1,"correction_turns":1,"interventions":1}`)
	if err != nil {
		t.Fatal(err)
	}
	var rows []jsonx.Value
	for _, item := range tValue.Rows {
		if boardDisplay(item, "arm", "") != "baseline" {
			continue
		}
		row := tourPut(item, "tokens", cockpitNum(200))
		notes.Insert(boardDisplay(item, "attempt", ""), note)
		rows = append(rows, tourPut(row, "verification_seconds", dlReal(0.5)))
	}
	rows[0] = tourPut(rows[0], "status", cockpitStr("failed"))
	arm, err := isumArm(rows, notes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumNumber(arm, "tokens_per_verified")
	if err != nil {
		t.Fatal(err)
	}
	if v != 18000.0/89.0 {
		t.Fatal("assert failed: v != 18000.0 / 89.0")
	}
	v2, ok := arm.Get("effort")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3, err := isumNumber(v2, "corrections_per_verified")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 90.0/89.0 {
		t.Fatal("assert failed: v3 != 90.0 / 89.0")
	}
	v4, err := isumNumber(arm, "verification_seconds")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 45.0 {
		t.Fatal("assert failed: v4 != 45.0")
	}
	notes.Remove(boardDisplay(rows[0], "attempt", ""))
	fields := decisionFields(rows[0])
	fields.Remove("tokens")
	rows[0] = rulesObj(fields)
	partial, err := isumArm(rows, notes)
	if err != nil {
		t.Fatal(err)
	}
	v5, ok2 := partial.Get("tokens_per_verified")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !v5.IsNull() {
		t.Fatal("assert failed: !v5.IsNull()")
	}
	v6, ok3 := partial.Get("effort")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v7, ok4 := v6.Get("corrections_per_verified")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !v7.IsNull() {
		t.Fatal("assert failed: !v7.IsNull()")
	}
	rows[0] = tourPut(rows[0], "tokens", dlReal(-1.0))
	result := rt.Try(isumArm(rows, notes))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok5 := result.Err.(UsageError)
	if !ok5 {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !strings.Contains(failure.Message, "tokens") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"tokens\")")
	}
}

func Test_ImpactEvalMetricsTests_ImpactEvalDashboardCompletionStillReportsAllFailedAndContaminatedAttempts(t *testing.T) {
	tValue, err := campaignTrialFixture("p/agent", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var rows []jsonx.Value
	for _, item := range tValue.Rows {
		var status string
		v, ok := item.Get("trial")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if rt.Equal(v, cockpitNum(3)) {
			status = "contaminated"
		} else {
			status = "error"
		}
		row := tourPut(item, "status", cockpitStr(status))
		row = tourPut(row, "tokens", cockpitNum(10))
		row = tourPut(row, "cost", dlReal(0.25))
		rows = append(rows, tourPut(row, "verification_seconds", dlReal(0.5)))
	}
	plan := tourPut(tValue.Frozen.Plan, "seed", cockpitNum(7))
	pin := reviewScoreDigest(plan)
	for i := range len(rows) {
		rows[i] = tourPut(rows[i], "manifest", cockpitStr(pin))
	}
	v, err := isumReport(plan, rows, tValue.Notes, pin)
	if err != nil {
		t.Fatal(err)
	}
	report := impactPublicReport(v)
	if !mcpBool(report, "complete") {
		t.Fatal("assert failed: !mcpBool(report, \"complete\")")
	}
	for _, name := range []string{"baseline", "candidate"} {
		v2, ok := report.Get("arms")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		arm, ok2 := v2.Get(name)
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		v3, err := isumNumber(arm, "pass_rate")
		if err != nil {
			t.Fatal(err)
		}
		if v3 != 0.0 {
			t.Fatal("assert failed: v3 != 0.0")
		}
		counts, ok3 := arm.Get("statuses")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		v4, err := isumCount(counts, "error")
		if err != nil {
			t.Fatal(err)
		}
		if v4 != 60 {
			t.Fatal("assert failed: v4 != 60")
		}
		v5, err := isumCount(counts, "contaminated")
		if err != nil {
			t.Fatal(err)
		}
		if v5 != 30 {
			t.Fatal("assert failed: v5 != 30")
		}
		v6, err := isumNumber(arm, "cost_estimate")
		if err != nil {
			t.Fatal(err)
		}
		if v6 != 22.5 {
			t.Fatal("assert failed: v6 != 22.5")
		}
		v7, err := isumCount(arm, "tokens")
		if err != nil {
			t.Fatal(err)
		}
		if v7 != 900 {
			t.Fatal("assert failed: v7 != 900")
		}
		v8, err := isumNumber(arm, "verification_seconds")
		if err != nil {
			t.Fatal(err)
		}
		if v8 != 45.0 {
			t.Fatal("assert failed: v8 != 45.0")
		}
		v9, ok4 := arm.Get("tokens_per_verified")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		if !v9.IsNull() {
			t.Fatal("assert failed: !v9.IsNull()")
		}
	}
}
