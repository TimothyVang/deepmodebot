package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CockpitMetric struct {
	Label string      `json:"label,required"`
	Value jsonx.Value `json:"value,required"`
	Tone  string      `json:"tone"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CockpitMetric) SetDefaults() {
	v.Tone = "neutral"
}

type CockpitSuggestion struct {
	Priority string   `json:"priority,required"`
	Kind     string   `json:"kind,required"`
	Title    string   `json:"title,required"`
	Evidence []string `json:"evidence,required"`
	Prompt   string   `json:"prompt,required"`
	Selected bool     `json:"selected,required"`
}

type CockpitDecision struct {
	ID       string   `json:"id,required"`
	Question string   `json:"question,required"`
	Choice   string   `json:"choice,required"`
	Options  []string `json:"options,required"`
	Why      string   `json:"why,required"`
	Reverse  string   `json:"reverse,required"`
}

type CockpitFinding struct {
	Severity string `json:"severity,required"`
	Category string `json:"category,required"`
	Location string `json:"location,required"`
	Detail   string `json:"detail,required"`
}

type CockpitData struct {
	Meta        rt.Map[string, string] `json:"meta,required"`
	Metrics     []CockpitMetric        `json:"metrics"`
	Suggestions []CockpitSuggestion    `json:"suggestions"`
	Decisions   []CockpitDecision      `json:"decisions"`
	Findings    []CockpitFinding       `json:"findings"`
}

func cockpitStr(s string) jsonx.Value {
	return jsonx.String(s)
}

func cockpitNum(n int) jsonx.Value {
	v, err := jsonx.Parse(strconv.Itoa(n))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func cockpitObject(entries []rt.Tuple2[string, jsonx.Value]) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	for _, item := range entries {
		fields.Insert(item.A, item.B)
	}
	return rulesObj(fields)
}

func cockpitStrings(row jsonx.Value, key string) []string {
	var result []string
	for _, item := range rulesRows(row, key) {
		found := item.AsString()
		if found == nil {
			found = new(simJSON(item))
		}
		result = append(result, *found)
	}
	return result
}

func cockpitAlias(item jsonx.Value, key string, alternate, fallback string) string {
	if item.Lookup(key) != nil {
		return boardDisplay(item, key, fallback)
	}
	return boardDisplay(item, alternate, fallback)
}

func cockpitFindings(spec jsonx.Value) []CockpitFinding {
	var rows []CockpitFinding
	for _, f := range rulesRows(spec, "findings") {
		rows = append(rows, CockpitFinding{
			Severity: boardDisplay(f, "severity", "P1"),
			Category: boardDisplay(f, "category", "audit"),
			Location: boardDisplay(f, "location", ""),
			Detail:   boardDisplay(f, "detail", ""),
		})
	}
	for _, f2 := range rulesRows(spec, "timeline") {
		rows = append(rows, CockpitFinding{
			Severity: boardDisplay(f2, "severity", "P2"),
			Category: "timeline",
			Location: cockpitAlias(f2, "at", "time", "event"),
			Detail:   cockpitAlias(f2, "label", "detail", ""),
		})
	}
	for _, f3 := range rulesRows(spec, "comparison") {
		rows = append(rows, CockpitFinding{
			Severity: boardDisplay(f3, "severity", "P1"),
			Category: "comparison",
			Location: cockpitAlias(f3, "dimension", "label", "diff"),
			Detail:   cockpitAlias(f3, "detail", "delta", ""),
		})
	}
	return rows
}

func cockpitData(spec jsonx.Value, generated string) CockpitData {
	title := boardDisplay(spec, "title", "")
	badge := boardDisplay(spec, "mode_badge", "")
	var meta rt.Map[string, string]
	var v string
	if title == "" {
		v = "Deepmodebot Visual Cockpit"
	} else {
		v = title
	}
	meta.Insert("title", v)
	meta.Insert("subtitle", boardDisplay(spec, "subtitle", ""))
	var v2 string
	if badge == "" {
		v2 = "A2UI 1.0 · Operate"
	} else {
		v2 = badge
	}
	meta.Insert("modeBadge", v2)
	meta.Insert("generatedAt", generated)
	data := CockpitData{Meta: meta, Findings: cockpitFindings(spec)}
	for _, item := range rulesRows(spec, "metrics") {
		v4 := boardDisplay(item, "label", "")
		v3, ok := item.Get("value")
		if !ok {
			v3 = cockpitNum(0)
		}
		data.Metrics = append(data.Metrics, CockpitMetric{Label: v4, Value: v3, Tone: boardDisplay(item, "tone", "neutral")})
	}
	for _, item2 := range rulesRows(spec, "suggestions") {
		v3, _ := item2.Get("selected")
		found := v3.AsBool()
		if found == nil {
			found = new(len(data.Suggestions) == 0)
		}
		selected := *found
		data.Suggestions = append(data.Suggestions, CockpitSuggestion{
			Priority: boardDisplay(item2, "priority", "P1"),
			Kind:     boardDisplay(item2, "kind", "gap"),
			Title:    boardDisplay(item2, "title", ""),
			Evidence: cockpitStrings(item2, "evidence"),
			Prompt:   boardDisplay(item2, "prompt", ""),
			Selected: selected,
		})
	}
	for _, item3 := range rulesRows(spec, "decisions") {
		options := cockpitStrings(item3, "options")
		var fallback string
		if len(options) == 0 {
			fallback = "Proceed"
		} else {
			fallback = options[0]
		}
		choice := boardDisplay(item3, "choice", fallback)
		if len(options) == 0 {
			options = append(options, choice)
		}
		id := boardDisplay(item3, "id", "d"+strconv.Itoa(len(data.Decisions)+1))
		data.Decisions = append(data.Decisions, CockpitDecision{
			ID:       id,
			Question: boardDisplay(item3, "question", ""),
			Choice:   choice,
			Options:  options,
			Why:      boardDisplay(item3, "why", ""),
			Reverse:  boardDisplay(item3, "reverse", ""),
		})
	}
	return data
}

func cockpitPath(path string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "@path", B: cockpitStr(path)}})
}

func cockpitAction(name string, context []rt.Tuple2[string, jsonx.Value]) jsonx.Value {
	event := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "context", B: cockpitObject(context)}})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "event", B: event}})
}

type CockpitTree struct {
	Components []jsonx.Value
	Children   []string
}

func cockpitFields(group string) (string, []string) {
	switch group {
	case "metric":
		return "MetricTile", []string{"label", "value", "tone"}
	case "decision":
		return "DecisionCard", []string{"question", "choice", "options", "why", "reverse"}
	case "suggestion":
		return "SuggestionCard", []string{"priority", "kind", "title", "evidence", "prompt", "selected"}
	default:
		return "FindingRow", []string{"severity", "category", "location", "detail"}
	}
}

func cockpitSection(tree *CockpitTree, data CockpitData, group string, count int, heading, summary string) {
	if count == 0 {
		return
	}
	kind, keys := cockpitFields(group)
	var children []string
	for i := range count {
		id := group + "_" + strconv.Itoa(i)
		children = append(children, id)
		base := group + "s/" + strconv.Itoa(i)
		var fields rt.Map[string, jsonx.Value]
		fields.Insert("id", cockpitStr(id))
		fields.Insert("component", cockpitStr(kind))
		for _, key := range keys {
			fields.Insert(key, cockpitPath("/"+base+"/"+key))
		}
		if group == "decision" {
			refID := data.Decisions[i].ID
			fields.Insert("decisionId", cockpitStr(refID))
			fields.Insert("action", cockpitAction("override_decision", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "decisionId", B: cockpitStr(refID)}, rt.Tuple2[string, jsonx.Value]{A: "choice", B: cockpitPath("/" + base + "/choice")}}))
		}
		if group == "suggestion" {
			fields.Insert("itemIndex", cockpitNum(i))
			fields.Insert("action", cockpitAction("run_suggested_prompt", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "priority", B: cockpitPath("/" + base + "/priority")}, rt.Tuple2[string, jsonx.Value]{A: "prompt", B: cockpitPath("/" + base + "/prompt")}}))
		}
		tree.Components = append(tree.Components, rulesObj(fields))
	}
	var section rt.Map[string, jsonx.Value]
	var name string
	if group == "metric" {
		name = "metrics_strip"
	} else {
		name = group + "s_section"
	}
	section.Insert("id", cockpitStr(name))
	section.Insert("children", modelList(children))
	if group == "metric" {
		section.Insert("component", cockpitStr("MetricStrip"))
	} else {
		section.Insert("component", cockpitStr("Section"))
		section.Insert("heading", cockpitStr(heading))
		section.Insert("summary", cockpitStr(summary))
	}
	tree.Children = append(tree.Children, name)
	tree.Components = append(tree.Components, rulesObj(section))
}

func cockpitText(id, content string) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "component", B: cockpitStr("Text")}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(content)}})
}

func cockpitComponents(data CockpitData) []jsonx.Value {
	tree := CockpitTree{}
	// The shell comes first and references the sections emitted below.
	tree.Components = append(tree.Components, jsonx.Value{})
	cockpitSection(&tree, data, "metric", len(data.Metrics), "", "")
	cockpitSection(&tree, data, "decision", len(data.Decisions), "Converged Decisions & Trade-offs", "Agent-recommended choices pre-selected; click any option to override and export back.")
	cockpitSection(&tree, data, "suggestion", len(data.Suggestions), "Ranked Hardcore /deep Prompts", "Filter by priority or category, inspect file:line receipts, or combine multiple prompts.")
	cockpitSection(&tree, data, "finding", len(data.Findings), "Prosecutor & Diff Audit Evidence", "Verified file:line observations, risk signals, and deterministic gate checks.")
	if len(tree.Children) == 0 {
		tree.Components = append(tree.Components, cockpitText("empty_note", "No findings, suggestions, or decisions in payload."))
		tree.Children = append(tree.Children, "empty_note")
	}
	tree.Components = append(tree.Components, cockpitText("export_btn_label", "Dispatch selection to agent"))
	action := cockpitAction("submit_cockpit_selection", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "suggestions", B: cockpitPath("/suggestions")}, rt.Tuple2[string, jsonx.Value]{A: "decisions", B: cockpitPath("/decisions")}})
	tree.Components = append(tree.Components, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr("export_btn")}, rt.Tuple2[string, jsonx.Value]{A: "component", B: cockpitStr("ActionButton")}, rt.Tuple2[string, jsonx.Value]{A: "child", B: cockpitStr("export_btn_label")}, rt.Tuple2[string, jsonx.Value]{A: "variant", B: cockpitStr("primary")}, rt.Tuple2[string, jsonx.Value]{A: "action", B: action}}))
	tree.Children = append(tree.Children, "export_btn")
	tree.Components[0] = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr("root")}, rt.Tuple2[string, jsonx.Value]{A: "component", B: cockpitStr("SurfaceShell")}, rt.Tuple2[string, jsonx.Value]{A: "title", B: cockpitPath("/meta/title")}, rt.Tuple2[string, jsonx.Value]{A: "subtitle", B: cockpitPath("/meta/subtitle")}, rt.Tuple2[string, jsonx.Value]{A: "modeBadge", B: cockpitPath("/meta/modeBadge")}, rt.Tuple2[string, jsonx.Value]{A: "children", B: modelList(tree.Children)}})
	return tree.Components
}

func a2uiCompile(h *Host, spec jsonx.Value, surfaceID string) jsonx.Value {
	data := cockpitData(spec, cqIso(h))
	components := cockpitComponents(data)
	surface := jsonx.Encode(surfaceID)
	catalog := a2uiCatalog().Encode()
	create := `{"version":"1.0","createSurface":{"surfaceId":` + surface + ",\"catalogId\":" + jsonx.Encode(a2uiCatalogID) + "}}"
	update := `{"version":"1.0","updateComponents":{"surfaceId":` + surface + ",\"components\":" + jsonx.Encode(components) + "}}"
	model := `{"version":"1.0","updateDataModel":{"surfaceId":` + surface + `,"path":"/","value":` + jsonx.Encode(data) + "}}"
	v, err := jsonx.Parse(`{"protocol":"A2UI","version":"1.0","catalog":` + catalog + ",\"messages\":[" + create + "," + update + "," + model + "]}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

type CockpitSpec struct {
	Title       string           `json:"title,required"`
	Subtitle    jsonx.Value      `json:"subtitle,required"`
	ModeBadge   string           `json:"mode_badge,required"`
	Metrics     []CockpitMetric  `json:"metrics,required"`
	Suggestions jsonx.Value      `json:"suggestions,required"`
	Findings    []CockpitFinding `json:"findings,required"`
}

func a2uiSuggestSpec(report jsonx.Value) jsonx.Value {
	path := rt.NormalizePath(boardDisplay(report, "root", "."))
	leaf := structureLeaf(rt.Replace(path, "\\", "/"))
	var name string
	if leaf == "" || leaf == "." || leaf == ".." {
		name = "repo"
	} else {
		name = leaf
	}
	claims := cqAckNumber(report, "overclaim_hits")
	broken := cqAckNumber(report, "broken_link_hits")
	skills := len(rulesRows(report, "verify_skills"))
	count := len(rulesRows(report, "suggestions"))
	v, _ := report.Get("total_leverage_tasks")
	total := rt.Or(v.AsInt(), count)
	var findings []CockpitFinding
	for _, src := range rulesRows(report, "core_modules") {
		v2, _ := src.Get("lines")
		lines := v2.Encode()
		findings = append(findings, CockpitFinding{
			Severity: "P1",
			Category: "core-module",
			Location: boardDisplay(src, "path", ""),
			Detail:   lines + " lines — top Hardcore Mode architectural ceiling candidate",
		})
	}
	v2, _ := report.Get("code_file_count")
	v4 := CockpitMetric{Label: "Code files", Value: v2, Tone: "neutral"}
	v3, _ := report.Get("diff_size")
	v7 := CockpitMetric{Label: "Active diff", Value: v3, Tone: "neutral"}
	v6 := cockpitNum(claims)
	var v5 string
	if claims > 0 {
		v5 = "warn"
	} else {
		v5 = "ok"
	}
	v10 := CockpitMetric{Label: "Overclaim hits", Value: v6, Tone: v5}
	v9 := cockpitNum(broken)
	var v8 string
	if broken > 0 {
		v8 = "warn"
	} else {
		v8 = "ok"
	}
	v13 := CockpitMetric{Label: "Broken doc links", Value: v9, Tone: v8}
	v12 := cockpitNum(skills)
	var v11 string
	if skills > 0 {
		v11 = "ok"
	} else {
		v11 = "warn"
	}
	metrics := []CockpitMetric{v4, v7, v10, v13, CockpitMetric{Label: "Verify skills", Value: v12, Tone: v11}, CockpitMetric{Label: "High-leverage tasks", Value: cockpitStr(strconv.Itoa(count) + "/" + strconv.Itoa(total)), Tone: "neutral"}}
	v15 := "Full-Scope High-Leverage Task & Gap Cockpit (" + name + ")"
	v14, _ := report.Get("root")
	v16, _ := report.Get("suggestions")
	spec := CockpitSpec{
		Title:       v15,
		Subtitle:    v14,
		ModeBadge:   "A2UI 1.0 · /suggest · full-scope",
		Metrics:     metrics,
		Suggestions: v16,
		Findings:    findings,
	}
	v17, err := jsonx.Parse(jsonx.Encode(spec))
	if err != nil {
		v17 = jsonx.Value{}
	}
	return v17
}
