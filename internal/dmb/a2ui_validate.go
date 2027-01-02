package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Match the diagnostic syntax used for optional serde_json values.
func a2uiDebug(value jsonx.Value) string {
	if value.IsNull() {
		return "Null"
	}
	if value.IsString() {
		s := value.Text()
		return "String(" + simDebug(s) + ")"
	}
	if value.IsBool() {
		return "Bool(" + value.Encode() + ")"
	}
	var entries []string
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			entries = append(entries, a2uiDebug(items[i]))
		}
		return "Array [" + strings.Join(entries, ", ") + "]"
	}
	if value.IsObject() {
		for _, k := range ompKeys(value) {
			v2 := simDebug(k)
			v, _ := value.Get(k)
			entries = append(entries, v2+": "+a2uiDebug(v))
		}
		return "Object {" + strings.Join(entries, ", ") + "}"
	}
	return "Number(" + value.Encode() + ")"
}

func a2uiGot(obj jsonx.Value, key string) string {
	v, ok := obj.Get(key)
	if !ok {
		return "None"
	}
	return "Some(" + a2uiDebug(v) + ")"
}

func a2uiEarly(errorsValue []string) jsonx.Value {
	v, err := jsonx.Parse(`{"component_count":0,"errors":` + jsonx.Encode(errorsValue) + ",\"valid\":false}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func a2uiOperations(msg jsonx.Value, i int, required []string, errorsValue *[]string) []string {
	var ops []string
	var unknown []string
	for _, op := range ompKeys(msg) {
		if op == "version" {
			continue
		}
		ops = append(ops, op)
		if !slices.Contains(required, op) && op != "deleteSurface" {
			unknown = append(unknown, op)
		}
	}
	if !(len(unknown) == 0) {
		*errorsValue = append(*errorsValue, "messages["+strconv.Itoa(i)+"] has unknown operation key(s): "+simDebugList(unknown))
	}
	return ops
}

func a2uiMessages(bundle jsonx.Value, errorsValue *[]string) rt.Map[string, jsonx.Value] {
	messages := rulesRows(bundle, "messages")
	var result rt.Map[string, jsonx.Value]
	if len(messages) < 3 {
		*errorsValue = append(*errorsValue, "messages must be a list containing createSurface, updateComponents, and updateDataModel")
		return result
	}
	required := []string{"createSurface", "updateComponents", "updateDataModel"}
	for i := range len(messages) {
		var msg jsonx.Value = messages[i]
		if !msg.IsObject() {
			*errorsValue = append(*errorsValue, "messages["+strconv.Itoa(i)+"] must be an object")
			continue
		}
		if boardDisplay(msg, "version", "") != "1.0" {
			*errorsValue = append(*errorsValue, "messages["+strconv.Itoa(i)+"].version must be '1.0', got "+a2uiGot(msg, "version"))
		}
		ops := a2uiOperations(msg, i, required, errorsValue)
		if len(ops) != 1 {
			*errorsValue = append(*errorsValue, "messages["+strconv.Itoa(i)+"] must contain exactly one A2UI operation key, got "+simDebugList(ops))
			continue
		}
		key := ops[0]
		if !slices.Contains(required, key) {
			continue
		}
		payload, _ := msg.Get(key)
		if result.Has(key) {
			*errorsValue = append(*errorsValue, "duplicate "+key+" message in initial bundle")
		} else if payload.IsObject() {
			result.Insert(key, payload)
		}
	}
	for _, key := range required {
		if !result.Has(key) {
			*errorsValue = append(*errorsValue, "missing "+key+" message")
		}
	}
	return result
}

func a2uiCatalogCheck(bundle jsonx.Value, errorsValue *[]string) (string, jsonx.Value) {
	if boardDisplay(bundle, "version", "") != "1.0" {
		*errorsValue = append(*errorsValue, "bundle version must be '1.0', got "+a2uiGot(bundle, "version"))
	}
	catalog, _ := bundle.Get("catalog")
	if !catalog.IsObject() {
		*errorsValue = append(*errorsValue, "missing or invalid 'catalog' object")
		return "", jsonx.Value{}
	}
	if boardDisplay(catalog, "protocolVersion", "") != "1.0" {
		*errorsValue = append(*errorsValue, "catalog.protocolVersion must be '1.0', got "+a2uiGot(catalog, "protocolVersion"))
	}
	id := boardDisplay(catalog, "catalogId", "")
	if id == "" {
		*errorsValue = append(*errorsValue, "catalog.catalogId must be non-empty")
	}
	types, _ := catalog.Get("components")
	if len(ompKeys(types)) == 0 {
		*errorsValue = append(*errorsValue, "catalog.components must be a non-empty object")
	}
	return id, types
}

func a2uiSurface(messages rt.Map[string, jsonx.Value], catalog string, errorsValue *[]string) (string, jsonx.Value) {
	create, _ := messages.Get("createSurface")
	surface := boardDisplay(create, "surfaceId", "")
	if rt.Trim(surface) == "" {
		*errorsValue = append(*errorsValue, "createSurface.surfaceId must be a non-empty string")
	}
	if boardDisplay(create, "catalogId", "") != catalog {
		*errorsValue = append(*errorsValue, "createSurface.catalogId "+a2uiGot(create, "catalogId")+" does not match catalog "+simDebug(catalog))
	}
	for _, op := range []string{"updateComponents", "updateDataModel"} {
		msg, _ := messages.Get(op)
		v, _ := msg.Get("surfaceId")
		id := v.AsString()
		if id == nil || rt.Or(id, "") != surface {
			*errorsValue = append(*errorsValue, op+".surfaceId does not match createSurface.surfaceId")
		}
	}
	update, _ := messages.Get("updateDataModel")
	if boardDisplay(update, "path", "") != "/" {
		*errorsValue = append(*errorsValue, "initial updateDataModel.path must be '/', got "+a2uiGot(update, "path"))
	}
	data, _ := update.Get("value")
	if data.IsObject() {
		a2uiScanData(data, "", errorsValue, 0)
	} else {
		*errorsValue = append(*errorsValue, "updateDataModel.value must be a JSON object")
		v, err := jsonx.Parse("{}")
		if err != nil {
			v = jsonx.Value{}
		}
		data = v
	}
	return surface, data
}

func a2uiRefs(comp jsonx.Value, id string, errorsValue *[]string) []string {
	var refs []string
	v, v2 := comp.Get("child")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		name := rt.Or(result.Value.AsString(), "")
		if name == "" {
			*errorsValue = append(*errorsValue, "component '"+id+"'.child must be a non-empty component id string")
		} else {
			refs = append(refs, name)
		}
	}
	v3, v4 := comp.Get("children")
	if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
		valid := false
		var names []string
		if result2.Value.IsList() {
			items := result2.Value.Items()
			valid = true
			for i := range len(items) {
				name := rt.Or(items[i].AsString(), "")
				if name == "" {
					valid = false
					break
				}
				names = append(names, name)
			}
		}
		if valid {
			for _, name := range names {
				refs = append(refs, name)
			}
		} else {
			*errorsValue = append(*errorsValue, "component '"+id+"'.children must be a list of component id strings")
		}
	}
	return refs
}

