package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func planCount(v jsonx.Value, key string) int {
	n, _ := v.Get(key)
	if evalInteger(n) {
		return rt.Or(n.AsInt(), 0)
	}
	return 0
}

func planContract(contract jsonx.Value) error {
	if !contract.IsObject() {
		return DbError{Message: "contract must be a JSON object"}
	}
	for _, key := range []string{"goal", "constraints"} {
		if rt.Trim(boardDisplay(contract, key, "")) == "" {
			return DbError{Message: "contract requires non-empty '" + key + "' string"}
		}
	}
	budget, ok := contract.Get("budget")
	if !ok {
		return nil
	}
	if !budget.IsObject() {
		return DbError{Message: "contract.budget must be an object"}
	}
	if budget.Lookup("max_iterations") != nil && planCount(budget, "max_iterations") == 0 {
		return DbError{Message: "contract.budget.max_iterations must be a positive integer"}
	}
	cost := rt.Or(visualNumber(budget, "max_cost_usd"), 0.0)
	if budget.Lookup("max_cost_usd") != nil && (cost <= 0.0 || !rt.IsFinite(cost)) {
		return DbError{Message: "contract.budget.max_cost_usd must be a positive number"}
	}
	return nil
}

func planScalar(field, value string) error {
	if strings.Contains(value, "\r") || strings.Contains(value, "\n") {
		return DbError{Message: "frontmatter field '" + field + "' must be single-line (contains CR/LF)"}
	}
	for c := range rt.Chars(value) {
		if c < 32 || c >= 127 && c <= 159 {
			return DbError{Message: "frontmatter field '" + field + "' contains forbidden control character(s)"}
		}
	}
	s := rt.Trim(value)
	if s == "---" || strings.HasPrefix(s, "--- ") || strings.HasSuffix(s, " ---") || strings.Contains(s, " --- ") {
		return DbError{Message: "frontmatter field '" + field + "' must not contain frontmatter delimiter '---'"}
	}
	return nil
}

func planQuantitative(text string) bool {
	low := rt.AsciiLower(text)
	for _, hint := range []string{"latency", "throughput", "p95", "p99", "fps", "memory", "size", "speed", "faster", "slower", "ms", "kb", "mb", "gb", "%", "ratio", "score", "accuracy", "f1", "auc", "rmse", "mae", "coverage", "bundle", "startup", "time", "duration", "cost"} {
		if strings.Contains(low, hint) {
			return true
		}
	}
	return false
}

func planCriteria(criteria []jsonx.Value) (bool, error) {
	if len(criteria) == 0 {
		return false, DbError{Message: "candidate requires a non-empty 'criteria' array"}
	}
	quantitative := false
	for i := range len(criteria) {
		var row jsonx.Value = criteria[i]
		label := "candidate.criteria[" + strconv.Itoa(i) + "]"
		if !row.IsObject() {
			return false, DbError{Message: label + " must be an object"}
		}
		description := rt.Trim(cockpitAlias(row, "description", "text", ""))
		metric := rt.Trim(boardDisplay(row, "metric", ""))
		if description == "" && metric == "" {
			return false, DbError{Message: label + " requires non-empty 'description' or 'metric'"}
		}
		if rt.Trim(boardDisplay(row, "anti_gaming", "")) == "" {
			return false, DbError{Message: label + " requires non-empty 'anti_gaming' explanation"}
		}
		if !planQuantitative(description + " " + metric) {
			continue
		}
		quantitative = true
		for _, key := range []string{"denominator", "workload"} {
			if rt.Trim(boardDisplay(row, key, "")) == "" {
				return false, DbError{Message: "quantitative " + label + " requires non-empty '" + key + "'"}
			}
		}
		if planCount(row, "sample_count") == 0 {
			return false, DbError{Message: "quantitative " + label + " requires sample_count >= 1"}
		}
	}
	return quantitative, nil
}

