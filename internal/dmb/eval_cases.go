package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type EvalOracle struct {
	Key      string
	Expected jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *EvalOracle) SetDefaults() {
	v.Expected = jsonx.Value{}
}

func evalOracle(kind string, outputs jsonx.Value) (EvalOracle, error) {
	if rt.Equal(outputs, jsonx.Value{}) {
		return EvalOracle{Expected: jsonx.Value{}}, nil
	}
	if !outputs.IsObject() {
		return EvalOracle{}, DbError{Message: "example outputs must be an object"}
	}
	var key string
	switch kind {
	case "", "kv", "exact":
		key = "exact"
	case "contains", "json":
		key = kind
	default:
		return EvalOracle{}, DbError{Message: "unsupported dataset oracle: " + kind}
	}
	selected := ""
	var expected jsonx.Value = jsonx.Value{}
	for _, field := range []string{"expected", "answer", "output", "contains", "target"} {
		found := outputs.Lookup(field)
		if found == nil {
			continue
		}
		if !(selected == "") {
			return EvalOracle{}, DbError{Message: "example has multiple expectations"}
		}
		selected = field
		expected = *found
	}
	if rt.Equal(expected, jsonx.Value{}) {
		return EvalOracle{Expected: jsonx.Value{}}, nil
	}
	if expected.IsString() {
		value := expected.Text()
		if rt.Trim(value) == "" {
			return EvalOracle{Expected: jsonx.Value{}}, nil
		}
	}
	if selected == "contains" {
		if kind == "exact" || kind == "json" {
			return EvalOracle{}, DbError{Message: "contains expectation conflicts with dataset oracle"}
		}
		key = "contains"
	}
	if key != "json" && !expected.IsString() {
		return EvalOracle{}, DbError{Message: "text oracle requires a string expectation"}
	}
	return EvalOracle{Key: key, Expected: expected}, nil
}

// serde_json compares numbers by representation class. Distinct integers must
// remain exact even beyond the range that fits in a double.
func evalInteger(value jsonx.Value) bool {
	if value.IsNumber() {
		number := value.Text()
		return number != "-0" && (value.AsInt64() != nil || value.AsInt() != nil)
	}
	return false
}

func evalJSONEqual(expected, actual jsonx.Value) bool {
	if expected.IsNumber() {
		if evalInteger(expected) || evalInteger(actual) {
			return rt.Equal(expected, actual)
		}
		found := expected.AsFloat()
		if found == nil {
			return false
		}
		return rt.Equal(actual.AsFloat(), new(*found))
	}
	if expected.IsList() {
		return evalObjectsEqual(expected, actual)
	}
	if !expected.IsObject() {
		return rt.Equal(expected, actual)
	}
	keys := expected.Keys()
	values := expected.Items()
	if !actual.IsObject() {
		return false
	}
	names := actual.Keys()
	fields := actual.Items()
	var left rt.Map[string, int]
	var right rt.Map[string, int]
	for i := range len(keys) {
		left.Insert(keys[i], i)
	}
	for i := range len(names) {
		right.Insert(names[i], i)
	}
	if left.Len() != right.Len() {
		return false
	}
	for i := range len(keys) {
		v, ok := left.Get(keys[i])
		if !ok {
			v = i
		}
		if v != i {
			continue
		}
		j, ok2 := right.Get(keys[i])
		if !ok2 {
			return false
		}
		if !evalJSONEqual(values[i], fields[j]) {
			return false
		}
	}
	return true

}

func evalObjectsEqual(expected, actual jsonx.Value) bool {
	items := expected.Items()
	if !actual.IsList() {
		return false
	}
	other := actual.Items()
	if len(items) != len(other) {
		return false
	}
	for i := range len(items) {
		if !evalJSONEqual(items[i], other[i]) {
			return false
		}
	}
	return true
}

func evalMatches(oracle EvalOracle, answer string) bool {
	if oracle.Key == "json" {
		actual, err := jsonx.Parse(answer)
		if err != nil {
			return false
		}
		return evalJSONEqual(oracle.Expected, actual)
	}
	found := oracle.Expected.AsString()
	if found == nil {
		return false
	}
	switch oracle.Key {
	case "exact":
		return rt.Trim(answer) == rt.Trim(*found)
	case "contains":
		return strings.Contains(answer, *found)
	default:
		return false
	}
}

func evalPrompt(inputs jsonx.Value) string {
	prompt := streamString(inputs, []string{"prompt", "question", "input", "query", "text"})
	if prompt == "" {
		return orderedJSON(inputs)
	}
	return prompt
}