func a2uiSchema(comp jsonx.Value, id string, types jsonx.Value, errorsValue *[]string) jsonx.Value {
	v, _ := comp.Get("component")
	found := v.AsString()
	if found == nil {
		*errorsValue = append(*errorsValue, "component '"+id+"' uses uncataloged component type None")
		return jsonx.Value{}
	}
	schema, ok2 := types.Get(*found)
	if !ok2 {
		*errorsValue = append(*errorsValue, "component '"+id+"' uses uncataloged component type Some("+simDebug(*found)+")")
		return jsonx.Value{}
	}
	for _, item := range rulesRows(schema, "required") {
		found2 := item.AsString()
		if found2 == nil {
			continue
		}
		v2, v3 := comp.Get(*found2)
		if rt.TryOK(v2, v3, rt.NotFound{}).Err != nil {
			*errorsValue = append(*errorsValue, "component '"+id+"' ("+*found+") missing required property "+simDebug(*found2))
		}
	}
	v2, _ := schema.Get("properties")
	return v2
}

func a2uiPropError(value jsonx.Value, expected []string, data jsonx.Value) string {
	if value.IsObject() {
		keys := value.Keys()
		if len(keys) == 1 && keys[0] == "@path" {
			v, _ := value.Get("@path")
			found := v.AsString()
			if found == nil {
				return ""
			}
			found2 := a2uiPointer(data, *found)
			if found2 == nil {
				return ""
			}
			var types []string
			for _, name := range expected {
				if name != "object" {
					types = append(types, name)
				}
			}
			if len(types) == 0 {
				types = slices.Clone(expected)
			}
			if a2uiMatchesType(*found2, types) {
				return ""
			}
			return " @path target has invalid type " + a2uiTypeName(*found2) + " (expected " + simDebugList(types) + ")"
		}
	}
	if a2uiMatchesType(value, expected) {
		return ""
	}
	return " has invalid type " + a2uiTypeName(value) + " (expected " + simDebugList(expected) + ")"
}

