package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func impactTaskFiles(files jsonx.Value) error {
	if !files.IsObject() || len(ompKeys(files)) == 0 {
		return UsageError{Message: "task must supply files"}
	}
	for _, path := range ompKeys(files) {
		for _, part := range rt.Split(path, "/") {
			if part == "" || part[0] >= 128 || !tokenIdent(part[0]) {
				return UsageError{Message: "unsafe task path: " + path}
			}
			for ch := range rt.Chars(part) {
				if !wordChar(ch) && ch != 45 && ch != 46 {
					return UsageError{Message: "unsafe task path: " + path}
				}
			}
		}
		if hookString(files, path) == nil {
			return UsageError{Message: "expected UTF-8 text for " + path}
		}
	}
	return nil
}

func impactCaseIdentity(row jsonx.Value) (string, string, string, error) {
	id := rt.Or(hookString(row, "id"), "")
	if !outcomeSlug(id) || len(id) > 80 {
		return "", "", "", UsageError{Message: "invalid identifier: " + id}
	}
	prompt := rt.Replace(rt.Replace(httpCatalogLower(workerNorm(rt.Or(hookString(row, "prompt"), ""))), "ß", "ss"), "ς", "σ")
	oracle := outcomeTrim(rt.Or(hookString(row, "oracle"), ""))
	if prompt == "" || oracle == "" {
		return "", "", "", UsageError{Message: "empty prompt or oracle"}
	}
	return id, prompt, oracle, nil
}

func impactCases(tasks jsonx.Value, excluded []jsonx.Value) (jsonx.Value, error) {
	rows, err := impactSummaryArray(tasks, "expected an array of impact tasks")
	if err != nil {
		return jsonx.Value{}, err
	}
	lanes := []string{"bugfix", "feature", "review", "ui", "workflow"}
	var counts rt.Map[string, int]
	var cases rt.Map[string, jsonx.Value]
	var prompts rt.Map[string, bool]
	var oracles rt.Map[string, bool]
	var blocked rt.Set[string]
	for _, item := range excluded {
		id, prompt, oracle, err := impactCaseIdentity(item)
		if err != nil {
			return jsonx.Value{}, err
		}
		blocked.Insert(id)
		prompts.Insert(prompt, true)
		oracles.Insert(oracle, true)
	}
	for _, row := range rows {
		lane := boardDisplay(row, "lane", "")
		v, _ := counts.Get(lane)
		counts.Insert(lane, v+1)
		v2, _ := row.Get("files")
		if err := impactTaskFiles(v2); err != nil {
			return jsonx.Value{}, err
		}
		v3, _ := row.Get("reference")
		if err := impactTaskFiles(v3); err != nil {
			return jsonx.Value{}, err
		}
		id, prompt, oracle, err := impactCaseIdentity(row)
		if err != nil {
			return jsonx.Value{}, err
		}
		if blocked.Has(id) || cases.Has(id) || prompts.Has(prompt) || oracles.Has(oracle) {
			return jsonx.Value{}, UsageError{Message: "duplicate or development overlap: " + id}
		}
		prompts.Insert(prompt, true)
		oracles.Insert(oracle, true)
		cases.Insert(id, cockpitStr(impactCanonical(row, false, false)))
	}
	for _, lane := range lanes {
		ok2 := len(rows) != 30
		if !ok2 {
			v, _ := counts.Get(lane)
			ok2 = v != 6
		}
		if ok2 {
			return jsonx.Value{}, UsageError{Message: "require six tasks in each of the five lanes"}
		}
	}
	return rulesObj(cases), nil
}

var impactFields []string = []string{"active_seconds", "review_seconds", "rework_seconds", "correction_turns", "interventions"}

func impactOptions(args []string) (rt.Map[string, string], error) {
	var options rt.Map[string, string]
	var allowed []string
	if args[0] == "inspect" || args[0] == "preview" {
		allowed = []string{"--ref", "--skill"}
	} else {
		allowed = []string{"--id"}
	}
	if args[0] == "effort" {
		allowed = append(allowed, "--attempt")
		for _, key := range impactFields {
			allowed = append(allowed, "--"+rt.Replace(key, "_", "-"))
		}
	}
	i := 1
	for i < len(args) {
		arg := args[i]
		end, ok := rt.Find(arg, "=")
		if !ok {
			end = len(arg)
		}
		flag := arg[:end]
		if !slices.Contains(allowed, flag) {
			return rt.Map[string, string]{}, UsageError{Message: "unrecognized argument: " + arg}
		}
		i++
		if end < len(arg) {
			options.Insert(flag, arg[end+1:len(arg)])
			continue
		}
		if i == len(args) || strings.HasPrefix(args[i], "--") {
			return rt.Map[string, string]{}, UsageError{Message: "expected value for " + flag}
		}
		options.Insert(flag, args[i])
		i++
	}
	for _, flag := range allowed {
		if (flag != "--skill" || args[0] == "preview") && !options.Has(flag) {
			return rt.Map[string, string]{}, UsageError{Message: "required argument: " + flag}
		}
	}
	return options, nil
}

