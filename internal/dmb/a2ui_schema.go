package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const a2uiCatalogID string = "https://a2ui.org/catalogs/deepmodebot-cockpit/v1/catalog.json"

func a2uiCatalog() jsonx.Value {
	rows := []string{`"SurfaceShell":{"type":"object","description":"Top-level Operate-mode cockpit container with header telemetry and body sections.","properties":{"title":{"type":["string","object"]},"subtitle":{"type":["string","object"]},"modeBadge":{"type":["string","object"]},"children":{"type":"array","items":{"type":"string"}}},"required":["title","children"]}`, `"MetricStrip":{"type":"object","description":"Horizontal strip of key numeric or categorical repo/audit metrics.","properties":{"children":{"type":"array","items":{"type":"string"}}},"required":["children"]}`, `"MetricTile":{"type":"object","description":"Single metric card bound to a label, value, and tone.","properties":{"label":{"type":["string","object"]},"value":{"type":["string","number","object"]},"tone":{"type":["string","object"]}},"required":["label","value"]}`, `"Section":{"type":"object","description":"Titled content group holding cards or rows.","properties":{"heading":{"type":["string","object"]},"summary":{"type":["string","object"]},"children":{"type":"array","items":{"type":"string"}}},"required":["heading","children"]}`, `"SuggestionCard":{"type":"object","description":"Ranked /deep prompt card with priority, category, evidence list, and action trigger.","properties":{"itemIndex":{"type":"integer"},"priority":{"type":["string","object"]},"kind":{"type":["string","object"]},"title":{"type":["string","object"]},"evidence":{"type":["array","object"]},"prompt":{"type":["string","object"]},"selected":{"type":["boolean","object"]},"action":{"type":"object"}},"required":["priority","kind","title","prompt"]}`, `"DecisionCard":{"type":"object","description":"Interactive decision-frontier node with options, recommended pick, rationale, and reversal path.","properties":{"itemIndex":{"type":"integer"},"decisionId":{"type":"string"},"question":{"type":["string","object"]},"choice":{"type":["string","object"]},"options":{"type":["array","object"]},"why":{"type":["string","object"]},"reverse":{"type":["string","object"]},"action":{"type":"object"}},"required":["decisionId","question","choice","options"]}`, `"FindingRow":{"type":"object","description":"Audit or Prosecutor finding row with severity, kind, file location, and detail.","properties":{"severity":{"type":["string","object"]},"category":{"type":["string","object"]},"location":{"type":["string","object"]},"detail":{"type":["string","object"]}},"required":["severity","location","detail"]}`, `"ActionButton":{"type":"object","description":"Explicit user action trigger emitting a v1.0 renderer_to_agent action message.","properties":{"child":{"type":"string"},"variant":{"type":"string"},"action":{"type":"object"}},"required":["child","action"]}`, `"Text":{"type":"object","description":"Plain text leaf component.","properties":{"text":{"type":["string","object"]}},"required":["text"]}`}
	components := strings.Join(rows, ",")
	raw := `{"protocolVersion":"1.0","catalogId":"` + a2uiCatalogID + `","components":{` + components + "}}"
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func a2uiSlug(slug string) string {
	var rules rt.Map[string, Pattern]
	rules.Insert("slug", compileRule("[^A-Za-z0-9._-]+"))
	clean := mdTrim(replaceMatches(rules, "slug", rt.Trim(slug), "-"), ".-")
	if clean == "" {
		return "surface"
	}
	return clean[:min(64, len(clean))]
}

func a2uiPointer(data jsonx.Value, pointer string) *jsonx.Value {
	if pointer == "/" {
		return new(data)
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil
	}
	i := 1
	for i < len(pointer) && pointer[i] == 47 {
		i++
	}
	var cur jsonx.Value = data
	for _, raw := range rt.Split(pointer[i:len(pointer)], "/") {
		part := rt.Replace(rt.Replace(raw, "~1", "/"), "~0", "~")
		if cur.IsList() {
			items := cur.Items()

			if !gapDigits(part) {
				return nil
			}
			index, err := rt.ParseCount(part)
			if err != nil {
				return nil
			}
			if index >= len(items) {
				return nil
			}
			cur = items[index]
		} else {
			v, ok := cur.Get(part)
			if !ok {
				return nil
			}
			cur = v
		}
	}
	return new(cur)
}

func a2uiTypeName(val jsonx.Value) string {
	if val.IsNull() {
		return "null"
	}
	if val.IsBool() {
		return "bool"
	}
	if val.IsString() {
		return "str"
	}
	if val.IsNumber() {
		if evalInteger(val) {
			return "int"
		}
		return "float"
	}
	if val.IsList() {
		return "list"
	}
	return "dict"
}

func a2uiMatchesType(val jsonx.Value, expected []string) bool {
	if val.IsNull() {
		return false
	}
	if val.IsBool() {
		return slices.Contains(expected, "boolean")
	}
	if val.IsString() {
		return slices.Contains(expected, "string")
	}
	if val.IsNumber() {
		return slices.Contains(expected, "number") || slices.Contains(expected, "integer") && evalInteger(val)
	}
	if val.IsList() {
		return slices.Contains(expected, "array")
	}
	return slices.Contains(expected, "object")
}

func a2uiTypes(v jsonx.Value) []string {
	if v.IsString() {
		value := v.Text()
		return []string{value}
	}
	var types []string
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			if value2 := items[i]; value2.IsString() {
				value3 := value2.Text()
				types = append(types, value3)
			}
		}
	}
	return types
}

