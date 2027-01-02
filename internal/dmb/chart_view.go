package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartLoadView(h *Host, path string) (jsonx.Value, error) {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "Cannot read statechart view " + path + "."}
	}
	view, err := jsonx.Parse(text)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "Invalid JSON in statechart view " + path + "."}
	}
	if err := chartValidateView(view); err != nil {
		return jsonx.Value{}, err
	}
	return view, nil
}

func chartViewFields(obj jsonx.Value, allowed []string) error {
	if !obj.IsObject() {
		return UsageError{Message: "Expected a statechart view object."}
	}
	keys := obj.Keys()
	for i := range len(keys) {
		key := keys[i]
		if !ciIn(allowed, key) {
			return UsageError{Message: "Unknown statechart view field: " + key}
		}
	}
	return nil
}

func chartViewMap(obj jsonx.Value, colors bool) error {
	if !obj.IsObject() {
		return UsageError{Message: "Expected a map of statechart labels or colors."}
	}
	values := obj.Items()
	for i := range len(values) {
		var value jsonx.Value = values[i]
		label := rt.Or(value.AsString(), "")
		if label == "" || colors && !ciIn([]string{"blue", "orange", "purple", "yellow", "teal", "tan", "pink"}, label) {
			return UsageError{Message: "Invalid statechart label or color: " + value.Encode()}
		}
	}
	return nil
}

func chartValidateView(view jsonx.Value) error {
	if err := chartViewFields(view, []string{"regions", "steps", "group", "title", "colors"}); err != nil {
		return err
	}
	if found := view.Lookup("colors"); found != nil {
		if err := chartViewMap(*found, true); err != nil {
			return err
		}
	}
	for _, key := range []string{"steps", "group", "title"} {
		if view.Lookup(key) != nil && boardDisplay(view, key, "") == "" {
			return UsageError{Message: "Expected a nonempty string for " + key + "."}
		}
	}
	if !ciIn([]string{"words", "action"}, boardDisplay(view, "steps", "action")) {
		return UsageError{Message: "Expected steps to be words or action."}
	}
	regions := rulesRows(view, "regions")
	if len(regions) == 0 {
		return UsageError{Message: "A statechart view needs at least one region."}
	}
	var names rt.Set[string]
	for _, field := range regions {
		name, err := chartValidateRegion(field, len(regions) > 1)
		if err != nil {
			return err
		}
		if !names.Insert(name) {
			return UsageError{Message: "Use unique region names for parallel states."}
		}
	}
	return nil
}

func chartValidateRegion(field jsonx.Value, parallel bool) (string, error) {
	if err := chartViewFields(field, []string{"name", "path", "split", "modulo", "labels"}); err != nil {
		return "", err
	}
	name := boardDisplay(field, "name", "")
	ok2 := field.Lookup("name") != nil
	if ok2 {
		v, _ := field.Get("name")
		ok2 = v.AsString() == nil
	}
	invalid := ok2
	if invalid || name == "" && parallel {
		return "", UsageError{Message: "Use unique region names for parallel states."}
	}
	if slices.Contains(rt.Split(boardDisplay(field, "path", ""), "."), "") {
		return "", UsageError{Message: "Expected a variable path for each region."}
	}
	if field.Lookup("split") != nil && boardDisplay(field, "split", "") == "" {
		return "", UsageError{Message: "A path separator cannot be empty."}
	}
	if field.Lookup("modulo") != nil && (boardRenderScore(field, "modulo") <= 0 || field.Lookup("labels") == nil) {
		return "", UsageError{Message: "Use a positive modulus with a labels map."}
	}
	if found := field.Lookup("labels"); found != nil {
		if err := chartViewMap(*found, false); err != nil {
			return "", err
		}
	}
	return name, nil
}

