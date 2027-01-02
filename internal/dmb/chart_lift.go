package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Preserve insertion order for equal-depth parents and equal-label transitions.
type ChartLiftParent struct {
	Path    []string
	Leaves  int
	Leaving []int
}

func chartLiftParents(states, steps []jsonx.Value) []ChartLiftParent {
	var index rt.Map[string, int]
	var parents []ChartLiftParent
	for _, state := range states {
		path := cockpitStrings(state, "path")
		end := len(path)
		for depth := 1; depth < end; depth++ {
			prefixValue := slices.Clone(path[0:depth])
			key := jsonx.Encode(prefixValue)
			i, ok := index.Get(key)
			if !ok {
				i = len(parents)
			}
			if i == len(parents) {
				index.Insert(key, i)
				parents = append(parents, ChartLiftParent{Path: slices.Clone(prefixValue)})
			}
			parents[i].Leaves++
		}
	}
	if len(parents) == 0 {
		return parents
	}
	for i := range len(steps) {
		source := cockpitStrings(steps[i], "from")
		target := cockpitStrings(steps[i], "to")
		same := 0
		for same < len(source) && same < len(target) && source[same] == target[same] {
			same++
		}
		end := len(source)
		for depth := 1; depth < end; depth++ {
			if depth <= same && depth < len(target) {
				continue
			}
			n, ok := index.Get(jsonx.Encode(slices.Clone(source[0:depth])))
			if !ok {
				continue
			}
			parents[n].Leaving = append(parents[n].Leaving, i)
		}
	}
	return parents
}

func chartLiftGroups(parent ChartLiftParent, steps []jsonx.Value, removed []bool) [][]int {
	var groups [][]int
	var index rt.Map[string, int]
	for _, i := range parent.Leaving {
		if removed[i] {
			continue
		}
		var step jsonx.Value = steps[i]
		v, _ := step.Get("label")
		v2, _ := step.Get("when")
		v3, _ := step.Get("to")
		parts := []jsonx.Value{v, v2, v3}
		key := jsonx.Encode(parts)
		n, ok4 := index.Get(key)
		if !ok4 {
			n = len(groups)
		}
		if n == len(groups) {
			index.Insert(key, n)
			groups = append(groups, []int{})
		}
		groups[n] = append(groups[n], i)
	}
	return groups
}

func chartLiftToParents(states, steps []jsonx.Value) []jsonx.Value {
	parents := chartLiftParents(states, steps)
	var order []ChartRank
	for n := range len(parents) {
		if parents[n].Leaves >= 2 {
			order = append(order, ChartRank{First: len(parents[n].Path), Second: 0, Pos: n})
		}
	}
	slices.SortStableFunc(order, chartRankOrder)
	removed := rt.Filled[bool](len(steps), false)
	var lifted []jsonx.Value
	for _, rank := range order {
		parent := parents[rank.Pos]
		for _, group := range chartLiftGroups(parent, steps, removed) {
			if len(group) < parent.Leaves {
				continue
			}
			for _, i := range group {
				removed[i] = true
			}
			lifted = append(lifted, tourPut(steps[group[0]], "from", modelList(parent.Path)))
		}
	}
	var kept []jsonx.Value
	for i := range len(steps) {
		if !removed[i] {
			kept = append(kept, steps[i])
		}
	}
	for _, step := range lifted {
		kept = append(kept, step)
	}
	return kept
}

func chartLiftSteps(area jsonx.Value) jsonx.Value {
	steps := chartLiftToParents(rulesRows(area, "states"), rulesRows(area, "steps"))
	var merged []jsonx.Value
	var index rt.Map[string, int]
	for _, step := range steps {
		// Value keys replace JS path interning, keeping absent conditions distinct from strings.
		v, _ := step.Get("from")
		v2, _ := step.Get("to")
		v3, _ := step.Get("when")
		parts := []jsonx.Value{v, v2, v3}
		key := jsonx.Encode(parts)
		i, ok4 := index.Get(key)
		if !ok4 {
			i = len(merged)
		}
		if i < len(merged) {
			prior := boardDisplay(merged[i], "label", "")
			label := boardDisplay(step, "label", "")
			merged[i] = tourPut(merged[i], "label", cockpitStr(prior+" or "+label))
		} else {
			index.Insert(key, len(merged))
			merged = append(merged, step)
		}
	}
	return tourPut(area, "steps", tourRows(merged))
}

func chartLift(chart jsonx.Value) jsonx.Value {
	var regions []jsonx.Value
	for _, r := range rulesRows(chart, "regions") {
		regions = append(regions, chartLiftSteps(r))
	}
	return tourPut(chart, "regions", tourRows(regions))
}
