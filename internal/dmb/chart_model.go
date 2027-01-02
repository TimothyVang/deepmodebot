package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartReadChecks(configFile string, config jsonx.Value) (jsonx.Value, error) {
	spec := !(boardDisplay(config, "spec", "") == "")
	init := !(boardDisplay(config, "init", "") == "")
	prefixValue := "TLC refuses the config " + configFile + "."
	if spec && (init || !(boardDisplay(config, "next", "") == "")) {
		return jsonx.Value{}, UsageError{Message: prefixValue + " The configuration file cannot specify both INIT/NEXT and SPECIFICATION fields."}
	}
	if !spec && !init {
		return jsonx.Value{}, UsageError{Message: prefixValue + " The configuration file did not specify the initial state predicate."}
	}
	var written []jsonx.Value
	for _, section := range rulesRows(config, "sections") {
		if !ciIn([]string{"INVARIANT", "PROPERTY", "CHECK_DEADLOCK"}, boardDisplay(section, "key", "")) {
			written = append(written, section)
		}
	}
	v, _ := config.Get("checkDeadlock")
	deadlock := rt.Or(v.AsBool(), true)
	v2, ok2 := config.Get("invariants")
	if !ok2 {
		v2 = tourRows([]jsonx.Value{})
	}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "invariants", B: v2}
	v3, ok3 := config.Get("properties")
	if !ok3 {
		v3 = tourRows([]jsonx.Value{})
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, rt.Tuple2[string, jsonx.Value]{A: "properties", B: v3}, rt.Tuple2[string, jsonx.Value]{A: "deadlock", B: jsonx.Bool(deadlock)}, rt.Tuple2[string, jsonx.Value]{A: "written", B: tourRows(written)}}), nil
}

func chartXMLText(node XmlNode, tag string) string {
	for _, child := range node.Children {
		if child.LocalName == tag {
			return child.Text
		}
	}
	return ""
}

func chartXMLValue(node XmlNode) jsonx.Value {
	var children []jsonx.Value
	for _, child := range node.Children {
		children = append(children, chartXMLValue(child))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tag", B: cockpitStr(node.LocalName)}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(node.Text)}, rt.Tuple2[string, jsonx.Value]{A: "children", B: tourRows(children)}})
}

type ChartVariable struct {
	Uid  int
	Name string
}

func chartReadSany(xml string) jsonx.Value {
	empty := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "variables", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "definitions", B: rulesObj(rt.Map[string, jsonx.Value]{})}})
	modules, err := docParseXML(xml)
	if err != nil {
		return empty
	}
	if modules.LocalName != "modules" {
		return empty
	}
	found := docChild(modules, "context")
	if found == nil {
		return empty
	}
	context := *found
	root := chartXMLText(modules, "RootModule")
	var symbols rt.Map[string, int]
	var rootIndex *int
	for i := range len(context.Children) {
		entry := context.Children[i]
		if len(entry.Children) < 2 {
			continue
		}
		symbols.Insert(chartXMLText(entry, "UID"), i)
		node := entry.Children[1]
		if node.LocalName == "ModuleNode" && chartXMLText(node, "uniquename") == root {
			rootIndex = new(i)
		}
	}
	if rootIndex == nil {
		return empty
	}
	index := *rootIndex
	var definitions rt.Map[string, jsonx.Value]
	var vars []ChartVariable
	for _, link := range context.Children[index].Children[1].Children {
		if !ciIn([]string{"OpDeclNodeRef", "UserDefinedOpKindRef"}, link.LocalName) {
			continue
		}
		uid := chartXMLText(link, "UID")
		pos, ok := symbols.Get(uid)
		if !ok {
			continue
		}
		node := context.Children[pos].Children[1]
		name := chartXMLText(node, "uniquename")
		definitions.Insert(name, chartXMLValue(node))
		if node.LocalName == "OpDeclNode" && chartXMLText(node, "kind") == "3" {
			v, _ := rt.ParseCount(uid)
			vars = append(vars, ChartVariable{Uid: v, Name: name})
		}
	}
	slices.SortStableFunc(vars, func(a ChartVariable, b ChartVariable) int {
		if a.Uid < b.Uid {
			return -1
		}
		if a.Uid > b.Uid {
			return 1
		}
		return 0
	})
	var names []jsonx.Value
	for _, item := range vars {
		names = append(names, cockpitStr(item.Name))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "variables", B: tourRows(names)}, rt.Tuple2[string, jsonx.Value]{A: "definitions", B: rulesObj(definitions)}})
}

