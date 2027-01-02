package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var modelTiers []string = []string{"low", "medium", "high", "xhigh"}

var modelPanels []string = []string{"arena_runners", "arena_cross_judge_pool", "interrogate_reviewers"}

var modelRoles []string = []string{"arena_cross_judge_pool", "arena_runners", "bug_fix", "feature_refactoring", "hillclimb", "interrogate_reviewers", "judgment_and_prose", "perf_issue", "swarm_workers"}

const modelOpus string = "claude-opus-5-5-high-fast"

const modelNeon string = "gemini-4-neon-xhigh"

func modelDefault(role string) []string {
	if role == "arena_cross_judge_pool" {
		return []string{modelOpus, modelNeon}
	}
	if slices.Contains(modelPanels, role) {
		return []string{"claude-fable-5-2-high", modelOpus, modelNeon}
	}
	if role == "swarm_workers" {
		return []string{modelOpus}
	}
	return []string{"claude-opus-5-5-xhigh-fast"}
}

func modelRole(raw string) string {
	subject := rt.Trim(raw)
	switch subject {
	case "feature, refactoring":
		return "feature_refactoring"
	case "bug-fix":
		return "bug_fix"
	case "perf-issue":
		return "perf_issue"
	case "judgment and prose":
		return "judgment_and_prose"
	case "arena runners":
		return "arena_runners"
	case "arena cross-judge pool":
		return "arena_cross_judge_pool"
	case "swarm workers":
		return "swarm_workers"
	case "interrogate reviewers":
		return "interrogate_reviewers"
	default:
		return rt.Trim(raw)
	}
}

func modelVendor(slug string) string {
	name := rt.AsciiLower(slug)
	if strings.HasPrefix(name, "claude-") {
		return "anthropic"
	}
	if strings.HasPrefix(name, "gemini-") {
		return "google"
	}
	for _, prefixValue := range []string{"gpt-", "o1-", "o3-", "o4-", "codex-"} {
		if strings.HasPrefix(name, prefixValue) {
			return "openai"
		}
	}
	v, ok := rt.At(rt.SplitN(name, "-", 2), 0)
	if !ok {
		v = name
	}
	return v
}

func modelAlias(slug string) bool {
	return slug == "auto" || slug == "inherit-parent"
}

func modelEffort(slug string) (string, string, bool) {
	fast := strings.HasSuffix(slug, "-fast")
	var end int
	if fast {
		end = len(slug) - 5
	} else {
		end = len(slug)
	}
	stem := slug[:end]
	v, v2 := rt.FindLast(stem, "-")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		effort := stem[result.Value+1:]
		if slices.Contains(modelTiers, effort) || effort == "max" || effort == "ultrafast" {
			return stem[:result.Value], effort, fast
		}
	}
	return stem, "", fast
}

func modelSlug(family string, tier int, fast bool) string {
	speed := strings.HasPrefix(family, "claude-opus-5-5") || fast && !strings.HasPrefix(family, "claude-fable-") && !strings.HasPrefix(family, "gemini-")
	var suffix string
	if speed {
		suffix = "-fast"
	} else {
		suffix = ""
	}
	return family + "-" + modelTiers[tier] + suffix
}

func modelAvailable(available *[]string, slug string) bool {
	if available != nil {
		return modelAlias(slug) || slices.Contains(*available, slug)
	}
	return true
}

func modelShift(slug, budget string, available *[]string) string {
	family, effort, fast := modelEffort(slug)
	if effort == "" {
		return slug
	}
	var base int
	switch effort {
	case "low":
		base = 0
	case "medium":
		base = 1
	case "high":
		base = 2
	default:
		base = 3
	}
	var drop int
	switch budget {
	case "small":
		drop = 2
	case "medium":
		drop = 1
	default:
		drop = 0
	}
	var target int
	if base > drop {
		target = base - drop
	} else {
		target = 0
	}
	tier := target
	for tier > 0 {
		candidate := modelSlug(family, tier, fast)
		if modelAvailable(available, candidate) {
			return candidate
		}
		tier--
	}
	low := modelSlug(family, 0, fast)
	if modelAvailable(available, low) {
		return low
	}
	return modelSlug(family, target, fast)
}

func modelBudgetLabel(budget string) string {
	switch budget {
	case "large":
		return "large (xhigh)"
	case "medium":
		return "medium (high)"
	case "small":
		return "small (medium)"
	default:
		return ""
	}
}

