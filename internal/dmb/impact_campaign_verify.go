package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type CampaignResult struct {
	Selected string
	Groups   [][]ImpactTrial
	Runs     []string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CampaignResult) SetDefaults() {
	v.Selected = "candidate"
}

func campaignState(group []string, trials []ImpactTrial, manifest jsonx.Value, alpha float64) (jsonx.Value, error) {
	var pins []string
	models, err := outcomeJudgeStrings(manifest, "models")
	if err != nil {
		return jsonx.Value{}, err
	}
	if len(models) != len(trials) {
		return jsonx.Value{}, UsageError{Message: "incomplete model cohort"}
	}
	for i := range len(models) {
		if trials[i].Model != models[i] {
			return jsonx.Value{}, UsageError{Message: "changed campaign model"}
		}
		pins = append(pins, trials[i].Frozen.Digest)
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "runs", B: outcomeModelList(group)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "plans", B: outcomeModelList(pins)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "alpha", B: outcomeJudgeReal(alpha)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "schedule", B: cockpitStr(reviewScoreDigest(manifest))}
	v, err := campaignEvaluate(trials, alpha)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, rt.Tuple2[string, jsonx.Value]{A: "decision", B: v}}), nil
}

func campaignExecuteGroup(h *Host, root string, group, pins []string, manifest jsonx.Value, alpha float64) (jsonx.Value, error) {
	var trials []ImpactTrial
	for i := range len(group) {
		if pins[i] == "" {
			return jsonx.Value{}, UsageError{Message: "missing campaign plan"}
		}
		status, _, err := impactExecuteControls(h, root, []string{"run", "--id", group[i], "--allow-model-runs"}, pins[i])
		if err != nil {
			return jsonx.Value{}, err
		}
		if status != 0 {
			return jsonx.Value{}, UsageError{Message: "campaign run blocked"}
		}
		trial, err := trialVerify(h, root, group[i])
		if err != nil {
			return jsonx.Value{}, err
		}
		if trial.Frozen.Digest != pins[i] {
			return jsonx.Value{}, UsageError{Message: "changed campaign evidence"}
		}
		trials = append(trials, trial)
	}
	v, err := campaignState(group, trials, manifest, alpha)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func campaignSchedule(name string, manifest jsonx.Value) ([][]string, float64, error) {
	v, _ := manifest.Get("plan_only")
	if !rt.Equal(v.AsBool(), new(false)) {
		return nil, 0, UsageError{Message: "a plan-only campaign is not dispatch authority"}
	}
	cycles, err := isumCount(manifest, "cycles")
	if err != nil {
		return nil, 0, err
	}
	var family int
	if slices.Contains(ompKeys(manifest), "family_size") {
		v2, err := isumCount(manifest, "family_size")
		if err != nil {
			return nil, 0, err
		}
		family = v2
	} else {
		family = 1
	}
	if family < 1 {
		return nil, 0, UsageError{Message: "invalid campaign family"}
	}
	models, err := outcomeJudgeStrings(manifest, "models")
	if err != nil {
		return nil, 0, err
	}
	groups, err := campaignGroups(CampaignConfig{
		Plan:   ImpactPlanOptions{ID: name, Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180},
		Models: models,
		Cycles: cycles,
		Family: 1,
	})
	if err != nil {
		return nil, 0, err
	}
	var runs []jsonx.Value
	for _, group := range groups {
		runs = append(runs, outcomeModelList(group))
	}
	v3 := tourRows(runs)
	v2, _ := manifest.Get("runs")
	if !evalJSONEqual(v3, v2) {
		return nil, 0, UsageError{Message: "campaign changed after scheduling"}
	}
	return groups, 0.05 / (float64(cycles) * float64(family)), nil
}

func campaignResolve(h *Host, root, name string) (CampaignResult, error) {
	if !impactValidID(name) {
		return CampaignResult{}, UsageError{Message: "invalid campaign ID"}
	}
	dir, err := impactEvidenceDirectory(h, root, ".scratch/impact/campaigns/"+name)
	if err != nil {
		return CampaignResult{}, err
	}
	manifest, err := trialObject(h, dir, "schedule.json")
	if err != nil {
		return CampaignResult{}, err
	}
	groups, alpha, err := campaignSchedule(name, manifest)
	if err != nil {
		return CampaignResult{}, err
	}
	result := CampaignResult{Selected: "candidate"}
	for i := range len(groups) {
		state, err := trialObject(h, dir, "cycle-"+strconv.Itoa(i+1)+".json")
		if err != nil {
			return CampaignResult{}, err
		}
		var trials []ImpactTrial
		for _, id := range groups[i] {
			v, err := trialVerify(h, root, id)
			if err != nil {
				return CampaignResult{}, err
			}
			trials = append(trials, v)
			result.Runs = append(result.Runs, id)
		}
		expected, err := campaignState(groups[i], trials, manifest, alpha)
		if err != nil {
			return CampaignResult{}, err
		}
		if !evalJSONEqual(expected, state) {
			return CampaignResult{}, UsageError{Message: "changed campaign evidence"}
		}
		v, _ := state.Get("decision")
		if boardDisplay(v, "selected", "") != "candidate" {
			result.Selected = "baseline"
		}
		result.Groups = append(result.Groups, trials)
	}
	return result, nil
}
