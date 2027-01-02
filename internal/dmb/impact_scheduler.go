package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func schedulerLimits(flags rt.Map[string, string]) (jsonx.Value, error) {
	v, _ := flags.Get("budget")
	budget, err := rt.ParseFloat(v)
	if err != nil {
		budget = -1.0
	}
	if !rt.IsFinite(budget) || budget < 0.0 {
		return jsonx.Value{}, UsageError{Message: "invalid budget"}
	}
	limits := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "budget", B: outcomeJudgeReal(budget)}})
	for _, key := range []string{"max-attempts", "count", "wall-seconds", "interval", "delay", "min-free-mib"} {
		raw, ok2 := flags.Get(key)
		if !ok2 {
			if key == "min-free-mib" {
				raw = "512"
			} else {
				raw = "0"
			}
		}
		n, err := rt.ParseCount(raw)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "invalid --" + key}
		}
		limits = tourPut(limits, rt.Replace(key, "-", "_"), cockpitNum(n))
	}
	return limits, nil
}

func schedulerRequest(request jsonx.Value, count int, limits jsonx.Value) (jsonx.Value, int, string, error) {
	if !request.IsObject() {
		return jsonx.Value{}, 0, "", UsageError{Message: "expected experiment object"}
	}
	controls := rt.Equal(hookString(request, "mode"), new("controls"))
	var allowed []string
	if controls {
		allowed = []string{"mode", "limit", "seed", "image"}
	} else {
		allowed = []string{"model", "baseline", "candidate", "pool", "history", "max_cost", "max_time", "exclude", "retire_skill", "compress_skill", "seed", "image"}
	}
	for _, key := range ompKeys(request) {
		if !slices.Contains(allowed, key) {
			return jsonx.Value{}, 0, "", UsageError{Message: "unsupported schedule field " + key}
		}
	}
	var frozen jsonx.Value = request
	attemptsValue := count
	cost := "0"
	if controls {
		var limit int
		if slices.Contains(ompKeys(request), "limit") {
			v, err := impactLimit(request, "limit", 1)
			if err != nil {
				return jsonx.Value{}, 0, "", err
			}
			limit = v
		} else {
			limit = 2
		}
		if limit > 180 {
			return jsonx.Value{}, 0, "", UsageError{Message: "control limit must be 1..180"}
		}
		attemptsValue *= limit
		frozen = tourPut(frozen, "limit", cockpitNum(limit))
	} else {
		models, err := outcomeJudgeStrings(request, "model")
		if err != nil {
			return jsonx.Value{}, 0, "", err
		}
		attemptsValue *= 180 * len(models)
		if _, err := campaignGroups(CampaignConfig{
			Models: models,
			Plan:   ImpactPlanOptions{ID: "check", Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180},
			Family: 1,
			Cycles: 1,
		}); err != nil {
			return jsonx.Value{}, 0, "", err
		}
		v, _ := request.Get("max_cost")
		v2, _ := limits.Get("budget")
		v3, err := scheduleCost(v, attemptsValue, rt.Or(v2.AsFloat(), 0.0))
		if err != nil {
			return jsonx.Value{}, 0, "", err
		}
		cost = v3
		frozen = tourPut(frozen, "mode", cockpitStr("campaign"))
	}
	v4, err := impactLimit(limits, "max_attempts", 1)
	if err != nil {
		return jsonx.Value{}, 0, "", err
	}
	if attemptsValue > v4 {
		return jsonx.Value{}, 0, "", UsageError{Message: "total reserved cost or attempts exceed authorized limits"}
	}
	return tourPut(frozen, "family_size", cockpitNum(count)), attemptsValue, cost, nil
}

func scheduleModel(opt *ImpactPlanOptions, request jsonx.Value) error {
	models, err := outcomeJudgeStrings(request, "model")
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return UsageError{Message: "missing model"}
	}
	opt.Model = models[0]
	v, _ := request.Get("max_cost")
	opt.MaxCost = rt.Or(v.AsFloat(), 0.0)
	opt.MaxTime = rt.Or(hookString(request, "max_time"), "")
	opt.Baseline = rt.Or(hookString(request, "baseline"), "")
	opt.Candidate = rt.Or(hookString(request, "candidate"), "")
	opt.Retire = rt.Or(hookString(request, "retire_skill"), "")
	opt.Compress = rt.Or(hookString(request, "compress_skill"), "")
	if err := impactAgentCaps(*opt); err != nil {
		return err
	}
	return nil
}

func schedulerPin(h *Host, root string, request jsonx.Value) (jsonx.Value, error) {
	opt := ImpactPlanOptions{Controls: boardDisplay(request, "mode", "") == "controls", Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180}
	if slices.Contains(ompKeys(request), "image") {
		opt.Image = rt.Or(hookString(request, "image"), "")
	}
	if opt.Image == "" || strings.HasPrefix(opt.Image, "-") {
		return jsonx.Value{}, UsageError{Message: "invalid verifier image"}
	}
	var frozen jsonx.Value = request
	if !opt.Controls {
		if err := scheduleModel(&opt, request); err != nil {
			return jsonx.Value{}, err
		}
		v, err := schedulerPaths(h, root, frozen)
		if err != nil {
			return jsonx.Value{}, err
		}
		frozen = v
	}
	settings, err := impactFreezeSettings(h, root, opt)
	if err != nil {
		return jsonx.Value{}, err
	}
	refs, _ := settings.Get("refs")
	for _, key := range ompKeys(refs) {
		v2, _ := refs.Get(key)
		frozen = tourPut(frozen, key, v2)
	}
	v2, _ := settings.Get("image")
	return tourPut(frozen, "image", v2), nil
}

