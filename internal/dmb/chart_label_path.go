package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartLabelStepKey(step jsonx.Value) string {
	return modelList([]string{boardDisplay(step, "from", ""), boardDisplay(step, "to", ""), boardDisplay(step, "action", "")}).Encode()
}

func chartLabelIndex(index jsonx.Value, id string) (int, error) {
	v, _ := index.Get(id)
	value := rt.Or(v.AsInt64(), -1)
	if value < 0 {
		return 0, UsageError{Message: "The chart lost track of " + jsonx.Encode(id) + "."}
	}
	return int(value), nil
}

func chartSeqOf(bug, index jsonx.Value) ([]int, error) {
	v, err := chartLabelIndex(index, boardDisplay(bug, "start", ""))
	if err != nil {
		return nil, err
	}
	seq := []int{v}
	for _, p := range rulesRows(bug, "path") {
		v2, err := chartLabelIndex(index, boardDisplay(p, "state", ""))
		if err != nil {
			return nil, err
		}
		seq = append(seq, v2)
	}
	return seq, nil
}

func chartLoopOf(bug, index jsonx.Value) ([]int, error) {
	var result []int
	v, _ := bug.Get("loop")
	found := v.AsInt64()
	if found == nil {
		return result, nil
	}
	seq, err := chartSeqOf(bug, index)
	if err != nil {
		return nil, err
	}
	var seen rt.Set[int]
	var first int
	if *found < 0 {
		first = int(max(0, int64(len(seq))+*found))
	} else {
		first = int(*found)
	}
	end := len(seq)
	for i := first; i < end; i++ {
		if !seen.Has(seq[i]) {
			seen.Insert(seq[i])
			result = append(result, seq[i])
		}
	}
	return result, nil
}

func chartUnlabeled(step jsonx.Value, bug, states jsonx.Value) string {
	v, _ := states.Get(boardDisplay(step, "from", ""))
	before, _ := v.Get("vars")
	v2, _ := states.Get(boardDisplay(step, "to", ""))
	after, _ := v2.Get("vars")
	var changed []string
	if after.IsObject() {
		keys := after.Keys()
		values := after.Items()
		for i := range len(keys) {
			v3, _ := before.Get(keys[i])
			if chartValueKey(v3) != chartValueKey(values[i]) {
				changed = append(changed, keys[i])
			}
		}
	}
	var what string
	if len(changed) == 0 {
		what = "nothing"
	} else {
		what = strings.Join(changed, ", ")
	}
	var suffix string
	v3, _ := bug.Get("loop")
	if v3.AsInt64() != nil {
		suffix = " or leaves its loop"
	} else {
		suffix = ""
	}
	v4, _ := bug.Get("rule")
	rule := boardDisplay(v4, "name", "")
	action := boardDisplay(step, "action", "")
	return "The view's step() returned null for the step " + action + " that changes " + what + ". It is on the path to the " + rule + " bug" + suffix + ", so label it."
}

type ChartPathIndex struct {
	Positions rt.Map[string, int]
	Entries   []jsonx.Value
	Marked    []int
}

func chartPathIndex(steps, found []jsonx.Value) ChartPathIndex {
	result := ChartPathIndex{}
	var onPath rt.Set[string]
	for _, bug := range found {
		for _, p := range rulesRows(bug, "path") {
			v, _ := p.Get("step")
			onPath.Insert(chartLabelStepKey(v))
		}
	}
	for j := range len(steps) {
		key := chartLabelStepKey(steps[j])
		// A serialized path has no JS object identity. BFS selects the first identical edge.
		if onPath.Has(key) && !result.Positions.Has(key) {
			result.Positions.Insert(key, j)
			result.Marked = append(result.Marked, 1)
			result.Entries = append(result.Entries, tourRows([]jsonx.Value{steps[j], cockpitNum(j)}))
		} else {
			result.Marked = append(result.Marked, 0)
		}
	}
	return result
}

func chartLabelCheck(graph, walked jsonx.Value, labels, found []jsonx.Value, positions rt.Map[string, int]) error {
	states, _ := graph.Get("states")
	steps := rulesRows(graph, "steps")
	sources := rulesRows(walked, "from")
	targets := rulesRows(walked, "to")
	for _, bug := range found {
		if err := chartCheckBugPath(labels, positions, states, bug); err != nil {
			return err
		}
		v, _ := walked.Get("index")
		members, err := chartLoopOf(bug, v)
		if err != nil {
			return err
		}
		if len(members) == 0 {
			continue
		}
		var inLoop rt.Set[int]
		for _, i := range members {
			inLoop.Insert(i)
		}
		for j := range len(labels) {
			is := false
			if value := labels[j]; value.IsNull() {
				is = true
			}
			if !is {
				continue
			}
			source := int(rt.Or(sources[j].AsInt64(), 0))
			target := int(rt.Or(targets[j].AsInt64(), 0))
			if inLoop.Has(source) && !inLoop.Has(target) {
				return UsageError{Message: chartUnlabeled(steps[j], bug, states)}
			}
		}
	}
	return nil
}

func chartCheckBugPath(labels []jsonx.Value, positions rt.Map[string, int], states, bug jsonx.Value) error {
	for _, p := range rulesRows(bug, "path") {
		step, _ := p.Get("step")
		j, ok3 := positions.Get(chartLabelStepKey(step))
		if !ok3 {
			return UsageError{Message: "The chart lost track of " + jsonx.Encode(step) + "."}
		}
		if value := labels[j]; value.IsNull() {
			return UsageError{Message: chartUnlabeled(step, bug, states)}
		}
	}
	return nil
}

func chartStories(graph, found jsonx.Value, walked, labels jsonx.Value) (jsonx.Value, error) {
	shapes := rulesRows(labels, "shapes")
	drawn := rulesRows(labels, "drawnLabels")
	var positions rt.Map[string, int]
	for _, pair := range rulesRows(labels, "pathStepIndex") {
		if pair.IsList() {
			items := pair.Items()
			if true && len(items) == 2 {
				positions.Insert(chartLabelStepKey(items[0]), int(rt.Or(items[1].AsInt64(), 0)))
			}
		}
	}
	var stories []jsonx.Value
	index, _ := walked.Get("index")
	if found.IsList() {
		items := found.Items()
		for i := range len(items) {
			var bug jsonx.Value = items[i]
			seq, err := chartSeqOf(bug, index)
			if err != nil {
				return jsonx.Value{}, err
			}
			path := rulesRows(bug, "path")
			story := []jsonx.Value{cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: shapes[seq[0]]}})}
			for k := range len(path) {
				step, _ := path[k].Get("step")
				j, ok3 := positions.Get(chartLabelStepKey(step))
				if !ok3 {
					return jsonx.Value{}, UsageError{Message: "The chart lost track of " + jsonx.Encode(step) + "."}
				}
				if value := drawn[j]; value.IsNull() {
					v, _ := graph.Get("states")
					return jsonx.Value{}, UsageError{Message: chartUnlabeled(step, bug, v)}
				}
				story = append(story, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "step", B: drawn[j]}, rt.Tuple2[string, jsonx.Value]{A: "state", B: shapes[seq[k+1]]}}))
			}
			stories = append(stories, tourRows(story))
		}
	}
	return tourRows(stories), nil
}
