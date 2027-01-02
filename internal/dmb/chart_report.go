package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartReportList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	end := len(items) - 1
	return strings.Join(slices.Clone(items[0:end]), ", ") + " and " + items[end]
}

func chartReportPresent(item jsonx.Value, key string) bool {
	v, _ := item.Get(key)
	if v.IsNull() {
		return false
	}
	if v.IsBool() {
		value := v.Truth()
		return value
	}
	return true
}

func chartReportSize(item jsonx.Value, key string) int {
	v, _ := item.Get(key)
	if v.IsList() {
		items := v.Items()
		return len(items)
	}
	return 0
}

type ChartReportCounts struct {
	Size     int
	Arrows   int
	Reached  int
	Steps    int
	Past     int
	Excluded int
}

func chartReportCounts(graph, chart jsonx.Value) (ChartReportCounts, error) {
	counts := ChartReportCounts{}
	for _, area := range rulesRows(chart, "regions") {
		counts.Size += chartReportSize(area, "states")
		counts.Arrows += chartReportSize(area, "steps")
	}
	var past rt.Map[string, bool]
	v, _ := graph.Get("states")
	if v.IsObject() {
		keys := v.Keys()
		values := v.Items()
		for i := range len(keys) {
			outside := mcpBool(values[i], "past")
			past.Insert(keys[i], outside)
			if mcpBool(values[i], "excluded") {
				counts.Excluded++
			} else if outside {
				counts.Past++
			} else {
				counts.Reached++
			}
		}
	}
	for _, step := range rulesRows(graph, "steps") {
		id := boardDisplay(step, "to", "")
		outside, ok2 := past.Get(id)
		if !ok2 {
			return ChartReportCounts{}, UsageError{Message: "The chart lost track of " + jsonx.Encode(id) + "."}
		}
		if !outside {
			counts.Steps++
		}
	}
	return counts, nil
}

func chartReportIncludes(n int, drawn bool) string {
	if !drawn {
		return ""
	}
	if n == 1 {
		return ", and the chart includes it"
	}
	return ", and the chart includes them"
}

func chartReportIntro(result, chart jsonx.Value, out *[]string) error {
	v, _ := result.Get("graph")
	counts, err := chartReportCounts(v, chart)
	if err != nil {
		return err
	}
	states, _ := result.Get("states")
	paths := chartReportPresent(result, "paths")
	drawn := !chart.IsNull()
	drawing, _ := result.Get("drawing")
	dimensions := strconv.Itoa(counts.Size) + " states and " + strconv.Itoa(counts.Arrows) + " arrows"
	if paths {
		v2, _ := states.Get("distinct")
		distinct := rt.Or(v2.AsInt(), 0)
		var reached string
		if mcpBool(states, "complete") && !mcpBool(states, "cut") && distinct > 500 {
			reached = cqCommas(distinct) + " states, more than"
		} else {
			reached = "more states than"
		}
		var action string
		if drawn {
			action = "the chart draws only the bug paths: " + dimensions
		} else {
			action = "the command wrote no chart.mmd"
		}
		*out = append(*out, "TLC reached "+reached+" the chart budget of 500, so "+action+".")
	} else {
		*out = append(*out, "TLC reached "+strconv.Itoa(counts.Reached)+" states and "+strconv.Itoa(counts.Steps)+" steps. The chart draws "+dimensions+".")
	}
	if !drawing.IsNull() {
		*out = append(*out, "TLC stopped the drawing run with exit "+jsonField(drawing, "status")+", so the chart draws only the states that it reached before it stopped.")
	} else if !paths && counts.Reached == 0 {
		if boardRenderScore(states, "initial") != 0 {
			*out = append(*out, "Every initial state is outside the constraints, so TLC explores none of them.")
		} else {
			*out = append(*out, "TLC found no state that satisfies Init, so no state can break a rule.")
		}
	}
	if counts.Past > 0 {
		var prefixValue string
		if counts.Past == 1 {
			prefixValue = "1 state outside the constraints ends"
		} else {
			prefixValue = strconv.Itoa(counts.Past) + " states outside the constraints each end"
		}
		*out = append(*out, prefixValue+" a rule's path"+chartReportIncludes(counts.Past, drawn)+". TLC checks the rules in a state outside the constraints, but it does not explore past it.")
	}
	if counts.Excluded > 0 {
		var prefixValue2 string
		if counts.Excluded == 1 {
			prefixValue2 = "1 step that the constraints exclude ends"
		} else {
			prefixValue2 = strconv.Itoa(counts.Excluded) + " steps that the constraints exclude each end"
		}
		*out = append(*out, prefixValue2+" a rule's path"+chartReportIncludes(counts.Excluded, drawn)+". TLC checks the rules after such a step, but it does not take the step.")
	}
	return nil
}

