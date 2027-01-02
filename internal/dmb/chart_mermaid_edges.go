package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartMmEdge struct {
	Source []string
	Dest   []string
	Start  bool
	Label  *string
}

func chartMmWithin(parent, path []string) bool {
	if len(parent) > len(path) {
		return false
	}
	for i := range len(parent) {
		if parent[i] != path[i] {
			return false
		}
	}
	return true
}

func chartMmEnters(parent []string, e ChartMmEdge) bool {
	return len(e.Dest) > len(parent) && chartMmWithin(parent, e.Dest) && !chartMmWithin(parent, e.Source)
}

// A parent can replace incoming edges only when they share one source.
func chartMmEnter(parent []string, edges []ChartMmEdge) []ChartMmEdge {
	var incoming []ChartMmEdge
	for _, e := range edges {
		if !chartMmEnters(parent, e) {
			continue
		}
		if !(len(incoming) == 0) && (incoming[0].Start != e.Start || jsonx.Encode(incoming[0].Source) != jsonx.Encode(e.Source)) {
			return rt.Clone(edges)
		}
		incoming = append(incoming, rt.Clone(e))
	}
	if len(incoming) == 0 {
		return rt.Clone(edges)
	}
	var rewritten []ChartMmEdge
	inserted := false
	single := len(incoming) == 1
	for _, e2 := range edges {
		if !chartMmEnters(parent, e2) {
			rewritten = append(rewritten, rt.Clone(e2))
			continue
		}
		if inserted {
			continue
		}
		inserted = true
		v2 := slices.Clone(e2.Source)
		v3 := slices.Clone(parent)
		var v *string
		if single {
			v = e2.Label
		} else {
			v = nil
		}
		rewritten = append(rewritten, ChartMmEdge{Source: v2, Start: e2.Start, Dest: v3, Label: v})
		for _, child := range incoming {
			v5 := slices.Clone(parent)
			v6 := slices.Clone(child.Dest)
			var v4 *string
			if single {
				v4 = nil
			} else {
				v4 = child.Label
			}
			rewritten = append(rewritten, ChartMmEdge{Source: v5, Start: true, Dest: v6, Label: v4})
		}
	}
	return rewritten
}

func chartMmEdges(panel jsonx.Value) []ChartMmEdge {
	var edges []ChartMmEdge
	var parents [][]string
	var ranks []ChartRank
	var seen rt.Set[string]
	for _, state := range rulesRows(panel, "states") {
		path := cockpitStrings(state, "path")
		v, _ := state.Get("start")
		if rt.Or(v.AsBool(), false) {
			edges = append(edges, ChartMmEdge{Dest: slices.Clone(path), Start: true})
		}
		end := len(path)
		for i := 1; i < end; i++ {
			prefixValue := slices.Clone(path[0:i])
			key := jsonx.Encode(prefixValue)
			if seen.Has(key) {
				continue
			}
			seen.Insert(key)
			ranks = append(ranks, ChartRank{First: i, Second: 0, Pos: len(parents)})
			parents = append(parents, prefixValue)
		}
	}
	for _, step := range rulesRows(panel, "steps") {
		label := boardDisplay(step, "label", "")
		guard := boardDisplay(step, "when", "")
		if !(guard == "") {
			label += (" [" + guard + "]")
		}
		edges = append(edges, ChartMmEdge{Source: cockpitStrings(step, "from"), Dest: cockpitStrings(step, "to"), Label: new(label)})
	}
	slices.SortStableFunc(ranks, chartRankOrder)
	for _, rank := range ranks {
		edges = chartMmEnter(parents[rank.Pos], edges)
	}
	return edges
}
