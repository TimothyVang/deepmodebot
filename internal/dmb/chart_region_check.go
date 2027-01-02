package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartUnkey(key string) ([]string, error) {
	invalid := UsageError{Message: "The chart cannot read the key " + key + "."}
	value, err := jsonx.Parse(key)
	if err != nil {
		return nil, invalid
	}
	if !value.IsList() {
		return nil, invalid
	}
	items := value.Items()
	parts := modelValues(value, false)
	if len(parts) != len(items) {
		return nil, invalid
	}
	return parts, nil
}

func chartHolds(condition jsonx.Value, others []string) bool {
	kind := boardDisplay(condition, "kind", "")
	if kind == "tuples" {
		return slices.Contains(cockpitStrings(condition, "otherTuples"), jsonx.Encode(others))
	}
	keys := rulesRows(condition, "otherKeys")
	if len(keys) < len(others) {
		return false
	}
	for j := range len(others) {
		hit := slices.Contains(modelValues(keys[j], false), others[j])
		if kind == "and" && !hit {
			return false
		}
		if kind == "or" && hit {
			return true
		}
	}
	return kind == "and"
}

func chartComboWords(names, combo []string) (string, error) {
	var parts []string
	for i := range len(names) {
		v, err := chartUnkey(combo[i])
		if err != nil {
			return "", err
		}
		path := strings.Join(v, " / ")
		parts = append(parts, names[i]+" "+path)
	}
	return strings.Join(parts, ", "), nil
}

// Advance in the same order as nested loops without storing the entire product.
func chartProductNext(positions *[]int, choices [][]string) bool {
	i := len(*positions)
	for i > 0 {
		i--
		(*positions)[i]++
		if (*positions)[i] < len(choices[i]) {
			return true
		}
		(*positions)[i] = 0
	}
	return false
}

func chartProductRow(positions []int, choices [][]string) []string {
	var row []string
	for i := range len(positions) {
		row = append(row, choices[i][positions[i]])
	}
	return row
}

func chartFalseStart(regions []jsonx.Value, data ChartRegionData, starts []int) *[]string {
	var choices [][]string
	for _, r := range regions {
		var paths []string
		for _, state := range rulesRows(r, "states") {
			if mcpBool(state, "start") {
				paths = append(paths, jsonx.Encode(cockpitStrings(state, "path")))
			}
		}
		if len(paths) == 0 {
			return nil
		}
		choices = append(choices, paths)
	}
	var valid rt.Set[string]
	for _, i := range starts {
		valid.Insert(jsonx.Encode(chartRegionTuple(data, i, len(data.Names))))
	}
	pos := rt.Filled[int](len(choices), 0)
	for {
		row := chartProductRow(pos, choices)
		if !valid.Has(jsonx.Encode(row)) {
			return new(row)
		}
		if !chartProductNext(&pos, choices) {
			break
		}
	}
	return nil
}

type ChartMove struct {
	Source []string
	Label  string
	Target []string
}

func chartMoveKey(source []string, label string, target []string) string {
	return modelList([]string{jsonx.Encode(source), label, jsonx.Encode(target)}).Encode()
}

func chartRealMoves(data ChartRegionData) []ChartMove {
	var moves []ChartMove
	for _, j := range data.Sorted {
		source := chartRegionTuple(data, data.Sources[j], len(data.Names))
		target := chartRegionTuple(data, data.Targets[j], len(data.Names))
		if jsonx.Encode(source) == jsonx.Encode(target) {
			continue
		}
		label := rt.Or(data.Labels[j].AsString(), "")
		moves = append(moves, ChartMove{Source: source, Label: label, Target: target})
	}
	return moves
}

type ChartEnabled struct {
	Label   string
	Choices [][]string
	Regions []int
}

func chartEnabledArrows(regions []jsonx.Value, combo []string) []ChartEnabled {
	var enabled []ChartEnabled
	var index rt.Map[string, int]
	for i := range len(regions) {
		var rest []string
		for k := range len(combo) {
			if k != i {
				rest = append(rest, combo[k])
			}
		}
		for _, arrow := range rulesRows(regions[i], "arrows") {
			if boardDisplay(arrow, "from", "") != combo[i] {
				continue
			}
			v, _ := arrow.Get("condition")
			if !chartHolds(v, rest) {
				continue
			}
			label := boardDisplay(arrow, "label", "")
			n, ok2 := index.Get(label)
			if !ok2 {
				n = len(enabled)
			}
			if n == len(enabled) {
				index.Insert(label, n)
				enabled = append(enabled, ChartEnabled{Label: label})
			}
			count := len(enabled[n].Regions)
			if count == 0 || enabled[n].Regions[count-1] != i {
				enabled[n].Regions = append(enabled[n].Regions, i)
				enabled[n].Choices = append(enabled[n].Choices, []string{})
			}
			at := len(enabled[n].Choices) - 1
			enabled[n].Choices[at] = append(enabled[n].Choices[at], boardDisplay(arrow, "to", ""))
		}
	}
	return enabled
}

