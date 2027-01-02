package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartRegionGuard struct {
	Tuples   [][]string
	Allowed  []string
	OK       rt.Set[string]
	Taken    [][]string
	Only     [][]string
	Excluded [][]string
}

func chartRegionMovesGuard(data ChartRegionData, r int, members, sources []int) ChartRegionGuard {
	guard := ChartRegionGuard{}
	for _, i := range sources {
		tuple := jsonx.Encode(chartRegionTuple(data, i, r))
		if !guard.OK.Has(tuple) {
			guard.Allowed = append(guard.Allowed, tuple)
			guard.OK.Insert(tuple)
		}
	}
	var seen rt.Set[string]
	for _, i2 := range members {
		tuple := chartRegionTuple(data, i2, r)
		key := jsonx.Encode(tuple)
		if !seen.Has(key) {
			guard.Tuples = append(guard.Tuples, tuple)
			seen.Insert(key)
		}
	}
	end := len(data.Names)
	for j := 1; j < end; j++ {
		taken, only, excluded := chartRegionGuardValues(guard, j-1)
		guard.Taken = append(guard.Taken, taken)
		guard.Only = append(guard.Only, only)
		guard.Excluded = append(guard.Excluded, excluded)
	}
	return guard
}

func chartRegionGuardValues(guard ChartRegionGuard, column int) ([]string, []string, []string) {
	var values []string
	var taken []string
	var untaken rt.Set[string]
	for _, tuple := range guard.Tuples {
		value := tuple[column]
		if !slices.Contains(values, value) {
			values = append(values, value)
		}
		if guard.OK.Has(jsonx.Encode(tuple)) {
			if !slices.Contains(taken, value) {
				taken = append(taken, value)
			}
		} else {
			untaken.Insert(value)
		}
	}
	var only []string
	var excluded []string
	for _, value := range values {
		if !untaken.Has(value) {
			only = append(only, value)
		}
		if !slices.Contains(taken, value) {
			excluded = append(excluded, value)
		}
	}
	return taken, only, excluded
}

func chartRegionPhrase(name string, values []string, two, negative bool) (string, error) {
	var texts []string
	for _, key := range values {
		v, err := chartUnkey(key)
		if err != nil {
			return "", err
		}
		texts = append(texts, strings.Join(v, " / "))
	}
	slices.SortStableFunc(texts, chartByText)
	var v string
	if two {
		v = " or "
	} else {
		v = ", "
	}
	words := strings.Join(texts, v)
	if two {
		if negative {
			return "unless " + words, nil
		}
		return "when " + words, nil
	}
	if negative {
		if len(values) > 1 {
			return name + " is none of " + words, nil
		}
		return name + " is not " + words, nil
	}
	if len(values) > 1 {
		return name + " is one of " + words, nil
	}
	return name + " is " + words, nil
}

func chartRegionWhen(data ChartRegionData, r int, guard ChartRegionGuard, disjunction bool) (string, error) {
	var parts []string
	two := len(data.Names) == 2
	j := 0
	for o := range len(data.Names) {
		if o == r {
			continue
		}
		name := data.Names[o]
		if disjunction {
			if !(len(guard.Only[j]) == 0) {
				v, err := chartRegionPhrase(name, guard.Only[j], two, false)
				if err != nil {
					return "", err
				}
				parts = append(parts, v)
			}
		} else if !(len(guard.Excluded[j]) == 0) {
			negative := len(guard.Taken[j]) > len(guard.Excluded[j])
			var values []string
			if negative {
				values = slices.Clone(guard.Excluded[j])
			} else {
				values = slices.Clone(guard.Taken[j])
			}
			v, err := chartRegionPhrase(name, values, two, negative)
			if err != nil {
				return "", err
			}
			parts = append(parts, v)
		}
		j++
	}
	if len(parts) == 0 {
		return "", nil
	}
	if two {
		return parts[0], nil
	}
	var v string
	if disjunction {
		v = " or "
	} else {
		v = " and "
	}
	text := strings.Join(parts, v)
	return "when " + text, nil
}

func chartRegionCondition(data ChartRegionData, r int, members, sources []int) (jsonx.Value, string, error) {
	if len(data.Names) == 1 {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("and")}, rt.Tuple2[string, jsonx.Value]{A: "otherKeys", B: tourRows([]jsonx.Value{})}}), "", nil
	}
	guard := chartRegionMovesGuard(data, r, members, sources)
	for _, kind := range []string{"and", "or"} {
		var choices string
		if kind == "and" {
			choices = jsonx.Encode(guard.Taken)
		} else {
			choices = jsonx.Encode(guard.Only)
		}
		keys, err := jsonx.Parse(choices)
		if err != nil {
			keys = jsonx.Value{}
		}
		condition := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "otherKeys", B: keys}})
		var fits bool
		found := false
		for _, tuple := range guard.Tuples {
			if chartHolds(condition, tuple) != guard.OK.Has(jsonx.Encode(tuple)) {
				fits = false
				found = true
				break
			}
		}
		if !found {
			fits = true
		}
		if fits {
			v, err := chartRegionWhen(data, r, guard, kind == "or")
			if err != nil {
				return jsonx.Value{}, "", err
			}
			return condition, v, nil
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("tuples")}, rt.Tuple2[string, jsonx.Value]{A: "otherTuples", B: modelList(guard.Allowed)}}), "", nil
}
