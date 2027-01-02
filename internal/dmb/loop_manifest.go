package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const loopSmeGateMessage string = "SME gate required before advancing; run sme-review / questionnaire and mark sme_gate: cleared"

type LoopScope struct {
	Product   string
	Sprint    *int64
	Active    []jsonx.Value
	Deferred  []jsonx.Value
	Later     []string
	Counts    rt.Map[string, int]
	Pending   []string
	Blocked   []string
	Resolved  []string
	Blockers  []string
	Inventory bool
	Gaps      []string
}

func loopManifestSprint(item jsonx.Value) int64 {
	v, _ := item.Get("sprint")
	return rt.Or(v.AsInt64(), 1)
}

func loopPartitionManifestSlices(data jsonx.Value, sprint *int64) ([]jsonx.Value, []jsonx.Value) {
	var active []jsonx.Value
	var deferred []jsonx.Value
	for _, item := range rulesRows(data, "slices") {
		if sprint != nil && loopManifestSprint(item) > *sprint {
			deferred = append(deferred, item)
			continue
		}
		active = append(active, item)
	}
	return active, deferred
}

func loopSummarizeInventory(data jsonx.Value) (rt.Map[string, int], []string, []string) {
	var counts rt.Map[string, int]
	var pending []string
	var blocked []string
	for _, key := range loopInventoryStatuses {
		counts.Insert(key, 0)
	}
	for _, item := range rulesRows(data, "inventory") {
		status := boardDisplay(item, "status", "")
		v, v2 := counts.Get(status)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			counts.Insert(status, result.Value+1)
		}
		if status == "pending" {
			pending = append(pending, loopTrim(item, "id"))
		}
		if status == "blocked" {
			blocked = append(blocked, loopTrim(item, "id"))
		}
	}
	return counts, pending, blocked
}

func loopActiveSmeBlockers(data jsonx.Value, active []jsonx.Value) []string {
	var blockers []string
	if boardDisplay(data, "sme_gate", "") == "required" {
		blockers = append(blockers, "manifest")
	}
	for _, item := range active {
		if boardDisplay(item, "sme_gate", "") == "required" {
			blockers = append(blockers, "slice:"+loopTrim(item, "id"))
		}
	}
	return blockers
}

func loopManifestScope(data jsonx.Value, sprint *int64) LoopScope {
	active, deferred := loopPartitionManifestSlices(data, sprint)
	var later []string
	for _, item := range deferred {
		later = append(later, loopTrim(item, "id"))
	}
	counts, pending, blocked := loopSummarizeInventory(data)
	blockers := loopActiveSmeBlockers(data, active)
	v3 := boardDisplay(data, "product", "")
	v, v2 := data.Get("inventory")
	return LoopScope{
		Product:   v3,
		Sprint:    sprint,
		Active:    active,
		Deferred:  deferred,
		Later:     later,
		Counts:    counts,
		Pending:   pending,
		Blocked:   blocked,
		Blockers:  blockers,
		Inventory: rt.TryOK(v, v2, rt.NotFound{}).Err == nil,
	}
}

func loopResolveInventory(scope *LoopScope, data jsonx.Value, results []jsonx.Value) {
	if len(scope.Blocked) == 0 {
		return
	}
	var passed rt.Set[string]
	for _, row := range results {
		if mcpBool(row, "passed") {
			passed.Insert(loopTrim(row, "id"))
		}
	}
	var outstanding []string
	for _, item := range rulesRows(data, "inventory") {
		if boardDisplay(item, "status", "") != "blocked" {
			continue
		}
		link := loopTrim(item, "resolve_by_slice")
		if !(link == "") && passed.Has(link) {
			scope.Resolved = append(scope.Resolved, loopTrim(item, "id"))
		} else {
			outstanding = append(outstanding, loopTrim(item, "id"))
		}
	}
	scope.Blocked = outstanding
	scope.Counts.Insert("blocked", len(scope.Blocked))
	v, _ := scope.Counts.Get("included")
	scope.Counts.Insert("included", v+len(scope.Resolved))
}

func loopArtifactPresent(h *Host, raw, root string) bool {
	path := nativeJoin(root, raw)
	if raw == "" || loopRelInsideRoot(h, path, root) == nil {
		return false
	}
	info, err := h.Fs.Stat(path)
	if err != nil {
		return false
	}
	if info.Kind == sys.KindDir {
		v, _ := h.Fs.List(path)
		return !(len(v) == 0)
	}
	return info.Len > 0
}

