package dmb

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func simDigestList(att jsonx.Value, key string) string {
	var values rt.Set[string]
	for _, item := range rulesRows(att, key) {
		raw := simStr(item)
		var value string
		if key == "files" {
			value = simNorm(raw)
		} else {
			value = rt.Trim(raw)
		}
		if !(value == "") {
			values.Insert(value)
		}
	}
	return strings.Join(slopUnique(values), ",")
}

func simDigestRound(value jsonx.Value) int64 {
	if found := value.AsInt64(); found != nil {
		return *found
	}
	if found2 := value.AsBool(); found2 != nil {
		if *found2 {
			return 1
		}
		return 0
	}
	if found3 := value.AsString(); found3 != nil {
		v, _ := rt.ParseInt(rt.Trim(*found3), int64(math.MaxInt64))
		return v
	}
	if found4 := value.AsFloat(); found4 != nil {
		if *found4 >= 9223372036854775808.0 {
			return 9223372036854775807
		}
		if *found4 <= -9223372036854775808.0 {
			return -9223372036854775807 - 1
		}
		return int64(*found4)
	}
	return 0
}

func simDigest(att jsonx.Value) string {
	v2 := simCause(simText(att, "cause_key"))
	v, _ := att.Get("round")
	payload := []string{"dmb-sim-proposal-v1", v2, "round=" + strconv.FormatInt(simDigestRound(v), 10), "sample=" + rt.Trim(simGet(att, "sample", "")), "domain=" + rt.Trim(simGet(att, "domain", "")), "benchmark=" + rt.Trim(simText(att, "benchmark")), "policy=" + rt.Trim(simGet(att, "policy", "")), "what=" + simWs(simText(att, "what")), "files=" + simDigestList(att, "files"), "predicted=" + simDigestList(att, "predicted")}
	return hex.EncodeToString(rt.SHA256([]byte(strings.Join(payload, "\n"))))
}

func simHashed(cause string) string {
	hash := hex.EncodeToString(rt.SHA256([]byte(simCause(cause))))
	return "P-" + hash[:8]
}

func simProblemNum(pid string) *int {
	if strings.HasPrefix(pid, "P-") && len(pid) == 10 {
		for c := range rt.Chars(pid[2:10]) {
			if !(c >= 48 && c <= 57) && !(c >= 97 && c <= 102) {
				return nil
			}
		}
		return new(0)
	}
	if !strings.HasPrefix(pid, "P") || len(pid) < 2 || strings.HasPrefix(pid, "P0") {
		return nil
	}
	for c := range rt.Chars(pid[1:len(pid)]) {
		if c < 48 || c > 57 {
			return nil
		}
	}
	v, err := rt.ParseCount(pid[1:len(pid)])
	if err != nil {
		return nil
	}
	return new(v)
}

func simWildcard(raw string) bool {
	rel := rt.Trim(simNorm(raw))
	for c := range rt.Chars(rel) {
		if c != 42 && c != 63 && c != 47 && c != 46 {
			return false
		}
	}
	return true
}

func simValidateID(id string) error {
	valid := !(id == "") && len(id) <= 81 && !strings.Contains(id, "..")
	first := true
	for c := range rt.Chars(id) {
		if !(c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122) && (first || c != 46 && c != 95 && c != 45) {
			valid = false
			break
		}
		first = false
	}
	if !valid {
		return UsageError{Message: "invalid proposal id " + simDebug(id)}
	}
	return nil
}

func simSchema(message, fix string, severity RuleSeverity) SlopFinding {
	return simFinding("sim-schema-invalid", severity, simRel, message, fix)
}

func simContains(rows []jsonx.Value, value jsonx.Value) bool {
	for _, row := range rows {
		if sameJSON(row, value) {
			return true
		}
	}
	return false
}

func simAttemptFiles(at string, att jsonx.Value, out *[]SlopFinding) {
	files := rulesRows(att, "files")
	validFiles := !(len(files) == 0)
	wildcard := false
	for _, f := range files {
		path := rt.Or(f.AsString(), "")
		if simNorm(path) == "" {
			validFiles = false
			break
		}
		if simWildcard(path) {
			wildcard = true
		}
	}
	if !validFiles {
		*out = append(*out, simSchema(at+" needs a non-empty `files` list.", "List the harness files the edit changed.", RuleSeverityP1))
	} else if wildcard {
		*out = append(*out, simSchema(at+" uses wildcard-only `files` entry.", "List specific harness files or scoped paths, not `*`, `**`, or `./*`.", RuleSeverityP1))
	}
}