func modelList(items []string) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(items))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func modelValues(value jsonx.Value, panel bool) []string {
	if value.IsList() {
		items := value.Items()
		var out []string
		for i := range len(items) {
			if found := items[i].AsString(); found != nil {
				out = append(out, *found)
			}
		}
		return out
	}
	raw := rt.Or(value.AsString(), "")
	if panel {
		return ledgerCsv([]string{raw})
	}
	return []string{rt.Trim(raw)}
}

type ModelCli struct {
	Installed bool    `json:"installed,required"`
	Path      *string `json:"path"`
}

type ModelPlan struct {
	Path             string                      `json:"path"`
	DefaultsVersion  int64                       `json:"defaults_version"`
	Budget           string                      `json:"budget"`
	BudgetLabel      string                      `json:"budget_label"`
	Tiers            []string                    `json:"tiers"`
	Clis             rt.Map[string, ModelCli]    `json:"clis,required"`
	Roles            rt.Map[string, jsonx.Value] `json:"roles,required"`
	ReplacedDefaults []string                    `json:"replaced_defaults"`
	DroppedRoles     []string                    `json:"dropped_roles"`
	NeedsChoice      []string                    `json:"needs_choice"`
	Errors           []string                    `json:"errors"`
	HasVerifySkill   bool                        `json:"has_verify_skill"`
	OK               bool                        `json:"ok"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ModelPlan) SetDefaults() {
	v.DefaultsVersion = 3
	v.Budget = "large"
	v.Tiers = modelTiers
	v.OK = true
}

func modelMigrateLegacyRoles(plan *ModelPlan) {
	for _, role := range modelRoles {
		modelMigrateLegacyRole(plan, role)
	}
}

func modelMigrateLegacyRole(plan *ModelPlan, role string) {
	val, ok := plan.Roles.Get(role)
	if !ok {
		return
	}
	panel := slices.Contains(modelPanels, role)
	defaults := modelDefault(role)
	if val.IsList() {
		if !panel {
			return
		}
		items := modelValues(val, true)
		if len(items) == 2 && modelHas(items, "claude-opus-") && modelHas(items, "grok-") {
			plan.ReplacedDefaults = append(plan.ReplacedDefaults, role+": "+simDebugList(items)+" -> List("+simDebugList(defaults)+")")
			plan.Roles.Insert(role, modelList(defaults))
		} else {
			for i := range len(items) {
				if strings.HasPrefix(items[i], "grok-") {
					items[i] = modelOpus
				}
			}
			plan.Roles.Insert(role, modelList(items))
		}
	} else if !panel && role != "judgment_and_prose" {
		old := rt.Or(val.AsString(), "")
		if strings.HasPrefix(old, "grok-") {
			plan.ReplacedDefaults = append(plan.ReplacedDefaults, role+": "+old+" -> "+defaults[0])
			plan.Roles.Insert(role, jsonx.String(defaults[0]))
		}
	}
}

func modelMigratePanels(plan *ModelPlan) {
	for _, role := range modelPanels {
		val, ok := plan.Roles.Get(role)
		if !ok {
			continue
		}
		if !val.IsList() {
			continue
		}
		items := modelValues(val, true)
		for i := range len(items) {
			old := items[i]
			if old == "gemini-4-neon-high" || strings.HasPrefix(old, "gemini-4-") && !strings.HasPrefix(old, "gemini-4-neon-") {
				plan.ReplacedDefaults = append(plan.ReplacedDefaults, role+": "+old+" -> "+modelNeon)
				items[i] = modelNeon
			}
		}
		plan.Roles.Insert(role, modelList(items))
	}
}

func modelMigrate(raw jsonx.Value, plan *ModelPlan) {
	version := boardRenderScore(raw, "defaults_version")
	label := boardDisplay(raw, "budget", "large")
	v, ok := rt.At(rt.Fields(label), 0)
	if !ok {
		v = "large"
	}
	budget := rt.AsciiLower(v)
	if modelBudgetLabel(budget) == "" {
		plan.ReplacedDefaults = append(plan.ReplacedDefaults, "budget: "+label+" -> large")
	} else {
		plan.Budget = budget
	}
	existing, _ := raw.Get("roles")
	if existing.IsObject() {
		keys := existing.Keys()
		var names []string
		for i := range len(keys) {
			names = append(names, keys[i])
		}
		rt.Sort(names)
		for _, key := range names {
			role := modelRole(key)
			if !slices.Contains(modelRoles, role) {
				plan.DroppedRoles = append(plan.DroppedRoles, key)
				continue
			}
			v2, _ := existing.Get(key)
			plan.Roles.Insert(role, v2)
		}
	}
	modelMigratePanels(plan)
	if version >= 3 {
		return
	}
	cross := "arena_cross_judge_pool"
	pool, _ := plan.Roles.Get(cross)
	if pool.IsList() {
		items := modelValues(pool, true)
		if len(items) == 3 && modelHas(items, "claude-fable-") && modelHas(items, "claude-opus-") && modelHas(items, "gemini-") {
			plan.ReplacedDefaults = append(plan.ReplacedDefaults, "arena_cross_judge_pool: collapsed single-vendor Claude pair to default cross-vendor pool")
			plan.Roles.Insert(cross, modelList(modelDefault(cross)))
		}
	}
	if version >= 2 {
		return
	}
	modelMigrateLegacyRoles(plan)
}

func modelHas(items []string, prefixValue string) bool {
	for _, item := range items {
		if strings.HasPrefix(item, prefixValue) {
			return true
		}
	}
	return false
}

func modelOverrides(args []string) (rt.Map[string, jsonx.Value], error) {
	var out rt.Map[string, jsonx.Value]
	for _, pair := range boardMulti(args, "--set") {
		parts := rt.SplitN(pair, "=", 2)
		if len(parts) != 2 {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "expected role=value, got " + simDebug(pair)}
		}
		role := modelRole(parts[0])
		if !slices.Contains(modelRoles, role) {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "unknown role " + simDebug(parts[0])}
		}
		if slices.Contains(modelPanels, role) {
			out.Insert(role, modelList(ledgerCsv([]string{parts[1]})))
		} else {
			out.Insert(role, jsonx.String(rt.Trim(parts[1])))
		}
	}
	return out, nil
}

func modelValidate(role string, items []string, available, errorsValue *[]string) {
	if role == "arena_cross_judge_pool" {
		var vendors rt.Set[string]
		alias := false
		for _, item := range items {
			if modelAlias(item) {
				alias = true
			} else {
				vendors.Insert(modelVendor(item))
			}
		}
		if alias {
			*errorsValue = append(*errorsValue, "arena_cross_judge_pool cannot contain inherit-parent or auto")
		}
		if vendors.Len() < 2 && len(items) >= 2 {
			*errorsValue = append(*errorsValue, "arena_cross_judge_pool should span at least two model vendors")
		}
	}
	for _, item := range items {
		if modelAlias(item) {
			continue
		}
		_, effort, _ := modelEffort(item)
		if effort == "max" || effort == "ultrafast" {
			*errorsValue = append(*errorsValue, role+": "+item+" exceeds xhigh reasoning cap")
		}
		if !modelAvailable(available, item) {
			*errorsValue = append(*errorsValue, role+": "+item+" is not in detected available models")
		}
	}
}

func modelPlanRole(role string, overrides rt.Map[string, jsonx.Value], existing jsonx.Value, available *[]string, plan *ModelPlan) {
	panel := slices.Contains(modelPanels, role)
	defaults := modelDefault(role)
	custom := overrides.Lookup(role) != nil
	had := existing.Lookup(role) != nil
	current, ok := overrides.Get(role)
	if !ok {
		v, ok2 := plan.Roles.Get(role)
		if !ok2 {
			v = modelList(defaults)
		}
		current = v
	}
	items := modelValues(current, panel)
	if !panel {
		v, _ := rt.At(items, 0)
		items = []string{v}
	}
	var out []string
	for i := range len(items) {
		item := items[i]
		var mapped string
		if custom || modelAlias(item) || had && !slices.Contains(defaults, item) {
			mapped = item
		} else {
			v2, ok2 := rt.At(defaults, i)
			if !ok2 {
				v2 = item
			}
			mapped = modelShift(v2, plan.Budget, available)
		}
		if !modelAvailable(available, mapped) {
			var v3 string
			if panel {
				v3 = role + "[" + strconv.Itoa(i) + "]=" + mapped
			} else {
				v3 = role + "=" + mapped
			}
			plan.NeedsChoice = append(plan.NeedsChoice, v3)
		}
		out = append(out, mapped)
	}
	modelValidate(role, out, available, &plan.Errors)
	if panel {
		plan.Roles.Insert(role, modelList(out))
	} else {
		plan.Roles.Insert(role, jsonx.String(out[0]))
	}
}

func modelPlan(h *Host, root string, args []string) (ModelPlan, error) {
	overrides, err := modelOverrides(args)
	if err != nil {
		return ModelPlan{}, err
	}
	path := nativeJoin(root, ".deepmodebot/models.json")
	var raw jsonx.Value = jsonx.Value{}
	if fileExists(h, path) {
		text, err := h.Fs.ReadText(path)
		if err != nil {
			switch failure := err.(type) {
			case sys.IoError:
				return ModelPlan{}, UsageError{Message: gateMapError(failure.Kind)}
			default:
				return ModelPlan{}, UsageError{Message: "stream did not contain valid UTF-8"}
			}
		}
		subject := rt.Try(jsonx.Parse(text))
		if subject.Err == nil {
			raw = subject.Value
		} else {
			errValue := subject.Err.(jsonx.Bad)
			return ModelPlan{}, UsageError{Message: guardJSONError(text, errValue)}
		}
	}
	plan := ModelPlan{
		Path:            path,
		Roles:           rt.Map[string, jsonx.Value]{},
		Clis:            rt.Map[string, ModelCli]{},
		DefaultsVersion: 3,
		Budget:          "large",
		Tiers:           modelTiers,
		OK:              true,
	}
	modelMigrate(raw, &plan)
	if found := boardOption(args, "--budget"); found != nil {
		plan.Budget = *found
	}
	plan.BudgetLabel = modelBudgetLabel(plan.Budget)
	if plan.BudgetLabel == "" {
		return ModelPlan{}, UsageError{Message: "budget must be one of ('large', 'medium', 'small'), got " + simDebug(plan.Budget)}
	}
	var available *[]string
	if found2 := boardOption(args, "--available"); found2 != nil {
		available = new(ledgerCsv([]string{*found2}))
	}
	existing, _ := raw.Get("roles")
	for _, role := range modelRoles {
		modelPlanRole(role, overrides, existing, available, &plan)
	}
	for _, bin := range []string{"agy", "claude", "codex", "gemini", "gh", "git", "omp", "orca"} {
		found3 := doctorTool(h, bin)
		plan.Clis.Insert(bin, ModelCli{Installed: found3 != nil, Path: found3})
	}
	plan.HasVerifySkill = !(len(agentsVerifySkills(h, root)) == 0)
	plan.OK = len(plan.Errors) == 0
	return plan, nil
}

func modelWrite(h *Host, plan ModelPlan) error {
	if !(len(plan.Errors) == 0) {
		return UsageError{Message: strings.Join(plan.Errors, "; ")}
	}
	path := plan.Path
	if path == "" {
		return UsageError{Message: "missing target path for models.json"}
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		dir = "."
	}
	if cqSymlink(h, dir) {
		return UsageError{Message: "refusing symlinked config directory: " + dir}
	}
	if cqSymlink(h, path) {
		return UsageError{Message: "refusing symlinked models.json: " + path}
	}
	v, err := jsonx.Parse(jsonx.Encode(plan.Roles))
	if err != nil {
		v = jsonx.Value{}
	}
	roles := orderedJSON(v)
	payload := "{\"budget\":" + jsonx.Encode(plan.Budget) + ",\"budget_label\":" + jsonx.Encode(plan.BudgetLabel) + ",\"defaults_version\":" + strconv.FormatInt(plan.DefaultsVersion, 10) + ",\"roles\":" + roles + "}"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	if err := h.Fs.WriteAtomic(path, []byte(prettyJSON(payload)+"\n")); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func modelResult(h *Host, args []string, write bool) (ModelPlan, error) {
	arg := rt.Or(boardOption(args, "--root"), ".")
	v, err := realPath(h, arg)
	if err != nil {
		v = arg
	}
	plan, err := modelPlan(h, v, args)
	if err != nil {
		return ModelPlan{}, err
	}
	if write {
		if err := modelWrite(h, plan); err != nil {
			return ModelPlan{}, err
		}
	}
	return plan, nil
}

func modelSetupCLI(h *Host, args []string) (byte, error) {
	if !(len(args) == 0) && !strings.HasPrefix(args[0], "-") {
		subject := args[0]
		switch subject {
		case "inspect", "detect", "plan", "write":
		default:
			h.Stdio.Eprintln("error: unknown model-setup subcommand: " + args[0])
			return 2, nil
		}
	}
	v, _ := rt.At(args, 0)
	write := v == "write"
	json := slices.Contains(args, "--json")
	plan, err := modelResult(h, args, write)
	if err != nil {
		failure := err.(UsageError)
		if json {
			payload := "{\"error\":" + jsonx.Encode(failure.Message) + ",\"ok\":false}"
			if err := h.Stdio.Write([]byte(prettyJSON(payload) + "\n")); err != nil {
				return 0, err
			}
		} else {
			h.Stdio.Eprintln("error: " + failure.Message)
		}
		return 2, nil
	}
	if json || !write {
		value, err := jsonx.Parse(jsonx.Encode(plan))
		if err != nil {
			value = jsonx.Value{}
		}
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(value)) + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("wrote " + plan.Path + " (budget=" + plan.BudgetLabel + ")\n")); err != nil {
		return 0, err
	}
	if plan.OK {
		return 0, nil
	}
	return 1, nil
}