func loopSweepDry(sweep jsonx.Value) bool {
	v, _ := sweep.Get("new_sources")
	ok3 := rt.Equal(v.AsInt(), new(0))
	if ok3 {
		v2, _ := sweep.Get("new_items")
		ok3 = rt.Equal(v2.AsInt(), new(0))
	}
	return ok3
}

// Reasons a collect-everything manifest is not finished; empty without a `coverage` object.
func loopCoverageGaps(h *Host, data jsonx.Value, root string) []string {
	var gaps []string
	coverage, _ := data.Get("coverage")
	if coverage.IsNull() {
		return gaps
	}
	for _, source := range rulesRows(coverage, "sources") {
		if loopTrim(source, "status") == "pending" {
			gaps = append(gaps, "source "+loopTrim(source, "id")+" is still pending")
		}
	}
	sweeps := rulesRows(coverage, "sweeps")
	n := len(sweeps)
	saturated := n >= 2 && loopSweepDry(sweeps[n-1]) && loopSweepDry(sweeps[n-2]) && rt.AsciiLower(loopTrim(sweeps[n-1], "query")) != rt.AsciiLower(loopTrim(sweeps[n-2], "query"))
	if !saturated {
		gaps = append(gaps, "the last two sweeps must use different queries and both find 0 new sources and 0 new items")
	}
	if loopTrim(coverage, "artifacts") == "required" {
		for _, item := range rulesRows(data, "inventory") {
			if loopTrim(item, "status") == "included" && !loopArtifactPresent(h, loopTrim(item, "artifact"), root) {
				gaps = append(gaps, "item "+loopTrim(item, "id")+" has no downloaded 'artifact' under the root")
			}
		}
	}
	return gaps
}

func loopManifestGateLines(lines *[]string, scope LoopScope) {
	if !(len(scope.Pending) == 0) {
		*lines = append(*lines, "[inventory gate failed] "+strconv.Itoa(len(scope.Pending))+" unclassified pending inventory item(s): "+strings.Join(scope.Pending, ", "))
	}
	if !(len(scope.Resolved) == 0) {
		*lines = append(*lines, "Verified previously blocked items: "+strings.Join(scope.Resolved, ", "))
	}
	if !(len(scope.Blocked) == 0) {
		*lines = append(*lines, "[inventory gate failed] blocked inventory: "+strings.Join(scope.Blocked, ", ")+"; resolve each recorded unblock step and verify its slice")
	}
	if !(len(scope.Gaps) == 0) {
		*lines = append(*lines, "[coverage gate failed] "+strconv.Itoa(len(scope.Gaps))+" gap(s):")
		for _, gap := range scope.Gaps {
			*lines = append(*lines, "  - "+gap)
		}
	}
}

func loopManifestScopeLines(lines *[]string, scope LoopScope) {
	if !(len(scope.Deferred) == 0) {
		for _, item := range scope.Deferred {
			id := loopTrim(item, "id")
			title := loopTrim(item, "title")
			*lines = append(*lines, "  [DEFERRED sprint "+strconv.FormatInt(loopManifestSprint(item), 10)+"] "+id+": "+title)
		}
		*lines = append(*lines, "  (total scope incomplete: "+strconv.Itoa(len(scope.Later))+" slice(s) remain deferred in later sprints: "+strings.Join(scope.Later, ", ")+")")
	}
	if scope.Inventory {
		var parts []string
		for _, key := range loopInventoryStatuses {
			v, _ := scope.Counts.Get(key)
			parts = append(parts, key+"="+strconv.Itoa(v))
		}
		*lines = append(*lines, "Inventory: "+strings.Join(parts, ", "))
	}
	loopManifestGateLines(lines, scope)
}

func loopManifestFields(scope LoopScope) rt.Map[string, jsonx.Value] {
	var fields rt.Map[string, jsonx.Value]
	v, err := jsonx.Parse(jsonx.Encode(scope.Sprint))
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("active_sprint", v)
	fields.Insert("total_slices", cockpitNum(len(scope.Active)+len(scope.Later)))
	fields.Insert("deferred_slices", modelList(scope.Later))
	if !(len(scope.Deferred) == 0) {
		next := loopManifestSprint(scope.Deferred[0])
		for _, item := range scope.Deferred {
			next = min(next, loopManifestSprint(item))
		}
		v2, err := jsonx.Parse(strconv.FormatInt(next, 10))
		if err != nil {
			v2 = jsonx.Value{}
		}
		fields.Insert("next_sprint", v2)
	}
	v3, err := jsonx.Parse(jsonx.Encode(scope.Counts))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("inventory_counts", v3)
	fields.Insert("pending_inventory", modelList(scope.Pending))
	fields.Insert("blocked_inventory", modelList(scope.Blocked))
	fields.Insert("resolved_inventory", modelList(scope.Resolved))
	fields.Insert("sme_gate_blocked", jsonx.Bool(!(len(scope.Blockers) == 0)))
	fields.Insert("sme_gate_blockers", modelList(scope.Blockers))
	return fields
}

