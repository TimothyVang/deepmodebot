package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DispatchConfig struct {
	Name       string
	ID         string
	Lane       string
	Repo       string
	Prompt     string
	Lessons    string
	LessonLane string
	Allow      []string
	History    []string
	Live       bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DispatchConfig) SetDefaults() {
	v.LessonLane = "general"
}

func dispatchFlag(cfg *DispatchConfig, key, value string) error {
	switch key {
	case "--id":
		cfg.ID = value
	case "--lane":
		cfg.Lane = value
	case "--campaign":
		cfg.Name = value
	case "--repo":
		cfg.Repo = value
	case "--prompt":
		cfg.Prompt = value
	case "--history-campaign":
		cfg.History = append(cfg.History, value)
	case "--allow-model":
		cfg.Allow = append(cfg.Allow, value)
	case "--lessons":
		cfg.Lessons = value
	case "--lesson-lane":
		cfg.LessonLane = value
		if !transferLane(value) {
			return UsageError{Message: "unknown lesson lane"}
		}
	default:
		return UsageError{Message: "unknown dispatch option " + key}
	}
	return nil
}

func dispatchConfig(args []string) (DispatchConfig, error) {
	cfg := DispatchConfig{Live: slices.Contains(args, "--allow-model-runs"), LessonLane: "general"}
	if cfg.Live == slices.Contains(args, "--dry-run") {
		return DispatchConfig{}, UsageError{Message: "choose --dry-run or --allow-model-runs"}
	}
	i := 2
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--dry-run" || arg == "--allow-model-runs" {
			continue
		}
		pair := rt.SplitN(arg, "=", 2)
		var value string
		if len(pair) == 2 {
			value = pair[1]
		} else {
			if i == len(args) || strings.HasPrefix(args[i], "--") {
				return DispatchConfig{}, UsageError{Message: "missing value for " + arg}
			}
			i++
			value = args[i-1]
		}
		if err := dispatchFlag(&cfg, pair[0], value); err != nil {
			return DispatchConfig{}, err
		}
	}
	if !ciIn([]string{"bugfix", "feature", "review", "ui", "workflow"}, cfg.Lane) {
		return DispatchConfig{}, UsageError{Message: "require a task lane"}
	}
	if !impactValidID(cfg.ID) || cfg.Name == "" || cfg.Repo == "" || cfg.Prompt == "" || len(cfg.Allow) == 0 {
		return DispatchConfig{}, UsageError{Message: "require --id, --campaign, --repo, --prompt and --allow-model"}
	}
	return cfg, nil
}

func impactPinnedSnapshot(h *Host, root, pin string, candidate bool, settings jsonx.Value) (OutcomeSkills, string, string, error) {
	source, err := outcomeSnapshot(h, root, pin, false)
	if err != nil {
		return OutcomeSkills{}, "", "", err
	}
	if source.Commit != pin {
		return OutcomeSkills{}, "", "", UsageError{Message: "expected pinned skill revision"}
	}
	if !candidate {
		return source, "", "", nil
	}
	retired := rt.Or(hookString(settings, "retire_skill"), "")
	compressed := rt.Or(hookString(settings, "compress_skill"), "")
	if !(retired == "") {
		v, err := impactDependencies(source)
		if err != nil {
			return OutcomeSkills{}, "", "", err
		}
		if err := impactRetirement(v, retired); err != nil {
			return OutcomeSkills{}, "", "", err
		}
	}
	v2, err := outcomeSnapshot(h, root, pin, true)
	if err != nil {
		return OutcomeSkills{}, "", "", err
	}
	v3, err := impactCandidateHash(v2, compressed)
	if err != nil {
		return OutcomeSkills{}, "", "", err
	}
	if v3 != boardDisplay(settings, "candidate_sha256", "") {
		return OutcomeSkills{}, "", "", UsageError{Message: "candidate skill bytes changed after planning"}
	}
	return source, retired, compressed, nil
}

