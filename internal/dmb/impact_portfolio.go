package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func portfolioProfile(settings jsonx.Value) string {
	fields := decisionFields(settings)
	fields.Remove("model")
	fields.Remove("excluded_sha256")
	return reviewScoreDigest(rulesObj(fields))
}

func portfolioBatch(group []ImpactTrial, profile string, seen *rt.Set[string]) error {
	if portfolioProfile(group[0].Settings) != profile {
		return UsageError{Message: "history requires the same runtime, caps and skill variants"}
	}
	for _, key := range ompKeys(group[0].Frozen.Cases) {
		v, err := impactTask(group[0].Frozen, key)
		if err != nil {
			return err
		}
		id, prompt, oracle, err := impactCaseIdentity(v)
		if err != nil {
			return err
		}
		if !seen.Insert("id:"+id) || !seen.Insert("prompt:"+prompt) || !seen.Insert("oracle:"+oracle) {
			return UsageError{Message: "historical task reused across cycles or campaigns"}
		}
	}
	return nil
}

func portfolioRank(result CampaignResult, lane, profile string) ([]jsonx.Value, error) {
	var seen rt.Set[string]
	var outcomes rt.Map[string, []jsonx.Value]
	for _, group := range result.Groups {
		if err := portfolioBatch(group, profile, &seen); err != nil {
			return nil, err
		}
		for _, trial := range group {
			rows, clean, err := strategyRows(trial, lane, result.Selected)
			if err != nil {
				return nil, err
			}
			if !clean {
				return nil, UsageError{Message: "incomplete historical trial"}
			}
			batch, _ := outcomes.GetClone(trial.Model)
			for _, row := range rows {
				batch = append(batch, row)
			}
			outcomes.Insert(trial.Model, batch)
		}
	}
	var scores []jsonx.Value
	for _, trial := range result.Groups[0] {
		rows, _ := outcomes.GetClone(trial.Model)
		if _, err := impactCalibration(rows); err != nil {
			return nil, err
		}
		summary, err := isumArm(rows, rt.Map[string, jsonx.Value]{})
		if err != nil {
			return nil, err
		}
		v, err := isumNumber(summary, "pass_rate")
		if err != nil {
			return nil, err
		}
		routable := v > 0.0
		scores = append(scores, tourPut(tourPut(summary, "routable", jsonx.Bool(routable)), "model", cockpitStr(trial.Model)))
	}
	slices.SortStableFunc(scores, func(a jsonx.Value, b jsonx.Value) int { return strategyOrder(a, b) })
	return scores, nil
}

func portfolioSameModels(a, b []ImpactTrial) bool {
	if len(a) != len(b) {
		return false
	}
	var models rt.Set[string]
	for _, trial := range a {
		models.Insert(trial.Model)
	}
	for _, trial2 := range b {
		if !models.Has(trial2.Model) {
			return false
		}
	}
	return true
}

func portfolioSelect(h *Host, root string, name, lane string, allow, history []string) (jsonx.Value, jsonx.Value, error) {
	result, err := campaignResolve(h, root, name)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	var settings jsonx.Value = result.Groups[0][0].Settings
	names := []string{name}
	for _, key := range history {
		if slices.Contains(names, key) {
			return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "duplicate campaign"}
		}
		names = append(names, key)
		prior, err := campaignResolve(h, root, key)
		if err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		if !portfolioSameModels(result.Groups[0], prior.Groups[0]) {
			return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "history requires the same model cohort"}
		}
		for _, group := range prior.Groups {
			result.Groups = append(result.Groups, rt.Clone(group))
		}
		for _, id := range prior.Runs {
			result.Runs = append(result.Runs, id)
		}
	}
	profile := portfolioProfile(settings)
	v, err := portfolioRank(result, lane, profile)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	for _, score := range v {
		model := boardDisplay(score, "model", "")
		if !mcpBool(score, "routable") || !slices.Contains(allow, model) {
			continue
		}
		refs, _ := settings.Get("refs")
		v3 := rt.Tuple2[string, jsonx.Value]{A: "lane", B: cockpitStr(lane)}
		v4 := rt.Tuple2[string, jsonx.Value]{A: "arm", B: cockpitStr(result.Selected)}
		v5 := rt.Tuple2[string, jsonx.Value]{A: "runs", B: outcomeModelList(result.Runs)}
		v6 := rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(model)}
		v7 := rt.Tuple2[string, jsonx.Value]{A: "campaigns", B: outcomeModelList(names)}
		v2, _ := refs.Get(result.Selected)
		v9 := rt.Tuple2[string, jsonx.Value]{A: "ref", B: v2}
		v8, _ := score.Get("pass_rate")
		v11 := rt.Tuple2[string, jsonx.Value]{A: "confidence", B: v8}
		v12 := rt.Tuple2[string, jsonx.Value]{A: "cycles", B: cockpitNum(len(result.Groups))}
		v13 := rt.Tuple2[string, jsonx.Value]{A: "profile", B: cockpitStr(profile)}
		v10, _ := score.Get("assigned")
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v4, v5, v6, v7, v9, v11, v12, v13, rt.Tuple2[string, jsonx.Value]{A: "assigned", B: v10}}), settings, nil
	}
	return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "no authorized model with verified results in this lane"}
}

func portfolioReplay(h *Host, root string, id, name string, allow []string) (jsonx.Value, error) {
	if !impactValidID(id) {
		return jsonx.Value{}, UsageError{Message: "invalid dispatch ID"}
	}
	dir, err := impactEvidenceDirectory(h, root, ".scratch/impact/dispatch/"+id)
	if err != nil {
		return jsonx.Value{}, err
	}
	selected, err := trialObject(h, dir, "selection.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := selected.Get("dry_run")
	if !rt.Equal(v.AsBool(), new(false)) {
		return jsonx.Value{}, UsageError{Message: "dry run is not delivery evidence"}
	}
	outcome, err := trialObject(h, dir, "outcome.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := impactReadArtifact(h, dir, "delivery.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 == nil {
		return jsonx.Value{}, UsageError{Message: "missing delivery.json"}
	}
	raw := *v2
	if boardDisplay(outcome, "selection", "") != reviewScoreDigest(selected) || boardDisplay(outcome, "output", "") != hex.EncodeToString(rt.SHA256(raw)) {
		return jsonx.Value{}, UsageError{Message: "production evidence changed"}
	}
	data, err := rt.Text(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid delivery encoding"}
	}
	result, err := jsonx.Parse(data)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid delivery"}
	}
	v3, err := impactDecisionField(selected, "lane")
	if err != nil {
		return jsonx.Value{}, err
	}
	proposal, _, err := portfolioSelect(h, root, name, v3, allow, []string{})
	if err != nil {
		return jsonx.Value{}, err
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "delivered", B: selected}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "proposal", B: proposal}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "result", B: result}
	v4, _ := outcome.Get("exit")
	v8, err := impactShadow(cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v6, v7, rt.Tuple2[string, jsonx.Value]{A: "exit_code", B: v4}}))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v8, nil
}

func strategyShadow(h *Host, root string, args []string) (jsonx.Value, error) {
	id := ""
	name := ""
	var allow []string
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
		case "--dispatch":
			id = value
		case "--campaign":
			name = value
		case "--allow-model":
			allow = append(allow, value)
		default:
			return jsonx.Value{}, UsageError{Message: "unknown shadow option " + pair[0]}
		}
	}
	if len(allow) == 0 || name == "" || id == "" {
		return jsonx.Value{}, UsageError{Message: "require --dispatch, --campaign and --allow-model"}
	}
	v, err := portfolioReplay(h, root, id, name, allow)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
