package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoopStop struct {
	Code   byte
	Reason string
}

func (e LoopStop) Error() string { return rt.Failure("LoopStop", e) }

type LoopRun struct {
	Ctx                 LoopContext
	State               GoalProgress
	Gate                LoopGate
	Cycles              int
	Cap                 *float64
	Own                 rt.Set[string]
	Skip                rt.Set[string]
	Guard               rt.Map[string, string]
	ConfigGuard         rt.Map[string, string]
	Slop                rt.Map[string, int]
	Imp                 LoopImproveCheckpoint
	Started             int
	InitialSeconds      float64
	VerificationSeconds float64
	Rounds              int
	InvocationCost      LoopCost
	Learning            LoopLearning
	Validation          LoopLearning
	Strategy            int
	Focus               string
	Research            LoopInvestigation
	Recovered           bool
	Tokens              *int
	PeakRss             *int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LoopRun) SetDefaults() {
	v.Gate = LoopGate{Stage: "not_run", Output: "", ExitCode: nil}
	v.Imp = LoopImproveCheckpoint{Cycle: 1}
	v.InvocationCost = LoopCost{}
	v.Learning = LoopLearning{}
	v.Validation = LoopLearning{}
	v.Research = LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}}
}

// A resumed run can carry a previous budget balance. Only count prices
// observed by this invocation, including retries within the same iteration.
type LoopCost struct {
	Priced   int
	Unpriced int
	Reported float64
}

func loopCostString(n float64, trim bool) string {
	if n > 900000000000000.0 {
		return rt.ShowFloat(n)
	}
	units := int(math.Round(n * 10000.0))
	digits := units%10000 + 10000
	frac := strconv.Itoa(digits)
	end := len(frac)
	if trim {
		for end > 1 && frac[end-1] == 48 {
			end--
		}
	}
	whole := units / 10000
	if end == 1 {
		return strconv.Itoa(whole)
	}
	return strconv.Itoa(whole) + "." + frac[1:end]
}

func loopCostFields(fields rt.Map[string, string], capValue *float64, spent float64) rt.Map[string, string] {
	result := rt.Clone(fields)
	if capValue != nil {
		var v float64
		if spent > *capValue {
			v = 0.0
		} else {
			v = *capValue - spent
		}
		result.Insert("max_cost_usd", loopCostString(v, true))
	}
	return result
}

func loopIterationLimit(opts LoopCliOpts, configured int) int {
	limit := rt.Or(opts.MaxIterationsOpt, configured)
	if opts.Supervise && configured > 0 && (limit == 0 || configured < limit) {
		return configured
	}
	return limit
}

func loopLaunchArgs(action string, args []string, restart bool) []string {
	var words []string
	if restart {
		words = append(words, "loop")
	}
	words = append(words, action)
	ticket := false
	for _, a := range args {
		if ticket {
			ticket = false
			continue
		}
		if a == "--watch-ticket" {
			ticket = true
			continue
		}
		if a != "--background" && (!restart || a != "--fresh") {
			words = append(words, a)
		}
	}
	return words
}

func loopPrepareRun(h *Host, ctx LoopContext, action string, args []string) (LoopRun, error) {
	fields := ctx.Goal.Fields
	opts := ctx.Opts
	ok2 := action == "improve"
	if !ok2 {
		v, _ := fields.Get("mode")
		ok2 = rt.AsciiLower(rt.Trim(v)) == "improve"
	}
	improve := ok2
	cycles := loopCycleLimit(ctx, opts.WindowMS != nil)
	found2 := opts.HarnessOpt
	if found2 == nil {
		v4, ok4 := fields.Get("harness")
		if !ok4 {
			v4 = "claude"
		}
		found2 = new(v4)
	}
	raw := *found2
	harness, err := loopResolveHarness(h, raw, opts.DryRun)
	if err != nil {
		return LoopRun{}, err
	}
	v5, _ := fields.Get("max_cost_usd")
	capValue := rt.Try(loopParsePositiveCostUsd(v5, "max_cost_usd")).Option()
	if opts.MaxCostOpt != nil {
		cli, err := loopParsePositiveCostUsd(*opts.MaxCostOpt, "--max-cost")
		if err != nil {
			return LoopRun{}, err
		}
		var v6 float64
		if cli < rt.Or(capValue, cli) {
			v6 = cli
		} else {
			v6 = rt.Or(capValue, cli)
		}
		capValue = new(v6)
	}
	v7, _ := fields.Get("max_iterations")
	configured, _ := rt.ParseCount(v7)
	limit := loopIterationLimit(opts, configured)
	identity := GoalIdentity{FrontmatterSha256: ctx.Goal.FrontmatterSha256, Harness: harness, ActiveSprint: ctx.ActiveSprint, IsImprove: improve}
	replay := loopReplayableArgs(h, loopLaunchArgs(action, args, false), opts.Target, ctx.GoalLabel)
	state := GoalProgress{Identity: identity, Args: replay, Limit: limit}
	var own rt.Set[string]
	own.Insert(ctx.GoalRel)
	own.Insert(".scratch")
	return LoopRun{
		Ctx:            rt.Clone(ctx),
		State:          state,
		Cycles:         cycles,
		Cap:            capValue,
		Own:            own,
		Skip:           loopSkip(ctx),
		Gate:           LoopGate{Stage: "not_run", Output: "", ExitCode: nil},
		Imp:            LoopImproveCheckpoint{Cycle: 1},
		InvocationCost: LoopCost{},
		Learning:       LoopLearning{},
		Validation:     LoopLearning{},
		Research:       LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}, nil
}

