package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func isumAdmit(record, assignment jsonx.Value, model, id string) error {
	if !impactContains(record, assignment) {
		return UsageError{Message: "arm/task identity changed for " + id}
	}
	status := boardDisplay(record, "status", "")
	if status == "abandoned" {
		return nil
	}
	if !ciIn([]string{"passed", "failed", "blocked", "error", "contaminated", "model_drift"}, status) {
		return UsageError{Message: "invalid terminal status for " + id}
	}
	if rt.Try(isumNumber(record, "wall_seconds")).Err != nil {
		return UsageError{Message: "invalid elapsed time: " + id}
	}
	if status != "passed" {
		return nil
	}
	if model != "" {
		v, _ := record.Get("models")
		if !rt.Equal(v, modelList([]string{model})) {
			return UsageError{Message: "model drift in successful attempt: " + id}
		}
	}
	code, _ := record.Get("exit")
	ok4 := !evalInteger(code) || !rt.Equal(code.AsInt64(), new(int64(0)))
	if !ok4 {
		v2, _ := record.Get("contaminated")
		ok4 = !rt.Equal(v2.AsBool(), new(false))
	}
	if ok4 || !mcpBool(record, "oracle_passed") {
		return UsageError{Message: "inconsistent claimed success: " + id}
	}
	return nil
}

func isumIndexes(plan jsonx.Value, records []jsonx.Value, binding string) (rt.Map[string, int], error) {
	settings, _ := plan.Get("settings")
	mode := boardDisplay(settings, "mode", "")
	model := ""
	if mode == "agent" {
		model = boardDisplay(settings, "model", "")
		if model == "" {
			return rt.Map[string, int]{}, UsageError{Message: "missing plan model"}
		}
	} else if mode != "controls" {
		return rt.Map[string, int]{}, UsageError{Message: "invalid impact plan mode"}
	}
	v, _ := plan.Get("assignments")
	assignments, err := impactSummaryArray(v, "expected impact assignments")
	if err != nil {
		return rt.Map[string, int]{}, err
	}
	var expected rt.Map[string, int]
	for i := range len(assignments) {
		id, err := isumID(assignments[i])
		if err != nil {
			return rt.Map[string, int]{}, err
		}
		if expected.Has(id) {
			return rt.Map[string, int]{}, UsageError{Message: "duplicate attempt in impact plan"}
		}
		expected.Insert(id, i)
	}
	var indexed rt.Map[string, int]
	for i := range len(records) {
		id, err := isumID(records[i])
		if err != nil {
			return rt.Map[string, int]{}, err
		}
		errorValue := "duplicate, foreign or unbound attempt: " + id
		index, ok3 := expected.Get(id)
		if !ok3 {
			return rt.Map[string, int]{}, UsageError{Message: errorValue}
		}
		if !rt.Equal(hookString(records[i], "manifest"), new(binding)) || indexed.Has(id) {
			return rt.Map[string, int]{}, UsageError{Message: errorValue}
		}
		if err := isumAdmit(records[i], assignments[index], model, id); err != nil {
			return rt.Map[string, int]{}, err
		}
		indexed.Insert(id, i)
	}
	return indexed, nil
}

func isumElapsed(rows []jsonx.Value) (jsonx.Value, error) {
	var lo float64
	var hi float64
	seen := false
	for _, row := range rows {
		v, v2 := row.Get("ended")
		if rt.TryOK(v, v2, rt.NotFound{}).Err != nil {
			continue
		}
		start, err := isumNumber(row, "started")
		if err != nil {
			return jsonx.Value{}, err
		}
		end, err := isumNumber(row, "ended")
		if err != nil {
			return jsonx.Value{}, err
		}
		if !seen || start < lo {
			lo = start
		}
		if !seen || end > hi {
			hi = end
		}
		seen = true
	}
	if seen {
		return dlReal(hi - lo), nil
	}
	return jsonx.Value{}, nil
}

func isumPairs(rows []jsonx.Value) ([]int64, error) {
	var tasks rt.Map[string, int]
	var masks []int
	var differences []int64
	for _, row := range rows {
		task, trial, err := isumPairKey(row)
		if err != nil {
			return nil, err
		}
		arm := boardDisplay(row, "arm", "")
		if arm != "baseline" && arm != "candidate" {
			return nil, UsageError{Message: "invalid impact assignment arm"}
		}
		index, ok2 := tasks.Get(task)
		if !ok2 {
			index = len(masks)
		}
		if index == len(masks) {
			tasks.Insert(task, index)
			masks = append(masks, 0)
			differences = append(differences, 0)
		}
		var offset int
		if arm == "baseline" {
			offset = 0
		} else {
			offset = 3
		}
		bit := int(1) << (offset + trial - 1)
		if masks[index]&bit != 0 {
			return nil, UsageError{Message: "duplicate paired trial for " + task}
		}
		masks[index] = masks[index] | bit
		if boardDisplay(row, "status", "") == "passed" {
			if arm == "baseline" {
				differences[index]--
			} else {
				differences[index]++
			}
		}
	}
	if len(masks) == 0 || len(rows) != 6*len(masks) {
		return nil, UsageError{Message: "impact bootstrap requires three trials per task and arm"}
	}
	return differences, nil
}

