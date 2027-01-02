package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Explicit input position breaks equal keys exactly as a stable sort would.
type ChartRank struct {
	First  int
	Second int
	Pos    int
}

func chartRankOrder(a, b ChartRank) int {
	if a.First != b.First {
		if a.First < b.First {
			return -1
		}
		return 1
	}
	if a.Second != b.Second {
		if a.Second < b.Second {
			return -1
		}
		return 1
	}
	if a.Pos < b.Pos {
		return -1
	}
	if a.Pos > b.Pos {
		return 1
	}
	return 0
}

func chartNameRanks(names []string) []int {
	sorted := slices.Clone(names)
	slices.SortStableFunc(sorted, chartByText)
	var ranks rt.Map[string, int]
	for _, name := range sorted {
		if !ranks.Has(name) {
			n := ranks.Len()
			ranks.Insert(name, n)
		}
	}
	var result []int
	for _, name2 := range names {
		v, _ := ranks.Get(name2)
		result = append(result, v)
	}
	return result
}

type ChartTraversal struct {
	Ids     []string
	States  []jsonx.Value
	Index   rt.Map[string, int]
	Names   []string
	Ranks   []int
	Sources []int
	Targets []int
	Actions []int
	Depth   []int64
	Via     []int64
	Reached []int
	Starts  []int
}

func chartLookup(index rt.Map[string, int], id string) (int, error) {
	v, ok := index.Get(id)
	if !ok {
		return 0, UsageError{Message: "The chart lost track of " + jsonx.Encode(id) + "."}
	}
	return v, nil
}

func chartPrepareWalk(graph jsonx.Value) (ChartTraversal, error) {
	walk := ChartTraversal{}
	v, _ := graph.Get("states")
	if !v.IsObject() {
		return ChartTraversal{}, UsageError{Message: "The chart needs a state map."}
	}
	keys := v.Keys()
	values := v.Items()
	// Object enumeration can reorder numeric state IDs across the view boundary.
	order := cockpitStrings(graph, "stateOrder")
	var positions rt.Map[string, int]
	if graph.Lookup("stateOrder") != nil {
		if len(order) != len(keys) {
			return ChartTraversal{}, UsageError{Message: "State order must include every state once."}
		}
		for i := range len(keys) {
			positions.Insert(keys[i], i)
		}
	}
	for i := range len(keys) {
		var j int
		if len(order) == 0 {
			j = i
		} else {
			v2, err := chartLookup(positions, order[i])
			if err != nil {
				return ChartTraversal{}, err
			}
			j = v2
		}
		if walk.Index.Has(keys[j]) {
			return ChartTraversal{}, UsageError{Message: "State order must include every state once."}
		}
		walk.Ids = append(walk.Ids, keys[j])
		walk.States = append(walk.States, values[j])
		walk.Index.Insert(keys[j], i)
		v3, _ := values[j].Get("vars")
		walk.Names = append(walk.Names, chartDefaultState(v3))
		walk.Depth = append(walk.Depth, -1)
		walk.Via = append(walk.Via, -1)
	}
	walk.Ranks = chartNameRanks(walk.Names)
	var names []string
	for _, step := range rulesRows(graph, "steps") {
		v2, err := chartLookup(walk.Index, boardDisplay(step, "from", ""))
		if err != nil {
			return ChartTraversal{}, err
		}
		walk.Sources = append(walk.Sources, v2)
		v3, err := chartLookup(walk.Index, boardDisplay(step, "to", ""))
		if err != nil {
			return ChartTraversal{}, err
		}
		walk.Targets = append(walk.Targets, v3)
		names = append(names, boardDisplay(step, "action", ""))
	}
	walk.Actions = chartNameRanks(names)
	return walk, nil
}

func chartBreadthFirst(walk *ChartTraversal) {
	var starts []ChartRank
	var edges [][]ChartRank
	for i := range len(walk.Ids) {
		edges = append(edges, []ChartRank{})
		if mcpBool(walk.States[i], "start") {
			starts = append(starts, ChartRank{First: walk.Ranks[i], Second: 0, Pos: i})
		}
	}
	for j := range len(walk.Sources) {
		tValue := walk.Targets[j]
		edges[walk.Sources[j]] = append(edges[walk.Sources[j]], ChartRank{First: walk.Actions[j], Second: walk.Ranks[tValue], Pos: j})
	}
	slices.SortStableFunc(starts, chartRankOrder)
	for _, start := range starts {
		walk.Starts = append(walk.Starts, start.Pos)
		walk.Reached = append(walk.Reached, start.Pos)
		walk.Depth[start.Pos] = 0
	}
	q := 0
	for q < len(walk.Reached) {
		source := walk.Reached[q]
		q++
		slices.SortStableFunc(edges[source], chartRankOrder)
		for _, edge := range edges[source] {
			target := walk.Targets[edge.Pos]
			if walk.Depth[target] >= 0 {
				continue
			}
			walk.Depth[target] = walk.Depth[source] + 1
			walk.Via[target] = int64(edge.Pos)
			walk.Reached = append(walk.Reached, target)
		}
	}
}