func loopCycleLimit(ctx LoopContext, timed bool) int {
	if ctx.Opts.CyclesOpt != nil {
		return *ctx.Opts.CyclesOpt
	}
	raw, _ := ctx.Goal.Fields.Get("cycles")
	if n, err := rt.ParseCount(raw); err == nil {
		return max(n, 1)
	}
	if timed {
		return 0
	}
	return 1
}

func loopEnsureScratchGitignore(h *Host, root string) error {
	scratch, err := boardContained(h, root, ".scratch")
	if err != nil {
		return err
	}
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		return DbError{Message: "cannot create " + scratch}
	}
	path, err := boardContained(h, root, nativeJoin(scratch, ".gitignore"))
	if err != nil {
		return err
	}
	if !fileExists(h, path) {
		if err := boardAtomic(h, root, path, "*\n!.gitignore\n"); err != nil {
			return err
		}
	}
	return nil
}

func loopInitialize(h *Host, run *LoopRun) (*sys.File, error) {
	ctx := run.Ctx
	dir := ctx.LogDir
	if err := loopEnsureScratchGitignore(h, ctx.Root); err != nil {
		failure := err.(DbError)
		return nil, LoopBeginError{Message: failure.Message, Code: 1}
	}
	if _, err := boardContained(h, ctx.Root, dir); err != nil {
		return nil, LoopBeginError{Message: "invalid log path", Code: 1}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return nil, LoopBeginError{Message: "cannot create " + dir, Code: 1}
	}
	trail := nativeJoin(dir, "trail.tsv")
	if !fileExists(h, trail) {
		if err := boardAtomic(h, ctx.Root, trail, "ts\trun\titeration\tharness\tharness_exit\tcheck_exit\tseconds\tstage\n"); err != nil {
			return nil, LoopBeginError{Message: "cannot initialize trail", Code: 1}
		}
	}
	run.Guard = loopProtectDigest(h, ctx.Root, ctx.Protect)
	if ctx.ProtectConfigs {
		run.ConfigGuard = loopGuardrailState(h, ctx.Root, run.Own)
	}
	fresh := loopNewState(h, run.State.Identity, run.State.Args, run.State.Limit, run.Guard, run.ConfigGuard)
	if ms := ctx.Opts.WindowMS; ms != nil {
		fresh.DeadlineMS = new(loopWallMS(h) + *ms)
	}
	fd, state, err := loopBegin(h, dir, fresh, ctx.Opts.Fresh)
	if err != nil {
		return nil, err
	}
	run.Recovered = state.RunID != fresh.RunID
	run.Cycles = loopCycleLimit(ctx, state.DeadlineMS != nil)
	run.State = state
	return fd, nil
}

