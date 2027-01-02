package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartMm struct {
	Next     int
	Ids      rt.Map[string, string]
	Colors   jsonx.Value
	Used     rt.Set[string]
	Definite rt.Set[string]
	Possible rt.Set[string]
	Marks    []string
	Body     []string
}

func chartMmID(mm *ChartMm, path []string) string {
	key := jsonx.Encode(path)
	v, v2 := mm.Ids.Get(key)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return result.Value
	}
	id := "s" + strconv.Itoa(mm.Next)
	mm.Next++
	mm.Ids.Insert(key, id)
	return id
}

func chartMmLine(mm *ChartMm, e ChartMmEdge, indent string) {
	var src string
	if e.Start {
		src = "[*]"
	} else {
		src = chartMmID(mm, e.Source)
	}
	dest := chartMmID(mm, e.Dest)
	var label string
	if e.Label != nil {
		label = ": " + chartMmEscape(*e.Label, false)
	} else {
		label = ""
	}
	mm.Body = append(mm.Body, indent+src+" --> "+dest+label)
}

func chartMmMarks(mm *ChartMm, state jsonx.Value, id string) {
	broken := rulesRows(state, "breaks")
	mark := ""
	if !(len(broken) == 0) && !mcpBool(state, "works") {
		mark = "mayBreak"
		for _, b := range broken {
			if mcpBool(b, "always") {
				mark = "breaks"
				break
			}
		}
		for _, b2 := range broken {
			v, _ := b2.Get("rule")
			name := boardDisplay(v, "name", "")
			if mark == "breaks" {
				mm.Definite.Insert(name)
			} else {
				mm.Possible.Insert(name)
			}
		}
	}
	group, _ := state.Get("group")
	var color string
	if rt.Equal(group, jsonx.Value{}) {
		color = ""
	} else {
		found := group.AsString()
		if found == nil {
			found = new(simJSON(group))
		}
		color = boardDisplay(mm.Colors, *found, "")
	}
	var lead string
	if mcpBool(state, "lead") {
		lead = "bugPath"
	} else {
		lead = ""
	}
	var repeats string
	if mcpBool(state, "repeats") {
		repeats = "repeats"
	} else {
		repeats = ""
	}
	for _, name := range []string{color, mark, lead, repeats} {
		if name == "" {
			continue
		}
		mm.Used.Insert(name)
		mm.Marks = append(mm.Marks, "  class "+id+" "+name)
	}
}

func chartMmTree(mm *ChartMm, prefixValue []string, indent string, states []jsonx.Value, edges []ChartMmEdge) error {
	var heads []string
	var leaves rt.Map[string, jsonx.Value]
	var groups rt.Map[string, []jsonx.Value]
	for _, state := range states {
		path := cockpitStrings(state, "path")
		if len(path) <= len(prefixValue) {
			return UsageError{Message: "Expected a nonempty statechart path"}
		}
		head := path[len(prefixValue)]
		if !groups.Has(head) {
			heads = append(heads, head)
		}
		found := groups.Remove(head)
		if found == nil {
			found = new([]jsonx.Value{})
		}
		inner := *found
		if len(path) > len(prefixValue)+1 {
			inner = append(inner, state)
		} else {
			leaves.Insert(head, state)
		}
		groups.Insert(head, inner)
	}
	for _, head := range heads {
		path := slices.Clone(prefixValue)
		path = append(path, head)
		id := chartMmID(mm, path)
		found := groups.Remove(head)
		if found == nil {
			found = new([]jsonx.Value{})
		}
		inner := *found
		if len(inner) == 0 {
			mm.Body = append(mm.Body, indent+id+": "+chartMmEscape(head, false))
			v, _ := leaves.Get(head)
			chartMmMarks(mm, v, id)
			continue
		}
		mm.Body = append(mm.Body, indent+"state \""+chartMmEscape(head, true)+"\" as "+id+" {")
		if err := chartMmTree(mm, path, indent+"  ", inner, edges); err != nil {
			return err
		}
		for _, e := range edges {
			if e.Start && len(e.Source) == len(path) && chartMmWithin(path, e.Source) {
				chartMmLine(mm, e, indent+"  ")
			}
		}
		mm.Body = append(mm.Body, indent+"}")
	}
	return nil
}

