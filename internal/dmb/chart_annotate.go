package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartBreak(breaks *[]jsonx.Value, rule jsonx.Value) {
	key := chartRuleKey(rule)
	for _, item := range *breaks {
		if chartRuleKey(item) == key {
			return
		}
	}
	*breaks = append(*breaks, rule)
}

func chartMarkBreak(g *ChartDrawing, id string, rule jsonx.Value, unique, terminal bool) {
	state, _ := g.States.Get(id)
	breaks := rulesRows(state, "breaks")
	if unique {
		chartBreak(&breaks, rule)
	} else {
		breaks = append(breaks, rule)
	}
	state = tourPut(state, "breaks", tourRows(breaks))
	if terminal {
		ends := rulesRows(state, "ends")
		ends = append(ends, rule)
		state = tourPut(state, "ends", tourRows(ends))
	}
	g.States.Insert(id, state)
}

func chartIndexGraph(g *ChartDrawing, graph jsonx.Value) {
	v, _ := graph.Get("states")
	g.States = decisionFields(v)
	g.Order = cockpitStrings(graph, "stateOrder")
	if len(g.Order) == 0 {
		v2, _ := graph.Get("states")
		if v2.IsObject() {
			keys := v2.Keys()
			for i := range len(keys) {
				g.Order = append(g.Order, keys[i])
			}
		}
	}
	for _, id := range g.Order {
		state, _ := g.States.Get(id)
		if !mcpBool(state, "excluded") {
			v3, _ := state.Get("vars")
			g.Ids.Insert(chartStateKey(v3, g.Names), id)
		}
	}
	g.Steps = rulesRows(graph, "steps")
	for _, step := range g.Steps {
		src := boardDisplay(step, "from", "")
		key := chartEdgeKey(src, boardDisplay(step, "to", ""), boardDisplay(step, "action", ""))
		if !g.Taken.Has(key) {
			g.Taken.Insert(key, step)
		}
		g.Outgoing.Insert(src)
	}
}

func chartApplyMarks(g *ChartDrawing, input jsonx.Value) {
	var broken rt.Map[string, jsonx.Value]
	for _, verdict := range rulesRows(input, "rules") {
		rule, _ := verdict.Get("rule")
		if boardDisplay(rule, "kind", "") == "invariant" && boardDisplay(verdict, "outcome", "") == "broken" {
			broken.Insert(boardDisplay(rule, "name", ""), rule)
		}
	}
	for _, mark := range rulesRows(input, "marks") {
		var parts []string
		for _, item := range rulesRows(mark, "values") {
			parts = append(parts, chartValueKey(item))
		}
		key := strings.Join(parts, ",")
		for _, name := range cockpitStrings(mark, "broken") {
			rule, ok := broken.Get(name)
			if !ok {
				continue
			}
			v, v2 := g.Ids.Get(key)
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				chartMarkBreak(g, result.Value, rule, false, false)
			} else {
				pending, _ := g.Past.GetClone(key)
				chartBreak(&pending, rule)
				g.Past.Insert(key, pending)
			}
		}
	}
}

func chartAddPast(g *ChartDrawing, seq []jsonx.Value, rule jsonx.Value, excludes bool) error {
	end := len(seq) - 1
	src := ""
	for i := range end {
		v, _ := seq[i].Get("vars")
		k := chartStateKey(v, g.Names)
		v2, ok2 := g.Ids.Get(k)
		if !ok2 {
			return UsageError{Message: "TLC's trace for " + boardDisplay(rule, "name", "") + " has a state before its last that the dump does not list."}
		}
		src = v2
	}
	vars, _ := seq[end].Get("vars")
	key := chartStateKey(vars, g.Names)
	action := boardDisplay(seq[end], "action", "")
	dest, _ := g.Ids.Get(key)
	reached, _ := g.States.Get(dest)
	excluded := excludes && end > 0 && !(dest == "") && !mcpBool(reached, "past") && !g.Taken.Has(chartEdgeKey(src, dest, action))
	if excluded {
		dest = "past " + dest + " " + action + " " + src
	}
	if dest == "" {
		dest = "past " + strconv.Itoa(len(g.Order))
	}
	if !g.States.Has(dest) {
		var marked []jsonx.Value
		if excluded {
			marked = rulesRows(reached, "breaks")
		} else {
			v, _ := g.Past.GetClone(key)
			marked = v
		}
		var breaks []jsonx.Value
		for _, item := range marked {
			chartBreak(&breaks, item)
		}
		state := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "vars", B: vars}, rt.Tuple2[string, jsonx.Value]{A: "start", B: jsonx.Bool(end == 0)}, rt.Tuple2[string, jsonx.Value]{A: "breaks", B: tourRows(breaks)}, rt.Tuple2[string, jsonx.Value]{A: "past", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "excluded", B: jsonx.Bool(excluded)}})
		g.States.Insert(dest, state)
		g.Order = append(g.Order, dest)
		if !excluded {
			g.Ids.Insert(key, dest)
		}
	}
	chartMarkBreak(g, dest, rule, true, true)
	if !(src == "") {
		v, _ := g.States.Get(dest)
		if mcpBool(v, "past") {
			chartAddEdge(g, src, dest, action)
		}
	}
	return nil
}

