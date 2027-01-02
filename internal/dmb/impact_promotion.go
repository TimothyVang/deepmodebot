package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Inclusive upper tail under the null of equally likely wins and losses.
// A campaign contains 30 matched tasks. Ties do not enter the sign test.
func promotionSign(wins, losses int) float64 {
	n := wins + losses
	weight := 1
	tail := 0
	for i := range n + 1 {
		if i >= wins {
			tail += weight
		}
		weight = weight * (n - i) / (i + 1)
	}
	return float64(tail) / float64(int(1)<<n)
}

type PromotionPair struct {
	Baseline  ImpactMeasure
	Candidate ImpactMeasure
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *PromotionPair) SetDefaults() {
	v.Baseline = ImpactMeasure{}
	v.Candidate = ImpactMeasure{}
}

func promotionPairs(trial ImpactTrial, ablation bool) ([]string, rt.Map[string, PromotionPair], bool, error) {
	var order []string
	var pairs rt.Map[string, PromotionPair]
	reliable := true
	for _, row := range trial.Rows {
		if !strategyClean(row, trial.Model) {
			return nil, rt.Map[string, PromotionPair]{}, false, UsageError{Message: "promotion requires independent, clean, completed task pairs"}
		}
		name := boardDisplay(row, "task", "")
		if !pairs.Has(name) {
			order = append(order, name)
		}
		pair, ok := pairs.Get(name)
		if !ok {
			pair = PromotionPair{Baseline: ImpactMeasure{}, Candidate: ImpactMeasure{}}
		}
		if ablation {
			if boardDisplay(row, "status", "") != "passed" {
				reliable = false
			}
			if boardDisplay(row, "arm", "") == "baseline" {
				if err := isumMeasure(&pair.Baseline, row, "tokens"); err != nil {
					return nil, rt.Map[string, PromotionPair]{}, false, err
				}
			} else if err := isumMeasure(&pair.Candidate, row, "tokens"); err != nil {
				return nil, rt.Map[string, PromotionPair]{}, false, err
			}
		}
		pairs.Insert(name, pair)
	}
	if len(order) != 30 || len(trial.Rows) != 180 {
		return nil, rt.Map[string, PromotionPair]{}, false, UsageError{Message: "incomplete paired experiment"}
	}
	return order, pairs, reliable, nil
}

func promotionSaving(pair PromotionPair) (float64, error) {
	before := pair.Baseline
	after := pair.Candidate
	if before.Count != 3 || after.Count != 3 || before.Integer == 0 || after.Integer == 0 {
		return 0, UsageError{Message: "skill ablation requires complete token evidence"}
	}
	return 1.0 - float64(after.Integer)/float64(before.Integer), nil
}

func promotionLanes(lanes rt.Map[string, ImpactTotal]) (jsonx.Value, bool, error) {
	var result rt.Map[string, jsonx.Value]
	safe := true
	for _, lane := range []string{"bugfix", "feature", "review", "ui", "workflow"} {
		total, ok := lanes.Get(lane)
		if !ok {
			return jsonx.Value{}, false, UsageError{Message: "missing task lane"}
		}
		delta := impactMean(total, 6)
		if delta < 0.0 {
			safe = false
		}
		result.Insert(lane, outcomeJudgeReal(delta))
	}
	return rulesObj(result), safe, nil
}

