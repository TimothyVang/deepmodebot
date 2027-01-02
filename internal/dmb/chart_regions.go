package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartRegionData struct {
	Names     []string
	Keys      [][]string
	States    []jsonx.Value
	Groups    []jsonx.Value
	Order     []int
	Sorted    []int
	Sources   []int
	Targets   []int
	Labels    []jsonx.Value
	PathSteps []int
	Paths     []string
	Loops     []string
	Lead      rt.Set[int]
	Repeats   rt.Set[int]
	Works     rt.Set[string]
	Hidden    rt.Set[string]
}

func chartRegionNums(raw jsonx.Value, limit int) ([]int, error) {
	var out []int
	if !raw.IsList() {
		return nil, UsageError{Message: "The chart needs an array of indices."}
	}
	items := raw.Items()
	for i := range len(items) {
		v := rt.Or(items[i].AsInt64(), -1)
		if v < 0 || int(v) >= limit {
			return nil, UsageError{Message: "The chart has an invalid index."}
		}
		out = append(out, int(v))
	}
	return out, nil
}

func chartRegionData(walked jsonx.Value, labels, order jsonx.Value) (ChartRegionData, error) {
	states := rulesRows(walked, "states")
	n := len(states)
	texts := rulesRows(labels, "drawnLabels")
	m := len(texts)
	names := cockpitStrings(labels, "names")
	var keys [][]string
	invalid := UsageError{Message: "The chart's regions and state labels do not match its graph."}
	for _, row := range rulesRows(labels, "keys") {
		paths := modelValues(row, false)
		if len(paths) != n {
			return ChartRegionData{}, invalid
		}
		keys = append(keys, paths)
	}
	v2 := rulesRows(labels, "group")
	v, err := chartRegionNums(order, n)
	if err != nil {
		return ChartRegionData{}, err
	}
	v3, _ := labels.Get("sorted")
	v4, err := chartRegionNums(v3, m)
	if err != nil {
		return ChartRegionData{}, err
	}
	v5, _ := walked.Get("from")
	v6, err := chartRegionNums(v5, n)
	if err != nil {
		return ChartRegionData{}, err
	}
	v7, _ := walked.Get("to")
	v8, err := chartRegionNums(v7, n)
	if err != nil {
		return ChartRegionData{}, err
	}
	v9, _ := labels.Get("pathSteps")
	v10, err := chartRegionNums(v9, 2)
	if err != nil {
		return ChartRegionData{}, err
	}
	data := ChartRegionData{
		Names:     names,
		Keys:      keys,
		States:    states,
		Labels:    texts,
		Groups:    v2,
		Order:     v,
		Sorted:    v4,
		Sources:   v6,
		Targets:   v8,
		PathSteps: v10,
	}
	if len(data.Keys) != len(data.Names) || len(data.Order) != n || len(data.Sorted) > m || len(data.Sources) != m || len(data.Targets) != m || len(data.PathSteps) != m {
		return ChartRegionData{}, invalid
	}
	return data, nil
}

func chartRegionPaths(data *ChartRegionData, found, index jsonx.Value) error {
	if !found.IsList() {
		return UsageError{Message: "The chart needs a list of broken rules."}
	}
	items := found.Items()
	for j := range len(items) {
		var bug jsonx.Value = items[j]
		v, _ := bug.Get("rule")
		name := boardDisplay(v, "name", "")
		v2, _ := bug.Get("loop")
		start := rt.Or(v2.AsInt64(), -1)
		if start != 0 {
			data.Paths = append(data.Paths, name)
		}
		if start >= 0 {
			data.Loops = append(data.Loops, name)
		}
		seq, err := chartSeqOf(bug, index)
		if err != nil {
			return err
		}
		for k := range len(seq) {
			if start < 0 || k < int(start) {
				data.Lead.Insert(seq[k])
			} else {
				data.Repeats.Insert(seq[k])
			}
		}
	}
	return nil
}

