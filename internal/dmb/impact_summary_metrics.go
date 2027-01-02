package dmb

import (
	"math"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func isumNumber(row jsonx.Value, key string) (float64, error) {
	v, _ := row.Get(key)
	n := rt.Or(v.AsFloat(), -1.0)
	if n < 0.0 || !rt.IsFinite(n) {
		return 0, UsageError{Message: "invalid measurement: " + key}
	}
	return n, nil
}

func isumCount(row jsonx.Value, key string) (int, error) {
	v, _ := row.Get(key)
	found := v.AsInt()
	if found == nil {
		return 0, UsageError{Message: "invalid measurement: " + key}
	}
	return *found, nil
}

func isumPlus(total, value int, key string) (int, error) {
	if total > math.MaxInt-value {
		return 0, UsageError{Message: "measurement overflow: " + key}
	}
	return total + value, nil
}

func isumFinite(n float64, key string) (float64, error) {
	if !rt.IsFinite(n) {
		return 0, UsageError{Message: "measurement overflow: " + key}
	}
	return n, nil
}

func isumRate(passed int, seconds float64, complete bool) (jsonx.Value, error) {
	if !complete || seconds == 0.0 {
		return jsonx.Value{}, nil
	}
	v, err := isumFinite(3600.0*float64(passed)/seconds, "hourly rate")
	if err != nil {
		return jsonx.Value{}, err
	}
	return dlReal(v), nil
}

type ImpactMeasure struct {
	Count   int
	Integer int
	Real    *float64
}

func isumMeasure(m *ImpactMeasure, row jsonx.Value, key string) error {
	value, _ := row.Get(key)
	if value.IsNull() {
		return nil
	}
	m.Count++
	if m.Real == nil && value.AsInt() != nil {
		v, err := isumCount(row, key)
		if err != nil {
			return err
		}
		v2, err := isumPlus(m.Integer, v, key)
		if err != nil {
			return err
		}
		m.Integer = v2
	} else {
		if key == "tokens" {
			return UsageError{Message: "invalid measurement: tokens"}
		}
		found := m.Real
		if found == nil {
			found = new(float64(m.Integer))
		}
		v, err := isumNumber(row, key)
		if err != nil {
			return err
		}
		v2, err := isumFinite(*found+v, key)
		if err != nil {
			return err
		}
		m.Real = new(v2)
	}
	return nil
}

func isumTotal(m ImpactMeasure, needed int) jsonx.Value {
	if m.Count < needed {
		return jsonx.Value{}
	}
	if m.Real != nil {
		return dlReal(*m.Real)
	}
	return cockpitNum(m.Integer)
}

func isumTokens(group jsonx.Value) (jsonx.Value, error) {
	rows, err := impactSummaryArray(group, "expected rows in token group")
	if err != nil {
		return jsonx.Value{}, err
	}
	m := ImpactMeasure{}
	for _, row := range rows {
		if err := isumMeasure(&m, row, "tokens"); err != nil {
			return jsonx.Value{}, err
		}
	}
	if len(rows) == 0 {
		return jsonx.Value{}, nil
	}
	return isumTotal(m, len(rows)), nil
}

type ImpactEffort struct {
	Active   float64
	Review   float64
	Rework   float64
	Turns    int
	Manual   int
	Recorded int
}

func isumNote(note jsonx.Value) (ImpactEffort, error) {
	fields := decisionFields(note)
	for _, key := range []string{"active_seconds", "review_seconds", "rework_seconds", "correction_turns", "interventions"} {
		if fields.Len() != 5 || !fields.Has(key) {
			return ImpactEffort{}, UsageError{Message: "record every effort field, using explicit zero for no intervention"}
		}
	}
	v, err := isumNumber(note, "active_seconds")
	if err != nil {
		return ImpactEffort{}, err
	}
	v2, err := isumNumber(note, "review_seconds")
	if err != nil {
		return ImpactEffort{}, err
	}
	v3, err := isumNumber(note, "rework_seconds")
	if err != nil {
		return ImpactEffort{}, err
	}
	v4, err := isumCount(note, "correction_turns")
	if err != nil {
		return ImpactEffort{}, err
	}
	v5, err := isumCount(note, "interventions")
	if err != nil {
		return ImpactEffort{}, err
	}
	return ImpactEffort{Active: v, Review: v2, Rework: v3, Turns: v4, Manual: v5}, nil
}

func isumID(row jsonx.Value) (string, error) {
	found := hookString(row, "attempt")
	if found == nil {
		return "", UsageError{Message: "missing attempt ID"}
	}
	return *found, nil
}

func isumEffort(rows []jsonx.Value, notes rt.Map[string, jsonx.Value], passed int) (jsonx.Value, error) {
	e := ImpactEffort{}
	for _, row := range rows {
		id, err := isumID(row)
		if err != nil {
			return jsonx.Value{}, err
		}
		note, ok := notes.Get(id)
		if !ok {
			continue
		}
		n, err := isumNote(note)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, err := isumFinite(e.Active+n.Active, "active_seconds")
		if err != nil {
			return jsonx.Value{}, err
		}
		e.Active = v
		v2, err := isumFinite(e.Review+n.Review, "review_seconds")
		if err != nil {
			return jsonx.Value{}, err
		}
		e.Review = v2
		v3, err := isumFinite(e.Rework+n.Rework, "rework_seconds")
		if err != nil {
			return jsonx.Value{}, err
		}
		e.Rework = v3
		v4, err := isumPlus(e.Turns, n.Turns, "correction_turns")
		if err != nil {
			return jsonx.Value{}, err
		}
		e.Turns = v4
		v5, err := isumPlus(e.Manual, n.Manual, "interventions")
		if err != nil {
			return jsonx.Value{}, err
		}
		e.Manual = v5
		e.Recorded++
	}
	total, err := isumFinite(e.Active+e.Review+e.Rework, "operator seconds")
	if err != nil {
		return jsonx.Value{}, err
	}
	complete := e.Recorded == len(rows)
	var ratio jsonx.Value
	if complete && passed > 0 {
		ratio = dlReal(float64(e.Turns) / float64(passed))
	} else {
		ratio = jsonx.Value{}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "active_seconds", B: dlReal(e.Active)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "review_seconds", B: dlReal(e.Review)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "rework_seconds", B: dlReal(e.Rework)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "correction_turns", B: cockpitNum(e.Turns)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "interventions", B: cockpitNum(e.Manual)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "recorded", B: cockpitNum(e.Recorded)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "complete", B: jsonx.Bool(complete)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "corrections_per_verified", B: ratio}
	v, err := isumRate(passed, total, complete)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, v7, v8, v9, rt.Tuple2[string, jsonx.Value]{A: "accepted_per_operator_hour", B: v}}), nil
}