func loopBuildScopeSummary(rel string, data jsonx.Value, sprint *int64, summary *jsonx.Value, source *string) jsonx.Value {
	scope := loopManifestScope(data, sprint)
	found := summary
	if found == nil {
		found = new(jsonx.Value{})
	}
	var result jsonx.Value = *found
	loopResolveInventory(&scope, data, rulesRows(result, "slices"))
	fields := loopManifestFields(scope)
	fields.Insert("manifest", cockpitStr(rel))
	v, ok := result.Get("passed")
	if !ok {
		v2, _ := result.Get("passed_slices")
		v = v2
	}
	fields.Insert("passed_slices", cockpitNum(rt.Or(v.AsInt(), 0)))
	fields.Insert("active_slices", cockpitNum(len(scope.Active)))
	fields.Insert("scope_complete", jsonx.Bool(mcpBool(result, "scope_complete")))
	if source != nil {
		fields.Insert("active_sprint_source", cockpitStr(*source))
	}
	return rulesObj(fields)
}

func loopActiveScopeReady(scope LoopScope, passed int) bool {
	return passed > 0 && passed == len(scope.Active) && len(scope.Pending) == 0 && len(scope.Blocked) == 0 && len(scope.Blockers) == 0 && len(scope.Gaps) == 0
}

func loopManifestSummary(scope LoopScope, passed int, results []jsonx.Value) jsonx.Value {
	ready := loopActiveScopeReady(scope, passed)
	fields := loopManifestFields(scope)
	var sum float64
	for _, row := range results {
		v, _ := row.Get("score")
		sum += rt.Or(v.AsFloat(), 0.0)
	}
	var avg float64
	if len(results) == 0 {
		avg = 0.0
	} else {
		avg = math.Round(sum/float64(len(results))*10.0) / 10.0
	}
	fields.Insert("product", cockpitStr(scope.Product))
	fields.Insert("passed", cockpitNum(passed))
	fields.Insert("total", cockpitNum(len(scope.Active)))
	fields.Insert("ready", jsonx.Bool(ready))
	fields.Insert("scope_complete", jsonx.Bool(ready && len(scope.Later) == 0))
	v, err := jsonx.Parse(wsOne(avg))
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("avg_spec_score", v)
	fields.Insert("coverage_gaps", modelList(scope.Gaps))
	fields.Insert("slices", tourRows(results))
	return rulesObj(fields)
}

func loopManifestEntry(item jsonx.Value, code *int32, output string, includeSprint bool) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("id", cockpitStr(loopTrim(item, "id")))
	fields.Insert("title", cockpitStr(loopTrim(item, "title")))
	v, err := jsonx.Parse(jsonx.Encode(code))
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("exit", v)
	fields.Insert("passed", jsonx.Bool(rt.Equal(code, new(int32(0)))))
	fields.Insert("output", cockpitStr(output))
	score := 100
	gap := ""
	if code == nil {
		score = 0
		gap = "timed out; optimize or fix hang"
	} else if code != nil && *code == 0 {

	} else {
		score = 50
		tail := "check failed"
		for _, line := range rt.Lines(output) {
			if !(rt.Trim(line) == "") {
				tail = firstChars(rt.Trim(line), 160)
			}
		}
		gap = "exit " + strconv.Itoa(int(*code)) + ": " + tail
	}
	fields.Insert("score", cockpitNum(score))
	fields.Insert("gap_to_100", cockpitStr(gap))
	ok := includeSprint
	if !ok {
		v2, v3 := item.Get("sprint")
		ok = rt.TryOK(v2, v3, rt.NotFound{}).Err == nil
	}
	if ok {
		v4, err := jsonx.Parse(strconv.FormatInt(loopManifestSprint(item), 10))
		if err != nil {
			v4 = jsonx.Value{}
		}
		fields.Insert("sprint", v4)
	}
	return rulesObj(fields)
}