func chartRegionTuple(data ChartRegionData, i, omit int) []string {
	var tuple []string
	for r := range len(data.Names) {
		if r != omit {
			tuple = append(tuple, data.Keys[r][i])
		}
	}
	return tuple
}

// A broken combination is otherwise invisible when each of its regional
// states also occurs in some clean combination. Mark all such states together.
func chartRegionWorks(data *ChartRegionData) {
	var dirty rt.Set[string]
	var combos []string
	var broken []int
	for i := range len(data.States) {
		combo := jsonx.Encode(chartRegionTuple(*data, i, len(data.Names)))
		if !(len(rulesRows(data.States[i], "breaks")) == 0) && !dirty.Has(combo) {
			dirty.Insert(combo)
			broken = append(broken, i)
		}
		combos = append(combos, combo)
	}
	for i := range len(data.States) {
		if dirty.Has(combos[i]) {
			continue
		}
		for r := range len(data.Names) {
			key := data.Keys[r][i]
			data.Works.Insert(strconv.Itoa(r) + ":" + key)
		}
	}
	for _, i := range broken {
		var group []string
		for r := range len(data.Names) {
			key := data.Keys[r][i]
			if !data.Works.Has(strconv.Itoa(r) + ":" + key) {
				break
			}
			group = append(group, strconv.Itoa(r)+":"+key)
		}
		if len(group) == len(data.Names) {
			for _, key := range group {
				data.Hidden.Insert(key)
			}
		}
	}
}

func chartRegionLoop(data ChartRegionData, j int) bool {
	return len(data.Names) == 1 && data.PathSteps[j] == 1
}

func chartRegionInside(data ChartRegionData) int {
	count := 0
	for _, j := range data.Sorted {
		if chartRegionLoop(data, j) {
			continue
		}
		var stays bool
		found := false
		for _, keys := range data.Keys {
			if keys[data.Sources[j]] != keys[data.Targets[j]] {
				stays = false
				found = true
				break
			}
		}
		if !found {
			stays = true
		}
		if stays {
			count++
		}
	}
	return count
}

func chartDrawRegions(walked jsonx.Value, labels, order jsonx.Value, found, view jsonx.Value) (jsonx.Value, error) {
	data, err := chartRegionData(walked, labels, order)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := walked.Get("index")
	if err := chartRegionPaths(&data, found, v); err != nil {
		return jsonx.Value{}, err
	}
	chartRegionWorks(&data)
	var regions []jsonx.Value
	for r := range len(data.Names) {
		states, err := chartRegionStates(data, r)
		if err != nil {
			return jsonx.Value{}, err
		}
		arrows, steps, err := chartRegionArrows(data, r)
		if err != nil {
			return jsonx.Value{}, err
		}
		regions = append(regions, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(data.Names[r])}, rt.Tuple2[string, jsonx.Value]{A: "states", B: tourRows(states)}, rt.Tuple2[string, jsonx.Value]{A: "steps", B: tourRows(steps)}, rt.Tuple2[string, jsonx.Value]{A: "arrows", B: tourRows(arrows)}}))
	}
	var fields rt.Map[string, jsonx.Value]
	if found2 := view.Lookup("title"); found2 != nil {
		fields.Insert("title", *found2)
	}
	fields.Insert("regions", tourRows(regions))
	v2, ok2 := labels.Get("notes")
	if !ok2 {
		v2 = tourRows([]jsonx.Value{})
	}
	fields.Insert("notes", v2)
	fields.Insert("inside", cockpitNum(chartRegionInside(data)))
	fields.Insert("quiet", cockpitNum(len(data.Labels)-len(data.Sorted)))
	colors, _ := view.Get("colors")
	var v3 jsonx.Value
	if rt.Equal(colors, jsonx.Value{}) {
		v3 = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	} else {
		v3 = colors
	}
	fields.Insert("colors", v3)
	fields.Insert("paths", modelList(data.Paths))
	fields.Insert("loops", modelList(data.Loops))
	return rulesObj(fields), nil
}
