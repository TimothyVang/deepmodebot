package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type SuggestContext struct {
	Root         string
	Diff         jsonx.Value
	VerifySkills []string
	Overclaims   []jsonx.Value
	BrokenLinks  []jsonx.Value
	RoadmapItems []jsonx.Value
	GapFindings  []jsonx.Value
	PerfFindings []jsonx.Value
}

type Suggestion struct {
	Priority      string   `json:"priority,required"`
	Wave          int      `json:"wave,required"`
	LeverageScore int      `json:"leverage_score,required"`
	Subsystem     string   `json:"subsystem,required"`
	Kind          string   `json:"kind,required"`
	Title         string   `json:"title,required"`
	Evidence      []string `json:"evidence,required"`
	Prompt        string   `json:"prompt,required"`
}

type SuggestList struct {
	FanIn rt.Map[string, int]
	Churn rt.Map[string, int]
	Items []Suggestion
}

func suggestPreview(items []string, n int) string {
	var v int
	if len(items) < n {
		v = len(items)
	} else {
		v = n
	}
	return strings.Join(slices.Clone(items[0:v]), ", ")
}

func suggestAdd(list *SuggestList, priority string, kind, title string, evidence []string, subsystem string, aux bool, prompt string) {
	var wave int
	if priority == "P0" {
		wave = 1
	} else if priority == "P1" {
		wave = 2
	} else {
		wave = 3
	}
	var base int
	switch priority {
	case "P0":
		base = 88
	case "P1":
		base = 68
	case "P2":
		base = 44
	default:
		base = 40
	}
	v, _ := list.FanIn.Get(subsystem)
	fi := v * 2
	ch, _ := list.Churn.Get(subsystem)
	var v2 int
	if fi < 8 {
		v2 = fi
	} else {
		v2 = 8
	}
	var v3 int
	if ch < 6 {
		v3 = ch
	} else {
		v3 = 6
	}
	score := base + v2 + v3
	var v4 int
	if len(evidence) < 6 {
		v4 = len(evidence)
	} else {
		v4 = 6
	}
	score += v4
	if aux {
		score -= 14
	} else {
		score += 4
	}
	if score > 99 {
		score = 99
	}
	list.Items = append(list.Items, Suggestion{
		Priority:      priority,
		Wave:          wave,
		LeverageScore: score,
		Subsystem:     subsystem,
		Kind:          kind,
		Title:         title,
		Evidence:      slices.Clone(evidence),
		Prompt:        prompt,
	})
}

type SuggestGroup struct {
	Name  string
	Aux   bool
	Items []jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SuggestGroup) SetDefaults() {
	v.Aux = true
}

func suggestGroupOrder(a, b SuggestGroup) int {
	if a.Aux != b.Aux {
		if a.Aux {
			return 1
		}
		return -1
	}
	if len(a.Items) > len(b.Items) {
		return -1
	}
	if len(a.Items) < len(b.Items) {
		return 1
	}
	return gatePathOrder(a.Name, b.Name)
}

func suggestGroups(items []jsonx.Value, key string) []rt.Tuple2[string, []jsonx.Value] {
	var index rt.Map[string, int]
	var groups []SuggestGroup
	for _, item := range items {
		path := boardDisplay(item, key, "")
		name := suggestSubsystem(path)
		i, ok := index.Get(name)
		if !ok {
			i = len(groups)
		}
		if i == len(groups) {
			index.Insert(name, i)
			groups = append(groups, SuggestGroup{Name: name, Aux: true})
		}
		if !suggestAux(path) {
			groups[i].Aux = false
		}
		groups[i].Items = append(groups[i].Items, item)
	}
	slices.SortStableFunc(groups, suggestGroupOrder)
	var result []rt.Tuple2[string, []jsonx.Value]
	for _, group := range groups {
		result = append(result, rt.Tuple2[string, []jsonx.Value]{A: group.Name, B: slices.Clone(group.Items)})
	}
	return result
}

func suggestOrder(a, b Suggestion) int {
	if a.Wave != b.Wave {
		if a.Wave < b.Wave {
			return -1
		}
		return 1
	}
	if a.LeverageScore != b.LeverageScore {
		if a.LeverageScore > b.LeverageScore {
			return -1
		}
		return 1
	}
	return gatePathOrder(a.Title, b.Title)
}