func planDag(deps rt.Map[string, []string]) error {
	for _, id := range slices.Clone(deps.Keys()) {
		v, _ := deps.GetClone(id)
		for _, dep := range v {
			if deps.Lookup(dep) == nil {
				return DbError{Message: "candidate milestone " + jsonx.Encode(id) + " depends on unknown milestone " + jsonx.Encode(dep)}
			}
		}
	}
	// Exit markers end a branch without recursion, so even a long chain is safe to check.
	var active rt.Set[string]
	var seen rt.Set[string]
	for _, id2 := range slices.Clone(deps.Keys()) {
		stack := []rt.Tuple2[string, bool]{rt.Tuple2[string, bool]{A: id2, B: false}}
		for !(len(stack) == 0) {
			pair, ok := rt.Pop(&stack)
			name, exit := pair.A, pair.B
			if !ok {
				break
			}
			if exit {
				active.Remove(name)
				seen.Insert(name)
				continue
			}
			if seen.Has(name) {
				continue
			}
			if active.Has(name) {
				return DbError{Message: "candidate.milestones contains a cycle involving " + jsonx.Encode(name)}
			}
			active.Insert(name)
			stack = append(stack, rt.Tuple2[string, bool]{A: name, B: true})
			after, _ := deps.GetClone(name)
			for i := range len(after) {
				stack = append(stack, rt.Tuple2[string, bool]{A: after[len(after)-1-i], B: false})
			}
		}
	}
	return nil
}

func planDependencies(row jsonx.Value) []string {
	var after []string
	for _, dep := range rulesRows(row, "after") {
		if found := dep.AsString(); found != nil {
			after = append(after, rt.Trim(*found))
		}
	}
	return after
}

func planMilestones(value jsonx.Value, quantitative bool) error {
	if !value.IsList() {
		return DbError{Message: "candidate.milestones must be an array"}
	}
	items := value.Items()
	var deps rt.Map[string, []string]
	var bases rt.Set[string]
	for i := range len(items) {
		var row jsonx.Value = items[i]
		if !row.IsObject() {
			return DbError{Message: "candidate.milestones[" + strconv.Itoa(i) + "] must be an object"}
		}
		id := rt.Trim(boardDisplay(row, "id", ""))
		if id == "" || deps.Lookup(id) != nil {
			return DbError{Message: "candidate.milestones[" + strconv.Itoa(i) + "] requires unique non-empty 'id'"}
		}
		if boardDisplay(row, "kind", "") == "baseline" || strings.Contains(rt.AsciiLower(id), "baseline") {
			bases.Insert(id)
		}
		deps.Insert(id, planDependencies(row))
	}
	if err := planDag(deps); err != nil {
		return err
	}
	if !quantitative || len(items) == 0 {
		return nil
	}
	if bases.Len() == 0 {
		return DbError{Message: "quantitative candidate with milestones requires a baseline milestone"}
	}
	if len(items) <= bases.Len() {
		return nil
	}
	for i := range len(items) {
		id := boardDisplay(items[i], "id", "")
		if bases.Has(id) {
			continue
		}
		v, _ := deps.GetClone(id)
		for _, dep := range v {
			if bases.Has(dep) {
				return nil
			}
		}
	}
	return DbError{Message: "quantitative candidate requires at least one post-baseline milestone depending on a baseline milestone"}
}

func planCandidate(candidate, contract jsonx.Value) error {
	if !candidate.IsObject() {
		return DbError{Message: "candidate must be a JSON object"}
	}
	for _, key := range []string{"goal", "check", "protect"} {
		value := boardDisplay(candidate, key, "")
		if err := planScalar(key, value); err != nil {
			return err
		}
		if rt.Trim(value) == "" {
			return DbError{Message: "candidate requires non-empty '" + key + "' string"}
		}
	}
	for _, key2 := range []string{"fast_check", "manifest", "constraints"} {
		value, _ := candidate.Get(key2)
		if value.IsNull() {
			continue
		}
		found := value.AsString()
		if found == nil {
			return DbError{Message: "candidate." + key2 + " must be a string"}
		}
		raw := *found
		if err := planScalar(key2, raw); err != nil {
			return err
		}
	}
	budget, _ := contract.Get("budget")
	count := planCount(candidate, "max_iterations")
	if candidate.Lookup("max_iterations") != nil && count == 0 {
		return DbError{Message: "candidate.max_iterations must be a positive integer"}
	}
	capValue := planCount(budget, "max_iterations")
	if capValue > 0 && count > capValue {
		return DbError{Message: "candidate.max_iterations (" + strconv.Itoa(count) + ") exceeds contract budget cap (" + strconv.Itoa(capValue) + ")"}
	}
	cost := rt.Or(visualNumber(candidate, "max_cost_usd"), 0.0)
	if candidate.Lookup("max_cost_usd") != nil && (cost <= 0.0 || !rt.IsFinite(cost)) {
		return DbError{Message: "candidate.max_cost_usd must be a positive number"}
	}
	if found := visualNumber(budget, "max_cost_usd"); found != nil && cost > *found {
		return DbError{Message: "candidate.max_cost_usd (" + benchDisplay(cost) + ") exceeds contract budget cap (" + benchDisplay(*found) + ")"}
	}
	quantitative, err := planCriteria(rulesRows(candidate, "criteria"))
	if err != nil {
		return err
	}
	v, v2 := candidate.Get("milestones")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if err := planMilestones(result.Value, quantitative); err != nil {
			return err
		}
	}
	return nil
}

