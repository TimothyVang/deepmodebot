package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartCount(text, pattern string) int {
	found := findRule(compileRule(pattern), text, 0)
	if found == nil {
		return 0
	}
	v, _ := rt.ParseCount(found.Groups[1])
	return v
}

func chartViolation(m ChartMessage) *jsonx.Value {
	var kind string
	var pattern string
	switch m.Code {
	case 2107:
		kind, pattern = "invariant", "^Invariant (.+) is violated by the initial"
	case 2108:
		kind, pattern = "property", "^Property (.+) is violated by the initial"
	case 2110:
		kind, pattern = "invariant", "^Invariant (.+) is violated\\.$"
	case 2112:
		kind, pattern = "property", "^Action property (.+) is violated\\.$"
	case 2114:
		kind, pattern = "deadlock", ""
	case 2116:
		kind, pattern = "temporal", ""
	default:
		return nil
	}
	rule := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}})
	if pattern == "" {
		return new(rule)
	}
	pat := compileRule(pattern)
	for _, line := range rt.Split(m.Text, "\n") {
		if found := findRule(pat, line, 0); found != nil {
			return new(tourPut(rule, "name", cockpitStr(found.Groups[1])))
		}
		if m.Code == 2107 || m.Code == 2108 {
			break
		}
	}
	return nil
}

func chartVerdict(messages []ChartMessage) jsonx.Value {
	distinct := 0
	initial := 0
	var broke *jsonx.Value
	for _, m := range messages {
		if m.Plain {
			continue
		}
		var count int
		switch m.Code {
		case 2190:
			count = chartCount(m.Text, "(\\d+) distinct states? generated")
		case 2191:
			count = chartCount(m.Text, "with (\\d+) of them distinct")
		case 2199:
			count = chartCount(m.Text, "(\\d+) distinct states found")
		default:
			count = 0
		}
		if count > distinct {
			distinct = count
		}
		if m.Code == 2190 || m.Code == 2191 {
			initial = chartCount(m.Text, "(\\d+) (?:distinct )?states? generated")
		}
		if broke == nil {
			broke = chartViolation(m)
		}
	}
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "distinct", B: cockpitNum(distinct)}, rt.Tuple2[string, jsonx.Value]{A: "initial", B: cockpitNum(initial)}})
	if broke != nil {
		return tourPut(result, "broke", *broke)
	}
	return result
}

func chartTraceResult(seq []jsonx.Value, index int) jsonx.Value {
	var offset jsonx.Value
	if index == 0 {
		v, err := jsonx.Parse("-1")
		if err != nil {
			v = jsonx.Value{}
		}
		offset = v
	} else {
		offset = cockpitNum(index - 1)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "seq", B: tourRows(seq)}, rt.Tuple2[string, jsonx.Value]{A: "loop", B: offset}})
}

func chartTrace(messages []ChartMessage, counterexample bool) (jsonx.Value, error) {
	var seq []jsonx.Value
	for _, m := range messages {
		if m.Plain {
			continue
		}
		if !counterexample && m.Code == 2218 {
			return chartTraceResult(seq, len(seq)), nil
		}
		if !counterexample && m.Code == 2122 {
			found := findRule(compileRule("^(\\d+): Back to state: "), m.Text, 0)
			if found == nil {
				continue
			}
			index, _ := rt.ParseCount(found.Groups[1])
			step := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr(rt.Or(chartActionOf(m), ""))}})
			if index > 0 && index <= len(seq) {
				v, _ := seq[index-1].Get("vars")
				step = tourPut(step, "vars", v)
			}
			seq = append(seq, step)
			return chartTraceResult(seq, index), nil
		}
		var action string
		switch m.Code {
		case 2217:
			found2 := chartActionOf(m)
			if found2 == nil {
				continue
			}
			action = *found2
		case 2107, 2108:
			action = ""
		default:
			continue
		}
		vars, err := chartParseState(chartStateBody(m))
		if err != nil {
			return jsonx.Value{}, err
		}
		seq = append(seq, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr(action)}, rt.Tuple2[string, jsonx.Value]{A: "vars", B: vars}}))
	}
	if counterexample {
		return tourRows(seq), nil
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "seq", B: tourRows(seq)}}), nil
}