type SuggestModule struct {
	Path      string `json:"path,required"`
	Lines     int    `json:"lines,required"`
	Subsystem string `json:"subsystem,required"`
}

type SuggestReport struct {
	Root                 string          `json:"root,required"`
	HardcoreMode         bool            `json:"hardcore_mode"`
	FullScope            bool            `json:"full_scope,required"`
	TotalLeverageTasks   int             `json:"total_leverage_tasks,required"`
	Truncated            bool            `json:"truncated,required"`
	SubsystemsMapped     []string        `json:"subsystems_mapped,required"`
	CodeFileCount        int             `json:"code_file_count,required"`
	CoreModules          []SuggestModule `json:"core_modules,required"`
	VerifySkills         []string        `json:"verify_skills,required"`
	DiffSize             string          `json:"diff_size,required"`
	OverclaimHits        int             `json:"overclaim_hits,required"`
	BrokenLinkHits       int             `json:"broken_link_hits,required"`
	RoadmapUncheckedHits int             `json:"roadmap_unchecked_hits,required"`
	DebtMarkerHits       int             `json:"debt_marker_hits,required"`
	PerfAuditHits        int             `json:"perf_audit_hits,required"`
	GapAuditHits         int             `json:"gap_audit_hits,required"`
	Suggestions          []Suggestion    `json:"suggestions,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SuggestReport) SetDefaults() {
	v.HardcoreMode = true
}

func suggestAudits(h *Host, ctx *SuggestContext, files []string) {
	rules := promptDiffRules()
	for _, path := range files {
		ext := rt.Replace(cqExt(path), ".", "")
		if !ciIn([]string{"py", "go", "rs", "cs", "fs", "ts", "js", "mjs", "java", "kt", "sql", "c", "cc", "cpp"}, ext) || matches(rules, "test_path", path) {
			continue
		}
		text, err := h.Fs.ReadText(nativeJoin(ctx.Root, path))
		if err != nil {
			continue
		}
		for _, f := range perfScan(path, text, ext) {
			json := "{\"rule_id\":" + jsonx.Encode(f.Rule) + ",\"severity\":" + jsonx.Encode(f.Severity) + ",\"file\":" + jsonx.Encode(f.File) + ",\"line\":" + strconv.Itoa(f.Line) + ",\"message\":" + jsonx.Encode(f.Message) + "}"
			v, err := jsonx.Parse(json)
			if err != nil {
				v = jsonx.Value{}
			}
			ctx.PerfFindings = append(ctx.PerfFindings, v)
		}
	}
	_, gaps := gapScan(h, ctx.Root)
	for _, gap := range gaps {
		v, err := jsonx.Parse(jsonx.Encode(gap))
		if err != nil {
			v = jsonx.Value{}
		}
		ctx.GapFindings = append(ctx.GapFindings, v)
	}
}

func suggestPrompts(h *Host, path string, limit int) (SuggestReport, error) {
	root, err := quotaRoot(h, path)
	if err != nil {
		failure := err.(UsageError)
		return SuggestReport{}, DbError{Message: failure.Message}
	}
	files, all := suggestFiles(h, root)
	overclaims, brokenLinks, roadmapItems := suggestDocs(h, root, files, all)
	v, err := suggestDiff(h, root)
	if err != nil {
		return SuggestReport{}, err
	}
	ctx := SuggestContext{
		Root:         root,
		Diff:         v,
		VerifySkills: upgradeSkills(h, root),
		Overclaims:   overclaims,
		BrokenLinks:  brokenLinks,
		RoadmapItems: roadmapItems,
	}
	info := suggestCode(h, root, files)
	suggestAudits(h, &ctx, files)
	list := SuggestList{FanIn: rt.Clone(info.SubsystemFanIn), Churn: suggestChurn(h, root)}
	suggestPriority(&list, info, ctx)
	suggestHygiene(h, &list, info, ctx)
	slices.SortStableFunc(list.Items, suggestOrder)
	count := len(list.Items)
	var names []string
	for _, task := range list.Items {
		if !slices.Contains(names, task.Subsystem) {
			names = append(names, task.Subsystem)
		}
	}
	slices.SortStableFunc(names, gatePathOrder)
	var modules []SuggestModule
	for _, item := range info.CoreModules {
		modules = append(modules, SuggestModule{Path: item.A, Lines: item.B, Subsystem: suggestSubsystem(item.A)})
	}
	truncated := limit > 0 && limit < count
	if truncated {
		list.Items = rt.Clone(list.Items[0:limit])
	}
	return SuggestReport{
		Root:                 root,
		FullScope:            limit == 0,
		TotalLeverageTasks:   count,
		Truncated:            truncated,
		SubsystemsMapped:     names,
		CodeFileCount:        info.CodeFileCount,
		CoreModules:          modules,
		VerifySkills:         ctx.VerifySkills,
		DiffSize:             boardDisplay(ctx.Diff, "measured_size", "none"),
		OverclaimHits:        len(ctx.Overclaims),
		BrokenLinkHits:       len(ctx.BrokenLinks),
		RoadmapUncheckedHits: len(ctx.RoadmapItems),
		DebtMarkerHits:       len(info.Debt),
		PerfAuditHits:        len(ctx.PerfFindings),
		GapAuditHits:         len(ctx.GapFindings),
		Suggestions:          list.Items,
		HardcoreMode:         true,
	}, nil
}

func suggestText(report SuggestReport) string {
	items := report.Suggestions
	var text strings.Builder
	text.WriteString("High-Leverage Project Map (" + strconv.Itoa(len(items)) + "/" + strconv.Itoa(report.TotalLeverageTasks) + " task(s) across " + strconv.Itoa(len(report.SubsystemsMapped)) + " subsystem(s)):")
	for i := range len(items) {
		s := items[i]
		text.WriteString("\n" + strconv.Itoa(i+1) + ". [W" + strconv.Itoa(s.Wave) + " " + s.Priority + "/" + s.Kind + " · score=" + strconv.Itoa(s.LeverageScore) + "] " + s.Title)
		text.WriteString("\n   evidence (" + strconv.Itoa(len(s.Evidence)) + "): " + suggestPreview(s.Evidence, 8))
		text.WriteString("\n   prompt: " + s.Prompt)
	}
	return text.String()
}

func suggestRun(h *Host, args []string) (string, error) {
	var root *string
	limit := 0
	json := false
	ui := false
	open := false
	i := 1
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--ui" {
			ui = true
			continue
		}
		if flag == "--open" {
			open = true
			ui = true
			continue
		}
		if flag == "--json" {
			json = true
			continue
		}
		if flag != "--root" && flag != "--limit" {
			return "", DbError{Message: "prompt suggest: unknown arg " + simDebug(flag)}
		}
		value, ok := rt.At(args, i)
		if !ok {
			return "", DbError{Message: "missing value for " + flag}
		}
		i++
		if flag == "--root" {
			root = new(value)
		} else {
			v, err := rt.ParseCount(value)
			if err != nil {
				return "", DbError{Message: "invalid --limit"}
			}
			limit = v
		}
	}
	if root == nil {
		return "", DbError{Message: "prompt suggest requires --root"}
	}
	path := *root
	report, err := suggestPrompts(h, path, limit)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "prompt suggest: " + failure.Message}
	}
	if ui {
		return suggestPrint(h, json, open, report)
	}
	if !json {
		return suggestText(report), nil
	}
	v3, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		v3 = jsonx.Value{}
	}
	return prettyJSON(orderedJSON(v3)), nil
}

func suggestPrint(h *Host, json, open bool, report SuggestReport) (string, error) {
	raw := jsonx.Encode(report)
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	spec := a2uiSuggestSpec(v)
	surface, err := genWrite(h, report.Root, "suggest", spec, open)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "prompt suggest --ui: " + failure.Message}
	}
	if !json {
		return suggestText(report) + "\n   a2ui: " + surface.A2uiPath + "\n   cockpit: " + surface.HTMLPath, nil
	}
	full := raw[:len(raw)-1] + ",\"ui_surface\":" + jsonx.Encode(surface) + "}"
	v2, err := jsonx.Parse(full)
	if err != nil {
		v2 = jsonx.Value{}
	}
	return prettyJSON(orderedJSON(v2)), nil
}
