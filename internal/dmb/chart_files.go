package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartDefaultAnswers(graph, walked jsonx.Value) (jsonx.Value, error) {
	var shapes []jsonx.Value
	var groups []jsonx.Value
	var labels []string
	invalid := compileRule(`\bundefined\b|\bNaN\b|\[object Object\]`)
	for _, name := range cockpitStrings(walked, "nameOf") {
		if name == "" || findRule(invalid, name, 0) != nil {
			return jsonx.Value{}, UsageError{Message: "Invalid default state label " + jsonx.Encode(name) + ". Supply a view with state()."}
		}
		shapes = append(shapes, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "", B: modelList([]string{name})}}))
		groups = append(groups, jsonx.Value{})
	}
	for _, step := range rulesRows(graph, "steps") {
		label := boardDisplay(step, "action", "")
		if label == "" || findRule(invalid, label, 0) != nil {
			return jsonx.Value{}, UsageError{Message: "The view's step() returned " + jsonx.Encode(label) + " for the step " + label + "."}
		}
		labels = append(labels, label)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "names", B: modelList([]string{""})}, rt.Tuple2[string, jsonx.Value]{A: "shapes", B: tourRows(shapes)}, rt.Tuple2[string, jsonx.Value]{A: "labels", B: modelList(labels)}, rt.Tuple2[string, jsonx.Value]{A: "group", B: tourRows(groups)}}), nil
}

func chartFiles(result, custom jsonx.Value) (jsonx.Value, error) {
	plain := custom.IsNull()
	var view jsonx.Value
	if plain {
		view = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "colors", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{})}})
	} else {
		view = custom
	}
	input := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "result", B: result}, rt.Tuple2[string, jsonx.Value]{A: "view", B: view}, rt.Tuple2[string, jsonx.Value]{A: "defaultView", B: jsonx.Bool(plain)}})
	v, err := chartCollectFiles(input)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func chartCollectFiles(input jsonx.Value) (jsonx.Value, error) {
	result, ok := input.Get("result")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "Expected a statechart result."}
	}
	rendered, err := chartRenderResult(input)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := rendered.Get("files")
	files := decisionFields(v)
	outputs := cockpitStrings(result, "outputs")
	runs, _ := result.Get("runs")
	first, ok4 := rt.At(outputs, 0)
	if !ok4 {
		return jsonx.Value{}, UsageError{Message: "Missing first TLC run."}
	}
	files.Insert("tlc.out", cockpitStr(chartPlainText(chartMessages(first))))
	logs := cockpitStrings(rendered, "logs")
	for _, field := range []string{"rules", "properties"} {
		for _, item := range rulesRows(result, field) {
			rule, _ := item.Get("rule")
			key := chartRuleKey(rule)
			if !ciIn(logs, key) {
				continue
			}
			v2, _ := runs.Get(key)
			found := v2.AsInt()
			if found == nil {
				found = new(len(outputs))
			}
			index := *found
			raw, ok7 := rt.At(outputs, index)
			if !ok7 {
				return jsonx.Value{}, UsageError{Message: "Missing TLC output for " + key + "."}
			}
			files.Insert("tlc-"+boardDisplay(rule, "name", "")+".out", cockpitStr(chartPlainText(chartMessages(raw))))
		}
	}
	v2, _ := result.Get("exit")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "exit", B: v2}, rt.Tuple2[string, jsonx.Value]{A: "files", B: rulesObj(files)}}), nil
}