type ImpactArm struct {
	Statuses     rt.Map[string, int]
	Successes    rt.Map[string, int]
	Retried      rt.Set[string]
	First        int
	FirstPassed  int
	Durations    []float64
	Counts       rt.Map[string, int]
	Tokens       ImpactMeasure
	Cost         ImpactMeasure
	Verification ImpactMeasure
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ImpactArm) SetDefaults() {
	v.Tokens = ImpactMeasure{}
	v.Cost = ImpactMeasure{}
	v.Verification = ImpactMeasure{}
}

func isumObserve(arm *ImpactArm, row jsonx.Value) error {
	found := hookString(row, "status")
	if found == nil {
		return UsageError{Message: "missing attempt status"}
	}
	status := *found
	found2 := hookString(row, "task")
	if found2 == nil {
		return UsageError{Message: "missing task ID"}
	}
	task := *found2
	v, err := isumCount(row, "trial")
	if err != nil {
		return err
	}
	first := v == 1
	count, _ := arm.Statuses.Get(status)
	arm.Statuses.Insert(status, count+1)
	if first {
		arm.First++
	}
	if status == "passed" {
		if first {
			arm.FirstPassed++
		}
		old, _ := arm.Successes.Get(task)
		arm.Successes.Insert(task, old+1)
	}
	v2, _ := row.Get("wall_seconds")
	if !v2.IsNull() {
		v3, err := isumNumber(row, "wall_seconds")
		if err != nil {
			return err
		}
		arm.Durations = append(arm.Durations, v3)
	}
	for _, key := range []string{"tool_calls", "helper_calls", "retries", "tool_denials"} {
		v4, v5 := row.Get(key)
		if rt.TryOK(v4, v5, rt.NotFound{}).Err != nil {
			continue
		}
		value, err := isumCount(row, key)
		if err != nil {
			return err
		}
		old2, _ := arm.Counts.Get(key)
		v6, err := isumPlus(old2, value, key)
		if err != nil {
			return err
		}
		arm.Counts.Insert(key, v6)
		if key == "retries" && value != 0 {
			arm.Retried.Insert(task)
		}
	}
	if err := isumMeasure(&arm.Tokens, row, "tokens"); err != nil {
		return err
	}
	if err := isumMeasure(&arm.Cost, row, "cost"); err != nil {
		return err
	}
	if err := isumMeasure(&arm.Verification, row, "verification_seconds"); err != nil {
		return err
	}
	return nil
}