func a2uiEdges(components []jsonx.Value, types, data jsonx.Value, errorsValue *[]string) rt.Map[string, []string] {
	var edges rt.Map[string, []string]
	for i := range len(components) {
		var comp jsonx.Value = components[i]
		if !comp.IsObject() {
			*errorsValue = append(*errorsValue, "components["+strconv.Itoa(i)+"] must be an object")
			continue
		}
		id := boardDisplay(comp, "id", "")
		if rt.Trim(id) == "" {
			*errorsValue = append(*errorsValue, "components["+strconv.Itoa(i)+"] missing valid string 'id'")
			continue
		}
		if edges.Has(id) {
			*errorsValue = append(*errorsValue, "duplicate component id "+simDebug(id))
			continue
		}
		props := a2uiSchema(comp, id, types, errorsValue)
		edges.Insert(id, a2uiRefs(comp, id, errorsValue))
		for _, key := range ompKeys(comp) {
			if ciIn([]string{"id", "component", "child", "children"}, key) {
				continue
			}
			val, _ := comp.Get(key)
			a2uiScanComponent(val, id, data, errorsValue)
			schema, ok2 := props.Get(key)
			if !ok2 {
				continue
			}
			expected, ok3 := schema.Get("type")
			if !ok3 {
				continue
			}
			problem := a2uiPropError(val, a2uiTypes(expected), data)
			if !(problem == "") {
				*errorsValue = append(*errorsValue, "component '"+id+"'."+key+problem)
			}
		}
	}
	return edges
}

// Each frame resumes at its next child after visiting a subtree.
type A2uiFrame struct {
	Node string
	Next int
}

func a2uiCheckGraph(edges rt.Map[string, []string], errorsValue *[]string) {
	if !edges.Has("root") {
		*errorsValue = append(*errorsValue, "updateComponents.components must include an entry with id='root'")
		return
	}
	a2uiMissingChildren(edges, errorsValue)
	var state rt.Map[string, byte]
	state.Insert("root", 1)
	stack := []A2uiFrame{A2uiFrame{Node: "root"}}
	for !(len(stack) == 0) {
		last := len(stack) - 1
		node := stack[last].Node
		next := stack[last].Next
		found := edges.Lookup(node)
		if found == nil {
			break
		}
		if next == len(*found) {
			state.Insert(node, 2)
			if _, ok := rt.Pop(&stack); !ok {
				break
			}
			continue
		}
		stack[last].Next++
		child := (*found)[next]
		if !edges.Has(child) {
			continue
		}
		seen, _ := state.Get(child)
		if seen == 1 {
			*errorsValue = append(*errorsValue, "cycle detected in component graph involving '"+node+"' -> '"+child+"'")
		}
		if seen != 0 {
			continue
		}
		state.Insert(child, 1)
		stack = append(stack, A2uiFrame{Node: child})

	}
	var orphans []string
	for _, id2 := range edges.Keys() {
		if !state.Has(id2) {
			orphans = append(orphans, id2)
		}
	}
	if len(orphans) == 0 {
		return
	}
	rt.Sort(orphans)
	*errorsValue = append(*errorsValue, "unreachable orphan component(s) not connected from 'root': "+simDebugList(orphans))

}

func a2uiMissingChildren(edges rt.Map[string, []string], errorsValue *[]string) {
	for _, id := range edges.Keys() {
		found := edges.Lookup(id)
		if found == nil {
			continue
		}
		for _, child := range *found {
			if !edges.Has(child) {
				*errorsValue = append(*errorsValue, "component '"+id+"' references non-existent child id "+simDebug(child))
			}
		}
	}
}

func a2uiValidate(bundle jsonx.Value) jsonx.Value {
	if !bundle.IsObject() {
		return a2uiEarly([]string{"bundle root must be a JSON object"})
	}
	var errorsValue []string
	catalog, types := a2uiCatalogCheck(bundle, &errorsValue)
	messages := a2uiMessages(bundle, &errorsValue)
	if !(len(errorsValue) == 0) {
		return a2uiEarly(errorsValue)
	}
	surface, data := a2uiSurface(messages, catalog, &errorsValue)
	v, _ := messages.Get("updateComponents")
	components := rulesRows(v, "components")
	if len(components) == 0 {
		errorsValue = append(errorsValue, "updateComponents.components must be a non-empty flat list")
		return a2uiEarly(errorsValue)
	}
	edges := a2uiEdges(components, types, data, &errorsValue)
	a2uiCheckGraph(edges, &errorsValue)
	report := "{\"catalog_id\":" + jsonx.Encode(catalog) + ",\"component_count\":" + strconv.Itoa(edges.Len()) + ",\"errors\":" + jsonx.Encode(errorsValue) + ",\"surface_id\":" + jsonx.Encode(surface) + ",\"valid\":" + strconv.FormatBool(len(errorsValue) == 0) + "}"
	v2, err := jsonx.Parse(report)
	if err != nil {
		v2 = jsonx.Value{}
	}
	return v2
}