func promotionDecision(trial ImpactTrial, ablation bool, alpha float64) (jsonx.Value, error) {
	if !rt.IsFinite(alpha) || alpha <= 0.0 || alpha > 0.05 {
		return jsonx.Value{}, UsageError{Message: "invalid promotion threshold"}
	}
	order, pairs, reliable, err := promotionPairs(trial, ablation)
	if err != nil {
		return jsonx.Value{}, err
	}
	deltas, err := isumPairs(trial.Rows)
	if err != nil {
		return jsonx.Value{}, err
	}
	var lanes rt.Map[string, ImpactTotal]
	quality := ImpactTotal{}
	var worst int64 = 3
	wins := 0
	losses := 0
	var sum float64
	var correction float64
	for i := range len(order) {
		task, err := impactTask(trial.Frozen, order[i])
		if err != nil {
			return jsonx.Value{}, err
		}
		lane := boardDisplay(task, "lane", "")
		subtotal, ok := lanes.Get(lane)
		if !ok {
			subtotal = ImpactTotal{}
		}
		delta := deltas[i]
		impactAccumulate(&subtotal, delta)
		lanes.Insert(lane, subtotal)
		impactAccumulate(&quality, delta)
		if delta < worst {
			worst = delta
		}
		var change float64
		if ablation {
			v, ok2 := pairs.Get(order[i])
			if !ok2 {
				v = PromotionPair{Baseline: ImpactMeasure{}, Candidate: ImpactMeasure{}}
			}
			v2, err := promotionSaving(v)
			if err != nil {
				return jsonx.Value{}, err
			}
			change = v2
		} else {
			change = float64(delta) / 3.0
		}
		if change > 0.0 {
			wins++
		} else if change < 0.0 {
			losses++
		}
		adjusted := change - correction
		next := sum + adjusted
		correction = next - sum - adjusted
		sum = next
	}
	byLane, noRegression, err := promotionLanes(lanes)
	if err != nil {
		return jsonx.Value{}, err
	}
	var safe bool
	if ablation {
		safe = worst >= 0
	} else {
		safe = noRegression
	}
	var effect float64
	if ablation {
		effect = sum / 30.0
	} else {
		effect = impactMean(quality, 30)
	}
	p := promotionSign(wins, losses)
	eligible := safe && reliable && p <= alpha && effect >= 0.05
	v2 := rt.Tuple2[string, jsonx.Value]{A: "eligible", B: jsonx.Bool(eligible)}
	var v string
	if ablation {
		v = "relative_token_saving"
	} else {
		v = "pass_rate_gain"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "metric", B: cockpitStr(v)}, rt.Tuple2[string, jsonx.Value]{A: "effect", B: outcomeJudgeReal(effect)}, rt.Tuple2[string, jsonx.Value]{A: "one_sided_sign_p", B: outcomeJudgeReal(p)}, rt.Tuple2[string, jsonx.Value]{A: "alpha", B: outcomeJudgeReal(alpha)}, rt.Tuple2[string, jsonx.Value]{A: "quality_by_lane", B: byLane}, rt.Tuple2[string, jsonx.Value]{A: "worst_task_delta", B: outcomeJudgeReal(float64(worst) / 3.0)}}), nil
}

func campaignEvaluate(trials []ImpactTrial, alpha float64) (jsonx.Value, error) {
	if _, err := strategyLeaderboard(trials, "all", "baseline"); err != nil {
		return jsonx.Value{}, err
	}
	var models rt.Map[string, jsonx.Value]
	selected := "candidate"
	for _, trial := range trials {
		var settings jsonx.Value = trial.Settings
		ablation := boardDisplay(settings, "retire_skill", "") != "" || boardDisplay(settings, "compress_skill", "") != ""
		refs, _ := settings.Get("refs")
		baseline := boardDisplay(refs, "baseline", "")
		candidate := boardDisplay(refs, "candidate", "")
		if baseline == "" || candidate == "" || ablation != (candidate == baseline) {
			return jsonx.Value{}, UsageError{Message: "unmatched skill ablation"}
		}
		decision, err := promotionDecision(trial, ablation, alpha/float64(len(trials)))
		if err != nil {
			return jsonx.Value{}, err
		}
		if !mcpBool(decision, "eligible") {
			selected = "baseline"
		}
		models.Insert(trial.Model, decision)
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "selected", B: cockpitStr(selected)}, rt.Tuple2[string, jsonx.Value]{A: "models", B: rulesObj(models)}}), nil
}