func schedulerPaths(h *Host, root string, request jsonx.Value) (jsonx.Value, error) {
	var frozen jsonx.Value = request
	for _, key := range []string{"pool", "history"} {
		path := rt.Or(hookString(request, key), "")
		if path == "" {
			return jsonx.Value{}, UsageError{Message: "missing " + key}
		}
		file := nativeJoin(root, path)
		if key == "pool" && !fileExists(h, file) && !wsIsDir(h, file) {
			return jsonx.Value{}, UsageError{Message: "missing pool"}
		}
		frozen = tourPut(frozen, key, cockpitStr(wsReal(h, file)))
	}
	var paths []string
	if slices.Contains(ompKeys(request), "exclude") {
		v, err := outcomeJudgeStrings(request, "exclude")
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, path := range v {
			file := nativeJoin(root, path)
			if !fileExists(h, file) {
				return jsonx.Value{}, UsageError{Message: "missing exclusion file"}
			}
			paths = append(paths, wsReal(h, file))
		}
	}
	return tourPut(frozen, "exclude", outcomeModelList(paths)), nil
}

func schedulerPrepare(h *Host, root string, args []string) (jsonx.Value, error) {
	keys := []string{"id", "request", "budget", "max-attempts", "count", "wall-seconds", "interval", "delay", "min-free-mib"}
	if slices.Contains(args, "--authorize") {
		return jsonx.Value{}, UsageError{Message: "unexpected --authorize"}
	}
	flags, err := impactStoreFlags("prepare", args, keys, []string{"interval", "delay", "min-free-mib"})
	if err != nil {
		return jsonx.Value{}, err
	}
	id, _ := flags.Get("id")
	limits, err := schedulerLimits(flags)
	if err != nil {
		return jsonx.Value{}, err
	}
	timing, err := impactValidateLimits(limits)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := flags.Get("request")
	raw, err := impactReadCorpus(h, nativeJoin(root, v))
	if err != nil {
		return jsonx.Value{}, err
	}
	request, attemptsValue, cost, err := schedulerRequest(raw, timing.Count, limits)
	if err != nil {
		return jsonx.Value{}, err
	}
	seed, ok3 := request.Get("seed")
	if !ok3 {
		seed = cockpitNum(7)
	}
	if !evalInteger(seed) || !impactValidID(id) {
		return jsonx.Value{}, UsageError{Message: "invalid schedule ID or seed"}
	}
	frozen, err := schedulerPin(h, root, request)
	if err != nil {
		return jsonx.Value{}, err
	}
	now, _, err := impactScheduleTime(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	jobs, err := impactPlanJobs(timing, id, seed, now)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "reserved_cost", B: cockpitStr(cost)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "reserved_attempts", B: cockpitNum(attemptsValue)}
	v2, _ := jobs.Get("deadline")
	receipt := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v4, v5, rt.Tuple2[string, jsonx.Value]{A: "deadline", B: v2}})
	plan := tourPut(receipt, "request", frozen)
	v6, _ := jobs.Get("jobs")
	plan = tourPut(plan, "jobs", v6)
	plan = tourPut(plan, "version", cockpitNum(1))
	for _, key := range []string{"min_free_mib", "max_attempts", "budget"} {
		v7, _ := limits.Get(key)
		plan = tourPut(plan, key, v7)
	}
	parent, err := workflowInside(h, root, ".scratch/impact/schedules")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pMkdir(h, parent); err != nil {
		return jsonx.Value{}, err
	}
	folder := nativeJoin(parent, id)
	if err := freezeNewDir(h, folder); err != nil {
		return jsonx.Value{}, err
	}
	if err := impactPublishMarker(h, folder, "plan.json", plan, ""); err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(receipt, "approve", cockpitStr(reviewScoreDigest(plan))), nil
}

func schedulerCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		if args[1] == "run" {
			return 0, "impact scheduler run --id ID --approve SHA256 [--allow-model-runs]\n", "", slices.Clone(cmd)
		}
		return 0, "impact scheduler prepare --id ID --request FILE --budget COST --count N --wall-seconds N --max-attempts N [--delay N] [--interval N] [--min-free-mib N]\n", "", slices.Clone(cmd)
	}
	result, err := func() (jsonx.Value, error) {
		flags := slices.Clone(args[2:len(args)])
		if args[1] == "run" {
			v, err := scheduleLaunch(h, root, flags)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v, nil
		}
		v2, err := schedulerPrepare(h, root, flags)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact scheduler " + args[1] + ": " + failure.Message + "\n", slices.Clone(cmd)
	}
	return 0, prettyJSON(result.Encode()) + "\n", "", slices.Clone(cmd)
}