func chartReportNotes(result jsonx.Value, chart, spec jsonx.Value, out *[]string) {
	insideValue := boardRenderScore(chart, "inside")
	quiet := boardRenderScore(chart, "quiet")
	if insideValue != 0 {
		*out = append(*out, "The chart does not draw "+strconv.FormatInt(insideValue, 10)+" steps that stay in one chart state.")
	}
	if quiet != 0 {
		*out = append(*out, "The view hides "+strconv.FormatInt(quiet, 10)+" steps, so the chart does not draw them.")
	}
	var keys rt.Set[string]
	for _, section := range rulesRows(spec, "written") {
		keys.Insert(boardDisplay(section, "key", ""))
	}
	if !chartReportPresent(result, "paths") {
		for _, verdict := range rulesRows(result, "rules") {
			rule, _ := verdict.Get("rule")
			if boardDisplay(rule, "kind", "") != "deadlock" || boardDisplay(verdict, "outcome", "") != "broken" {
				continue
			}
			if chartReportPresent(result, "drawing") {
				*out = append(*out, "The chart marks only the deadlock that TLC reports, because the drawing run stopped before it reached every state.")
			} else if keys.Has("CONSTRAINT") || keys.Has("ACTION_CONSTRAINT") {
				*out = append(*out, "The chart marks only the deadlock that TLC reports. Under a CONSTRAINT or an ACTION_CONSTRAINT, a state with no step in the chart can still have steps that the constraints leave out, and TLC does not count it as a deadlock.")
			}
		}
	}
	lie := boardDisplay(chart, "lie", "")
	if !(lie == "") {
		*out = append(*out, lie+" So the chart draws parent states in place of regions.")
	}
	for _, note := range cockpitStrings(chart, "notes") {
		*out = append(*out, note)
	}
	var merged []string
	for _, key := range []string{"VIEW", "SYMMETRY"} {
		if keys.Has(key) {
			merged = append(merged, key)
		}
	}
	if !chart.IsNull() && !(len(merged) == 0) {
		*out = append(*out, "With "+chartReportList(merged)+", TLC keeps one representative for each group of states that it counts as the same. An arrow can lead to the representative rather than to the state that the step reaches.")
	}
}

func chartReportState(state jsonx.Value) string {
	var parts []string
	if state.IsObject() {
		keys := state.Keys()
		for i := range len(keys) {
			name := keys[i]
			var prefixValue string
			if name == "" {
				prefixValue = ""
			} else {
				prefixValue = name + " "
			}
			parts = append(parts, prefixValue+strings.Join(cockpitStrings(state, name), " / "))
		}
	}
	return strings.Join(parts, ", ")
}

func chartReportStory(bug, story jsonx.Value, out *[]string) error {
	if !story.IsList() {
		return UsageError{Message: "The chart lost track of " + jsonx.Encode(bug) + "."}
	}
	items := story.Items()
	v, _ := bug.Get("loop")
	found := v.AsInt()
	if found == nil {
		found = new(len(items))
	}
	start := *found
	var runs []string
	for i := range len(items) {
		v2, _ := items[i].Get("state")
		state := chartReportState(v2)
		step := boardDisplay(items[i], "step", "")
		var prefixValue string
		if step == "" {
			prefixValue = ""
		} else {
			prefixValue = step + ": "
		}
		*out = append(*out, strconv.Itoa(i)+". "+prefixValue+state)
		quoted := "\"" + state + "\""
		if i >= start && !ciIn(runs, quoted) {
			runs = append(runs, quoted)
		}
	}
	if len(runs) == 0 {
		return nil
	}
	if mcpBool(bug, "stutters") {
		*out = append(*out, "The run stops in "+runs[0]+" forever.")
	} else if len(runs) == 1 {
		*out = append(*out, "The run stays in "+runs[0]+" forever.")
	} else {
		*out = append(*out, "The run loops through "+chartReportList(runs)+" forever.")
	}
	return nil
}

