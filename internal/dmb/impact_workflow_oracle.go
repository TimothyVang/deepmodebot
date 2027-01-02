package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Reconstruct visible state from the plan independently of the GUI adapter.
type AppModel struct {
	Tasks   []rt.Tuple2[string, bool]
	History [][]rt.Tuple2[string, bool]
}

func appModelApply(model *AppModel, action jsonx.Value) bool {
	op := boardDisplay(action, "op", "")
	if op == "undo" {
		v, v2 := rt.Pop(&model.History)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			model.Tasks = result.Value
		}
		return true
	}
	text := outcomeTrim(rt.Or(hookString(action, "text"), ""))
	if op == "add" && text == "" {
		return true
	}
	model.History = append(model.History, slices.Clone(model.Tasks))
	if op == "add" {
		model.Tasks = append(model.Tasks, rt.Tuple2[string, bool]{A: text, B: false})
		return true
	}
	if op == "clear" {
		model.Tasks = model.Tasks[:0]
		return true
	}
	v, _ := action.Get("index")
	found := v.AsInt()
	if found == nil {
		return false
	}
	i := *found
	if i >= len(model.Tasks) {
		return false
	}
	if op == "delete" {
		v2, v3 := rt.RemoveAt(&model.Tasks, i)
		return rt.TryOK(v2, v3, rt.NotFound{}).Err == nil
	}
	if op != "toggle" {
		return false
	}
	pair := model.Tasks[i]
	label, checked := pair.A, pair.B
	model.Tasks[i] = rt.Tuple2[string, bool]{A: label, B: !checked}
	return true
}

func appVisible(model AppModel) jsonx.Value {
	var rows []jsonx.Value
	for _, item := range model.Tasks {
		rows = append(rows, tourRows([]jsonx.Value{cockpitStr(item.A), jsonx.Bool(item.B)}))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tasks", B: tourRows(rows)}, rt.Tuple2[string, jsonx.Value]{A: "count", B: cockpitNum(len(model.Tasks))}, rt.Tuple2[string, jsonx.Value]{A: "undo", B: jsonx.Bool(!(len(model.History) == 0))}, rt.Tuple2[string, jsonx.Value]{A: "input", B: cockpitStr("")}})
}

func appPredicate(row, value jsonx.Value) bool {
	v, v2 := row.Get("equals")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil && !evalJSONEqual(result.Value, value) {
		return false
	}
	v3, v4 := row.Get("one_of")
	if rt.TryOK(v3, v4, rt.NotFound{}).Err == nil {
		var found bool
		found2 := false
		for _, option := range rulesRows(row, "one_of") {
			if evalJSONEqual(option, value) {
				found = true
				found2 = true
				break
			}
		}
		if !found2 {
			found = false
		}
		if !found {
			return false
		}
	}
	for _, key := range []string{"min", "max"} {
		v5, _ := row.Get(key)
		found3 := v5.AsFloat()
		if found3 == nil {
			continue
		}
		bound := *found3
		var number float64
		if found4 := value.AsBool(); found4 != nil {
			if *found4 {
				number = 1.0
			} else {
				number = 0.0
			}
		} else {
			found5 := value.AsFloat()
			if found5 == nil {
				v6, err := rt.ParseFloat(rt.Trim(rt.Or(value.AsString(), "")))
				if err != nil {
					return false
				}
				found5 = new(v6)
			}
			number = *found5
		}
		if !rt.IsFinite(number) || key == "min" && number < bound || key == "max" && number > bound {
			return false
		}
	}
	return true
}

func appObservations(spec jsonx.Value, op string, record, observed jsonx.Value) bool {
	ok2 := boardDisplay(record, "event", "") != "subject-observed"
	if !ok2 {
		v, _ := record.Get("observed")
		ok2 = !evalJSONEqual(v, observed)
	}
	if ok2 {
		return false
	}
	expected := rulesRows(spec, "invariants")
	for _, item := range rulesRows(spec, "operations") {
		if boardDisplay(item, "name", "") != op {
			continue
		}
		for _, row := range rulesRows(item, "after") {
			expected = append(expected, row)
		}
		break
	}
	v3 := tourRows(expected)
	v2, _ := record.Get("assertions")
	if !evalJSONEqual(v3, v2) {
		return false
	}
	if !observed.IsList() {
		return false
	}
	items := observed.Items()
	if len(expected) != len(items) {
		return false
	}
	for i := range len(expected) {
		if !appPredicate(expected[i], items[i]) {
			return false
		}
	}
	return true
}

func appDispatchOK(dispatch jsonx.Value, row, action jsonx.Value, index int) bool {
	ok2 := boardDisplay(dispatch, "event", "") == "dispatch"
	if ok2 {
		v, _ := dispatch.Get("action")
		ok2 = evalJSONEqual(v, action)
	}
	ok4 := ok2
	if ok4 {
		v2, _ := dispatch.Get("index")
		ok4 = rt.Equal(v2.AsInt(), new(index))
	}
	ok6 := ok4 && boardDisplay(row, "event", "") == "observed"
	if ok6 {
		v3, _ := row.Get("index")
		ok6 = rt.Equal(v3.AsInt(), new(index))
	}
	return ok6
}

func appJournalOK(plan jsonx.Value, events []jsonx.Value) bool {
	actions := rulesRows(plan, "actions")
	spec, _ := plan.Get("subject")
	custom := spec.IsObject()
	stride := appJournalStride(custom)
	if len(events) != stride*(len(actions)+1) || boardDisplay(events[len(events)-1], "event", "") != "passed" {
		return false
	}
	model := AppModel{Tasks: []rt.Tuple2[string, bool]{}, History: [][]rt.Tuple2[string, bool]{}}
	for step := range len(actions) + 1 {
		offset := step * stride
		var row jsonx.Value = events[offset+stride-2]
		op := ""
		if step == 0 {
			if boardDisplay(row, "event", "") != "initial" {
				return false
			}
		} else {
			var action jsonx.Value = actions[step-1]
			if !appDispatchOK(events[offset-1], row, action, step-1) {
				return false
			}
			op = boardDisplay(action, "op", "")
			if !custom && !appModelApply(&model, action) {
				return false
			}
		}
		observed, ok2 := row.Get("observed")
		if !ok2 {
			return false
		}
		var valid bool
		if custom {
			valid = appObservations(spec, op, events[offset], observed)
		} else {
			valid = evalJSONEqual(appVisible(model), observed)
		}
		if !valid {
			return false
		}
	}
	return true
}

func appJournalStride(custom bool) int {
	var stride int
	if custom {
		stride = 3
	} else {
		stride = 2
	}
	return stride
}
