package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartLoopData struct {
	Names   []string
	Keys    [][]string
	Labels  []string
	From    []jsonx.Value
	To      []jsonx.Value
	Sorted  []jsonx.Value
	Regions []jsonx.Value
}

func chartLoopCombo(data ChartLoopData, i int) []string {
	var parts []string
	for _, keys := range data.Keys {
		parts = append(parts, keys[i])
	}
	return parts
}

func chartLoopTakes(data ChartLoopData, twins []int, axis int, arrow jsonx.Value) bool {
	label := boardDisplay(arrow, "label", "")
	dest := boardDisplay(arrow, "to", "")
	for _, item := range data.Sorted {
		j := int(rt.Or(item.AsInt64(), 0))
		source := int(rt.Or(data.From[j].AsInt64(), 0))
		if !slices.Contains(twins, source) || data.Labels[j] != label {
			continue
		}
		target := int(rt.Or(data.To[j].AsInt64(), 0))
		if data.Keys[axis][target] == dest {
			return true
		}
	}
	return false
}

func chartLoopArrows(data ChartLoopData, combo []string, r int, twins rt.Map[string, []int], rule string) error {
	var rest []string
	for o := range len(combo) {
		if o != r {
			rest = append(rest, combo[o])
		}
	}
	for _, arrow := range rulesRows(data.Regions[r], "arrows") {
		if boardDisplay(arrow, "from", "") != combo[r] {
			continue
		}
		v, _ := arrow.Get("condition")
		if !chartHolds(v, rest) {
			continue
		}
		next := slices.Clone(combo)
		next[r] = boardDisplay(arrow, "to", "")
		if twins.Has(jsonx.Encode(next)) {
			continue
		}
		v2, _ := twins.GetClone(jsonx.Encode(combo))
		if chartLoopTakes(data, v2, r, arrow) {
			continue
		}
		var prefixValue string
		if data.Names[r] == "" {
			prefixValue = ""
		} else {
			prefixValue = data.Names[r] + " "
		}
		v3, err := chartUnkey(combo[r])
		if err != nil {
			return err
		}
		path := strings.Join(v3, " / ")
		label := boardDisplay(arrow, "label", "")
		return UsageError{Message: "The chart draws the step " + label + " out of " + prefixValue + path + ", but the " + rule + " loop cannot take it there. Show in a label what stops it."}
	}
	return nil
}

func chartLoopCheck(chart jsonx.Value, labels, walked jsonx.Value, found []jsonx.Value) error {
	if len(rulesRows(chart, "loops")) == 0 {
		return nil
	}
	data := ChartLoopData{
		Names:   cockpitStrings(labels, "names"),
		Keys:    [][]string{},
		Labels:  cockpitStrings(labels, "drawnLabels"),
		From:    rulesRows(walked, "from"),
		To:      rulesRows(walked, "to"),
		Sorted:  rulesRows(labels, "sorted"),
		Regions: rulesRows(chart, "regions"),
	}
	for _, row := range rulesRows(labels, "keys") {
		var keys []string
		if row.IsList() {
			items := row.Items()
			for i := range len(items) {
				keys = append(keys, rt.Or(items[i].AsString(), ""))
			}
		}
		data.Keys = append(data.Keys, keys)
	}
	for _, bug := range found {
		v, _ := bug.Get("loop")
		if v.AsInt64() == nil {
			continue
		}
		v2, _ := bug.Get("rule")
		rule := boardDisplay(v2, "name", "")
		v3, _ := walked.Get("index")
		indices, err := chartLoopOf(bug, v3)
		if err != nil {
			return err
		}
		var twins rt.Map[string, []int]
		for _, i := range indices {
			key := jsonx.Encode(chartLoopCombo(data, i))
			same, _ := twins.GetClone(key)
			same = append(same, i)
			twins.Insert(key, same)
		}
		for _, i2 := range indices {
			combo := chartLoopCombo(data, i2)
			for r := range len(data.Names) {
				if err := chartLoopArrows(data, combo, r, twins, rule); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