func chartReportBugs(input jsonx.Value, out *[]string) (rt.Set[string], error) {
	found := rulesRows(input, "found")
	stories := rulesRows(input, "stories")
	var drawn rt.Set[string]
	for i := range len(found) {
		rule, _ := found[i].Get("rule")
		drawn.Insert(chartRuleKey(rule))
		name := boardDisplay(rule, "name", "")
		n := chartReportSize(found[i], "path")
		var steps string
		if n == 1 {
			steps = "1 step"
		} else {
			steps = strconv.Itoa(n) + " steps"
		}
		*out = append(*out, "")
		*out = append(*out, "## "+name+" breaks")
		if boardDisplay(rule, "kind", "") == "property" {
			*out = append(*out, "TLC's counterexample is in tlc-"+name+".out. It has "+steps+":")
		} else {
			*out = append(*out, "The shortest path has "+steps+":")
		}
		var story jsonx.Value
		if i < len(stories) {
			story = stories[i]
		} else {
			story = jsonx.Value{}
		}
		if err := chartReportStory(found[i], story, out); err != nil {
			return rt.Set[string]{}, err
		}
	}
	return drawn, nil
}

func chartReportStop(result jsonx.Value, n int, out *[]string) {
	var which string
	if n == 1 {
		which = "this rule"
	} else {
		which = "these rules"
	}
	if n > 0 {
		v, _ := result.Get("states")
		if mcpBool(v, "cut") {
			*out = append(*out, "After the first break, each TLC run stops at 100,000 distinct states. A run reached that bound before it checked "+which+" in every state.")
		}
	}
	stop, _ := result.Get("stop")
	if stop.IsNull() {
		return
	}
	status := jsonField(stop, "status")
	if n > 0 {
		*out = append(*out, "TLC stopped with exit "+status+" before it checked "+which+":")
	} else {
		*out = append(*out, "")
		*out = append(*out, "## TLC stopped")
		*out = append(*out, "TLC stopped with exit "+status+":")
	}
	*out = append(*out, "```")
	*out = append(*out, boardDisplay(stop, "message", ""))
	*out = append(*out, "```")
}

func chartReportRules(result jsonx.Value, drawn rt.Set[string], out *[]string) {
	var holds []string
	var unchecked []string
	var initial []string
	for _, field := range []string{"rules", "properties"} {
		for _, verdict := range rulesRows(result, field) {
			rule, _ := verdict.Get("rule")
			name := boardDisplay(rule, "name", "")
			outcome := boardDisplay(verdict, "outcome", "")
			if outcome == "holds" {
				holds = append(holds, name)
				if field == "properties" && mcpBool(verdict, "initialOnly") {
					initial = append(initial, name)
				}
			} else if outcome == "not checked" {
				unchecked = append(unchecked, name)
			} else if chartReportPresent(verdict, "messages") && !drawn.Has(chartRuleKey(rule)) {
				*out = append(*out, "")
				*out = append(*out, "## "+name+" breaks")
				*out = append(*out, "TLC found a counterexample. It is in tlc-"+name+".out.")
			}
		}
	}
	if !(len(holds) == 0) {
		*out = append(*out, "")
		*out = append(*out, "## Rules that hold")
		*out = append(*out, strings.Join(holds, ", "))
	}
	if !(len(unchecked) == 0) {
		*out = append(*out, "")
		*out = append(*out, "## Rules not checked")
		*out = append(*out, strings.Join(unchecked, ", "))
	}
	chartReportStop(result, len(unchecked), out)
	for _, name := range initial {
		*out = append(*out, "TLC checked "+name+" only in the initial states, because it has no [], <>, or ~>. List it as an INVARIANT to check every state.")
	}
}

func chartReport(input jsonx.Value) (string, error) {
	result, _ := input.Get("result")
	spec, _ := result.Get("spec")
	chart, _ := input.Get("chart")
	out := []string{"# " + boardDisplay(spec, "module", ""), ""}
	if err := chartReportIntro(result, chart, &out); err != nil {
		return "", err
	}
	chartReportNotes(result, chart, spec, &out)
	drawn, err := chartReportBugs(input, &out)
	if err != nil {
		return "", err
	}
	chartReportRules(result, drawn, &out)
	return strings.Join(out, "\n"), nil
}
