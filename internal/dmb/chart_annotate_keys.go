package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// TLC can print the same value in several forms. Canonical keys let marks,
// traces and the DOT dump agree despite enumeration order and display syntax.
func chartSpan(lo, hi int64) string {
	if lo > hi {
		return ""
	}
	if lo == hi {
		return strconv.FormatInt(lo, 10)
	}
	return strconv.FormatInt(lo, 10) + ".." + strconv.FormatInt(hi, 10)
}

func chartSetKey(members []jsonx.Value) string {
	var ints []int64
	var others []string
	for _, item := range members {
		if found := item.AsInt64(); found != nil {
			ints = append(ints, *found)
		} else {
			others = append(others, chartValueKey(item))
		}
	}
	rt.Sort(ints)
	slices.SortStableFunc(others, chartByText)
	var parts []string
	i := 0
	for i < len(ints) {
		first := ints[i]
		i++
		for i < len(ints) && (ints[i] == ints[i-1] || ints[i] == ints[i-1]+1) {
			i++
		}
		parts = append(parts, chartSpan(first, ints[i-1]))
	}
	for j := range len(others) {
		if j == 0 || others[j] != others[j-1] {
			parts = append(parts, others[j])
		}
	}
	return "{" + strings.Join(parts, ",") + "}"
}

type ChartDomain struct {
	Number *int64
	Text   string
	Pos    int
}

func chartDomainOrder(a, b ChartDomain) int {
	if a.Number != nil {
		if b.Number == nil {
			return -1
		}
		if *a.Number < *b.Number {
			return -1
		}
		if *a.Number > *b.Number {
			return 1
		}
	} else if b.Number != nil {
		return 1
	}
	if a.Text != b.Text {
		return chartByText(a.Text, b.Text)
	}
	if a.Pos < b.Pos {
		return -1
	}
	if a.Pos > b.Pos {
		return 1
	}
	return 0
}

func chartFunctionKey(v jsonx.Value) string {
	keys := rulesRows(v, "keys")
	values := rulesRows(v, "values")
	var order []ChartDomain
	for i := range min(len(keys), len(values)) {
		order = append(order, ChartDomain{Number: keys[i].AsInt64(), Text: chartValueKey(keys[i]), Pos: i})
	}
	slices.SortStableFunc(order, chartDomainOrder)
	var tuple bool
	found := false
	for i := range len(order) {
		if !rt.Equal(order[i].Number, new(int64(i)+1)) {
			tuple = false
			found = true
			break
		}
	}
	if !found {
		tuple = true
	}
	var parts []string
	for i := range len(order) {
		if i > 0 && order[i-1].Text == order[i].Text {
			continue
		}
		item := chartValueKey(values[order[i].Pos])
		if tuple {
			parts = append(parts, item)
		} else {
			parts = append(parts, order[i].Text+":>"+item)
		}
	}
	if tuple {
		return "<<" + strings.Join(parts, ",") + ">>"
	}
	return "(" + strings.Join(parts, "@@") + ")"
}

func chartValueKey(v jsonx.Value) string {
	if found := v.AsBool(); found != nil {
		if *found {
			return "TRUE"
		}
		return "FALSE"
	}
	subject := boardDisplay(v, "kind", "")
	switch subject {
	case "model":
		return boardDisplay(v, "name", "")
	case "interval":
		v2, _ := v.Get("lo")
		lo := rt.Or(v2.AsInt64(), 0)
		v3, _ := v.Get("hi")
		hi := rt.Or(v3.AsInt64(), 0)
		return "{" + chartSpan(lo, hi) + "}"
	case "set":
		return chartSetKey(rulesRows(v, "members"))
	case "function":
		return chartFunctionKey(v)
	default:
		return jsonx.Encode(v)
	}
}

func chartStateKey(vars jsonx.Value, names []string) string {
	var parts []string
	for _, name := range names {
		v, _ := vars.Get(name)
		parts = append(parts, chartValueKey(v))
	}
	return strings.Join(parts, ",")
}