func simAttemptOutcomes(at string, att jsonx.Value, out *[]SlopFinding) {
	for _, key := range []string{"predicted", "fixed", "missed"} {
		v, _ := att.Get(key)
		if !v.IsList() {
			*out = append(*out, simSchema(at+" needs `predicted`, `fixed`, `missed` lists.", "Record predictions before evaluation and both outcome lists after it.", RuleSeverityP1))
			return
		}
	}
	fixed := rulesRows(att, "fixed")
	missed := rulesRows(att, "missed")
	var overlap bool
	found := false
	for _, item := range fixed {
		if simContains(missed, item) {
			overlap = true
			found = true
			break
		}
	}
	if !found {
		overlap = false
	}
	var missing bool
	found2 := false
	for _, item2 := range rulesRows(att, "predicted") {
		if !simContains(fixed, item2) && !simContains(missed, item2) {
			missing = true
			found2 = true
			break
		}
	}
	if !found2 {
		missing = false
	}
	if overlap || missing {
		*out = append(*out, simFinding("sim-prediction-mismatch", RuleSeverityP1, simRel, at+" drops or double-counts a prediction.", "Keep each predicted task in exactly one of `fixed` or `missed`, unresolved ones included."))
	}
}

func simAttempt(pid string, idx int, att jsonx.Value, out *[]SlopFinding) {
	at := pid + " attempt[" + strconv.Itoa(idx) + "]"
	if !att.IsObject() {
		*out = append(*out, simSchema(at+" must be an object.", "Record attempts with `dmb sim record`.", RuleSeverityP0))
		return
	}
	split := simText(att, "split")
	v, _ := att.Get("split")
	if simTruthy(v) && rt.AsciiLower(rt.Trim(split)) != "evolve" {
		*out = append(*out, simFinding("sim-holdout-leakage", RuleSeverityP0, simRel, at+" uses split="+simDebug(split)+".", "SIM takes evolve-set feedback only; keep held-out evaluation outside the loop."))
	}
	v2, _ := att.Get("accepted")
	if !rt.Equal(v2.AsBool(), new(true)) {
		*out = append(*out, simSchema(at+" is not an accepted edit.", "SIM stores the selected candidate only; record rejected ones with `--no-accepted`.", RuleSeverityP1))
	}
	if utf8.RuneCountInString(simWs(simText(att, "what"))) < 15 {
		*out = append(*out, simSchema(at+" lacks the modification and rationale (`what`).", "State what changed and why.", RuleSeverityP1))
	}
	simAttemptFiles(at, att, out)
	v3, _ := att.Get("passed")
	passed := rt.Or(v3.AsInt64(), -1)
	v4, _ := att.Get("total")
	total := rt.Or(v4.AsInt64(), 0)
	if passed < 0 || passed > total || total <= 0 {
		*out = append(*out, simSchema(at+" has invalid passed/total ("+simGet(att, "passed", "None")+"/"+simGet(att, "total", "None")+").", "Record evolve-set trials with 0 <= passed <= total and total > 0.", RuleSeverityP1))
	}
	if simWs(simText(att, "domain")) == "" || simWs(simText(att, "policy")) == "" {
		*out = append(*out, simSchema(at+" lacks `domain` or `policy` provenance.", "Record the benchmark domain and the policy model that executed the tasks.", RuleSeverityP1))
	}
	simAttemptOutcomes(at, att, out)
	v5, _ := att.Get("backfilled")
	if !simTruthy(v5) && simText(att, "proposal_sha256") != simDigest(att) {
		*out = append(*out, simFinding("sim-proposal-digest-invalid", RuleSeverityP1, simRel, at+" does not match its pre-evaluation proposal digest.", "Stage with `dmb sim propose` before evaluating, then `dmb sim record`; never hand-edit attempts."))
	}
}

func simValidate(data jsonx.Value) []SlopFinding {
	var out []SlopFinding
	v, _ := data.Get("next_id")
	nextID := v.AsInt64()
	if rt.Or(nextID, 0) < 1 {
		out = append(out, simSchema("`next_id` must be a positive integer.", "Run `dmb sim init`.", RuleSeverityP0))
	}
	v2, _ := data.Get("aliases")
	if !v2.IsObject() {
		out = append(out, simSchema("`aliases` must be an object.", "Set `aliases` to `{}`.", RuleSeverityP0))
	}
	v3, _ := data.Get("problems")
	if !v3.IsList() {
		out = append(out, simSchema("`problems` must be a list.", "Restore the SIM store.", RuleSeverityP0))
		return out
	}
	v4, _ := data.Get("carried_from")
	mode := simText(v4, "mode")
	var seen rt.Set[string]
	var causes rt.Map[string, string]
	maximum := 0
	problems := rulesRows(data, "problems")
	for idx := range len(problems) {
		var prob jsonx.Value = problems[idx]
		pid := simText(prob, "id")
		number := simProblemNum(pid)
		if number == nil || seen.Has(pid) {
			out = append(out, simSchema("problems["+strconv.Itoa(idx)+"] has an invalid or duplicate id "+simDebug(pid)+".", "Use unique ids P1, P2, ...", RuleSeverityP0))
			continue
		}
		seen.Insert(pid)
		maximum = max(maximum, rt.Or(number, 0))
		cause := simCause(simText(prob, "name"))
		if utf8.RuneCountInString(cause) < 8 {
			out = append(out, simSchema(pid+" needs a specific root-cause `name`.", "Name the recurring harness problem (8+ characters).", RuleSeverityP1))
		} else {
			v5, v6 := causes.Get(cause)
			if result := rt.TryOK(v5, v6, rt.NotFound{}); result.Err == nil {
				out = append(out, simFinding("sim-unmerged-duplicate-cause", RuleSeverityP1, simRel, pid+" repeats the root cause of "+result.Value+".", "Merge entries with identical root-cause text and keep the id in `aliases`."))
			} else {
				causes.Insert(cause, pid)
			}
		}
		attemptsValue := rulesRows(prob, "attempts")
		if len(attemptsValue) == 0 {
			ok6 := mode != "problem-only"
			if !ok6 {
				v7, _ := prob.Get("attempts")
				ok6 = !v7.IsList()
			}
			if ok6 {
				out = append(out, simSchema(pid+" has no recorded attempts.", "Open a problem only by recording an accepted attempt.", RuleSeverityP1))
			}
		}
		for i := range len(attemptsValue) {
			simAttempt(pid, i, attemptsValue[i], &out)
		}
	}
	simCheckNextID(&out, nextID, maximum)
	return out
}