type ChartTransitions struct {
	Real  rt.Set[string]
	Drawn rt.Set[string]
}

func chartExtraTarget(moves *ChartTransitions, combo []string, action ChartEnabled, sync bool) *[]string {
	pos := rt.Filled[int](len(action.Choices), 0)
	i := 0
	for {
		target := slices.Clone(combo)
		if sync {
			for j := range len(action.Regions) {
				target[action.Regions[j]] = action.Choices[j][pos[j]]
			}
		} else {
			target[action.Regions[i]] = action.Choices[i][pos[i]]
		}
		key := chartMoveKey(combo, action.Label, target)
		if !moves.Real.Has(key) {
			return new(target)
		}
		moves.Drawn.Insert(key)
		if sync {
			if !chartProductNext(&pos, action.Choices) {
				break
			}
		} else {
			pos[i]++
			if pos[i] == len(action.Choices[i]) {
				i++
			}
			if i == len(action.Choices) {
				break
			}
		}
	}
	return nil
}

func chartMoveLie(regions []jsonx.Value, data ChartRegionData, together []string) (jsonx.Value, error) {
	moves := ChartTransitions{}
	realValue := chartRealMoves(data)
	for _, m := range realValue {
		moves.Real.Insert(chartMoveKey(m.Source, m.Label, m.Target))
	}
	var seen rt.Set[string]
	for _, i := range data.Order {
		combo := chartRegionTuple(data, i, len(data.Names))
		key := jsonx.Encode(combo)
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		for _, action := range chartEnabledArrows(regions, combo) {
			found := chartExtraTarget(&moves, combo, action, slices.Contains(together, action.Label))
			if found == nil {
				continue
			}
			before, err := chartComboWords(data.Names, combo)
			if err != nil {
				return jsonx.Value{}, err
			}
			after, err := chartComboWords(data.Names, *found)
			if err != nil {
				return jsonx.Value{}, err
			}
			return cockpitStr("The regions chart lets " + before + " go to " + after + " by " + action.Label + ", which the model never does."), nil
		}
	}
	for _, m2 := range realValue {
		if moves.Drawn.Has(chartMoveKey(m2.Source, m2.Label, m2.Target)) {
			continue
		}
		before, err := chartComboWords(data.Names, m2.Source)
		if err != nil {
			return jsonx.Value{}, err
		}
		after, err := chartComboWords(data.Names, m2.Target)
		if err != nil {
			return jsonx.Value{}, err
		}
		return cockpitStr("The model goes from " + before + " to " + after + " by " + m2.Label + ", which the regions chart cannot show."), nil
	}
	return jsonx.Value{}, nil
}

func chartRegionsLie(regions, labels jsonx.Value, walked, order jsonx.Value) (jsonx.Value, error) {
	if len(cockpitStrings(labels, "names")) < 2 {
		return jsonx.Value{}, nil
	}
	data, err := chartRegionData(walked, labels, order)
	if err != nil {
		return jsonx.Value{}, err
	}
	rows, err := rvArray(regions, "regions")
	if err != nil {
		return jsonx.Value{}, err
	}
	if len(rows) != len(data.Names) {
		return jsonx.Value{}, UsageError{Message: "The chart needs one region per name."}
	}
	v, _ := walked.Get("starts")
	starts, err := chartRegionNums(v, len(data.States))
	if err != nil {
		return jsonx.Value{}, err
	}
	if found := chartFalseStart(rows, data, starts); found != nil {
		words, err := chartComboWords(data.Names, *found)
		if err != nil {
			return jsonx.Value{}, err
		}
		return cockpitStr("The regions chart starts at " + words + ", where the model never starts."), nil
	}
	for i := range len(rows) {
		for _, arrow := range rulesRows(rows[i], "arrows") {
			v2, _ := arrow.Get("condition")
			if boardDisplay(v2, "kind", "") != "tuples" {
				continue
			}
			v3, err := chartUnkey(boardDisplay(arrow, "from", ""))
			if err != nil {
				return jsonx.Value{}, err
			}
			path := strings.Join(v3, " / ")
			label := boardDisplay(arrow, "label", "")
			return cockpitStr("In " + data.Names[i] + ", " + label + " from " + path + ` depends on the other regions in a way that one "and" or "or" condition cannot say.`), nil
		}
	}
	v2, err := chartMoveLie(rows, data, cockpitStrings(labels, "together"))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}
