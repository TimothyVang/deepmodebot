package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ImpactTrial struct {
	Frozen   ImpactFrozen
	Settings jsonx.Value
	Model    string
	Cohort   string
	Rows     []jsonx.Value
	Notes    rt.Map[string, jsonx.Value]
	Indexes  rt.Map[string, int]
}

func strategyTrial(h *Host, root, id string) (ImpactTrial, error) {
	frozen, err := impactFrozen(h, root, id)
	if err != nil {
		return ImpactTrial{}, err
	}
	settings, _ := frozen.Plan.Get("settings")
	ok3 := boardDisplay(settings, "mode", "") != "agent"
	if !ok3 {
		v, _ := settings.Get("public_controls")
		ok3 = !rt.Equal(v.AsBool(), new(false))
	}
	if ok3 {
		return ImpactTrial{}, UsageError{Message: "model evidence requires private agent trials"}
	}
	model := boardDisplay(settings, "model", "")
	shared := decisionFields(settings)
	shared.Remove("model")
	cohort := reviewScoreDigest(tourPut(frozen.Plan, "settings", rulesObj(shared)))
	rows, notes, err := impactTrialRows(h, root, frozen)
	if err != nil {
		return ImpactTrial{}, err
	}
	indexes, err := isumIndexes(frozen.Plan, rows, frozen.Digest)
	if err != nil {
		return ImpactTrial{}, err
	}
	return ImpactTrial{Frozen: frozen, Settings: settings, Model: model, Cohort: cohort, Rows: rows, Notes: notes, Indexes: indexes}, nil
}

func strategyClean(row jsonx.Value, model string) bool {
	ok2 := ciIn([]string{"passed", "failed"}, boardDisplay(row, "status", ""))
	if ok2 {
		v, _ := row.Get("models")
		ok2 = rt.Equal(v, outcomeModelList([]string{model}))
	}
	ok4 := ok2
	if ok4 {
		v2, _ := row.Get("exit")
		ok4 = rt.Equal(v2.AsInt64(), new(int64(0)))
	}
	ok6 := ok4
	if ok6 {
		v3, _ := row.Get("contaminated")
		ok6 = rt.Equal(v3.AsBool(), new(false))
	}
	return ok6
}

func strategyRows(trial ImpactTrial, lane, arm string) ([]jsonx.Value, bool, error) {
	var selected []jsonx.Value
	clean := true
	for _, job := range rulesRows(trial.Frozen.Plan, "assignments") {
		if boardDisplay(job, "arm", "") != arm {
			continue
		}
		if lane != "all" {
			task, err := impactTask(trial.Frozen, boardDisplay(job, "task", ""))
			if err != nil {
				return nil, false, err
			}
			if boardDisplay(task, "lane", "") != lane {
				continue
			}
		}
		id, err := isumID(job)
		if err != nil {
			return nil, false, err
		}
		var row jsonx.Value
		v, v2 := trial.Indexes.Get(id)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			row = trial.Rows[result.Value]
		} else {
			row = tourPut(job, "status", cockpitStr("missing"))
		}
		if !strategyClean(row, trial.Model) {
			clean = false
		}
		selected = append(selected, row)
	}
	return selected, clean, nil
}

func strategySummary(trial ImpactTrial, lane, arm string) (jsonx.Value, error) {
	selected, clean, err := strategyRows(trial, lane, arm)
	if err != nil {
		return jsonx.Value{}, err
	}
	summary, err := isumArm(selected, trial.Notes)
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := clean
	if ok {
		v, err := isumNumber(summary, "pass_rate")
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = v > 0.0
	}
	routable := ok
	return tourPut(tourPut(summary, "routable", jsonx.Bool(routable)), "model", cockpitStr(trial.Model)), nil
}

func strategyOrder(a, b jsonx.Value) int {
	if mcpBool(a, "routable") != mcpBool(b, "routable") {
		if mcpBool(a, "routable") {
			return -1
		}
		return 1
	}
	for _, key := range []string{"all_three", "pass_rate", "tokens_per_verified"} {
		v, _ := a.Get(key)
		x := rt.Or(v.AsFloat(), 0.0)
		v2, _ := b.Get(key)
		y := rt.Or(v2.AsFloat(), 0.0)
		if x == y {
			continue
		}
		if key == "tokens_per_verified" {
			if x != 0.0 && (y == 0.0 || x < y) {
				return -1
			}
			return 1
		}
		if x > y {
			return -1
		}
		return 1
	}
	if boardDisplay(a, "model", "") == boardDisplay(b, "model", "") {
		return 0
	}
	if boardDisplay(a, "model", "") < boardDisplay(b, "model", "") {
		return -1
	}
	return 1
}

func strategyLeaderboard(trials []ImpactTrial, lane, arm string) (jsonx.Value, error) {
	if len(trials) == 0 {
		return jsonx.Value{}, UsageError{Message: "no models tested"}
	}
	var seen rt.Set[string]
	var ranks []jsonx.Value
	for _, trial := range trials {
		if trial.Cohort != trials[0].Cohort || !seen.Insert(trial.Model) {
			return jsonx.Value{}, UsageError{Message: "models require distinct identities and the same paired workload and runtime"}
		}
		v, err := strategySummary(trial, lane, arm)
		if err != nil {
			return jsonx.Value{}, err
		}
		ranks = append(ranks, v)
	}
	slices.SortStableFunc(ranks, func(a jsonx.Value, b jsonx.Value) int { return strategyOrder(a, b) })
	return tourRows(ranks), nil
}

func strategyRank(h *Host, root string, args []string) (jsonx.Value, error) {
	var runs []string
	arm := ""
	lane := "all"
	i := 2
	for i < len(args) {
		pair := rt.SplitN(args[i], "=", 2)
		i++
		var value string
		if len(pair) == 2 {
			value = pair[1]
		} else {
			if i == len(args) || strings.HasPrefix(args[i], "--") {
				return jsonx.Value{}, UsageError{Message: "missing value for " + pair[0]}
			}
			i++
			value = args[i-1]
		}
		subject := pair[0]
		switch subject {
		case "--run":
			runs = append(runs, value)
		case "--arm":
			arm = value
		case "--lane":
			lane = value
		default:
			return jsonx.Value{}, UsageError{Message: "unknown rank option " + pair[0]}
		}
	}
	if !ciIn([]string{"baseline", "candidate"}, arm) {
		return jsonx.Value{}, UsageError{Message: "require --arm baseline or candidate"}
	}
	if !ciIn([]string{"all", "bugfix", "feature", "review", "ui", "workflow"}, lane) {
		return jsonx.Value{}, UsageError{Message: "unknown task lane"}
	}
	if len(runs) == 0 {
		return jsonx.Value{}, UsageError{Message: "require --run"}
	}
	var trials []ImpactTrial
	for _, id := range runs {
		v, err := strategyTrial(h, root, id)
		if err != nil {
			return jsonx.Value{}, err
		}
		trials = append(trials, v)
	}
	v, err := strategyLeaderboard(trials, lane, arm)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