func isumArm(rows []jsonx.Value, notes rt.Map[string, jsonx.Value]) (jsonx.Value, error) {
	a := ImpactArm{Tokens: ImpactMeasure{}, Cost: ImpactMeasure{}, Verification: ImpactMeasure{}}
	for _, row := range rows {
		if err := isumObserve(&a, row); err != nil {
			return jsonx.Value{}, err
		}
	}
	if a.First == 0 {
		return jsonx.Value{}, UsageError{Message: "impact arm has no first trials"}
	}
	slices.SortStableFunc(a.Durations, func(x float64, y float64) int {
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return 0
	})
	timed := len(a.Durations)
	// Rust's floating-point Sum uses negative zero as the additive identity.
	var total float64 = math.Copysign(0, -1)
	for _, duration := range a.Durations {
		v, err := isumFinite(total+duration, "worker_seconds")
		if err != nil {
			return jsonx.Value{}, err
		}
		total = v
	}
	passed, _ := a.Statuses.Get("passed")
	assigned := len(rows)
	var median jsonx.Value = jsonx.Value{}
	var p95 jsonx.Value = jsonx.Value{}
	if timed > 0 {
		median = dlReal((a.Durations[(timed-1)/2] + a.Durations[timed/2]) / 2.0)
		if timed == 1 {
			median = dlReal(a.Durations[0])
		}
		p95 = dlReal(a.Durations[timed-timed/20-1])
	}
	three := 0
	for _, key := range slices.Clone(a.Successes.Keys()) {
		v, _ := a.Successes.Get(key)
		if v == 3 {
			three++
		}
	}
	var ratio jsonx.Value = jsonx.Value{}
	if a.Tokens.Count == assigned && passed > 0 {
		ratio = dlReal(float64(a.Tokens.Integer) / float64(passed))
	}
	statuses, err := jsonx.Parse(jsonx.Encode(a.Statuses))
	if err != nil {
		statuses = jsonx.Value{}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "assigned", B: cockpitNum(assigned)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "statuses", B: statuses}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "pass_rate", B: dlReal(float64(passed) / float64(assigned))}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "first_run", B: dlReal(float64(a.FirstPassed) / float64(a.First))}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "all_three", B: dlReal(float64(three) / float64(a.First))}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "observed_cost", B: isumTotal(a.Cost, 1)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "observed_tokens", B: isumTotal(a.Tokens, 1)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "observed_verification_seconds", B: isumTotal(a.Verification, 1)}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "timed", B: cockpitNum(timed)}
	v11 := rt.Tuple2[string, jsonx.Value]{A: "worker_seconds", B: outcomeJudgeReal(total)}
	v12 := rt.Tuple2[string, jsonx.Value]{A: "p50_seconds", B: median}
	v13 := rt.Tuple2[string, jsonx.Value]{A: "p95_seconds", B: p95}
	v, err := isumRate(passed, total, timed == assigned)
	if err != nil {
		return jsonx.Value{}, err
	}
	v15 := rt.Tuple2[string, jsonx.Value]{A: "accepted_per_worker_hour", B: v}
	v14, _ := a.Counts.Get("tool_calls")
	v17 := rt.Tuple2[string, jsonx.Value]{A: "tool_calls", B: cockpitNum(v14)}
	v16, _ := a.Counts.Get("helper_calls")
	v19 := rt.Tuple2[string, jsonx.Value]{A: "helper_calls", B: cockpitNum(v16)}
	v18, _ := a.Counts.Get("retries")
	v21 := rt.Tuple2[string, jsonx.Value]{A: "retries", B: cockpitNum(v18)}
	v20, _ := a.Counts.Get("tool_denials")
	v23 := rt.Tuple2[string, jsonx.Value]{A: "tool_denials", B: cockpitNum(v20)}
	v24 := rt.Tuple2[string, jsonx.Value]{A: "cost_estimate", B: isumTotal(a.Cost, assigned)}
	v25 := rt.Tuple2[string, jsonx.Value]{A: "verification_seconds", B: isumTotal(a.Verification, assigned)}
	v26 := rt.Tuple2[string, jsonx.Value]{A: "tokens", B: isumTotal(a.Tokens, assigned)}
	v27 := rt.Tuple2[string, jsonx.Value]{A: "tokens_per_verified", B: ratio}
	v28 := rt.Tuple2[string, jsonx.Value]{A: "retried_tasks", B: cockpitNum(a.Retried.Len())}
	v22, err := isumEffort(rows, notes, passed)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, v7, v8, v9, v10, v11, v12, v13, v15, v17, v19, v21, v23, v24, v25, v26, v27, v28, rt.Tuple2[string, jsonx.Value]{A: "effort", B: v22}}), nil
}
