package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CampaignConfig struct {
	Interval int
	Live     bool
	Family   int
	Pool     string
	History  string
	Cycles   int
	Models   []string
	Plan     ImpactPlanOptions
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CampaignConfig) SetDefaults() {
	v.Family = 1
	v.Cycles = 1
	v.Plan = ImpactPlanOptions{Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180}
}

func campaignModel(model string) bool {
	parts := rt.SplitN(model, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	for c := range rt.Chars(parts[0]) {
		if !wordChar(c) && c != 45 && c != 46 {
			return false
		}
	}
	for c := range rt.Chars(parts[1]) {
		if wordChar(c) {
			continue
		}
		switch c {
		case 43, 45, 46, 47, 58, 64, 126:
		default:
			return false
		}
	}
	return true
}

func campaignGroups(cfg CampaignConfig) ([][]string, error) {
	if !impactValidID(cfg.Plan.ID) {
		return nil, UsageError{Message: "invalid campaign ID"}
	}
	if cfg.Cycles < 1 || cfg.Cycles > 100 || len(cfg.Models) == 0 {
		return nil, UsageError{Message: "require 1..100 cycles and distinct models"}
	}
	var seen rt.Set[string]
	for _, model := range cfg.Models {
		if !seen.Insert(model) {
			return nil, UsageError{Message: "require 1..100 cycles and distinct models"}
		}
		if !campaignModel(model) {
			return nil, UsageError{Message: "use exact provider/model identities"}
		}
	}
	var groups [][]string
	for cycle := range cfg.Cycles {
		var group []string
		for i := range len(cfg.Models) {
			id := cfg.Plan.ID + "-c" + strconv.Itoa(cycle+1) + "-m" + strconv.Itoa(i)
			if !impactValidID(id) {
				return nil, UsageError{Message: "invalid identifier: " + id}
			}
			group = append(group, id)
		}
		groups = append(groups, group)
	}
	return groups, nil
}

func campaignFlag(cfg *CampaignConfig, holdout bool, key, value string) error {
	if key == "--pool" {
		cfg.Pool = value
		return nil
	}
	if key == "--history" {
		cfg.History = value
		return nil
	}
	if holdout && key != "--seed" && key != "--exclude" {
		return UsageError{Message: "unknown holdout option " + key}
	}
	switch key {
	case "--cycles":
		v, _ := rt.ParseCount(value)
		cfg.Cycles = v
	case "--interval":
		v2, err := rt.ParseCount(value)
		if err != nil {
			v2 = math.MaxInt
		}
		cfg.Interval = v2
		if cfg.Interval > 86400 {
			return UsageError{Message: "interval must be 0..86400 seconds"}
		}
	case "--model":
		cfg.Models = append(cfg.Models, value)
	case "--corpus":
		return UsageError{Message: "use --pool for private campaigns"}
	default:
		if err := impactPlanFlag(&cfg.Plan, "plan", key, value); err != nil {
			return err
		}
	}
	return nil
}

func campaignConfig(args []string) (CampaignConfig, error) {
	cfg := CampaignConfig{Family: 1, Cycles: 1, Plan: ImpactPlanOptions{Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180}}
	holdout := args[0] == "holdout"
	if !holdout {
		cfg.Live = slices.Contains(args, "--allow-model-runs")
		if cfg.Live == slices.Contains(args, "--plan-only") {
			return CampaignConfig{}, UsageError{Message: "choose exactly one of --plan-only or --allow-model-runs"}
		}
	}
	seeded := false
	i := 1
	for i < len(args) {
		arg := args[i]
		i++
		if !holdout && ciIn([]string{"--plan-only", "--allow-model-runs"}, arg) {
			continue
		}
		pair := rt.SplitN(arg, "=", 2)
		var value string
		if len(pair) == 2 {
			value = pair[1]
		} else {
			if i == len(args) || strings.HasPrefix(args[i], "--") {
				return CampaignConfig{}, UsageError{Message: "missing value for " + arg}
			}
			i++
			value = args[i-1]
		}
		if pair[0] == "--seed" {
			seeded = true
		}
		if err := campaignFlag(&cfg, holdout, pair[0], value); err != nil {
			return CampaignConfig{}, err
		}
	}
	if cfg.Pool == "" || cfg.History == "" {
		return CampaignConfig{}, UsageError{Message: "require --pool and --history"}
	}
	if holdout && !seeded {
		return CampaignConfig{}, UsageError{Message: "require --seed"}
	}
	return cfg, nil
}

func campaignPlanGroup(h *Host, root string, cfg CampaignConfig, group []string, seed int64, pinned jsonx.Value) ([]string, error) {
	opt := rt.Clone(cfg.Plan)
	refs, _ := pinned.Get("refs")
	opt.Baseline = boardDisplay(refs, "baseline", "")
	opt.Candidate = boardDisplay(refs, "candidate", "")
	v, err := jsonx.Parse(strconv.FormatInt(seed, 10))
	if err != nil {
		return nil, UsageError{Message: "invalid cycle seed"}
	}
	opt.Seed = v
	var pins []string
	v2, err := leaseReserve(h, root, cfg.Pool, cfg.History, opt)
	if err != nil {
		return nil, err
	}
	opt.Corpus = v2
	for i := range len(group) {
		opt.Model = cfg.Models[i]
		opt.ID = group[i]
		frozen, err := impactPlanCreate(h, root, opt)
		if err != nil {
			return nil, err
		}
		pins = append(pins, boardDisplay(frozen, "manifest", ""))
		settings, _ := frozen.Get("settings")
		expected := tourPut(pinned, "model", cockpitStr(opt.Model))
		expected = tourPut(expected, "public_controls", jsonx.Bool(false))
		v3, _ := settings.Get("excluded_sha256")
		expected = tourPut(expected, "excluded_sha256", v3)
		if impactCanonical(settings, false, false) != impactCanonical(expected, false, false) {
			return nil, UsageError{Message: "runtime drift between scheduled runs"}
		}
	}
	return pins, nil
}

func campaignPlan(h *Host, root string, cfg CampaignConfig) (jsonx.Value, error) {
	groups, err := campaignGroups(cfg)
	if err != nil {
		return jsonx.Value{}, err
	}
	opt := rt.Clone(cfg.Plan)
	opt.Model = cfg.Models[0]
	if err := impactAgentCaps(opt); err != nil {
		return jsonx.Value{}, err
	}
	found := opt.Seed.AsInt64()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "invalid campaign seed"}
	}
	seed := *found
	if seed > int64(math.MaxInt64)-int64(cfg.Cycles-1) {
		return jsonx.Value{}, UsageError{Message: "campaign seed overflow"}
	}
	if cfg.Live {
		if _, err := evalRuntime(h, cfg.Models, []string{}); err != nil {
			return jsonx.Value{}, err
		}
	}
	parent, err := workflowInside(h, root, ".scratch/impact/campaigns")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pMkdir(h, parent); err != nil {
		return jsonx.Value{}, err
	}
	dir := nativeJoin(parent, opt.ID)
	if err := freezeNewDir(h, dir); err != nil {
		return jsonx.Value{}, err
	}
	pinned, err := impactFreezeSettings(h, root, opt)
	if err != nil {
		return jsonx.Value{}, err
	}
	var runs []jsonx.Value
	for _, group := range groups {
		runs = append(runs, outcomeModelList(group))
	}
	manifest := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "models", B: outcomeModelList(cfg.Models)}, rt.Tuple2[string, jsonx.Value]{A: "cycles", B: cockpitNum(cfg.Cycles)}, rt.Tuple2[string, jsonx.Value]{A: "seed", B: opt.Seed}, rt.Tuple2[string, jsonx.Value]{A: "settings", B: pinned}, rt.Tuple2[string, jsonx.Value]{A: "family_size", B: cockpitNum(cfg.Family)}, rt.Tuple2[string, jsonx.Value]{A: "runs", B: tourRows(runs)}, rt.Tuple2[string, jsonx.Value]{A: "attempts", B: cockpitNum(180 * cfg.Cycles * len(cfg.Models))}, rt.Tuple2[string, jsonx.Value]{A: "plan_only", B: jsonx.Bool(!cfg.Live)}})
	if err := impactPublishMarker(h, dir, "schedule.json", manifest, ""); err != nil {
		return jsonx.Value{}, err
	}
	for i := range len(groups) {
		if cfg.Live && i > 0 {
			h.Clock.Sleep(time.Duration(int64(cfg.Interval)*1000) * time.Millisecond)
		}
		pins, err := campaignPlanGroup(h, root, cfg, groups[i], seed+int64(i), pinned)
		if err != nil {
			return jsonx.Value{}, err
		}
		if cfg.Live {
			state, err := campaignExecuteGroup(h, root, groups[i], pins, manifest, 0.05/(float64(cfg.Cycles)*float64(cfg.Family)))
			if err != nil {
				return jsonx.Value{}, err
			}
			if err := impactPublishMarker(h, dir, "cycle-"+strconv.Itoa(i+1)+".json", state, ""); err != nil {
				return jsonx.Value{}, err
			}
		}
	}
	if cfg.Live {
		v, err := campaignResolve(h, root, opt.ID)
		if err != nil {
			return jsonx.Value{}, err
		}
		return tourPut(manifest, "selected", cockpitStr(v.Selected)), nil
	}
	return manifest, nil
}

func campaignCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		common := "--pool PATH --history DB [--exclude FILE]"
		var flags string
		if args[0] == "holdout" {
			flags = "--seed INT"
		} else {
			flags = "(--plan-only | --allow-model-runs) [--interval SECONDS] --id ID --model PROVIDER/MODEL [--model ...] --baseline REF --candidate REF --max-cost COST --max-time TIME [--cycles N] [--seed INT] [--image IMAGE] [--retire-skill NAME | --compress-skill NAME]"
		}
		return 0, "impact " + args[0] + " " + common + " " + flags + "\n", "", slices.Clone(cmd)
	}
	text, err := func() (string, error) {
		cfg, err := campaignConfig(args)
		if err != nil {
			return "", err
		}
		if args[0] == "holdout" {
			v, err := leaseReserve(h, root, cfg.Pool, cfg.History, cfg.Plan)
			if err != nil {
				return "", err
			}
			return v, nil
		}
		v2, err := campaignPlan(h, root, cfg)
		if err != nil {
			return "", err
		}
		return prettyJSON(v2.Encode()), nil
	}()
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact " + args[0] + ": " + failure.Message + "\n", slices.Clone(cmd)
	}
	return 0, text + "\n", "", slices.Clone(cmd)
}
