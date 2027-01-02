package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartNamedRule(kind, name string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(name)}})
}

func chartAllRules(spec jsonx.Value) []jsonx.Value {
	invariants := cockpitStrings(spec, "invariants")
	properties := cockpitStrings(spec, "properties")
	var all []jsonx.Value
	for _, name := range invariants {
		all = append(all, chartNamedRule("invariant", name))
	}
	if mcpBool(spec, "deadlock") {
		taken := ciIn(invariants, "NoDeadlock") || ciIn(properties, "NoDeadlock")
		var v string
		if taken {
			v = "CHECK_DEADLOCK"
		} else {
			v = "NoDeadlock"
		}
		all = append(all, chartNamedRule("deadlock", v))
	}
	for _, name2 := range properties {
		all = append(all, chartNamedRule("property", name2))
	}
	return all
}

// TLC may find violations in any order. Keep its output indexes while
// restoring the declaration order used by the report and graph annotations.
func chartCheckedResult(prepared jsonx.Value, all []jsonx.Value, plan jsonx.Value, outputs []string, graph, marks jsonx.Value, drawing, stop jsonx.Value, exit int) (jsonx.Value, error) {
	spec, _ := prepared.Get("spec")
	initial := cockpitStrings(prepared, "initialOnly")
	var verdicts rt.Map[string, jsonx.Value]
	var runs rt.Map[string, jsonx.Value]
	for _, item := range rulesRows(plan, "verdicts") {
		v, _ := item.Get("rule")
		key := chartRuleKey(v)
		verdicts.Insert(key, item)
		if item.Lookup("run") != nil {
			v2, _ := item.Get("run")
			runs.Insert(key, v2)
		}
	}
	var rules []jsonx.Value
	var traces []jsonx.Value
	var properties []jsonx.Value
	for _, rule := range all {
		key := chartRuleKey(rule)
		verdict, ok2 := verdicts.Get(key)
		if !ok2 {
			return jsonx.Value{}, UsageError{Message: "Missing TLC verdict for " + key + "."}
		}
		property := boardDisplay(rule, "kind", "") == "property"
		outcome := boardDisplay(verdict, "outcome", "")
		row := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "rule", B: rule}, rt.Tuple2[string, jsonx.Value]{A: "outcome", B: cockpitStr(outcome)}})
		var trace jsonx.Value = jsonx.Value{}
		if outcome == "broken" && verdict.Lookup("run") != nil {
			v, _ := verdict.Get("run")
			found := v.AsInt()
			if found == nil {
				found = new(len(outputs))
			}
			index := *found
			raw, ok4 := rt.At(outputs, index)
			if !ok4 {
				return jsonx.Value{}, UsageError{Message: "Missing TLC output for " + key + "."}
			}
			v2, err := chartTrace(chartMessages(raw), !property)
			if err != nil {
				return jsonx.Value{}, err
			}
			trace = v2
			row = tourPut(row, "messages", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))
		}
		if !property {
			rules = append(rules, row)
		}
		if !trace.IsNull() {
			row = tourPut(row, "trace", trace)
		}
		if property {
			only := ciIn(initial, boardDisplay(rule, "name", ""))
			properties = append(properties, tourPut(row, "initialOnly", jsonx.Bool(only)))
		} else {
			traces = append(traces, row)
		}
	}
	annotated, err := chartAnnotate(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "spec", B: spec}, rt.Tuple2[string, jsonx.Value]{A: "graph", B: graph}, rt.Tuple2[string, jsonx.Value]{A: "marks", B: marks}, rt.Tuple2[string, jsonx.Value]{A: "drawing", B: drawing}, rt.Tuple2[string, jsonx.Value]{A: "rules", B: tourRows(traces)}, rt.Tuple2[string, jsonx.Value]{A: "properties", B: tourRows(properties)}}))
	if err != nil {
		return jsonx.Value{}, err
	}
	result := decisionFields(annotated)
	result.Insert("spec", spec)
	result.Insert("rules", tourRows(rules))
	result.Insert("exit", cockpitNum(exit))
	v, _ := plan.Get("states")
	result.Insert("states", v)
	result.Insert("messages", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))
	result.Insert("outputs", modelList(outputs))
	result.Insert("runs", rulesObj(runs))
	if !drawing.IsNull() {
		result.Insert("drawing", drawing)
	}
	if !stop.IsNull() {
		result.Insert("stop", stop)
	}
	return rulesObj(result), nil
}
