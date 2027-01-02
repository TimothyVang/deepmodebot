package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func impactAgentCaps(opt ImpactPlanOptions) error {
	if !(opt.Compress == "") && !(opt.Retire == "") {
		return UsageError{Message: "test one skill change at a time"}
	}
	if opt.Model == "" || opt.Baseline == "" || opt.Candidate == "" || opt.MaxCost == 0.0 || opt.MaxTime == "" {
		return UsageError{Message: "provide --model, --baseline, --candidate, --max-cost and --max-time or use --controls"}
	}
	if !rt.IsFinite(opt.MaxCost) || opt.MaxCost < 0.0 || rt.Try(impactTimeout(opt.MaxTime)).Err != nil {
		return UsageError{Message: "require positive caps, e.g. --max-cost 1 --max-time 5m"}
	}
	return nil
}

func impactAgentSettings(h *Host, root string, opt ImpactPlanOptions) (jsonx.Value, error) {
	v, err := outcomeSnapshot(h, root, opt.Baseline, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	baseline := v.Commit
	candidate, err := outcomeSnapshot(h, root, opt.Candidate, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	if baseline == candidate.Commit == (opt.Retire == "" && opt.Compress == "") {
		return jsonx.Value{}, UsageError{Message: "skill variants require identical revisions; other comparisons require distinct revisions"}
	}
	var retired jsonx.Value = jsonx.Value{}
	if !(opt.Retire == "") {
		source, err := outcomeSnapshot(h, root, candidate.Commit, false)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := impactDependencies(source)
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := impactRetirement(v2, opt.Retire); err != nil {
			return jsonx.Value{}, err
		}
		retired = cockpitStr(opt.Retire)
	}
	refs := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "baseline", B: cockpitStr(baseline)}, rt.Tuple2[string, jsonx.Value]{A: "candidate", B: cockpitStr(candidate.Commit)}})
	hash, err := impactCandidateHash(candidate, opt.Compress)
	if err != nil {
		return jsonx.Value{}, err
	}
	var compressed jsonx.Value
	if opt.Compress == "" {
		compressed = jsonx.Value{}
	} else {
		compressed = cockpitStr(opt.Compress)
	}
	v3, err := evalRuntime(h, []string{}, []string{})
	if err != nil {
		return jsonx.Value{}, err
	}
	version, err := evalVersion(h, v3, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr("agent")}, rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(opt.Model)}, rt.Tuple2[string, jsonx.Value]{A: "refs", B: refs}, rt.Tuple2[string, jsonx.Value]{A: "candidate_sha256", B: cockpitStr(hash)}, rt.Tuple2[string, jsonx.Value]{A: "retire_skill", B: retired}, rt.Tuple2[string, jsonx.Value]{A: "compress_skill", B: compressed}, rt.Tuple2[string, jsonx.Value]{A: "confidence_protocol", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "omp", B: cockpitStr(version)}, rt.Tuple2[string, jsonx.Value]{A: "max_cost", B: outcomeJudgeReal(opt.MaxCost)}, rt.Tuple2[string, jsonx.Value]{A: "max_time", B: cockpitStr(opt.MaxTime)}}), nil
}

func impactAgentSnapshots(h *Host, root string, settings jsonx.Value) (rt.Map[string, OutcomeSkills], error) {
	v, err := evalRuntime(h, []string{}, []string{})
	if err != nil {
		return rt.Map[string, OutcomeSkills]{}, err
	}
	v2, err := evalVersion(h, v, root)
	if err != nil {
		return rt.Map[string, OutcomeSkills]{}, err
	}
	if v2 != boardDisplay(settings, "omp", "") {
		return rt.Map[string, OutcomeSkills]{}, UsageError{Message: "omp version changed since planning"}
	}
	if _, err := evalRuntime(h, []string{boardDisplay(settings, "model", "")}, []string{}); err != nil {
		return rt.Map[string, OutcomeSkills]{}, err
	}
	refs, _ := settings.Get("refs")
	var snapshots rt.Map[string, OutcomeSkills]
	for _, arm := range []string{"baseline", "candidate"} {
		pin := boardDisplay(refs, arm, "")
		source, _, _, err := impactPinnedSnapshot(h, root, pin, arm == "candidate", settings)
		if err != nil {
			return rt.Map[string, OutcomeSkills]{}, err
		}
		snapshots.Insert(arm, source)
	}
	return snapshots, nil
}

func impactAgentInput(h *Host, project string, source OutcomeSkills, settings jsonx.Value, request string, retired, compressed string) (ImpactLaunch, error) {
	hashes, err := workflowExtractSkills(h, project, source.Prefix, source.Archive, retired, compressed, ".omp/skills")
	if err != nil {
		return ImpactLaunch{}, err
	}
	skills := outcomeSetupNames(hashes)
	if len(skills) == 0 {
		return ImpactLaunch{}, UsageError{Message: "incomplete skill snapshot"}
	}
	prompt := rt.Replace(source.Command, "$ARGUMENTS", request)
	v, _ := settings.Get("confidence_protocol")
	if rt.Equal(v.AsInt64(), new(int64(1))) {
		prompt = prompt + "\nBefore independent verification, predict the probability your answer passes all checks. End your reply with exactly DMB_CONFIDENCE=<probability from 0 to 1>."
	}
	v2, _ := settings.Get("max_cost")
	cost := rt.Or(v2.AsFloat(), 0.0)
	return ImpactLaunch{
		Model:   boardDisplay(settings, "model", ""),
		MaxTime: boardDisplay(settings, "max_time", ""),
		MaxCost: cost,
		Skills:  skills,
		Prompt:  prompt,
	}, nil
}
