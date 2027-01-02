package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartAsParents(walked, answers jsonx.Value) (jsonx.Value, error) {
	names := cockpitStrings(answers, "names")
	shapes := rulesRows(answers, "shapes")
	states := rulesRows(walked, "states")
	valid := compileRule(`\bundefined\b|\bNaN\b|\[object Object\]`)
	var parents []jsonx.Value
	for i := range len(shapes) {
		var path []string
		invalid := false
		for _, name := range names {
			for _, part := range cockpitStrings(shapes[i], name) {
				label := name + " " + part
				if findRule(valid, label, 0) != nil {
					invalid = true
				}
				path = append(path, label)
			}
		}
		if invalid || len(path) == 0 {
			vars, _ := states[i].Get("vars")
			var parts []string
			if vars.IsObject() {
				keys := vars.Keys()
				values := vars.Items()
				for j := range len(keys) {
					parts = append(parts, keys[j]+" = "+chartShow(values[j]))
				}
			}
			state := strings.Join(parts, " /\\ ")
			return jsonx.Value{}, UsageError{Message: "The view's state() returned " + jsonx.Encode(path) + " for the state " + state + ". Return a string, an array of strings, or an object of those."}
		}
		parents = append(parents, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "", B: modelList(path)}}))
	}
	fields := decisionFields(answers)
	fields.Insert("names", modelList([]string{""}))
	fields.Insert("shapes", tourRows(parents))
	return rulesObj(fields), nil
}

type ChartRegionsIndex struct {
	Keys  []jsonx.Value
	Kinds [][]int
	Sizes []int
}

func chartRegionIndex(names []string, shapes []jsonx.Value) ChartRegionsIndex {
	result := ChartRegionsIndex{}
	for _, name := range names {
		var keys []string
		var kinds []int
		var seen rt.Map[string, int]
		for _, shape := range shapes {
			key := jsonx.Encode(cockpitStrings(shape, name))
			kind, ok := seen.Get(key)
			if !ok {
				kind = seen.Len()
			}
			if kind == seen.Len() {
				seen.Insert(key, kind)
			}
			keys = append(keys, key)
			kinds = append(kinds, kind)
		}
		result.Keys = append(result.Keys, modelList(keys))
		result.Kinds = append(result.Kinds, kinds)
		result.Sizes = append(result.Sizes, seen.Len())
	}
	return result
}

type ChartDrawnEdge struct {
	Source int
	Target int
	Action int
	Pos    int
}

func chartEdgeOrder(a, b ChartDrawnEdge) int {
	if a.Source != b.Source {
		if a.Source < b.Source {
			return -1
		}
		return 1
	}
	return chartRankOrder(ChartRank{First: a.Target, Second: a.Action, Pos: a.Pos}, ChartRank{First: b.Target, Second: b.Action, Pos: b.Pos})
}

func chartLabelNumbers(value jsonx.Value) []int {
	var out []int
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			out = append(out, int(rt.Or(items[i].AsInt64(), 0)))
		}
	}
	return out
}

func chartDrawnEdges(labels []jsonx.Value, rank, sources []int, targets, actions []int) []int {
	var drawn []ChartDrawnEdge
	for j := range len(labels) {
		if value := labels[j]; value.IsNull() {
			continue
		}
		drawn = append(drawn, ChartDrawnEdge{Source: rank[sources[j]], Target: rank[targets[j]], Action: actions[j], Pos: j})
	}
	slices.SortStableFunc(drawn, chartEdgeOrder)
	var sorted []int
	for _, edge := range drawn {
		sorted = append(sorted, edge.Pos)
	}
	return sorted
}

type ChartChangeGroup struct {
	Text    string
	Changed rt.Set[int]
	Sets    []string
}

func chartLabelChanges(names []string, kinds [][]int, labels []jsonx.Value, sorted []int, sources, targets []int) []ChartChangeGroup {
	var groups []ChartChangeGroup
	if len(names) <= 1 {
		return groups
	}
	var positions rt.Map[string, int]
	for _, j := range sorted {
		text := rt.Or(labels[j].AsString(), "")
		pos, ok := positions.Get(text)
		if !ok {
			pos = len(groups)
		}
		if pos == len(groups) {
			positions.Insert(text, pos)
			groups = append(groups, ChartChangeGroup{Text: text})
		}
		var changed []string
		for r := range len(names) {
			if kinds[r][sources[j]] == kinds[r][targets[j]] {
				continue
			}
			groups[pos].Changed.Insert(r)
			changed = append(changed, names[r])
		}
		if len(changed) > 1 {
			set := chartReportList(changed)
			if !ciIn(groups[pos].Sets, set) {
				groups[pos].Sets = append(groups[pos].Sets, set)
			}
		}
	}
	return groups
}

func chartLabelNotes(names []string, groups []ChartChangeGroup) ([]string, []string) {
	var together []string
	var notes []string
	for _, group := range groups {
		var changed []string
		for r := range len(names) {
			if group.Changed.Has(r) {
				changed = append(changed, names[r])
			}
		}
		if len(changed) < 2 {
			continue
		}
		if len(group.Sets) == 0 {
			notes = append(notes, "The step "+group.Text+" changes only one of "+chartReportList(changed)+" at a time.")
		} else {
			together = append(together, group.Text)
			sets := strings.Join(group.Sets, ", or ")
			if len(group.Sets) > 1 {
				sets += ","
			}
			notes = append(notes, "The step "+group.Text+" changes "+sets+" at the same time.")
		}
	}
	return together, notes
}

func chartLabelGraph(graph jsonx.Value, walked, answers jsonx.Value, rank, found jsonx.Value) (jsonx.Value, error) {
	names := cockpitStrings(answers, "names")
	shapes := rulesRows(answers, "shapes")
	labels := rulesRows(answers, "labels")
	steps := rulesRows(graph, "steps")
	ranks := chartLabelNumbers(rank)
	if len(shapes) != len(ranks) || len(steps) != len(labels) {
		return jsonx.Value{}, UsageError{Message: "The chart needs one shape per state and one label per step."}
	}
	var bugs []jsonx.Value
	if found.IsList() {
		items := found.Items()
		for i := range len(items) {
			bugs = append(bugs, items[i])
		}
	}
	paths := chartPathIndex(steps, bugs)
	if err := chartLabelCheck(graph, walked, labels, bugs, paths.Positions); err != nil {
		return jsonx.Value{}, err
	}
	regions := chartRegionIndex(names, shapes)
	v, _ := walked.Get("from")
	sources := chartLabelNumbers(v)
	v2, _ := walked.Get("to")
	targets := chartLabelNumbers(v2)
	v3, _ := walked.Get("action")
	actions := chartLabelNumbers(v3)
	sorted := chartDrawnEdges(labels, ranks, sources, targets, actions)
	changes := chartLabelChanges(names, regions.Kinds, labels, sorted, sources, targets)
	together, notes := chartLabelNotes(names, changes)
	out := decisionFields(answers)
	out.Insert("drawnLabels", tourRows(labels))
	out.Insert("keys", tourRows(regions.Keys))
	v4, err := jsonx.Parse(jsonx.Encode(regions.Kinds))
	if err != nil {
		v4 = jsonx.Value{}
	}
	out.Insert("kinds", v4)
	out.Insert("sizes", chartIndices(regions.Sizes))
	out.Insert("sorted", chartIndices(sorted))
	out.Insert("pathStepIndex", tourRows(paths.Entries))
	out.Insert("pathSteps", chartIndices(paths.Marked))
	out.Insert("together", modelList(together))
	out.Insert("notes", modelList(notes))
	return rulesObj(out), nil
}
