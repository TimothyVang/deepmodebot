package dmb

import (
	"math"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LoopContext struct {
	Goal              LoopGoal
	GoalRel           string
	GoalLabel         string
	Root              string
	Protect           []string
	ManifestRel       string
	ManifestData      *jsonx.Value
	ActiveSprint      *int64
	SprintSource      *string
	LogDir            string
	TrailRel          string
	Opts              LoopCliOpts
	ForbidSlop        bool
	ForbidRewardHacks bool
	ProtectConfigs    bool
}

func loopSprintFrom(opts LoopCliOpts, fields rt.Map[string, string]) (*int64, *string) {
	if opts.SprintOpt != nil {
		return opts.SprintOpt, new("cli")
	}
	v, _ := fields.Get("active_sprint")
	fm := rt.Try(rt.ParseInt(v, int64(math.MaxInt64))).Option()
	if fm != nil {
		return fm, new("frontmatter")
	}
	return nil, nil
}

func loopContext(h *Host, path string, opts LoopCliOpts) (LoopContext, error) {
	goal, err := loopParseGoal(h, path)
	if err != nil {
		return LoopContext{}, err
	}
	root, err := loopProjectRoot(h, path)
	if err != nil {
		return LoopContext{}, err
	}
	fields := goal.Fields
	v, _ := fields.Get("protect")
	none := rt.AsciiLower(rt.Trim(v)) == "none"
	configs, err := loopParseBoolField(fields, "protect_configs", !none, path)
	if err != nil {
		return LoopContext{}, err
	}
	slop, err := loopParseBoolField(fields, "forbid_slop", true, path)
	if err != nil {
		return LoopContext{}, err
	}
	reward, err := loopParseBoolField(fields, "forbid_reward_hacks", true, path)
	if err != nil {
		return LoopContext{}, err
	}
	v2, _ := fields.Get("manifest")
	arg := rt.Trim(v2)
	manifestRel := ""
	var manifestData *jsonx.Value
	if !(arg == "") {
		rel, data, err := loopLoadManifest(h, arg, root, path)
		if err != nil {
			return LoopContext{}, err
		}
		manifestRel = rel
		manifestData = new(data)
	} else if opts.SprintOpt != nil {
		return LoopContext{}, DbError{Message: "--sprint requires a manifest in the goal frontmatter"}
	}
	v3, v4 := fields.Get("requirements")
	requirements := rt.TryOK(v3, v4, rt.NotFound{}).Option()
	if err := loopCheckRequirements(requirements, manifestData, path); err != nil {
		return LoopContext{}, err
	}
	sprint, source := loopSprintFrom(opts, fields)
	protect, err := loopProtectedPaths(h, fields, root, path)
	if err != nil {
		return LoopContext{}, err
	}
	found := loopRelInsideRoot(h, wsAbsolute(h, path), root)
	if found == nil {
		found = new(rt.Replace(path, "\\", "/"))
	}
	rel := *found
	if opts.Supervise {
		if err := loopSupervisedContract(goal, manifestData, sprint, opts); err != nil {
			return LoopContext{}, err
		}
		if !slices.Contains(protect, rel) {
			protect = append(protect, rel)
		}
	}
	name, err := rt.FileName(rel)
	if err != nil {
		name = "goal"
	}
	dot, ok3 := rt.FindLast(name, ".")
	if !ok3 {
		dot = len(name)
	}
	var slug string
	if dot == 0 {
		slug = name
	} else {
		slug = name[:dot]
	}
	dir := ".scratch/loop/" + slug
	return LoopContext{
		Goal:              goal,
		GoalRel:           rel,
		GoalLabel:         path,
		Root:              root,
		Protect:           protect,
		ManifestRel:       manifestRel,
		ManifestData:      manifestData,
		ActiveSprint:      sprint,
		SprintSource:      source,
		LogDir:            nativeJoin(root, dir),
		TrailRel:          dir + "/trail.tsv",
		Opts:              opts,
		ForbidSlop:        slop,
		ForbidRewardHacks: reward,
		ProtectConfigs:    configs,
	}, nil
}

func loopSkip(ctx LoopContext) rt.Set[string] {
	var skip rt.Set[string]
	skip.Insert(ctx.GoalRel)
	skip.Insert(".scratch")
	for _, p := range ctx.Protect {
		skip.Insert(p)
	}
	return skip
}

func loopGoalCLI(h *Host, action string, args []string) (byte, error) {
	var opts LoopCliOpts
	subject := rt.Try(loopParseCLIOpts(action, args))
	if subject.Err == nil {
		opts = subject.Value
	} else {
		e := subject.Err.(DbError)
		h.Stdio.Eprintln(e.Message)
		return 2, nil
	}
	var path string
	if action == "improve" {
		subject2 := rt.Try(loopEnsureImproveGoal(h, opts.Target, rt.Or(opts.CyclesOpt, 1), opts.MaxCostOpt, opts.MaxIterationsOpt))
		if subject2.Err == nil {
			path = subject2.Value
		} else {
			e2 := subject2.Err.(DbError)
			h.Stdio.Eprintln("loop improve: " + e2.Message)
			return 1, nil
		}
	} else {
		if opts.Target == nil {
			h.Stdio.Eprintln("loop " + action + " requires a <goal.md> path")
			return 2, nil
		}
		path = *opts.Target
	}
	var ctx LoopContext
	subject2 := rt.Try(loopContext(h, path, opts))
	if subject2.Err == nil {
		ctx = subject2.Value
	} else {
		e2 := subject2.Err.(DbError)
		h.Stdio.Eprintln(e2.Message)
		return 1, nil
	}
	v, err := loopDispatchGoal(h, ctx, action, args)
	if err != nil {
		return 0, err
	}
	return v, nil
}

func loopDispatchGoal(h *Host, ctx LoopContext, action string, args []string) (byte, error) {
	if action == "cancel" {
		v, err := loopCancel(h, ctx)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if action == "replay" {
		v, err := loopReplayReport(h, ctx)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if action == "watch" {
		v2, err := loopWatch(h, ctx, args)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if action == "run" || action == "improve" || ctx.Opts.Supervise {
		v3, err := loopRunGoal(h, ctx, action, args)
		if err != nil {
			return 0, err
		}
		return v3, nil
	}
	if action == "status" {
		if err := h.Stdio.Write([]byte(loopStatus(h, ctx))); err != nil {
			return 0, err
		}
		return 0, nil
	}
	status, out := loopCheck(h, ctx)
	if err := h.Stdio.Write([]byte(out)); err != nil {
		return 0, err
	}
	return status, nil
}