func chartDeadEnds(g *ChartDrawing, rule jsonx.Value) {
	order := slices.Clone(g.Order)
	for _, id := range order {
		if !g.Outgoing.Has(id) {
			v, _ := g.States.Get(id)
			if !mcpBool(v, "past") {
				chartMarkBreak(g, id, rule, false, false)
			}
		}
	}
}

func chartRuleTrace(g *ChartDrawing, verdict jsonx.Value, create bool, partial, excludes bool) (*jsonx.Value, error) {
	v, _ := verdict.Get("trace")
	if v.IsNull() {
		return nil, nil
	}
	rule, _ := verdict.Get("rule")
	seq := rulesRows(verdict, "trace")
	if !create && partial {
		v2, err := chartRoute(g, seq, false)
		if err != nil {
			return nil, err
		}
		if v2 == nil {
			return nil, nil
		}
	}
	if len(seq) == 0 {
		return nil, UsageError{Message: "TLC's trace for " + boardDisplay(rule, "name", "") + " has no states."}
	}
	if !create {
		if err := chartAddPast(g, seq, rule, excludes); err != nil {
			return nil, err
		}
		return nil, nil
	}
	v3, err := chartRoute(g, seq, true)
	if err != nil {
		return nil, err
	}
	if v3 == nil {
		return nil, nil
	}
	v4, _ := seq[len(seq)-1].Get("vars")
	id, err := chartPathID(g, v4, false, false)
	if err != nil {
		return nil, err
	}
	chartMarkBreak(g, id, rule, true, false)
	return new(tourPut(*v3, "rule", rule)), nil
}

func chartAnnotate(input jsonx.Value) (jsonx.Value, error) {
	spec, _ := input.Get("spec")
	g := ChartDrawing{Names: cockpitStrings(spec, "variables")}
	graph, _ := input.Get("graph")
	create := graph.IsNull()
	v, _ := input.Get("drawing")
	partial := !v.IsNull()
	if !create {
		chartIndexGraph(&g, graph)
		chartApplyMarks(&g, input)
	}
	excludes := false
	constrained := false
	for _, section := range rulesRows(spec, "written") {
		kind := boardDisplay(section, "key", "")
		if kind == "ACTION_CONSTRAINT" {
			excludes = true
		}
		if kind == "CONSTRAINT" {
			constrained = true
		}
	}
	var paths []jsonx.Value
	for _, verdict := range rulesRows(input, "rules") {
		if boardDisplay(verdict, "outcome", "") != "broken" {
			continue
		}
		rule, _ := verdict.Get("rule")
		if !create && !partial && !constrained && !excludes && boardDisplay(rule, "kind", "") == "deadlock" {
			chartDeadEnds(&g, rule)
		}
		v2, err := chartRuleTrace(&g, verdict, create, partial, excludes)
		if err != nil {
			return jsonx.Value{}, err
		}
		if v2 != nil {
			paths = append(paths, *v2)
		}
	}
	properties, err := chartProperties(&g, rulesRows(input, "properties"), create)
	if err != nil {
		return jsonx.Value{}, err
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "states", B: rulesObj(g.States)}, rt.Tuple2[string, jsonx.Value]{A: "stateOrder", B: modelList(g.Order)}, rt.Tuple2[string, jsonx.Value]{A: "steps", B: tourRows(g.Steps)}})
	out := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "graph", B: result}, rt.Tuple2[string, jsonx.Value]{A: "properties", B: properties}})
	if create {
		return tourPut(out, "paths", tourRows(paths)), nil
	}
	return out, nil
}