func chartViewSelect(vars jsonx.Value, path string) (jsonx.Value, error) {
	parts := rt.Split(path, ".")
	missing := "Cannot find state variable " + path + "."
	value, ok := vars.Get(parts[0])
	if !ok {
		return jsonx.Value{}, UsageError{Message: missing}
	}
	end := len(parts)
	for i := 1; i < end; i++ {
		keys := rulesRows(value, "keys")
		values := rulesRows(value, "values")
		found := false
		for j := range min(len(keys), len(values)) {
			found2 := keys[j].AsString()
			if found2 == nil {
				found2 = new(chartShow(keys[j]))
			}
			if *found2 == parts[i] {
				value = values[j]
				found = true
				break
			}
		}
		if !found {
			return jsonx.Value{}, UsageError{Message: missing}
		}
	}
	return value, nil
}

func chartViewRegion(vars, field jsonx.Value, invalid Pattern) (jsonx.Value, error) {
	path := boardDisplay(field, "path", "")
	value, err := chartViewSelect(vars, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	found := value.AsString()
	if found == nil {
		found = new(chartShow(value))
	}
	text := *found
	key := text
	divisor := boardRenderScore(field, "modulo")
	if divisor > 0 {
		found2 := value.AsInt64()
		if found2 == nil {
			return jsonx.Value{}, UsageError{Message: "Expected an integer for " + path + "."}
		}
		number := *found2
		key = strconv.FormatInt(number%divisor, 10)
	}
	v, _ := field.Get("labels")
	label := boardDisplay(v, key, text)
	sep := boardDisplay(field, "split", "")
	var parts []string
	if sep == "" {
		parts = []string{label}
	} else {
		parts = rt.Split(label, sep)
	}
	for _, part := range parts {
		if part == "" || findRule(invalid, part, 0) != nil {
			return jsonx.Value{}, UsageError{Message: "Invalid state label for " + path + "."}
		}
	}
	return modelList(parts), nil
}

func chartViewAnswers(graph jsonx.Value, walked, view jsonx.Value) (jsonx.Value, error) {
	regions := rulesRows(view, "regions")
	var names []string
	for _, field := range regions {
		names = append(names, boardDisplay(field, "name", ""))
	}
	var shapes []jsonx.Value
	var groups []jsonx.Value
	var labels []string
	group := boardDisplay(view, "group", "")
	invalid := compileRule(`\bundefined\b|\bNaN\b|\[object Object\]`)
	for _, state := range rulesRows(walked, "states") {
		vars, _ := state.Get("vars")
		var shape rt.Map[string, jsonx.Value]
		for i := range len(names) {
			v2 := names[i]
			v, err := chartViewRegion(vars, regions[i], invalid)
			if err != nil {
				return jsonx.Value{}, err
			}
			shape.Insert(v2, v)
		}
		shapes = append(shapes, rulesObj(shape))
		if group == "" {
			groups = append(groups, jsonx.Value{})
		} else {
			value, err := chartViewSelect(vars, group)
			if err != nil {
				return jsonx.Value{}, err
			}
			found := value.AsString()
			if found == nil {
				found = new(chartShow(value))
			}
			groups = append(groups, cockpitStr(*found))
		}
	}
	words := boardDisplay(view, "steps", "") == "words"
	for _, step := range rulesRows(graph, "steps") {
		action := boardDisplay(step, "action", "")
		var label string
		if words {
			label = strings.Join(gapCamelComponents(action), " ")
		} else {
			label = action
		}
		if label == "" || findRule(invalid, label, 0) != nil {
			return jsonx.Value{}, UsageError{Message: "Invalid step label for " + action + "."}
		}
		labels = append(labels, label)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "names", B: modelList(names)}, rt.Tuple2[string, jsonx.Value]{A: "shapes", B: tourRows(shapes)}, rt.Tuple2[string, jsonx.Value]{A: "labels", B: modelList(labels)}, rt.Tuple2[string, jsonx.Value]{A: "group", B: tourRows(groups)}}), nil
}
