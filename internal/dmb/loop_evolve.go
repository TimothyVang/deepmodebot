package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LoopTrial struct {
	RunID              string            `json:"run_id"`
	Iteration          int               `json:"iteration"`
	Strategy           int               `json:"strategy"`
	Stage              string            `json:"stage"`
	Focus              string            `json:"focus"`
	Before             []string          `json:"before"`
	After              []string          `json:"after"`
	Result             string            `json:"result"`
	WorkerExit         *int32            `json:"worker_exit"`
	Completed          bool              `json:"completed"`
	Premature          bool              `json:"premature"`
	Regressed          bool              `json:"regressed"`
	Recovered          bool              `json:"recovered"`
	ElapsedMs          int               `json:"elapsed_ms"`
	CostUsd            float64           `json:"cost_usd"`
	Tokens             *int              `json:"tokens"`
	PeakRssBytes       *int              `json:"peak_rss_bytes"`
	Decision           string            `json:"decision"`
	Generation         int               `json:"generation"`
	Unmet              []string          `json:"unmet"`
	Priced             bool              `json:"priced"`
	ValidationContract string            `json:"validation_contract"`
	ValidationWins     int               `json:"validation_wins"`
	Workspace          string            `json:"workspace"`
	Worker             string            `json:"worker"`
	Research           LoopInvestigation `json:"research"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LoopTrial) SetDefaults() {
	v.Research = LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}}
}

type LoopLearning struct {
	Contract   string      `json:"contract"`
	Incumbent  int         `json:"incumbent"`
	Parent     *int        `json:"parent"`
	Generation int         `json:"generation"`
	Trials     []LoopTrial `json:"trials"`
}

func loopLearningLoad(h *Host, ctx LoopContext) (LoopLearning, error) {
	path, err := boardContained(h, ctx.Root, nativeJoin(ctx.LogDir, "replay.json"))
	if err != nil {
		return LoopLearning{}, err
	}
	if !fileExists(h, path) {
		return LoopLearning{}, nil
	}
	raw, err := loopReadText(h, path, "loop replay")
	if err != nil {
		return LoopLearning{}, err
	}
	db, err := jsonx.Decode[LoopLearning](raw)
	if err != nil {
		return LoopLearning{}, DbError{Message: "invalid supervisor replay at " + path}
	}
	if db.Incumbent >= 3 || rt.Or(db.Parent, 0) >= 3 || len(db.Trials) > 128 {
		return LoopLearning{}, DbError{Message: "invalid supervisor policy at " + path}
	}
	return db, nil
}

func loopValidationSnapshot(h *Host, ctx LoopContext) (LoopLearning, error) {
	target, ok := ctx.Goal.Fields.Get("strategy_validation")
	if !ok {
		return LoopLearning{}, nil
	}
	path, err := boardContained(h, ctx.Root, target)
	if err != nil {
		return LoopLearning{}, err
	}
	other, err := loopContext(h, path, LoopCliOpts{Supervise: true})
	if err != nil {
		return LoopLearning{}, err
	}
	ok2 := other.Root != ctx.Root || wsReal(h, other.LogDir) == wsReal(h, ctx.LogDir) || other.ManifestRel == ctx.ManifestRel
	if !ok2 {
		found := other.ManifestData
		if found == nil {
			found = new(jsonx.Value{})
		}
		v := loopManifestDigest(*found)
		found2 := ctx.ManifestData
		if found2 == nil {
			found2 = new(jsonx.Value{})
		}
		ok2 = v == loopManifestDigest(*found2)
	}
	ok5 := ok2
	if !ok5 {
		v2, _ := other.Goal.Fields.Get("check")
		v4 := rt.Trim(v2)
		v3, _ := ctx.Goal.Fields.Get("check")
		ok5 = v4 == rt.Trim(v3)
	}
	if ok5 {
		return LoopLearning{}, DbError{Message: "strategy_validation needs a separate supervised goal, manifest and joined check"}
	}
	if goalActive(h, other.LogDir) {
		return LoopLearning{}, DbError{Message: "strategy validation goal is still running"}
	}
	snapshotValue, err := loopLearningLoad(h, other)
	if err != nil {
		return LoopLearning{}, err
	}
	if len(snapshotValue.Trials) == 0 {
		return LoopLearning{}, nil
	}
	var configs rt.Map[string, string]
	if other.ProtectConfigs {
		var skip rt.Set[string]
		skip.Insert(other.GoalRel)
		skip.Insert(".scratch")
		configs = loopGuardrailState(h, other.Root, skip)
	}
	digest := loopContractDigest(loopProtectDigest(h, other.Root, other.Protect), configs)
	if snapshotValue.Contract != digest {
		return LoopLearning{}, DbError{Message: "strategy validation evidence is stale; re-run " + target}
	}
	return snapshotValue, nil
}

func loopReplayReport(h *Host, ctx LoopContext) (byte, error) {
	var db LoopLearning
	subject := rt.Try(loopLearningLoad(h, ctx))
	if subject.Err == nil {
		db = subject.Value
	} else {
		e := subject.Err.(DbError)
		h.Stdio.Eprintln(e.Message)
		return 4, nil
	}
	if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(db)) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func loopStrategyPrompt(run LoopRun) string {
	var approach string
	switch run.Strategy {
	case 1:
		approach = "Trace the failure backwards through the real caller. Disprove the previous diagnosis before changing implementation."
	case 2:
		approach = "Start from the smallest failing end-to-end example. Test an alternative implementation at the broken boundary and reconnect all callers."
	default:
		approach = "Implement the smallest missing vertical slice, then exercise it through the public entrypoint."
	}
	var focus string
	if run.Focus == "" {
		focus = "the joined workflow"
	} else {
		focus = "slice " + run.Focus
	}
	return "Fresh supervised worker. Prioritize " + focus + ". " + approach + "\nThe goal body is the immutable original request. Do not change the evaluator or claim completion for a subset.\n" + loopResearchPrompt(run)
}

func loopWorkerUsage(run *LoopRun, log string) {
	run.Tokens = nil
	run.PeakRss = nil
	for _, line := range rt.Split(log, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		event, err := jsonx.Parse(line)
		if err != nil {
			continue
		}
		v, v2 := event.Get("usage")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			run.Tokens = outcomeMessageTokens(result.Value)
			if run.Tokens == nil {
				input := planCount(result.Value, "input_tokens")
				output := planCount(result.Value, "output_tokens")
				if input <= math.MaxInt-output && input+output > 0 {
					run.Tokens = new(input + output)
				}
			}
		}
		peak := planCount(event, "peak_rss_bytes")
		if peak > rt.Or(run.PeakRss, 0) {
			run.PeakRss = new(peak)
		}
	}
}

func loopTacticScore(db LoopLearning, trial LoopTrial, strategy int) int64 {
	var score int64
	for _, prior := range db.Trials {
		if prior.Strategy != strategy || prior.Stage != trial.Stage || prior.Focus != trial.Focus || prior.Worker != trial.Worker {
			continue
		}
		if prior.Regressed || prior.Decision == "rollback" {
			score -= 3
		} else if prior.Premature {
			score -= 2
		} else if prior.Completed && len(prior.Unmet) == 0 {
			score++
		}
	}
	return score
}

func loopTrialStart(h *Host, run *LoopRun) LoopTrial {
	trial := LoopTrial{
		RunID:     run.State.RunID,
		Iteration: run.State.Iteration,
		Stage:     run.Gate.Stage,
		Recovered: run.Recovered,
		Research:  LoopInvestigation{Search: "local_only", Action: "investigate", Reading: RhReading{Judgment: "insufficient"}},
	}
	var failed []string
	found := run.Gate.ManifestSummary
	if found == nil {
		found = new(jsonx.Value{})
	}
	for _, row := range rulesRows(*found, "slices") {
		if mcpBool(row, "passed") {
			trial.Before = append(trial.Before, loopTrim(row, "id"))
		} else {
			failed = append(failed, loopTrim(row, "id"))
		}
	}
	shift := run.State.Unchanged
	if !(len(failed) == 0) {
		trial.Focus = failed[shift%len(failed)]
	}
	db := run.Learning
	trial.Workspace = loopWorkspaceState(h, run.Ctx.Root, run.Own)
	trial.Worker = loopWorkerKey(*run)
	offset := shift % 3
	trial.Strategy = db.Incumbent
	if offset != 0 {
		a := (db.Incumbent + 1) % 3
		b := (db.Incumbent + 2) % 3
		preferA := loopTacticScore(db, trial, a) >= loopTacticScore(db, trial, b)
		if offset == 1 == preferA {
			trial.Strategy = a
		} else {
			trial.Strategy = b
		}
		if !(len(db.Trials) == 0) && db.Trials[len(db.Trials)-1].Strategy == trial.Strategy {
			if trial.Strategy == a {
				trial.Strategy = b
			} else {
				trial.Strategy = a
			}
		}
	}
	if shift == 0 && !(len(db.Trials) == 0) {
		last := db.Trials[len(db.Trials)-1]
		if !last.Completed && last.Stage == trial.Stage && rt.Equal(last.Before, trial.Before) && last.Focus == trial.Focus {
			trial.Strategy = (last.Strategy%3 + 1) % 3
		}
	}
	run.Focus = trial.Focus
	run.Strategy = trial.Strategy
	trial.Research = loopInvestigate(h, *run, trial)
	run.Research = rt.Clone(trial.Research)
	return trial
}

func loopWorkerKey(run LoopRun) string {
	args := loopHarnessArgs(run.State, run.Ctx.Goal.Fields)
	return run.State.Identity.Harness + ":" + hex.EncodeToString(rt.SHA256([]byte(args)))
}

func loopLostChecks(before, after []string) bool {
	for _, id := range before {
		if !slices.Contains(after, id) {
			return true
		}
	}
	return false
}

func loopCostRegression(base, candidate *int) bool {
	if base == nil {
		return true
	}
	n := *base
	return candidate == nil || rt.Or(candidate, 0) > n
}

func loopTrialWins(base, candidate LoopTrial) bool {
	if candidate.Regressed || candidate.Premature || !candidate.Completed || !(len(candidate.Unmet) == 0) || loopLostChecks(base.After, candidate.After) {
		return false
	}
	if !candidate.Priced || !base.Priced {
		return false
	}
	if candidate.CostUsd > base.CostUsd || loopCostRegression(base.Tokens, candidate.Tokens) || loopCostRegression(base.PeakRssBytes, candidate.PeakRssBytes) {
		return false
	}
	if candidate.ElapsedMs > base.ElapsedMs && candidate.ElapsedMs-base.ElapsedMs > base.ElapsedMs/4 {
		return false
	}
	return candidate.Completed != base.Completed || len(candidate.After) > len(base.After) || base.Regressed || base.Premature
}

func loopComparableTrial(base, candidate LoopTrial, incumbent int) bool {
	return base.Generation == candidate.Generation && base.Strategy == incumbent && base.RunID == candidate.RunID && base.Iteration < candidate.Iteration && !(candidate.Workspace == "") && candidate.Workspace == base.Workspace && candidate.Worker == base.Worker && base.Stage == candidate.Stage && base.Focus == candidate.Focus && rt.Equal(base.Before, candidate.Before) && base.Recovered == candidate.Recovered && rt.Equal(base.Research.Local, candidate.Research.Local) && rt.Equal(base.Research.PublicSources, candidate.Research.PublicSources) && base.Research.ProbeSource == candidate.Research.ProbeSource && jsonx.Encode(base.Research.Reading.Evidence) == jsonx.Encode(candidate.Research.Reading.Evidence) && base.Research.Action == "independent_probe" == (candidate.Research.Action == "independent_probe")
}

func loopBenchmark(db LoopLearning, incumbent, strategy int, worker string, validation bool) *int {
	var wins rt.Set[string]
	for _, candidate := range db.Trials {
		if candidate.Strategy != strategy || candidate.Worker != worker || !validation && candidate.Generation != db.Generation {
			continue
		}
		if candidate.Regressed || candidate.Premature {
			return nil
		}
		for _, base := range db.Trials {
			if !loopComparableTrial(base, candidate, incumbent) {
				continue
			}
			if !loopTrialWins(base, candidate) {
				return nil
			}
			wins.Insert(candidate.RunID)
		}
	}
	return new(wins.Len())
}

func loopEvolve(db *LoopLearning, trial *LoopTrial, validation LoopLearning) {
	trial.Generation = db.Generation
	if len(db.Trials) == 128 {
		db.Trials = rt.Clone(db.Trials[1:128])
	}
	db.Trials = append(db.Trials, rt.Clone(*trial))
	if trial.Strategy == db.Incumbent {
		matched := false
		if db.Parent != nil {
			parent := *db.Parent
			if true && (trial.Regressed || trial.Premature) {
				matched = true
				db.Incumbent = parent
				db.Parent = nil
				db.Generation++
				trial.Decision = "rollback"
			}
		}
		if !matched {
			trial.Decision = "baseline"
		}
	} else {
		trial.Decision = "insufficient_evidence"
		wins := loopBenchmark(*db, db.Incumbent, trial.Strategy, trial.Worker, false)
		if wins == nil {
			trial.Decision = "reject"
		}
		if rt.Or(wins, 0) >= 2 && trial.Completed && !(len(validation.Trials) == 0) && validation.Contract != db.Contract {
			trial.ValidationContract = validation.Contract
			score := loopBenchmark(validation, db.Incumbent, trial.Strategy, trial.Worker, true)
			if score == nil {
				trial.Decision = "reject"
			}
			trial.ValidationWins = rt.Or(score, 0)
		}
		if trial.ValidationWins > 0 {
			db.Parent = new(db.Incumbent)
			db.Incumbent = trial.Strategy
			db.Generation++
			trial.Decision = "promote"
		}
	}
	db.Trials[len(db.Trials)-1] = rt.Clone(*trial)
}

func loopRecordTrial(h *Host, run *LoopRun, trial *LoopTrial, started int, spent float64, exit *int32) (bool, error) {
	trial.Result = run.Gate.Stage
	trial.WorkerExit = exit
	trial.Tokens = run.Tokens
	trial.PeakRssBytes = run.PeakRss
	trial.ElapsedMs = (h.Clock.Now() - started) / 1000000
	trial.CostUsd = run.State.SpentUsd - spent
	trial.Priced = run.InvocationCost.Unpriced == 0 && trial.Worker == loopWorkerKey(*run)
	trial.Completed = rt.Equal(run.Gate.ExitCode, new(int32(0))) && run.Gate.Stage == "passed"
	trial.Premature = rt.Equal(exit, new(int32(0))) && !trial.Completed
	found := run.Gate.ManifestSummary
	if found == nil {
		found = new(jsonx.Value{})
	}
	for _, row := range rulesRows(*found, "slices") {
		if mcpBool(row, "passed") {
			trial.After = append(trial.After, loopTrim(row, "id"))
		}
	}
	found2 := run.Ctx.ManifestData
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	for _, row2 := range rulesRows(*found2, "inventory") {
		status := loopTrim(row2, "status")
		var link string
		if status == "blocked" {
			link = "resolve_by_slice"
		} else {
			link = "slice"
		}
		if status == "pending" || (status == "blocked" || status == "included") && !slices.Contains(trial.After, loopTrim(row2, link)) {
			trial.Unmet = append(trial.Unmet, loopTrim(row2, "id"))
		}
	}
	trial.Regressed = loopLostChecks(trial.Before, trial.After) || rt.Equal(run.Gate.ExitCode, new(int32(4)))
	trial.Research.Outcome = loopResearchOutcome(*trial)
	progress := !trial.Regressed && (trial.Completed || len(trial.After) > len(trial.Before))
	loopEvolve(&run.Learning, trial, run.Validation)
	if err := boardAtomic(h, run.Ctx.LogDir, "replay.json", jsonx.Encode(run.Learning)); err != nil {
		return false, err
	}
	return progress, nil
}
