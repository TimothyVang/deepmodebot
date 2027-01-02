package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillNonwaivable(q jsonx.Value) bool {
	if boardDisplay(q, "severity", "") != "critical" {
		return false
	}
	triggers := []string{"toy-shortcuts", "reward-hacks", "proof-touched", "ui-touched"}
	return slices.Contains(triggers, boardDisplay(q, "trigger", "")) || slices.Contains(triggers, boardDisplay(q, "id", ""))
}

func grillLineLimit(h *Host, path string) int {
	data, err := h.Fs.Read(path)
	if err != nil {
		return 1
	}
	if len(data) == 0 {
		return 1
	}
	n := 0
	for i := range len(data) {
		if i < 8192 && data[i] == 0 {
			return 1
		}
		if data[i] == 10 {
			n++
		}
	}
	if data[len(data)-1] != 10 {
		n++
	}
	return n
}

func grillValidReceipt(h *Host, raw string, root *string) bool {
	text := rt.Trim(raw)
	if len(text) < 4 {
		return false
	}
	if findRule(compileRule(`(?i)^cmd:\s*\S+.*(?:\bexit\s+0\b|\bok\b|\bpass(?:ed)?\b)`), text, 0) != nil {
		return true
	}
	if findRule(compileRule("(?i)^https?://\\S+$"), text, 0) != nil {
		return true
	}
	pattern := compileRule(`([A-Za-z0-9_./\\-]+?\.[A-Za-z0-9]{1,10})(?::(\d+))?`)
	at := 0
	for {
		found := findRule(pattern, text, at)
		if found == nil {
			break
		}
		at = found.End
		token := found.Groups[1]
		low := rt.AsciiLower(token)
		if low == "e.g" || low == "i.e" || low == "etc.py" {
			continue
		}
		line := found.Groups[2]
		number, _ := rt.ParseCount(line)
		if root != nil {
			target := nativeJoin(*root, token)
			v, _ := inside(h, target, *root)
			if !v || !fileExists(h, target) {
				continue
			}
			if line == "" || number >= 1 && number <= grillLineLimit(h, target) {
				return true
			}
		} else if number >= 1 {
			return true
		}
	}
	return false
}

func grillRead(h *Host, path string) (jsonx.Value, error) {
	raw, err := dagRead(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, DbError{Message: guardJSONError(raw, bad)}
	}
	return v, nil
}

func grillScratch(h *Host, root string) (string, error) {
	scratch, err := proofContained(h, nativeJoin(root, ".scratch"), root)
	if err != nil {
		return "", err
	}
	ignore, err := proofContained(h, nativeJoin(scratch, ".gitignore"), root)
	if err != nil {
		return "", err
	}
	v, _ := h.Fs.Exists(ignore)
	if !v {
		if err := proofWrite(h, ignore, root, "*\n!.gitignore\n"); err != nil {
			return "", err
		}
	}
	return scratch, nil
}

func grillLoad(h *Host, gdir string) (string, string, jsonx.Value, error) {
	path := nativeJoin(gdir, "grill.json")
	if !fileExists(h, path) {
		return "", "", jsonx.Value{}, DbError{Message: "missing grill.json in " + gdir}
	}
	data, err := grillRead(h, path)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	v, _ := data.Get("root")
	found := v.AsString()
	if found == nil {
		return "", "", jsonx.Value{}, DbError{Message: "missing root in grill.json"}
	}
	raw := *found
	root, err := proofRoot(h, raw)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	if _, err := proofContained(h, path, root); err != nil {
		return "", "", jsonx.Value{}, err
	}
	return root, path, data, nil
}

// Only completed plan questions can survive a refresh. A seed also depends on its prompt.
func grillRestore(old jsonx.Value, questions *[]jsonx.Value) {
	var answered rt.Map[string, jsonx.Value]
	for _, q := range rulesRows(old, "questions") {
		answered = grillRestoreCategory(answered, q)
	}
	for i := range len(*questions) {
		var q2 jsonx.Value = (*questions)[i]
		prev, ok := answered.Get(boardDisplay(q2, "id", ""))
		if !ok {
			continue
		}
		if boardDisplay(q2, "trigger", "") == "prompt-seed" && boardDisplay(q2, "prompt", "") != boardDisplay(prev, "prompt", "") {
			continue
		}
		updated := decisionFields(q2)
		for _, key := range []string{"status", "answer", "receipt"} {
			v, _ := prev.Get(key)
			updated.Insert(key, v)
		}
		(*questions)[i] = rulesObj(updated)
	}
}

func grillRestoreCategory(answered rt.Map[string, jsonx.Value], q jsonx.Value) rt.Map[string, jsonx.Value] {
	category := boardDisplay(q, "category", "")
	trigger := boardDisplay(q, "trigger", "")
	if category != "plan" && category != "hardcore" {
		return answered
	}
	if trigger != "always-plan" && trigger != "prompt-seed" {
		return answered
	}
	if boardDisplay(q, "status", "") == "open" {
		return answered
	}
	var valid bool
	found := false
	for _, key := range []string{"id", "severity", "prompt", "answer", "receipt", "status"} {
		v, _ := q.Get(key)
		if v.AsString() != nil {
			continue
		}
		valid = false
		found = true
		break

	}
	if !found {
		valid = true
	}
	if valid {
		answered.Insert(boardDisplay(q, "id", ""), q)
	}
	return answered
}