func chartReadSpec(moduleName string, sany, checks jsonx.Value) jsonx.Value {
	fields := decisionFields(checks)
	fields.Insert("module", cockpitStr(moduleName))
	v, ok := sany.Get("variables")
	if !ok {
		v = tourRows([]jsonx.Value{})
	}
	fields.Insert("variables", v)
	return rulesObj(fields)
}

func chartInitialOnlyProperties(sany, spec jsonx.Value) []string {
	var replaced rt.Map[string, string]
	valid := compileRule("^[A-Za-z0-9_]*[A-Za-z][A-Za-z0-9_]*$")
	for _, section := range rulesRows(spec, "written") {
		replaced = chartReplacedConstants(replaced, valid, section)
	}
	definitions, _ := sany.Get("definitions")
	var names []string
	for _, name := range cockpitStrings(spec, "properties") {
		v, ok2 := replaced.Get(name)
		if !ok2 {
			v = name
		}
		node, ok3 := definitions.Get(v)
		if !ok3 {
			continue
		}
		level := ""
		for _, child := range rulesRows(node, "children") {
			if boardDisplay(child, "tag", "") != "level" {
				continue
			}
			level = rt.Trim(boardDisplay(child, "text", ""))
			break

		}
		ok4 := level == ""
		if !ok4 {
			v2, err := rt.ParseCount(level)
			if err != nil {
				v2 = 2
			}
			ok4 = v2 <= 1
		}
		if ok4 && !ciIn(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func chartReplacedConstants(replaced rt.Map[string, string], valid Pattern, section jsonx.Value) rt.Map[string, string] {
	if boardDisplay(section, "key", "") != "CONSTANT" {
		return replaced
	}
	tokens := cockpitStrings(section, "tokens")
	end := len(tokens)
	for i := 1; i < end; i++ {
		if i+1 < len(tokens) && tokens[i] == "<-" && findRule(valid, tokens[i+1], 0) != nil {
			replaced.Insert(tokens[i-1], tokens[i+1])
		}
	}
	return replaced
}

func chartConfigText(sections jsonx.Value, extra []string) string {
	var lines []string
	if sections.IsList() {
		items := sections.Items()
		for i := range len(items) {
			var section jsonx.Value = items[i]
			key := boardDisplay(section, "key", "")
			tokens := cockpitStrings(section, "tokens")
			lines = append(lines, key+" "+strings.Join(tokens, " "))
		}
	}
	for _, line := range extra {
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func chartBoundRun(moduleName string) string {
	return strings.Join([]string{"---- MODULE ChartBound ----", "EXTENDS " + moduleName, "ChartTLC == INSTANCE TLC", "ChartNaturals == INSTANCE Naturals", "ChartBound == ChartNaturals!<(ChartTLC!TLCGet(\"distinct\"), 100000)", "===="}, "\n")
}

func chartRun(spec jsonx.Value, tag string) string {
	var every strings.Builder
	for _, name := range cockpitStrings(spec, "invariants") {
		every.WriteString("(IF ~" + name + " THEN {\"" + name + "\"} ELSE {}) \\cup ")
	}
	moduleName := boardDisplay(spec, "module", "")
	vars := strings.Join(cockpitStrings(spec, "variables"), ", ")
	return strings.Join([]string{"---- MODULE ChartRun ----", "EXTENDS " + moduleName, "ChartTLC == INSTANCE TLC", "ChartNaturals == INSTANCE Naturals", "ChartBudget == ChartNaturals!<=(ChartTLC!TLCGet(\"distinct\"), 500)", "ChartBroken == " + every.String() + "{}", "ChartMark == ChartBroken = {} \\/ ChartTLC!PrintT(<<\"" + tag + "\", <<" + vars + ">>, ChartBroken>>)", "===="}, "\n")
}
