package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// JS compares UTF-16 code units, so astral characters precede U+E000..U+FFFF.
func chartByText(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) {
		x := a[i]
		y := b[i]
		if x != y {
			if x >= 240 && (y == 238 || y == 239) {
				return -1
			}
			if y >= 240 && (x == 238 || x == 239) {
				return 1
			}
			if x < y {
				return -1
			}
			return 1
		}
		i++
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func chartRuleKey(rule jsonx.Value) string {
	parts := []string{boardDisplay(rule, "kind", ""), boardDisplay(rule, "name", "")}
	return jsonx.Encode(parts)
}

func chartFunctionShow(v jsonx.Value, values []string) string {
	style := boardDisplay(v, "printedAs", "")
	if style == "tuple" {
		return "<<" + strings.Join(values, ", ") + ">>"
	}
	keys := rulesRows(v, "keys")
	var parts []string
	for i := range min(len(keys), len(values)) {
		if style == "record" {
			found := keys[i].AsString()
			if found == nil {
				found = new(jsonx.Encode(keys[i]))
			}
			name := *found
			parts = append(parts, name+" |-> "+values[i])
		} else {
			parts = append(parts, chartShow(keys[i])+" :> "+values[i])
		}
	}
	if style == "record" {
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return "(" + strings.Join(parts, " @@ ") + ")"
}

func chartShow(v jsonx.Value) string {
	if found := v.AsBool(); found != nil {
		if *found {
			return "TRUE"
		}
		return "FALSE"
	}
	if found2 := v.AsString(); found2 != nil {
		quoted := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(*found2, "\\", "\\\\"), "\"", "\\\""), "\n", "\\n"), "\t", "\\t"), "\r", "\\r"), "\f", "\\f")
		return "\"" + quoted + "\""
	}
	kind := boardDisplay(v, "kind", "")
	if kind == "model" {
		return boardDisplay(v, "name", "")
	}
	if kind == "interval" {
		return jsonField(v, "lo") + ".." + jsonField(v, "hi")
	}
	if kind != "set" && kind != "function" {
		return jsonx.Encode(v)
	}
	var values []string
	var v2 string
	if kind == "set" {
		v2 = "members"
	} else {
		v2 = "values"
	}
	for _, member := range rulesRows(v, v2) {
		values = append(values, chartShow(member))
	}
	if kind == "set" {
		return "{" + strings.Join(values, ", ") + "}"
	}
	return chartFunctionShow(v, values)
}

func chartDefaultState(vars jsonx.Value) string {
	if !vars.IsObject() {
		return ""
	}
	keys := vars.Keys()
	values := vars.Items()
	if len(keys) == 1 {
		return chartShow(values[0])
	}
	var parts []string
	for i := range len(keys) {
		parts = append(parts, keys[i]+"="+chartShow(values[i]))
	}
	return strings.Join(parts, " ")
}