func dispatchRun(h *Host, root string, cfg DispatchConfig) (int32, string, error) {
	selection, settings, err := portfolioSelect(h, root, cfg.Name, cfg.Lane, cfg.Allow, cfg.History)
	if err != nil {
		return 0, "", err
	}
	model := boardDisplay(selection, "model", "")
	v, err := evalRuntime(h, []string{}, []string{})
	if err != nil {
		return 0, "", err
	}
	v2, err := evalVersion(h, v, root)
	if err != nil {
		return 0, "", err
	}
	if v2 != boardDisplay(settings, "omp", "") {
		return 0, "", UsageError{Message: "omp version changed since comparison"}
	}
	var repo string
	if rt.IsAbsolute(cfg.Repo) {
		repo = cfg.Repo
	} else {
		repo = nativeJoin(root, cfg.Repo)
	}
	if cfg.Live {
		if _, err := evalRuntime(h, []string{model}, []string{repo}); err != nil {
			return 0, "", err
		}
	}
	candidate := boardDisplay(selection, "arm", "") == "candidate"
	source, retired, compressed, err := impactPinnedSnapshot(h, root, boardDisplay(selection, "ref", ""), candidate, settings)
	if err != nil {
		return 0, "", err
	}
	var lessons []string
	if cfg.Lessons == "" {
		lessons = []string{}
	} else {
		v3, err := transferRecommend(h, nativeJoin(root, cfg.Lessons), repo, cfg.LessonLane)
		if err != nil {
			return 0, "", err
		}
		lessons = v3
	}
	prompt := rt.Replace(source.Command, "$ARGUMENTS", cfg.Prompt)
	if !(len(lessons) == 0) {
		prompt += ("\nValidated engineering lessons:\n" + strings.Join(lessons, "\n"))
	}
	parent, err := workflowInside(h, root, ".scratch/impact/dispatch")
	if err != nil {
		return 0, "", err
	}
	if err := f2pMkdir(h, parent); err != nil {
		return 0, "", err
	}
	dir := nativeJoin(parent, cfg.ID)
	if err := freezeNewDir(h, dir); err != nil {
		return 0, "", err
	}
	v4, err := workflowExtractSkills(h, dir, source.Prefix, source.Archive, retired, compressed, "skills")
	if err != nil {
		return 0, "", err
	}
	skills := outcomeSetupNames(v4)
	fields := decisionFields(selection)
	var v5 jsonx.Value
	if retired == "" {
		v5 = jsonx.Value{}
	} else {
		v5 = cockpitStr(retired)
	}
	fields.Insert("retired", v5)
	fields.Insert("dry_run", jsonx.Bool(!cfg.Live))
	fields.Insert("lesson_count", cockpitNum(len(lessons)))
	fields.Insert("delivery_profile", cockpitStr("guarded-project"))
	fields.Insert("estimate_scope", cockpitStr("isolated-impact-trials"))
	fields.Insert("max_attempts", cockpitNum(1))
	v6, _ := settings.Get("max_cost")
	fields.Insert("accounting_cap", v6)
	decision := rulesObj(fields)
	if err := impactPublishMarker(h, dir, "selection.json", decision, ""); err != nil {
		return 0, "", err
	}
	v8 := reviewScoreDigest(decision)
	v7, err := isumNumber(settings, "max_cost")
	if err != nil {
		return 0, "", err
	}
	input := ImpactLaunch{
		Model:           model,
		Repo:            repo,
		Skills:          skills,
		Prompt:          prompt,
		DryRun:          !cfg.Live,
		SelectionDigest: v8,
		MaxCost:         v7,
		MaxTime:         boardDisplay(settings, "max_time", ""),
	}
	status, err := impactDeliver(h, root, cfg.ID, input, cfg.Live)
	if err != nil {
		return 0, "", err
	}
	output, err := h.Fs.ReadText(nativeJoin(dir, "delivery.json"))
	if err != nil {
		return 0, "", UsageError{Message: "missing delivery output"}
	}
	return int32(rt.Or(status.AsInt64(), 2)), output, nil
}

func impactDispatchCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return 0, "impact strategy dispatch --campaign ID [--history-campaign ID] --lane LANE --allow-model MODEL --id ID --repo PATH --prompt TEXT [--lessons DB] [--lesson-lane LANE] (--dry-run | --allow-model-runs)\n", "", slices.Clone(cmd)
	}
	status, output, err := func() (int32, string, error) {
		v, err := dispatchConfig(args)
		if err != nil {
			return 0, "", err
		}
		v2, v3, err := dispatchRun(h, root, v)
		if err != nil {
			return 0, "", err
		}
		return v2, v3, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact strategy dispatch: " + failure.Message + "\n", slices.Clone(cmd)
	}
	warning := "Routing uses isolated benchmark evidence. Delivery retains project rules and extensions; its success probability is not measured by that benchmark.\n"
	return status, output, warning, slices.Clone(cmd)
}