func planConsensus(reviews []jsonx.Value) (jsonx.Value, error) {
	if len(reviews) < 3 {
		return jsonx.Value{}, DbError{Message: "consensus requires at least 3 reviews from distinct lenses"}
	}
	lenses := []string{"feasibility_safety", "intent_fidelity", "measurement_validity"}
	var seen rt.Set[string]
	approve := 0
	revise := 0
	reject := 0
	var requests []jsonx.Value
	var minority []jsonx.Value
	for _, r := range reviews {
		lens := rt.Trim(boardDisplay(r, "lens", ""))
		if !slices.Contains(lenses, lens) {
			return jsonx.Value{}, DbError{Message: "unknown review lens " + jsonx.Encode(lens)}
		}
		if seen.Has(lens) {
			return jsonx.Value{}, DbError{Message: "duplicate review lens " + jsonx.Encode(lens)}
		}
		seen.Insert(lens)
		verdict := rt.Trim(boardDisplay(r, "verdict", ""))
		switch verdict {
		case "approve":
			approve++
		case "revise":
			revise++
		case "reject":
			reject++
		default:
			return jsonx.Value{}, DbError{Message: "invalid review verdict " + jsonx.Encode(verdict) + " for lens " + lens}
		}
		for _, req := range rulesRows(r, "evidence_requests") {
			if req.IsNull() {
				continue
			}
			requests = append(requests, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "lens", B: cockpitStr(lens)}, rt.Tuple2[string, jsonx.Value]{A: "request", B: req}}))
		}
	}
	var outcome string
	if !(len(requests) == 0) {
		outcome = "needs_context"
	} else if approve >= 2 {
		outcome = "approved"
	} else if reject >= 2 {
		outcome = "rejected"
	} else {
		outcome = "revise"
	}
	if outcome == "approved" {
		for _, r2 := range reviews {
			minority = planMinorityView(minority, r2)
		}
	}
	votes := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "approve", B: cockpitNum(approve)}, rt.Tuple2[string, jsonx.Value]{A: "revise", B: cockpitNum(revise)}, rt.Tuple2[string, jsonx.Value]{A: "reject", B: cockpitNum(reject)}})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "outcome", B: cockpitStr(outcome)}, rt.Tuple2[string, jsonx.Value]{A: "votes", B: votes}, rt.Tuple2[string, jsonx.Value]{A: "lenses", B: modelList(lenses)}, rt.Tuple2[string, jsonx.Value]{A: "evidence_requests", B: tourRows(requests)}, rt.Tuple2[string, jsonx.Value]{A: "minority_report", B: tourRows(minority)}}), nil
}

func planMinorityView(minority []jsonx.Value, r2 jsonx.Value) []jsonx.Value {
	if boardDisplay(r2, "verdict", "") == "approve" {
		return minority
	}
	v, _ := r2.Get("lens")
	v3 := rt.Tuple2[string, jsonx.Value]{A: "lens", B: v}
	v2, _ := r2.Get("verdict")
	v6 := rt.Tuple2[string, jsonx.Value]{A: "verdict", B: v2}
	v4, ok3 := r2.Get("rationale")
	if !ok3 {
		v5, ok4 := r2.Get("summary")
		if !ok4 {
			v5 = cockpitStr("")
		}
		v4 = v5
	}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "rationale", B: v4}
	v7, ok5 := r2.Get("issues")
	if !ok5 {
		v7 = tourRows([]jsonx.Value{})
	}
	minority = append(minority, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v6, v8, rt.Tuple2[string, jsonx.Value]{A: "issues", B: v7}}))
	return minority
}

