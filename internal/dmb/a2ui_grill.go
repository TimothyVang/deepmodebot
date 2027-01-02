package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type A2uiGrillFinding struct {
	Category string `json:"category,required"`
	Detail   string `json:"detail,required"`
	Location string `json:"location,required"`
	Severity string `json:"severity,required"`
}

type A2uiGrillMetric struct {
	Label string      `json:"label,required"`
	Tone  string      `json:"tone"`
	Value jsonx.Value `json:"value,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *A2uiGrillMetric) SetDefaults() {
	v.Tone = "neutral"
}

type A2uiGrillSpec struct {
	Findings  []A2uiGrillFinding `json:"findings,required"`
	Metrics   []A2uiGrillMetric  `json:"metrics,required"`
	ModeBadge string             `json:"mode_badge"`
	Subtitle  string             `json:"subtitle,required"`
	Title     string             `json:"title,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *A2uiGrillSpec) SetDefaults() {
	v.ModeBadge = "A2UI 1.0 · self-grill"
}

func a2uiGrillDefault(custom jsonx.Value, root, name string) jsonx.Value {
	if !custom.IsObject() {
		return custom
	}
	fields := decisionFields(custom)
	if fields.Lookup("title") == nil {
		fields.Insert("title", jsonx.String("Decision & Plan Grill Cockpit ("+name+")"))
	}
	if fields.Lookup("subtitle") == nil {
		fields.Insert("subtitle", jsonx.String(root))
	}
	if fields.Lookup("mode_badge") == nil {
		fields.Insert("mode_badge", jsonx.String("A2UI 1.0 · grill"))
	}
	return rulesObj(fields)
}

func a2uiGrillCount(label string, count int) A2uiGrillMetric {
	var tone string
	if count > 0 {
		tone = "warn"
	} else {
		tone = "ok"
	}
	v, err := jsonx.Parse(strconv.Itoa(count))
	if err != nil {
		v = jsonx.Value{}
	}
	return A2uiGrillMetric{Label: label, Tone: tone, Value: v}
}

func a2uiGrillDiff(root, name string, diff jsonx.Value) jsonx.Value {
	var findings []A2uiGrillFinding
	sensitive := rulesRows(diff, "sensitive_paths")
	for _, path := range sensitive {
		findings = append(findings, A2uiGrillFinding{
			Severity: "P0",
			Category: "sensitive-path",
			Location: rt.Or(path.AsString(), ""),
			Detail:   "Touches trust, auth, secret, or harness boundary",
		})
	}
	for _, key := range []string{"toy_shortcuts", "workaround_smells", "added_comments"} {
		items := rulesRows(diff, key)
		for i := range len(items) {
			if key == "added_comments" && i >= 15 {
				break
			}
			var row jsonx.Value = items[i]
			var severity string
			var category string
			switch key {
			case "toy_shortcuts":
				var v string
				if mcpBool(row, "critical") {
					v = "P0"
				} else {
					v = "P1"
				}
				severity, category = v, boardDisplay(row, "kind", "shortcut")
			case "workaround_smells":
				severity, category = "P1", boardDisplay(row, "kind", "smell")
			default:
				severity, category = "P2", "added-comment"
			}
			findings = append(findings, A2uiGrillFinding{Severity: severity, Category: category, Location: suggestRef(row, "path"), Detail: boardDisplay(row, "text", "")})
		}
	}
	v, _ := diff.Get("lines_added")
	added := v.Encode()
	v2, _ := diff.Get("lines_deleted")
	deleted := v2.Encode()
	v3, _ := diff.Get("measured_size")
	v5 := A2uiGrillMetric{Label: "Measured size", Value: v3, Tone: "neutral"}
	v4, _ := diff.Get("file_count")
	v7 := A2uiGrillMetric{Label: "Changed files", Value: v4, Tone: "neutral"}
	v8 := A2uiGrillMetric{Label: "Lines +/-", Value: jsonx.String("+" + added + "/-" + deleted), Tone: "neutral"}
	v9 := a2uiGrillCount("Sensitive paths", len(sensitive))
	v6, _ := diff.Get("toy_shortcut_count")
	v11 := a2uiGrillCount("Toy shortcuts", rt.Or(v6.AsInt(), 0))
	v10, _ := diff.Get("added_comment_count")
	metrics := []A2uiGrillMetric{v5, v7, v8, v9, v11, a2uiGrillCount("Added comments", rt.Or(v10.AsInt(), 0))}
	spec := A2uiGrillSpec{
		Findings:  findings,
		Metrics:   metrics,
		Subtitle:  root,
		Title:     "Self-Grill & Prosecutor Diff Cockpit (" + name + ")",
		ModeBadge: "A2UI 1.0 · self-grill",
	}
	v12, err := jsonx.Parse(jsonx.Encode(spec))
	if err != nil {
		v12 = jsonx.Value{}
	}
	return v12
}

func a2uiGrillSpec(h *Host, root string, base *string, custom *jsonx.Value) (jsonx.Value, error) {
	name, err := rt.FileNameIn(rt.HostFlavor(), root)
	if err != nil {
		name = "repo"
	}
	if custom != nil {
		return a2uiGrillDefault(*custom, root, name), nil
	}
	v, err := grillDiff(h, root, base)
	if err != nil {
		return jsonx.Value{}, err
	}
	return a2uiGrillDiff(root, name, v), nil
}
