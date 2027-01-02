package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartRegionRuleOrder(a, b jsonx.Value) int {
	cmpValue := chartByText(boardDisplay(a, "name", ""), boardDisplay(b, "name", ""))
	if cmpValue != 0 {
		return cmpValue
	}
	return chartByText(boardDisplay(a, "kind", ""), boardDisplay(b, "kind", ""))
}

func chartRegionBreaks(data ChartRegionData, members []int) jsonx.Value {
	var rules []jsonx.Value
	var counts rt.Map[string, int]
	for _, i := range members {
		var seen rt.Set[string]
		for _, rule := range rulesRows(data.States[i], "breaks") {
			key := chartRuleKey(rule)
			if seen.Has(key) {
				continue
			}
			seen.Insert(key)
			count, _ := counts.Get(key)
			if count == 0 {
				rules = append(rules, rule)
			}
			counts.Insert(key, count+1)
		}
	}
	slices.SortStableFunc(rules, chartRegionRuleOrder)
	var breaks []jsonx.Value
	for _, rule := range rules {
		v, _ := counts.Get(chartRuleKey(rule))
		always := v == len(members)
		breaks = append(breaks, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "rule", B: rule}, rt.Tuple2[string, jsonx.Value]{A: "always", B: jsonx.Bool(always)}}))
	}
	return tourRows(breaks)
}

func chartRegionState(data ChartRegionData, r int, key string, path []string, members []int) jsonx.Value {
	start := false
	lead := false
	repeats := false
	group, _ := rt.At(data.Groups, members[0])
	for _, i := range members {
		start = start || mcpBool(data.States[i], "start")
		lead = lead || data.Lead.Has(i)
		repeats = repeats || data.Repeats.Has(i)
		v, _ := rt.At(data.Groups, i)
		if !rt.Equal(v, group) {
			group = jsonx.Value{}
		}
	}
	works := data.Works.Has(strconv.Itoa(r)+":"+key) && !data.Hidden.Has(strconv.Itoa(r)+":"+key)
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("path", modelList(path))
	fields.Insert("start", jsonx.Bool(start))
	fields.Insert("members", chartIndices(members))
	fields.Insert("works", jsonx.Bool(works))
	fields.Insert("lead", jsonx.Bool(lead))
	fields.Insert("repeats", jsonx.Bool(repeats))
	fields.Insert("breaks", chartRegionBreaks(data, members))
	if !rt.Equal(group, jsonx.Value{}) {
		fields.Insert("group", group)
	}
	return rulesObj(fields)
}

func chartRegionStates(data ChartRegionData, r int) ([]jsonx.Value, error) {
	var order []string
	var grouped rt.Map[string, []int]
	var parents rt.Set[string]
	for _, i := range data.Order {
		key := data.Keys[r][i]
		found := grouped.Remove(key)
		if found == nil {
			found = new([]int{})
		}
		members := *found
		if len(members) == 0 {
			order = append(order, key)
			path, err := chartUnkey(key)
			if err != nil {
				return nil, err
			}
			end := len(path)
			for k := 1; k < end; k++ {
				parents.Insert(jsonx.Encode(slices.Clone(path[0:k])))
			}
		}
		members = append(members, i)
		grouped.Insert(key, members)
	}
	var states []jsonx.Value
	for _, key := range order {
		path, err := chartUnkey(key)
		if err != nil {
			return nil, err
		}
		if parents.Has(key) {
			text := strings.Join(path, " / ")
			name := data.Names[r]
			var suffix string
			if name == "" {
				suffix = ""
			} else {
				suffix = " in " + name
			}
			return nil, UsageError{Message: "The view's state() returned " + text + " both as a state and as a parent state" + suffix + ". Give that state a child name of its own."}
		}
		found := grouped.Remove(key)
		if found == nil {
			continue
		}
		members := *found
		states = append(states, chartRegionState(data, r, key, path, members))
	}
	return states, nil
}