func isumPairKey(row jsonx.Value) (string, int, error) {
	found := hookString(row, "task")
	if found == nil {
		return "", 0, UsageError{Message: "missing task ID"}
	}
	task := *found
	v, _ := row.Get("trial")
	trial := rt.Or(v.AsInt(), 0)
	if trial < 1 || trial > 3 {
		return "", 0, UsageError{Message: "expected trial 1, 2, or 3"}
	}
	return task, trial, nil
}

func isumCalibrate(summary jsonx.Value, records []jsonx.Value, arm string, index int) (jsonx.Value, error) {
	var subset []jsonx.Value
	for _, row := range records {
		if boardDisplay(row, "arm", "") == arm {
			subset = append(subset, row)
		}
	}
	calibration, err := impactCalibration(subset)
	if err != nil {
		failure := err.(UsageError)
		return jsonx.Value{}, UsageError{Message: "cohort " + strconv.Itoa(index) + ": " + failure.Message}
	}
	v, _ := summary.Get("assigned")
	return tourPut(summary, "calibration", tourPut(calibration, "assigned", v)), nil
}

func isumReport(plan jsonx.Value, records []jsonx.Value, notes rt.Map[string, jsonx.Value], binding string) (jsonx.Value, error) {
	indexed, err := isumIndexes(plan, records, binding)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, id := range slices.Clone(notes.Keys()) {
		if !indexed.Has(id) {
			return jsonx.Value{}, UsageError{Message: "effort must reference an observed attempt"}
		}
	}
	var baseline []jsonx.Value
	var candidate []jsonx.Value
	var rows []jsonx.Value
	complete := true
	for _, assignment := range rulesRows(plan, "assignments") {
		id2, err := isumID(assignment)
		if err != nil {
			return jsonx.Value{}, err
		}
		var row jsonx.Value
		v, v2 := indexed.Get(id2)
		subject := rt.TryOK(v, v2, rt.NotFound{})
		if subject.Err == nil {
			row = records[subject.Value]
		} else {
			row = tourPut(assignment, "status", cockpitStr("missing"))
		}
		if ciIn([]string{"missing", "model_drift", "abandoned"}, boardDisplay(row, "status", "")) {
			complete = false
		}
		subject2 := boardDisplay(row, "arm", "")
		switch subject2 {
		case "baseline":
			baseline = append(baseline, row)
		case "candidate":
			candidate = append(candidate, row)
		default:
			return jsonx.Value{}, UsageError{Message: "invalid impact assignment arm"}
		}
		rows = append(rows, row)
	}
	var paired jsonx.Value = jsonx.Value{}
	if complete {
		v, err := isumPairs(rows)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, _ := plan.Get("seed")
		v3, err := impactPairedDelta(v, v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		paired = v3
	}
	a, err := isumArm(baseline, notes)
	if err != nil {
		return jsonx.Value{}, err
	}
	b, err := isumArm(candidate, notes)
	if err != nil {
		return jsonx.Value{}, err
	}
	elapsed, err := isumElapsed(rows)
	if err != nil {
		return jsonx.Value{}, err
	}
	settings, _ := plan.Get("settings")
	protocol, _ := settings.Get("confidence_protocol")
	if rt.Equal(protocol.AsFloat(), new(float64(1.0))) || rt.Equal(protocol.AsBool(), new(true)) {
		v4, err := isumCalibrate(a, records, "baseline", 1)
		if err != nil {
			return jsonx.Value{}, err
		}
		a = v4
		v5, err := isumCalibrate(b, records, "candidate", 2)
		if err != nil {
			return jsonx.Value{}, err
		}
		b = v5
	}
	arms := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "baseline", B: a}, rt.Tuple2[string, jsonx.Value]{A: "candidate", B: b}})
	v6, _ := settings.Get("mode")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mode", B: v6}, rt.Tuple2[string, jsonx.Value]{A: "assigned", B: cockpitNum(len(rows))}, rt.Tuple2[string, jsonx.Value]{A: "complete", B: jsonx.Bool(complete)}, rt.Tuple2[string, jsonx.Value]{A: "arms", B: arms}, rt.Tuple2[string, jsonx.Value]{A: "elapsed_seconds", B: elapsed}, rt.Tuple2[string, jsonx.Value]{A: "paired", B: paired}}), nil
}