func chartMmBody(mm *ChartMm, panels []jsonx.Value) error {
	multi := len(panels) > 1
	var indent string
	if multi {
		indent = "      "
	} else {
		indent = "  "
	}
	if multi {
		mm.Body = append(mm.Body, "  state \"At the same time\" as all {")
	}
	for i := range len(panels) {
		var panel jsonx.Value = panels[i]
		if multi {
			if i > 0 {
				mm.Body = append(mm.Body, "    --")
			}
			name := chartMmEscape(boardDisplay(panel, "name", ""), true)
			mm.Body = append(mm.Body, "    state \""+name+"\" as r"+strconv.Itoa(i)+" {")
		}
		mm.Ids = rt.Map[string, string]{}
		edges := chartMmEdges(panel)
		if err := chartMmTree(mm, []string{}, indent, rulesRows(panel, "states"), edges); err != nil {
			return err
		}
		for _, e := range edges {
			if !e.Start || len(e.Source) == 0 {
				chartMmLine(mm, e, indent)
			}
		}
		if multi {
			mm.Body = append(mm.Body, "    }")
		}
	}
	if multi {
		mm.Body = append(mm.Body, "  }")
	}
	return nil
}

func chartMmOr(names []string) string {
	sorted := slices.Clone(names)
	slices.SortStableFunc(sorted, chartByText)
	return strings.Join(sorted, " or ")
}

func chartMmLegend(mm ChartMm, chart jsonx.Value, lines *[]string) {
	var entries []rt.Tuple2[string, string]
	if mm.Colors.IsObject() {
		keys := mm.Colors.Keys()
		values := mm.Colors.Items()
		for i := range len(keys) {
			cls := rt.Or(values[i].AsString(), "")
			if mm.Used.Has(cls) {
				entries = append(entries, rt.Tuple2[string, string]{A: keys[i], B: cls})
			}
		}
	}
	if mm.Used.Has("breaks") {
		entries = append(entries, rt.Tuple2[string, string]{A: "Breaks " + chartMmOr(slices.Clone(mm.Definite.Items())), B: "breaks"})
	}
	if mm.Used.Has("mayBreak") {
		entries = append(entries, rt.Tuple2[string, string]{A: "Breaks " + chartMmOr(slices.Clone(mm.Possible.Items())) + " in some cases", B: "mayBreak"})
	}
	if mm.Used.Has("bugPath") {
		paths := chartMmOr(cockpitStrings(chart, "paths"))
		entries = append(entries, rt.Tuple2[string, string]{A: "Path to the " + paths + " bug", B: "bugPath"})
	}
	if mm.Used.Has("repeats") {
		loops := chartMmOr(cockpitStrings(chart, "loops"))
		entries = append(entries, rt.Tuple2[string, string]{A: "Repeats forever, so " + loops + " breaks", B: "repeats"})
	}
	if len(entries) == 0 {
		return
	}
	*lines = append(*lines, "  state \"Legend\" as legend {")
	for i := range len(entries) {
		pair := entries[i]
		name, _ := pair.A, pair.B
		*lines = append(*lines, "    lg"+strconv.Itoa(i)+": "+chartMmEscape(name, false))
	}
	*lines = append(*lines, "  }")
	for i := range len(entries) {
		pair := entries[i]
		_, cls := pair.A, pair.B
		*lines = append(*lines, "  class lg"+strconv.Itoa(i)+" "+cls)
	}
}

func chartMermaid(chart jsonx.Value) (string, error) {
	v, _ := chart.Get("colors")
	mm := ChartMm{Colors: v}
	panels := rulesRows(chart, "regions")
	if len(panels) == 0 {
		return "", UsageError{Message: "Expected a chart with at least one region"}
	}
	if err := chartMmBody(&mm, panels); err != nil {
		return "", err
	}
	var lines []string
	title := rt.Replace(chartMmCode(boardDisplay(chart, "title", ""), true), "<", "ﬂ°°60¶ß")
	if !(title == "") {
		lines = append(lines, "---")
		lines = append(lines, "title: "+jsonx.Encode(title))
		lines = append(lines, "---")
	}
	lines = append(lines, "stateDiagram-v2")
	if len(panels) > 1 {
		lines = append(lines, "  direction LR")
	}
	chartMmLegend(mm, chart, &lines)
	for _, line := range mm.Body {
		lines = append(lines, line)
	}
	if mm.Used.Has("breaks") {
		lines = append(lines, "  classDef breaks fill:#ffecee,stroke:#e72e3b,stroke-width:2.5px,color:#cd2834")
	}
	if mm.Used.Has("mayBreak") {
		lines = append(lines, "  classDef mayBreak fill:#fff3e6,stroke:#e8730c,stroke-width:2.5px,color:#b85a06")
	}
	for _, line2 := range mm.Marks {
		lines = append(lines, line2)
	}
	return strings.Join(lines, "\n"), nil
}