func chartIndices(nums []int) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(nums))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func chartWalk(graph jsonx.Value) (jsonx.Value, error) {
	walk, err := chartPrepareWalk(graph)
	if err != nil {
		return jsonx.Value{}, err
	}
	chartBreadthFirst(&walk)
	v2 := rt.Tuple2[string, jsonx.Value]{A: "ids", B: modelList(walk.Ids)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "states", B: tourRows(walk.States)}
	v, err := jsonx.Parse(jsonx.Encode(walk.Index))
	if err != nil {
		v = jsonx.Value{}
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "index", B: v}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "nameOf", B: modelList(walk.Names)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "nameRank", B: chartIndices(walk.Ranks)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "from", B: chartIndices(walk.Sources)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "to", B: chartIndices(walk.Targets)}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "action", B: chartIndices(walk.Actions)}
	v4, err := jsonx.Parse(jsonx.Encode(walk.Depth))
	if err != nil {
		v4 = jsonx.Value{}
	}
	v12 := rt.Tuple2[string, jsonx.Value]{A: "depth", B: v4}
	v11, err := jsonx.Parse(jsonx.Encode(walk.Via))
	if err != nil {
		v11 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v5, v6, v7, v8, v9, v10, v12, rt.Tuple2[string, jsonx.Value]{A: "via", B: v11}, rt.Tuple2[string, jsonx.Value]{A: "reached", B: chartIndices(walk.Reached)}, rt.Tuple2[string, jsonx.Value]{A: "starts", B: chartIndices(walk.Starts)}}), nil
}

func chartDrawOrder(walked jsonx.Value) jsonx.Value {
	depth := rulesRows(walked, "depth")
	names := rulesRows(walked, "nameRank")
	var sorted []ChartRank
	for i := range len(depth) {
		d := rt.Or(depth[i].AsInt64(), -1)
		var level int
		if d < 0 {
			level = len(depth)
		} else {
			level = int(d)
		}
		sorted = append(sorted, ChartRank{First: level, Second: int(rt.Or(names[i].AsInt64(), 0)), Pos: i})
	}
	slices.SortStableFunc(sorted, chartRankOrder)
	var order []int
	rank := rt.Filled[int](len(depth), 0)
	for _, item := range sorted {
		rank[item.Pos] = len(order)
		order = append(order, item.Pos)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "order", B: chartIndices(order)}, rt.Tuple2[string, jsonx.Value]{A: "rank", B: chartIndices(rank)}})
}

func chartEnds(states []jsonx.Value) rt.Map[string, int] {
	var ends rt.Map[string, int]
	for i := range len(states) {
		for _, rule := range rulesRows(states[i], "ends") {
			ends.Insert(chartRuleKey(rule), i)
		}
	}
	return ends
}

func chartBugs(graph, walked jsonx.Value) []jsonx.Value {
	states := rulesRows(walked, "states")
	ids := rulesRows(walked, "ids")
	sources := rulesRows(walked, "from")
	via := rulesRows(walked, "via")
	steps := rulesRows(graph, "steps")
	ends := chartEnds(states)
	var seen rt.Set[string]
	var found []jsonx.Value
	for _, item := range rulesRows(walked, "reached") {
		i := int(rt.Or(item.AsInt64(), 0))
		var field string
		if mcpBool(states[i], "past") {
			field = "ends"
		} else {
			field = "breaks"
		}
		for _, rule := range rulesRows(states[i], field) {
			key := chartRuleKey(rule)
			v, ok := ends.Get(key)
			if !ok {
				v = i
			}
			if v != i || seen.Has(key) {
				continue
			}
			seen.Insert(key)
			var path []jsonx.Value
			start := i
			for {
				j := rt.Or(via[start].AsInt64(), -1)
				if j < 0 {
					break
				}
				var step jsonx.Value = steps[int(j)]
				v2, _ := step.Get("action")
				v4 := rt.Tuple2[string, jsonx.Value]{A: "action", B: v2}
				v3, _ := step.Get("to")
				path = append(path, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, rt.Tuple2[string, jsonx.Value]{A: "state", B: v3}, rt.Tuple2[string, jsonx.Value]{A: "step", B: step}}))
				start = int(rt.Or(sources[int(j)].AsInt64(), 0))
			}
			slices.Reverse(path)
			found = append(found, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "rule", B: rule}, rt.Tuple2[string, jsonx.Value]{A: "start", B: ids[start]}, rt.Tuple2[string, jsonx.Value]{A: "path", B: tourRows(path)}}))
		}
	}
	return found
}