func impactMeasurements(options rt.Map[string, string]) (jsonx.Value, error) {
	var fields rt.Map[string, jsonx.Value]
	for _, key := range impactFields {
		value, _ := options.Get("--" + rt.Replace(key, "_", "-"))
		if strings.HasSuffix(key, "_seconds") {
			n, err := rt.ParseFloat(value)
			if err != nil {
				n = -1.0
			}
			if !rt.IsFinite(n) || n < 0.0 {
				return jsonx.Value{}, UsageError{Message: "invalid measurement: " + key}
			}
			fields.Insert(key, outcomeJudgeReal(n))
		} else {
			count, err := rt.ParseCount(value)
			if err != nil {
				return jsonx.Value{}, UsageError{Message: "invalid measurement: " + key}
			}
			fields.Insert(key, cockpitNum(count))
		}
	}
	return rulesObj(fields), nil
}

func impactOperator(h *Host, root string, args []string) (jsonx.Value, error) {
	options, err := impactOptions(args)
	if err != nil {
		return jsonx.Value{}, err
	}
	id, _ := options.Get("--id")
	frozen, err := impactFrozen(h, root, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	if args[0] == "report" {
		v, err := isumFrozenReport(h, root, frozen)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	expected := cockpitStr(impactCanonical(frozen.Plan, false, false))
	note, err := impactMeasurements(options)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "run_id", B: cockpitStr(id)}
	v2, _ := options.Get("--attempt")
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr(v2)}, rt.Tuple2[string, jsonx.Value]{A: "expected_plan_json", B: expected}})
	if err := isumWriteEffort(h, root, packet, note); err != nil {
		return jsonx.Value{}, err
	}
	return note, nil
}

func impactOperatorUsage(args []string) string {
	var usage strings.Builder
	usage.WriteString("impact " + args[0] + " --id ID")
	if args[0] == "strategy" && args[1] == "shadow" {
		usage.Reset()
		usage.WriteString("impact strategy shadow --dispatch ID --campaign ID --allow-model MODEL [--allow-model MODEL ...]")
	} else if args[0] == "strategy" {
		usage.Reset()
		usage.WriteString("impact strategy rank --run ID [--run ID ...] --arm baseline|candidate [--lane LANE]")
	}
	if args[0] == "skills" {
		usage.Reset()
		usage.WriteString("impact skills inspect --ref REF [--skill NAME]\nimpact skills preview --ref REF --skill NAME")
	}
	if args[0] == "effort" {
		usage.WriteString(" --attempt ATTEMPT")
		for _, key := range impactFields {
			usage.WriteString(" --" + rt.Replace(key, "_", "-") + " VALUE")
		}
	}
	return usage.String()
}

func impactOperatorRun(h *Host, root, id string, args []string) (int32, string, string, []string) {
	cmd := []string{"dmb", "verify-control", "run", "--root", root, "--id", id, "impact", "--"}
	for _, arg := range args {
		cmd = append(cmd, arg)
	}
	if args[0] == "fuzz" {
		return appCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "contracts" {
		return contractCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "recovery" {
		return impactRecoverCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "scheduler" {
		return schedulerCLI(h, wsReal(h, root), args, cmd)
	}
	if ciIn([]string{"holdout", "campaign"}, args[0]) {
		return campaignCLI(h, wsReal(h, root), args, cmd)
	}
	if ciIn([]string{"plan", "preflight", "run"}, args[0]) {
		return impactControlsCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "strategy" && args[1] == "dispatch" {
		return impactDispatchCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "failures" {
		return failureCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "transfer" {
		return transferCLI(h, wsReal(h, root), args, cmd)
	}
	if args[0] == "dashboard" {
		return impactDashboardRun(h, wsReal(h, root), args, cmd)
	}
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		usage := impactOperatorUsage(args)
		return 0, usage + "\n", "", cmd
	}
	result, err := func() (jsonx.Value, error) {
		subject := args[0]
		switch subject {
		case "skills":
			v, err := impactInspect(h, wsReal(h, root), args)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v, nil
		case "strategy":
			if args[1] == "shadow" {
				v2, err := strategyShadow(h, wsReal(h, root), args)
				if err != nil {
					return jsonx.Value{}, err
				}
				return v2, nil
			}
			v3, err := strategyRank(h, wsReal(h, root), args)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v3, nil
		default:
			v2, err := impactOperator(h, wsReal(h, root), args)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v2, nil
		}
	}()
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact " + args[0] + ": " + failure.Message + "\n", cmd
	}
	var status int32
	v, _ := result.Get("complete")
	if rt.Equal(v.AsBool(), new(false)) {
		status = 1
	} else {
		status = 0
	}
	return status, prettyJSON(result.Encode()) + "\n", "", cmd
}
