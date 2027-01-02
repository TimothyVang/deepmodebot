package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartUnescapeDot(raw string) string {
	var out strings.Builder
	escape := false
	for c := range rt.Chars(raw) {
		if escape {
			if c == 10 || c == 13 || c == 8232 || c == 8233 {
				out.WriteString("\\")
			}
			if c == 110 {
				out.WriteString("\n")
			} else {
				out.WriteRune(rune(c))
			}
			escape = false
		} else if c == 92 {
			escape = true
		} else {
			out.WriteRune(rune(c))
		}
	}
	if escape {
		out.WriteString("\\")
	}
	return out.String()
}

func chartStatePair(part string) (string, jsonx.Value, error) {
	pos := 0
	for pos < len(part) && rewardWord(part[pos]) {
		pos++
	}
	name := part[:pos]
	for pos < len(part) {
		ch := rt.DecodeChar(part, pos)
		if !chartSpace(ch.C) {
			break
		}
		pos += ch.Len
	}
	if name == "" || pos == len(part) || part[pos] != 61 {
		return "", jsonx.Value{}, UsageError{Message: "cannot read the TLC state line \"" + part + "\""}
	}
	v, err := chartParseValue(part[pos+1 : len(part)])
	if err != nil {
		return "", jsonx.Value{}, err
	}
	return name, v, nil
}

func chartStateCached(label string, pairs *rt.Map[string, rt.Tuple2[string, jsonx.Value]]) (jsonx.Value, error) {
	var start int
	if strings.HasPrefix(label, "/\\ ") {
		start = 3
	} else {
		start = 0
	}
	var fields rt.Map[string, jsonx.Value]
	for _, part := range rt.Split(label[start:len(label)], "\n/\\ ") {
		v, v2 := pairs.Get(part)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			fields.Insert(result.Value.A, result.Value.B)
		} else {
			name, value, err := chartStatePair(part)
			if err != nil {
				return jsonx.Value{}, err
			}
			pairs.Insert(part, rt.Tuple2[string, jsonx.Value]{A: name, B: value})
			fields.Insert(name, value)
		}
	}
	return rulesObj(fields), nil
}

func chartParseState(label string) (jsonx.Value, error) {
	var pairs rt.Map[string, rt.Tuple2[string, jsonx.Value]]
	v, err := chartStateCached(label, &pairs)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func chartParseDot(input string) (jsonx.Value, error) {
	edge := compileRule(`^(-?[0-9]+) -> (-?[0-9]+) \[label="([^"]*)"`)
	node := compileRule(`^(-?[0-9]+) \[label="((?:[^"\\]|\\.)*)"(,style = filled)?`)
	var pairs rt.Map[string, rt.Tuple2[string, jsonx.Value]]
	var states rt.Map[string, jsonx.Value]
	var order []jsonx.Value
	var steps []jsonx.Value
	var seen rt.Set[string]
	for _, line := range rt.Split(input, "\n") {
		if found := findRule(edge, line, 0); found != nil {
			key := found.Groups[1] + " " + found.Groups[2] + " " + found.Groups[3]
			if seen.Has(key) {
				continue
			}
			seen.Insert(key)
			steps = append(steps, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "from", B: cockpitStr(found.Groups[1])}, rt.Tuple2[string, jsonx.Value]{A: "to", B: cockpitStr(found.Groups[2])}, rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr(found.Groups[3])}}))
		} else if found2 := findRule(node, line, 0); found2 != nil {
			vars, err := chartStateCached(chartUnescapeDot(found2.Groups[2]), &pairs)
			if err != nil {
				return jsonx.Value{}, err
			}
			initial := !(found2.Groups[3] == "")
			if !states.Has(found2.Groups[1]) {
				order = append(order, cockpitStr(found2.Groups[1]))
			}
			v3 := found2.Groups[1]
			v2 := rt.Tuple2[string, jsonx.Value]{A: "vars", B: vars}
			v, err := jsonx.Parse(jsonx.Encode(initial))
			if err != nil {
				v = jsonx.Value{}
			}
			states.Insert(v3, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "start", B: v}, rt.Tuple2[string, jsonx.Value]{A: "breaks", B: tourRows([]jsonx.Value{})}}))
		}
	}
	for _, step := range steps {
		v, _ := step.Get("from")
		source := rt.Or(v.AsString(), "")
		v2, _ := step.Get("to")
		dest := rt.Or(v2.AsString(), "")
		if !states.Has(source) || !states.Has(dest) {
			v3, _ := step.Get("action")
			action := rt.Or(v3.AsString(), "")
			return jsonx.Value{}, UsageError{Message: "The TLC graph dump has a step " + action + " to or from a state that it does not list."}
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "states", B: rulesObj(states)}, rt.Tuple2[string, jsonx.Value]{A: "stateOrder", B: tourRows(order)}, rt.Tuple2[string, jsonx.Value]{A: "steps", B: tourRows(steps)}}), nil
}