func planGoalHeader(candidate, contract jsonx.Value) ([]string, error) {
	lines := []string{"---", "goal: " + rt.Trim(boardDisplay(candidate, "goal", "")), "check: " + rt.Trim(boardDisplay(candidate, "check", ""))}
	for _, key := range []string{"fast_check", "manifest"} {
		value := rt.Trim(boardDisplay(candidate, key, ""))
		if !(value == "") {
			lines = append(lines, key+": "+value)
		}
	}
	if contract.Lookup("requirements") != nil {
		raw := loopTrim(contract, "requirements")
		if err := planScalar("requirements", raw); err != nil {
			return nil, err
		}
		if _, err := loopRequirementIds(raw, "contract"); err != nil {
			return nil, err
		}
		if loopTrim(candidate, "manifest") == "" {
			return nil, DbError{Message: "contract.requirements requires a candidate manifest"}
		}
		lines = append(lines, "requirements: "+raw)
	}
	lines = append(lines, "protect: "+rt.Trim(boardDisplay(candidate, "protect", "")))
	lines = append(lines, "protect_configs: true")
	lines = append(lines, "forbid_slop: true")
	return lines, nil
}

func planCompile(candidate jsonx.Value, contract, consensus jsonx.Value) (string, error) {
	if err := planContract(contract); err != nil {
		return "", err
	}
	if err := planCandidate(candidate, contract); err != nil {
		return "", err
	}
	constraints := boardDisplay(contract, "constraints", "")
	if err := planScalar("constraints", constraints); err != nil {
		return "", err
	}
	lines, err := planGoalHeader(candidate, contract)
	if err != nil {
		return "", err
	}
	budget, _ := contract.Get("budget")
	count := planCount(candidate, "max_iterations")
	var limit int
	if count > 0 {
		limit = count
	} else {
		limit = planCount(budget, "max_iterations")
	}
	if limit > 0 {
		lines = append(lines, "max_iterations: "+strconv.Itoa(limit))
	}
	found := visualNumber(candidate, "max_cost_usd")
	if found == nil {
		found = new(rt.Or(visualNumber(budget, "max_cost_usd"), 0.0))
	}
	cost := *found
	if cost > 0.0 {
		lines = append(lines, "max_cost_usd: "+benchDisplay(cost))
	}
	lines = append(lines, "constraints: "+rt.Trim(constraints))
	lines = append(lines, "---")
	lines = append(lines, "# Working Plan")
	lines = append(lines, "")
	lines = append(lines, "## Acceptance Criteria")
	criteria := rulesRows(candidate, "criteria")
	for i := range len(criteria) {
		var row jsonx.Value = criteria[i]
		lines = append(lines, strconv.Itoa(i+1)+". "+cockpitAlias(row, "description", "text", "")+" (anti-gaming: "+boardDisplay(row, "anti_gaming", "")+")")
	}
	milestones := rulesRows(candidate, "milestones")
	if !(len(milestones) == 0) {
		lines = append(lines, "")
		lines = append(lines, "## Milestones")
		for _, row := range milestones {
			id := boardDisplay(row, "id", "")
			lines = append(lines, "- **"+id+"**: "+boardDisplay(row, "title", id))
		}
	}
	notes := rulesRows(consensus, "minority_report")
	if !(len(notes) == 0) {
		lines = append(lines, "")
		lines = append(lines, "## Minority Review Notes")
		for _, note := range notes {
			lines = append(lines, "- ["+boardDisplay(note, "lens", "")+" / "+boardDisplay(note, "verdict", "")+"]: "+boardDisplay(note, "rationale", ""))
		}
	}
	lines = append(lines, "")
	rendered := strings.Join(lines, "\n")
	if _, err := loopParseGoalText(rendered, "compiled-goal"); err != nil {
		return "", err
	}
	return rendered, nil
}

func planRead(h *Host, path, label string) (jsonx.Value, error) {
	prefixValue := "failed to read " + label
	raw, err := loopReadText(h, path, prefixValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, DbError{Message: prefixValue + ": " + guardJSONError(raw, bad)}
	}
	return v, nil
}