func simCheckNextID(out *[]SlopFinding, nextID *int64, maximum int) {
	if nextID != nil && int64(maximum) >= *nextID {
		var fix string
		if maximum == 0 {
			fix = "Set it to 1."
		} else {
			fix = "Set it above the highest problem id."
		}
		*out = append(*out, simSchema("`next_id` must exceed P"+strconv.Itoa(maximum)+".", fix, RuleSeverityP1))
	}
}

func simAlias(aliases jsonx.Value, pid string) string {
	current := rt.Trim(pid)
	var seen rt.Set[string]
	for !seen.Has(current) {
		next, ok := aliases.Get(current)
		if !ok {
			break
		}
		seen.Insert(current)
		current = rt.Trim(simStr(next))
	}
	return current
}

func simTamper(message, fix string) SlopFinding {
	return simFinding("sim-history-tamper", RuleSeverityP0, simRel, message, fix)
}

// Matching consumes one copy at a time so duplicate committed attempts survive merges.
func simReconcile(pid string, prob jsonx.Value, pending []jsonx.Value, out *[]SlopFinding, added *[]jsonx.Value) {
	var used rt.Set[int]
	for _, att := range rulesRows(prob, "attempts") {
		if !att.IsObject() {
			continue
		}
		var matched bool
		found := false
		for i := range len(pending) {
			if !used.Has(i) && sameJSON(pending[i], att) {
				used.Insert(i)
				matched = true
				found = true
				break
			}
		}
		if !found {
			matched = false
		}
		if matched {
			continue
		}
		v, _ := att.Get("backfilled")
		if simTruthy(v) {
			*out = append(*out, simTamper("Newly added attempt under "+pid+" cannot set `backfilled: true`.", "Stage new attempts with `dmb sim propose` and `dmb sim record`; `backfilled` is reserved for committed history."))
		} else {
			*added = append(*added, att)
		}
	}
	if used.Len() < len(pending) {
		*out = append(*out, simTamper("Committed attempts under "+pid+" were deleted or rewritten.", "Restore them; record a new attempt to revise, replace, or remove an edit."))
	}
}

func simCompare(base, cur jsonx.Value) ([]SlopFinding, []jsonx.Value) {
	var out []SlopFinding
	v, _ := base.Get("next_id")
	if found := v.AsInt64(); found != nil {
		v2, _ := cur.Get("next_id")
		if rt.Or(v2.AsInt64(), *found) < *found {
			out = append(out, simTamper("`next_id` went backwards.", "Keep `next_id` monotonic."))
		}
	}
	aliases, _ := cur.Get("aliases")
	var ids []string
	var current rt.Map[string, jsonx.Value]
	for _, prob := range rulesRows(cur, "problems") {
		if !prob.IsObject() {
			continue
		}
		id := simGet(prob, "id", "None")
		if !current.Has(id) {
			ids = append(ids, id)
		}
		current.Insert(id, prob)
	}
	var expected rt.Map[string, []jsonx.Value]
	for _, prob2 := range rulesRows(base, "problems") {
		if !prob2.IsObject() {
			continue
		}
		id := simGet(prob2, "id", "None")
		target := simAlias(aliases, id)
		if !current.Has(target) {
			out = append(out, simTamper("Committed problem "+id+" was removed.", "SIM is append-only; merge duplicates through `aliases` instead of deleting."))
			continue
		}
		found2 := expected.Remove(target)
		if found2 == nil {
			found2 = new([]jsonx.Value{})
		}
		pending := *found2
		for _, att := range rulesRows(prob2, "attempts") {
			if att.IsObject() {
				pending = append(pending, att)
			}
		}
		expected.Insert(target, pending)
	}
	var added []jsonx.Value
	for _, pid := range ids {
		found2 := current.Remove(pid)
		if found2 == nil {
			continue
		}
		var prob3 jsonx.Value = *found2
		found3 := expected.Remove(pid)
		if found3 == nil {
			found3 = new([]jsonx.Value{})
		}
		simReconcile(pid, prob3, *found3, &out, &added)
	}
	return out, added
}
