package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RouteFields struct {
	Primary         string
	RouteFile       string
	SecList         []string
	RefList         []string
	Size            string
	SelfGrillMode   string
	Confidence      float64
	Deliverables    []jsonx.Value
	DecodedIntent   string
	HardcoreMode    bool
	HardcoreCeiling string
}

func routeSkillName(raw string) string {
	if strings.HasPrefix(raw, "skill://") {
		return raw[8:len(raw)]
	}
	return raw
}

func routeSubfile(h *Host, dir string, rest, label string, violations *[]string) bool {
	target := nativeJoin(dir, rest)
	ok := dir == "" || slices.Contains(rt.Split(rest, "/"), "..")
	if !ok {
		v, _ := inside(h, target, dir)
		ok = !v
	}
	if ok {
		*violations = append(*violations, label+" escapes skill root")
		return false
	}
	if !fileExists(h, target) {
		*violations = append(*violations, label+" does not exist on disk")
		return false
	}
	return true
}

func routeValidateFile(h *Host, raw string, primary, path string, catalog MenuCatalog, violations *[]string) string {
	uri := "skill://" + primary
	mode := catalog.Skills.Lookup(uri)
	if raw != uri && path != uri && !strings.HasPrefix(path, uri+"/") {
		if found := catalog.Modes.Lookup(primary); found != nil {
			mode = new(*found)
		}
	}
	if mode == nil {
		*violations = append(*violations, "unknown primary_mode "+simDebug(raw)+": must match a live playbook, technique, reference, or sibling skill")
		return path
	}
	expected := mode.File
	if path == "" || path == expected {
		return expected
	}
	label := "route_file " + simDebug(path)
	if strings.HasPrefix(expected, "skill://") && strings.HasPrefix(path, expected+"/") {
		routeSubfile(h, mode.Dir, path[len(expected)+1:len(path)], label, violations)
	} else {
		*violations = append(*violations, label+" does not match primary_mode "+simDebug(raw)+" (expected "+simDebug(expected)+")")
	}
	return path
}

func routeNames(value jsonx.Value, message string, violations *[]string) []string {
	var names []string
	if value.IsList() {
		items := value.Items()

		for i := range len(items) {
			name := rt.Trim(rt.Or(items[i].AsString(), ""))
			if !(name == "") {
				names = append(names, name)
			}
		}
	} else if !value.IsNull() {
		*violations = append(*violations, message)
	}
	return names
}

func routeReferences(h *Host, value jsonx.Value, catalog MenuCatalog, violations *[]string) []string {
	var refs []string
	for _, raw := range routeNames(value, "reference_skills must be a JSON list of skill:// URIs", violations) {
		var parts []string
		for _, part := range rt.Split(routeSkillName(raw), "/") {
			if !(part == "") {
				parts = append(parts, part)
			}
		}
		label := "reference_skill " + simDebug(raw)
		if len(parts) == 0 {
			*violations = append(*violations, "invalid "+label)
			continue
		}
		name := parts[0]
		uri := "skill://" + name
		found := catalog.Skills.Lookup(uri)
		if found == nil {
			*violations = append(*violations, "unknown "+label+": skill "+simDebug(name)+" not found in plugin or repo")
			continue
		}
		if len(parts) > 1 {
			var tail []string
			end := len(parts)
			for i := 1; i < end; i++ {
				tail = append(tail, parts[i])
			}
			rest := strings.Join(tail, "/")
			if !routeSubfile(h, found.Dir, rest, label, violations) {
				continue
			}
			uri += ("/" + rest)
		}
		if !slices.Contains(refs, uri) {
			refs = append(refs, uri)
		}
	}
	return refs
}

func routeConfidence(value jsonx.Value, violations *[]string) float64 {
	if value.IsNull() {
		return 0.0
	}
	found := value.AsFloat()
	if found == nil {
		var v float64
		{
			raw := rt.Or(value.AsString(), "")
			v2, err := rt.ParseFloat(raw)
			if err != nil {
				*violations = append(*violations, "confidence must be a number between 0.0 and 1.0")
				return 0.0
			}
			v = v2
		}
		found = new(v)
	}
	n := *found
	if !(n >= 0.0 && n <= 1.0) {
		*violations = append(*violations, "confidence "+rewardMetricText(n)+" out of range [0.0, 1.0]")
	}
	return n
}

func routeFields(h *Host, decision jsonx.Value, catalog MenuCatalog, violations *[]string) RouteFields {
	raw := rt.Trim(boardDisplay(decision, "primary_mode", ""))
	primary := routeSkillName(raw)
	routeFile := routeValidateFile(h, raw, primary, rt.Trim(boardDisplay(decision, "route_file", "")), catalog, violations)
	v, _ := decision.Get("secondary_techniques")
	secList := routeNames(v, "secondary_techniques must be a JSON list of technique names", violations)
	v2, _ := decision.Get("reference_skills")
	refList := routeReferences(h, v2, catalog, violations)
	size := rt.Trim(boardDisplay(decision, "size", ""))
	sizes := []string{"S", "M", "L", "none"}
	if !slices.Contains(sizes, size) {
		*violations = append(*violations, "invalid size "+simDebug(size)+": must be S, M, L, or none")
	}
	selfGrillMode := rt.Trim(boardDisplay(decision, "self_grill", ""))
	grills := []string{"none", "plan", "checks", "both"}
	if !slices.Contains(grills, selfGrillMode) {
		*violations = append(*violations, "invalid self_grill "+simDebug(selfGrillMode)+": must be none, plan, checks, or both")
	}
	v3, _ := decision.Get("confidence")
	confidence := routeConfidence(v3, violations)
	deliverables := rulesRows(decision, "deliverables")
	if len(deliverables) == 0 {
		*violations = append(*violations, "deliverables must be a non-empty list covering full request scope")
	}
	decodedIntent := rt.Trim(boardDisplay(decision, "decoded_intent", ""))
	if decodedIntent == "" {
		*violations = append(*violations, "decoded_intent must be a nonblank string")
	}
	hardcoreMode := true
	v4, v5 := decision.Get("hardcore_mode")
	if result := rt.TryOK(v4, v5, rt.NotFound{}); result.Err == nil {
		if found := result.Value.AsBool(); found != nil {
			hardcoreMode = *found
		} else {
			*violations = append(*violations, "hardcore_mode must be boolean, got "+jsonx.Encode(result.Value))
		}
	}
	hardcoreCeiling := rt.Trim(boardDisplay(decision, "hardcore_ceiling", ""))
	return RouteFields{
		Primary:         primary,
		RouteFile:       routeFile,
		SecList:         secList,
		RefList:         refList,
		Size:            size,
		SelfGrillMode:   selfGrillMode,
		Confidence:      confidence,
		Deliverables:    deliverables,
		DecodedIntent:   decodedIntent,
		HardcoreMode:    hardcoreMode,
		HardcoreCeiling: hardcoreCeiling,
	}
}

func routeTestCatalog() MenuCatalog {
	catalog := MenuCatalog{
		Playbooks:        rt.Map[string, MenuEntry]{},
		Modes:            rt.Map[string, MenuEntry]{},
		Skills:           rt.Map[string, MenuEntry]{},
		TechniqueEntries: rt.Map[string, MenuEntry]{},
		ReferenceEntries: rt.Map[string, MenuEntry]{},
	}
	catalog.Skills.Insert("skill://plan", MenuEntry{Kind: "skill", File: "skill://plan", Summary: "", Dir: "/skills/plan"})
	catalog.Modes.Insert("plan", MenuEntry{Kind: "playbook", File: "plan.md", Summary: ""})
	return catalog
}