func planExecute(h *Host, paths rt.Map[string, string], json bool) (byte, string, error) {
	v, _ := paths.Get("--contract")
	contract, err := planRead(h, v, "contract")
	if err != nil {
		return 0, "", err
	}
	if err := planContract(contract); err != nil {
		failure := err.(DbError)
		return 0, "", DbError{Message: "invalid contract: " + failure.Message}
	}
	path, ok2 := paths.Get("--candidate")
	if !ok2 {
		var v2 string
		if json {
			v2 = prettyJSON(`{"contract_valid":true,"ok":true}`) + "\n"
		} else {
			v2 = "contract valid\n"
		}
		return 0, v2, nil
	}
	candidate, err := planRead(h, path, "candidate")
	if err != nil {
		return 0, "", err
	}
	if err := planCandidate(candidate, contract); err != nil {
		failure := err.(DbError)
		return 0, "", DbError{Message: "invalid candidate: " + failure.Message}
	}
	var consensus jsonx.Value = jsonx.Value{}
	v3, v4 := paths.Get("--reviews")
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		reviews, err := planRead(h, result.Value, "reviews")
		if err != nil {
			return 0, "", err
		}
		if !reviews.IsList() {
			return 0, "", DbError{Message: "failed to read reviews: expected a sequence"}
		}
		items := reviews.Items()
		var rows []jsonx.Value
		for i := range len(items) {
			rows = append(rows, items[i])
		}
		v5, err := planConsensus(rows)
		if err != nil {
			failure := err.(DbError)
			return 0, "", DbError{Message: "consensus error: " + failure.Message}
		}
		consensus = v5
		result2 := boardDisplay(consensus, "outcome", "")
		if result2 != "approved" {
			value := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(result2)}, rt.Tuple2[string, jsonx.Value]{A: "consensus", B: consensus}})
			var v6 string
			if json {
				v6 = prettyJSON(simJSON(value)) + "\n"
			} else {
				v6 = "plan outcome: " + result2 + "\n"
			}
			return 1, v6, nil
		}
	}
	markdown, err := planCompile(candidate, contract, consensus)
	if err != nil {
		failure := err.(DbError)
		return 0, "", DbError{Message: "compile error: " + failure.Message}
	}
	v6, v7 := paths.Get("--output")
	if result3 := rt.TryOK(v6, v7, rt.NotFound{}); result3.Err == nil {
		if result4 := rt.Try(rt.ParentPathIn(rt.HostFlavor(), result3.Value)); result4.Err == nil {
			_ = h.Fs.MakeDirAll(result4.Value)
		}
		if err := h.Fs.WriteText(result3.Value, markdown); err != nil {
			failure := err.(sys.IoError)
			return 0, "", DbError{Message: "write output failed: " + gateMapError(failure.Kind)}
		}
	}
	if !json {
		return 0, markdown, nil
	}
	out := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("approved")}, rt.Tuple2[string, jsonx.Value]{A: "consensus", B: consensus}, rt.Tuple2[string, jsonx.Value]{A: "goal_markdown", B: cockpitStr(markdown)}})
	return 0, prettyJSON(simJSON(out)) + "\n", nil
}

func loopPlanCLI(h *Host, args []string) (byte, error) {
	if !(len(args) == 0) && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		if err := h.Stdio.Write([]byte("dmb plan — goal contract validation, 3-lens consensus evaluation, and goal compilation\nUsage: plan --contract <contract.json> --candidate <candidate.json> [--reviews <reviews.json>] [--output <goal.md>] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var paths rt.Map[string, string]
	json := false
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--json":
			json = true
		case "--contract", "--candidate", "--reviews", "--output", "-o":
			if i == len(args) {
				return 2, nil
			}
			var v string
			if flag == "-o" {
				v = "--output"
			} else {
				v = flag
			}
			paths.Insert(v, args[i])
			i++
		default:
			h.Stdio.Eprintln("plan: unknown arg " + jsonx.Encode(flag))
			return 2, nil
		}
	}
	if paths.Lookup("--contract") == nil {
		h.Stdio.Eprintln("plan: --contract is required")
		return 2, nil
	}
	code, out, err := planExecute(h, paths, json)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("plan: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(out)); err != nil {
		return 0, err
	}
	return code, nil
}