func loopManifestHeader(scope LoopScope, passed int) string {
	green := strconv.Itoa(passed) + "/" + strconv.Itoa(len(scope.Active))
	if scope.Sprint != nil {
		if !(len(scope.Later) == 0) {
			total := len(scope.Active) + len(scope.Later)
			return "[manifest sprint " + strconv.FormatInt(*scope.Sprint, 10) + ": " + green + " active slices green; " + strconv.Itoa(len(scope.Later)) + " deferred of " + strconv.Itoa(total) + " total] Product: " + scope.Product
		}
		return "[manifest sprint " + strconv.FormatInt(*scope.Sprint, 10) + ": " + green + " slices green] Product: " + scope.Product
	}
	return "[manifest " + green + " slices green] Product: " + scope.Product
}

func loopManifestReport(scope LoopScope, header string, results []jsonx.Value, timeout bool) string {
	lines := []string{header}
	for _, row := range results {
		code, _ := row.Get("exit")
		var tag string
		if mcpBool(row, "passed") {
			tag = "PASS"
		} else if code.IsNull() {
			tag = "TIMEOUT"
		} else {
			tag = "FAIL exit " + code.Encode()
		}
		gap := boardDisplay(row, "gap_to_100", "")
		var suffix string
		if timeout || gap == "" {
			suffix = ""
		} else {
			suffix = " | left_to_100: " + gap
		}
		lines = append(lines, "  ["+tag+"] "+boardDisplay(row, "id", "")+" ("+strconv.FormatInt(boardRenderScore(row, "score"), 10)+"/100): "+boardDisplay(row, "title", "")+suffix)
	}
	loopManifestScopeLines(&lines, scope)
	return strings.Join(lines, "\n") + "\n"
}

func loopEvaluateManifest(h *Host, data jsonx.Value, root string, protect []string, minutes float64, sprint *int64) (*int32, string, jsonx.Value) {
	scope := loopManifestScope(data, sprint)
	scope.Gaps = loopCoverageGaps(h, data, root)
	var results []jsonx.Value
	if !(len(scope.Blockers) == 0) {
		header := "[manifest blocked by sme_gate] Product: " + scope.Product + "\n  " + loopSmeGateMessage + " (blocked by: " + strings.Join(scope.Blockers, ", ") + ")"
		return new(int32(1)), loopManifestReport(scope, header, results, false), loopManifestSummary(scope, 0, results)
	}
	if sprint != nil && len(scope.Active) == 0 {
		n := len(scope.Later)
		header := "[manifest failed] no slices match active_sprint <= " + strconv.FormatInt(*sprint, 10) + " (" + strconv.Itoa(n) + " deferred of " + strconv.Itoa(n) + " total) for Product: " + scope.Product
		return new(int32(1)), loopManifestReport(scope, header, results, false), loopManifestSummary(scope, 0, results)
	}
	passed := 0
	var first *int32
	detail := ""
	for _, item := range scope.Active {
		id := loopTrim(item, "id")
		cmd := loopTrim(item, "check")
		code, output, err := loopFeedbackCheck(h, cmd, root, protect, minutes)
		if err != nil {
			failure := err.(DbError)
			summary := loopManifestSummary(scope, passed, results)
			return new(int32(4)), "Slice " + id + ": " + failure.Message, tourPut(summary, "invalid_feedback", jsonx.Bool(true))
		}
		results = append(results, loopManifestEntry(item, code, output, sprint != nil))
		if code == nil {
			header := "[manifest timeout on " + id + "] Product: " + scope.Product
			report := loopManifestReport(scope, header, results, true)
			if !(rt.Trim(output) == "") {
				report += ("\nTimed-out slice (" + id + ") output:\n" + output + "\n")
			}
			return nil, report, loopManifestSummary(scope, passed, results)
		}
		if *code == 0 {
			passed++
		} else if first == nil {
			first = new(*code)
			detail = "\nFirst failing slice (" + id + " - " + loopTrim(item, "title") + "):\n" + rt.TrimEnd(output) + "\n"
		}
	}
	loopResolveInventory(&scope, data, results)
	report := loopManifestReport(scope, loopManifestHeader(scope, passed), results, false)
	report += detail
	summary := loopManifestSummary(scope, passed, results)
	found := first
	if found == nil {
		var v int32
		if mcpBool(summary, "ready") {
			v = 0
		} else {
			v = 1
		}
		found = new(v)
	}
	code := *found
	return new(code), report, summary
}