func grillInit(h *Host, root string, slug, phase string, base *string, staged bool, explicit *[]string, force, refresh bool, prompt string) (jsonx.Value, error) {
	if !gapSlug(slug) {
		return jsonx.Value{}, DbError{Message: "invalid slug " + simDebug(slug) + ": use lowercase kebab-case"}
	}
	if base != nil {
		if err := grillValidateBase(*base); err != nil {
			return jsonx.Value{}, err
		}
	}
	var norm string
	switch phase {
	case "post":
		norm = "checks"
	case "plan", "checks", "both":
		norm = phase
	default:
		return jsonx.Value{}, DbError{Message: "invalid phase " + simDebug(phase) + ": use plan, checks, post, or both"}
	}
	safe, err := proofRoot(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := grillScratch(h, safe)
	if err != nil {
		return jsonx.Value{}, err
	}
	dir, err := proofContained(h, nativeJoin(v, "self-grill/"+slug), safe)
	if err != nil {
		return jsonx.Value{}, err
	}
	path, err := proofContained(h, nativeJoin(dir, "grill.json"), safe)
	if err != nil {
		return jsonx.Value{}, err
	}
	text := rt.Trim(prompt)
	var old jsonx.Value = jsonx.Value{}
	v2, _ := h.Fs.Exists(path)
	if v2 {
		if refresh {
			v3, err := grillRead(h, path)
			if err != nil {
				return jsonx.Value{}, err
			}
			old = v3
			if text == "" {
				text = boardDisplay(old, "prompt", "")
			}
		} else if !force {
			return jsonx.Value{}, DbError{Message: "self-grill session already exists at " + dir + "; pass --refresh or --force"}
		}
	}
	report, err := grillReport(h, safe, base, staged, explicit)
	if err != nil {
		return jsonx.Value{}, err
	}
	questions := grillQuestions(norm, report)
	if norm == "plan" || norm == "both" {
		grillSeed(text, &questions)
	}
	if refresh {
		grillRestore(old, &questions)
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("slug", cockpitStr(slug))
	fields.Insert("phase", cockpitStr(norm))
	fields.Insert("prompt", cockpitStr(text))
	fields.Insert("root", cockpitStr(safe))
	fields.Insert("staged", jsonx.Bool(staged))
	for _, key := range []string{"head_sha", "tree_digest", "base", "measured_size", "file_count", "total_lines", "sensitive_paths", "toy_shortcuts", "reward_hacks", "recommend_cross_family_skeptic"} {
		v3, _ := report.Get(key)
		fields.Insert(key, v3)
	}
	v3, err := jsonx.Parse(jsonx.Encode(questions))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("questions", v3)
	if err := proofWrite(h, path, safe, prettyJSON(jsonx.Encode(fields))+"\n"); err != nil {
		return jsonx.Value{}, err
	}
	fields.Insert("dir", cockpitStr(dir))
	fields.Insert("state", cockpitStr(path))
	return rulesObj(fields), nil
}

func grillAnswer(h *Host, gdir string, qid, status string, response rt.Tuple2[string, string]) (jsonx.Value, error) {
	answer, receipt := response.A, response.B
	statuses := []string{"proven", "na", "failed", "blocked"}
	if !slices.Contains(statuses, status) {
		return jsonx.Value{}, DbError{Message: "invalid status " + simDebug(status)}
	}
	root, path, data, err := grillLoad(h, gdir)
	if err != nil {
		return jsonx.Value{}, err
	}
	text := rt.Trim(answer)
	evidence := rt.Trim(receipt)
	if text == "" {
		return jsonx.Value{}, DbError{Message: "--answer cannot be empty"}
	}
	if status == "proven" && !grillValidReceipt(h, evidence, new(root)) {
		return jsonx.Value{}, DbError{Message: "status 'proven' requires a verified --receipt (existing repo file:line, 'cmd:<cmd> -> exit 0', or URL)"}
	}
	if status == "na" && len(text) < 8 {
		return jsonx.Value{}, DbError{Message: "status 'na' requires a concrete reason in --answer"}
	}
	questions := rulesRows(data, "questions")
	for i := range len(questions) {
		var q jsonx.Value = questions[i]
		v, _ := q.Get("id")
		if !rt.Equal(v.AsString(), new(qid)) {
			continue
		}
		if status == "na" && grillNonwaivable(q) {
			trigger := simDebug(boardDisplay(q, "trigger", ""))
			return jsonx.Value{}, DbError{Message: "status 'na' is disallowed for deterministically triggered critical finding " + simDebug(qid) + " (trigger=" + trigger + "); resolve and prove it with a verified --receipt"}
		}
		fields := decisionFields(q)
		fields.Insert("status", cockpitStr(status))
		fields.Insert("answer", cockpitStr(text))
		fields.Insert("receipt", cockpitStr(evidence))
		questions[i] = rulesObj(fields)
		updated := decisionFields(data)
		v2, err := jsonx.Parse(jsonx.Encode(questions))
		if err != nil {
			v2 = jsonx.Value{}
		}
		updated.Insert("questions", v2)
		if err := proofWrite(h, path, root, prettyJSON(jsonx.Encode(updated))+"\n"); err != nil {
			return jsonx.Value{}, err
		}
		return questions[i], nil
	}
	return jsonx.Value{}, DbError{Message: "unknown question id " + simDebug(qid)}
}

func grillOpenQuestions(h *Host, questions []jsonx.Value, root *string, blocked *[]string, failed, critical *[]string, missing, advisory *[]string) {
	for _, q := range questions {
		id := boardDisplay(q, "id", "")
		status := boardDisplay(q, "status", "open")
		severity := boardDisplay(q, "severity", "advisory")
		if status == "blocked" {
			*blocked = append(*blocked, id)
		}
		if status == "failed" {
			*failed = append(*failed, id)
		}
		if severity == "critical" && status != "proven" && (status != "na" || grillNonwaivable(q)) {
			*critical = append(*critical, id)
		}
		if status == "proven" && !grillValidReceipt(h, boardDisplay(q, "receipt", ""), root) {
			*missing = append(*missing, id)
		}
		if severity != "critical" && status == "open" {
			*advisory = append(*advisory, id)
		}
	}
}

func grillVerdict(h *Host, data jsonx.Value, root *string, allowStale bool) (jsonx.Value, error) {
	questions := rulesRows(data, "questions")
	var blocked []string
	var failed []string
	var critical []string
	var missing []string
	var advisory []string
	grillOpenQuestions(h, questions, root, &blocked, &failed, &critical, &missing, &advisory)
	recorded := boardDisplay(data, "tree_digest", "")
	phase := boardDisplay(data, "phase", "checks")
	live := recorded
	if root != nil && !(recorded == "") && (phase == "checks" || phase == "both") && !allowStale {
		v, err := grillDigest(h, *root)
		if err != nil {
			return jsonx.Value{}, err
		}
		live = v
	}
	stale := live != recorded
	var verdict string
	if !(len(blocked) == 0) {
		verdict = "BLOCKED"
	} else if !(len(failed) == 0) || !(len(critical) == 0) || !(len(missing) == 0) || stale {
		verdict = "NEEDS_WORK"
	} else {
		verdict = "PASS"
	}
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"slug", "head_sha", "measured_size"} {
		v, _ := data.Get(key)
		fields.Insert(key, v)
	}
	fields.Insert("verdict", cockpitStr(verdict))
	fields.Insert("phase", cockpitStr(phase))
	fields.Insert("tree_digest", cockpitStr(recorded))
	var v string
	if live == "" {
		v = recorded
	} else {
		v = live
	}
	fields.Insert("live_tree_digest", cockpitStr(v))
	fields.Insert("stale_tree", jsonx.Bool(stale))
	fields.Insert("total_questions", cockpitNum(len(questions)))
	fields.Insert("open_critical", modelList(critical))
	fields.Insert("failed", modelList(failed))
	fields.Insert("blocked", modelList(blocked))
	fields.Insert("missing_receipts", modelList(missing))
	fields.Insert("open_advisory", modelList(advisory))
	fields.Insert("recommend_cross_family_skeptic", jsonx.Bool(mcpBool(data, "recommend_cross_family_skeptic")))
	return rulesObj(fields), nil
}

func grillSieve(h *Host, root string, candidates []jsonx.Value) (jsonx.Value, error) {
	safe, err := proofRoot(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	var kept []jsonx.Value
	var dropped []jsonx.Value
	for _, item := range candidates {
		loc := boardDisplay(item, "location", boardDisplay(item, "file", boardDisplay(item, "receipt", "")))
		trigger := rt.Trim(boardDisplay(item, "trigger", boardDisplay(item, "detail", boardDisplay(item, "message", ""))))
		if !(trigger == "") && grillValidReceipt(h, loc, new(safe)) {
			kept = append(kept, item)
		} else if item.IsObject() {
			fields := decisionFields(item)
			var reason string
			if trigger == "" {
				reason = "missing concrete trigger/detail"
			} else {
				reason = "unverified file:line or receipt"
			}
			fields.Insert("drop_reason", cockpitStr(reason))
			dropped = append(dropped, rulesObj(fields))
		} else {
			dropped = append(dropped, item)
		}
	}
	var out rt.Map[string, jsonx.Value]
	out.Insert("root", cockpitStr(safe))
	out.Insert("input_count", cockpitNum(len(candidates)))
	out.Insert("kept_count", cockpitNum(len(kept)))
	out.Insert("dropped_count", cockpitNum(len(dropped)))
	v, err := jsonx.Parse(jsonx.Encode(kept))
	if err != nil {
		v = jsonx.Value{}
	}
	out.Insert("kept", v)
	v2, err := jsonx.Parse(jsonx.Encode(dropped))
	if err != nil {
		v2 = jsonx.Value{}
	}
	out.Insert("dropped", v2)
	return rulesObj(out), nil
}