func a2uiForbidden() Pattern {
	return compileRule(`(?i)(?:<\s*/?\s*(?:script|iframe|object|embed)\b|javascript\s*:|vbscript\s*:|data\s*:\s*text/html|\bon[a-z]{2,20}\s*=)`)
}

func a2uiUnique(errorsValue *[]string, message string) {
	if !slices.Contains(*errorsValue, message) {
		*errorsValue = append(*errorsValue, message)
	}
}

func a2uiScanData(val jsonx.Value, ptr string, errorsValue *[]string, depth int) {
	a2uiWalkData(val, ptr, errorsValue, depth, a2uiForbidden())
}

func a2uiWalkData(val jsonx.Value, ptr string, errorsValue *[]string, depth int, rule Pattern) {
	if depth > 64 {
		a2uiUnique(errorsValue, "updateDataModel"+ptr+" exceeds maximum nesting depth (64)")
		return
	}
	if val.IsString() {
		value := val.Text()

		if findRule(rule, value, 0) != nil {
			a2uiUnique(errorsValue, "updateDataModel"+ptr+" contains forbidden executable/script pattern in string value")
		}
	} else if val.IsList() {
		items := val.Items()

		for i := range len(items) {
			a2uiWalkData(items[i], ptr+"/"+strconv.Itoa(i), errorsValue, depth+1, rule)
		}
	} else if val.IsObject() {
		for _, name := range ompKeys(val) {
			if findRule(rule, name, 0) != nil {
				a2uiUnique(errorsValue, "updateDataModel"+ptr+" has forbidden pattern in key "+simDebug(name))
			}
			found := val.Lookup(name)
			if found == nil {
				continue
			}
			a2uiWalkData(*found, ptr+"/"+name, errorsValue, depth+1, rule)
		}
	}
}

func a2uiScanComponent(val jsonx.Value, id string, data jsonx.Value, errorsValue *[]string) {
	a2uiWalkComponent(val, id, data, errorsValue, a2uiForbidden())
}

func a2uiScanBinding(binding jsonx.Value, id string, data jsonx.Value, errorsValue *[]string, rule Pattern) {
	shown := "None"
	if binding.IsString() {
		ptr := binding.Text()
		if strings.HasPrefix(ptr, "/") {
			if found := a2uiPointer(data, ptr); found != nil {
				a2uiWalkData(*found, ptr, errorsValue, 0, rule)
			} else {
				*errorsValue = append(*errorsValue, "component '"+id+"' @path "+simDebug(ptr)+" does not resolve in updateDataModel")
			}
			return
		}
		shown = "Some(" + simDebug(ptr) + ")"
	}
	*errorsValue = append(*errorsValue, "component '"+id+"' has invalid @path pointer "+shown+" (must start with '/')")
}

func a2uiWalkComponent(val jsonx.Value, id string, data jsonx.Value, errorsValue *[]string, rule Pattern) {
	if val.IsString() {
		value := val.Text()

		if findRule(rule, value, 0) != nil {
			*errorsValue = append(*errorsValue, "component '"+id+"' contains forbidden executable/script pattern in string value")
		}
	} else if val.IsList() {
		items := val.Items()

		for i := range len(items) {
			a2uiWalkComponent(items[i], id, data, errorsValue, rule)
		}
	} else if val.IsObject() {
		keys := val.Keys()
		values := val.Items()
		if len(keys) == 1 && keys[0] == "@path" {
			a2uiScanBinding(values[0], id, data, errorsValue, rule)
			return
		}
		for _, name := range ompKeys(val) {
			if findRule(rule, name, 0) != nil {
				*errorsValue = append(*errorsValue, "component '"+id+"' has forbidden pattern in property key "+simDebug(name))
			}
			found := val.Lookup(name)
			if found == nil {
				continue
			}
			a2uiWalkComponent(*found, id, data, errorsValue, rule)
		}
	}
}