func loopPrompt(h *Host, run LoopRun, body string, dry bool) string {
	ctx := run.Ctx
	imp := run.Imp
	var block string
	if run.State.Identity.IsImprove {
		block = loopBuildStageDirective(imp.Idx, imp.Cycle, run.Cycles, imp.AuditText, imp.Changed)
	} else if ctx.Opts.Supervise {
		block = loopStrategyPrompt(run)
	} else {
		block = ""
	}
	var code string
	if dry {
		code = "not run (dry run)"
	} else if run.Gate.ExitCode != nil {
		code = strconv.Itoa(int(*run.Gate.ExitCode))
	} else {
		code = "timeout"
	}
	var v string
	if len(ctx.Protect) == 0 {
		v = "none"
	} else {
		v = strings.Join(ctx.Protect, ", ")
	}
	var v2 int
	if dry {
		v2 = 1
	} else {
		v2 = run.State.Iteration
	}
	return loopBuildIterationPrompt(h, ctx.Goal.Fields, ctx.Root, LoopPrompt{
		GoalRel:      ctx.GoalRel,
		TrailRel:     ctx.TrailRel,
		ProtectText:  v,
		PlanBody:     body,
		Stage:        run.Gate.Stage,
		CheckCode:    code,
		Output:       run.Gate.Output,
		Iteration:    v2,
		Limit:        run.State.Limit,
		StalledTurns: run.State.Unchanged,
		ImproveBlock: block,
		FocusFiles:   slices.Clone(imp.Changed),
	})
}

func loopPreviewRun(h *Host, run *LoopRun, argv []string) error {
	if run.State.Identity.IsImprove {
		root := run.Ctx.Root
		_, audit := loopCollectProjectAudit(h, root, loopAuditRepo(h, root), run.Skip)
		run.Imp.AuditText = audit
	}
	if err := h.Stdio.Write([]byte(loopShlexJoin(argv) + "\n")); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("prompt on stdin:\n" + loopPrompt(h, *run, run.Ctx.Goal.Body, true) + "\n")); err != nil {
		return err
	}
	return nil
}

func loopRunGoal(h *Host, ctx LoopContext, action string, args []string) (byte, error) {
	var run LoopRun
	subject := rt.Try(loopPrepareRun(h, ctx, action, args))
	if subject.Err == nil {
		run = subject.Value
	} else {
		e := subject.Err.(DbError)
		h.Stdio.Eprintln(e.Message)
		return 1, nil
	}
	fields := loopCostFields(ctx.Goal.Fields, run.Cap, 0.0)
	var argv []string
	v, _ := fields.Get("harness_args")
	subject2 := rt.Try(loopHarnessCommand(fields, run.State.Identity.Harness, v))
	if subject2.Err == nil {
		argv = subject2.Value
	} else {
		e2 := subject2.Err.(DbError)
		h.Stdio.Eprintln(e2.Message)
		return 1, nil
	}
	if ctx.Opts.Supervise && !ctx.Opts.Background {
		subject3 := rt.Try(loopValidationSnapshot(h, ctx))
		if subject3.Err == nil {
			run.Validation = subject3.Value
		} else {
			e3 := subject3.Err.(DbError)
			h.Stdio.Eprintln(e3.Message)
			return 4, nil
		}
	}
	if ctx.Opts.DryRun {
		if err := loopPreviewRun(h, &run, argv); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if ctx.Opts.Background {
		v2, err := loopDetach(h, ctx, args)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	var fd *sys.File
	subject4 := rt.Try(loopInitialize(h, &run))
	if subject4.Err == nil {
		fd = subject4.Value
	} else {
		e3 := subject4.Err.(LoopBeginError)
		h.Stdio.Eprintln("loop " + action + ": " + e3.Message)
		return e3.Code, nil
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if ctx.Opts.Supervise && !loopBindSupervision(h, &run) {
		return 4, nil
	}
	v3, err := loopExecute(h, &run, fd)
	if err != nil {
		return 0, err
	}
	return v3, nil
}

func loopBindSupervision(h *Host, run *LoopRun) bool {
	ctx := run.Ctx
	subject := rt.Try(loopLearningLoad(h, ctx))
	if subject.Err == nil {
		run.Learning = subject.Value
	} else {
		e := subject.Err.(DbError)
		h.Stdio.Eprintln(e.Message)
		return false
	}
	if run.Learning.Contract != run.State.GuardDigest {
		run.Learning = LoopLearning{Contract: run.State.GuardDigest}
	}
	if ctx.Opts.Ticket != nil {
		if err := boardAtomic(h, ctx.LogDir, "watch-"+strconv.Itoa(*ctx.Opts.Ticket), strconv.Itoa(int(run.State.PID))); err != nil {
			return false
		}
	}
	return true
}
