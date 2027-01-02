package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartDrawing struct {
	Names    []string
	States   rt.Map[string, jsonx.Value]
	Order    []string
	Steps    []jsonx.Value
	Ids      rt.Map[string, string]
	Taken    rt.Map[string, jsonx.Value]
	Outgoing rt.Set[string]
	Past     rt.Map[string, []jsonx.Value]
}

func chartEdgeKey(src string, dest, action string) string {
	parts := []string{src, dest, action}
	return jsonx.Encode(parts)
}

func chartAddEdge(g *ChartDrawing, src string, dest, action string) jsonx.Value {
	key := chartEdgeKey(src, dest, action)
	v, v2 := g.Taken.Get(key)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return result.Value
	}
	step := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "from", B: cockpitStr(src)}, rt.Tuple2[string, jsonx.Value]{A: "to", B: cockpitStr(dest)}, rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr(action)}})
	g.Taken.Insert(key, step)
	g.Steps = append(g.Steps, step)
	g.Outgoing.Insert(src)
	return step
}

func chartPathID(g *ChartDrawing, vars jsonx.Value, start, create bool) (string, error) {
	if vars.IsNull() {
		if !create {
			return "", nil
		}
		return "", UsageError{Message: "TLC's trace has a state with no values."}
	}
	key := chartStateKey(vars, g.Names)
	v, v2 := g.Ids.Get(key)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if start && create {
			state, _ := g.States.Get(result.Value)
			g.States.Insert(result.Value, tourPut(state, "start", jsonx.Bool(true)))
		}
		return result.Value, nil
	}
	if !create {
		return "", nil
	}
	id := strconv.Itoa(len(g.Order))
	g.Order = append(g.Order, id)
	g.Ids.Insert(key, id)
	g.States.Insert(id, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "vars", B: vars}, rt.Tuple2[string, jsonx.Value]{A: "start", B: jsonx.Bool(start)}, rt.Tuple2[string, jsonx.Value]{A: "breaks", B: tourRows([]jsonx.Value{})}}))
	return id, nil
}

// A dump constrains every edge of a lasso. When TLC only supplied traces,
// construct a shared graph instead, reusing states and labeled edges.
func chartRoute(g *ChartDrawing, seq []jsonx.Value, create bool) (*jsonx.Value, error) {
	if len(seq) == 0 {
		return nil, nil
	}
	v, _ := seq[0].Get("vars")
	start, err := chartPathID(g, v, true, create)
	if err != nil {
		return nil, err
	}
	if start == "" {
		return nil, nil
	}
	src := start
	var path []jsonx.Value
	end := len(seq)
	for i := 1; i < end; i++ {
		v2, _ := seq[i].Get("vars")
		dest, err := chartPathID(g, v2, false, create)
		if err != nil {
			return nil, err
		}
		if dest == "" {
			return nil, nil
		}
		action := boardDisplay(seq[i], "action", "")
		var step jsonx.Value
		if create {
			step = chartAddEdge(g, src, dest, action)
		} else {
			v3, ok3 := g.Taken.Get(chartEdgeKey(src, dest, action))
			if !ok3 {
				return nil, nil
			}
			step = v3
		}
		path = append(path, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr(action)}, rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr(dest)}, rt.Tuple2[string, jsonx.Value]{A: "step", B: step}}))
		src = dest
	}
	return new(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "start", B: cockpitStr(start)}, rt.Tuple2[string, jsonx.Value]{A: "path", B: tourRows(path)}})), nil
}

func chartProperties(g *ChartDrawing, properties []jsonx.Value, create bool) (jsonx.Value, error) {
	var out []jsonx.Value
	for _, verdict := range properties {
		fields := decisionFields(verdict)
		fields.Remove("trace")
		if boardDisplay(verdict, "outcome", "") == "broken" {
			trace, _ := verdict.Get("trace")
			seq := rulesRows(trace, "seq")
			v, err := chartRoute(g, seq, create)
			if err != nil {
				return jsonx.Value{}, err
			}
			if v != nil {
				offset, _ := trace.Get("loop")
				stutters := rt.Equal(offset.AsInt64(), new(int64(len(seq))-1))
				bug := tourPut(*v, "stutters", jsonx.Bool(stutters))
				if !offset.IsNull() {
					bug = tourPut(bug, "loop", offset)
				}
				fields.Insert("bug", bug)
			}
		}
		out = append(out, rulesObj(fields))
	}
	return tourRows(out), nil
}
