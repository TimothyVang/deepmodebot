package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartRegionMove struct {
	Source  string
	Target  string
	Label   string
	Sources []int
}

func chartRegionMoves(data ChartRegionData, r int) []ChartRegionMove {
	var moves []ChartRegionMove
	var positions rt.Map[string, int]
	for _, j := range data.Sorted {
		source := data.Keys[r][data.Sources[j]]
		target := data.Keys[r][data.Targets[j]]
		if source == target && !chartRegionLoop(data, j) {
			continue
		}
		label := rt.Or(data.Labels[j].AsString(), "")
		id := modelList([]string{source, target, label}).Encode()
		at, ok := positions.Get(id)
		if !ok {
			at = len(moves)
		}
		if at == len(moves) {
			positions.Insert(id, at)
			moves = append(moves, ChartRegionMove{Source: source, Target: target, Label: label})
		}
		if len(data.Names) > 1 {
			moves[at].Sources = append(moves[at].Sources, data.Sources[j])
		}
	}
	return moves
}

func chartRegionArrows(data ChartRegionData, r int) ([]jsonx.Value, []jsonx.Value, error) {
	var groups rt.Map[string, []int]
	if len(data.Names) > 1 {
		for _, i := range data.Order {
			key := data.Keys[r][i]
			found := groups.Remove(key)
			if found == nil {
				found = new([]int{})
			}
			members := *found
			members = append(members, i)
			groups.Insert(key, members)
		}
	}
	var arrows []jsonx.Value
	var steps []jsonx.Value
	for _, edge := range chartRegionMoves(data, r) {
		members, _ := groups.GetClone(edge.Source)
		condition, phrase, err := chartRegionCondition(data, r, members, edge.Sources)
		if err != nil {
			return nil, nil, err
		}
		arrow := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "from", B: cockpitStr(edge.Source)}, rt.Tuple2[string, jsonx.Value]{A: "to", B: cockpitStr(edge.Target)}, rt.Tuple2[string, jsonx.Value]{A: "label", B: cockpitStr(edge.Label)}, rt.Tuple2[string, jsonx.Value]{A: "condition", B: condition}})
		v, err := chartUnkey(edge.Source)
		if err != nil {
			return nil, nil, err
		}
		v3 := rt.Tuple2[string, jsonx.Value]{A: "from", B: modelList(v)}
		v2, err := chartUnkey(edge.Target)
		if err != nil {
			return nil, nil, err
		}
		step := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "to", B: modelList(v2)}, rt.Tuple2[string, jsonx.Value]{A: "label", B: cockpitStr(edge.Label)}})
		if !(phrase == "") {
			arrow = tourPut(arrow, "when", cockpitStr(phrase))
			if !strings.HasSuffix(edge.Label, "]") {
				step = tourPut(step, "when", cockpitStr(phrase))
			}
		}
		arrows = append(arrows, arrow)
		steps = append(steps, step)
	}
	return arrows, steps, nil
}
