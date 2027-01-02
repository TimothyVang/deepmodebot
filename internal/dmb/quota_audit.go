package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const quotaLog string = ".system_generated/logs/transcript.jsonl"

type QuotaAudit struct {
	CodingSpawns         int           `json:"coding_spawns"`
	ConversationsScanned int           `json:"conversations_scanned"`
	HeavyReviewerSpawns  int           `json:"heavy_reviewer_spawns"`
	InheritModelSpawns   int           `json:"inherit_model_spawns"`
	InheritPct           float64       `json:"inherit_pct"`
	LightModelSpawns     int           `json:"light_model_spawns"`
	OverheadPct          float64       `json:"overhead_pct"`
	OverheadSpawns       int           `json:"overhead_spawns"`
	RespawnHits          int           `json:"respawn_hits"`
	SubagentSpawns       int           `json:"subagent_spawns"`
	TotalSteps           int           `json:"total_steps"`
	TraceFindings        []jsonx.Value `json:"trace_findings"`
	TranscriptMb         float64       `json:"transcript_mb"`
	Warnings             []string      `json:"warnings"`
}

type QuotaRoles struct {
	Overhead Pattern
	Review   Pattern
	Respawn  Pattern
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *QuotaRoles) SetDefaults() {
	v.Overhead = compileRule("(?i)(?:^|[^A-Za-z0-9])(?:orchestrator|explorer|scout|reviewer|challenger|auditor|verifier|judge|sentinel|interviewer|monitor|heartbeat)(?:$|[^A-Za-z0-9])")
	v.Review = compileRule("(?i)(?:^|[^A-Za-z0-9])(?:reviewer|security-reviewer|verifier|panel|prosecutor|auditor|judge)(?:$|[^A-Za-z0-9])")
	v.Respawn = compileRule("(?i)(?:_[rR][2-9](?:$|[^A-Za-z0-9])|(?:^|[^A-Za-z0-9])round\\s*[2-9](?:$|[^A-Za-z0-9]))")
}

// A transcript can refer to itself or any ancestor. Keep breadth-first order and
// deduplicate the case-insensitive conversation IDs before reading their logs.
func quotaRelated(h *Host, root, id string) []string {
	start := nativeJoin(root, id)
	if !wsIsDir(h, start) {
		return []string{}
	}
	uuid := compileRule("(?i)\\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\\b")
	queue := []string{start}
	var seen rt.Set[string]
	seen.Insert(rt.AsciiLower(id))
	i := 0
	for i < len(queue) {
		path := nativeJoin(queue[i], quotaLog)
		i++
		if !fileExists(h, path) {
			continue
		}
		raw, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		pos := 0
		for pos < len(raw) {
			found := findRule(uuid, raw, pos)
			if found == nil {
				break
			}
			hit := *found
			pos = hit.End
			name := hit.Groups[0]
			key := rt.AsciiLower(name)
			if seen.Has(key) {
				continue
			}
			dir := nativeJoin(root, name)
			if wsIsDir(h, dir) {
				seen.Insert(key)
				queue = append(queue, dir)
			}
		}
	}
	return queue
}

func quotaTargets(h *Host, root string, id *string) ([]string, error) {
	if !wsIsDir(h, root) {
		return nil, DbError{Message: "brain directory not found: " + root}
	}
	if id != nil {
		related := quotaRelated(h, root, *id)
		if !(len(related) == 0) {
			return related, nil
		}
	}
	entries, err := h.Fs.List(root)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: gateMapError(failure.Kind)}
	}
	var dirs []string
	for _, entry := range entries {
		dir := nativeJoin(root, entry.Name)
		if wsIsDir(h, dir) {
			dirs = append(dirs, dir)
		}
	}
	rt.Sort(dirs)
	return dirs, nil
}

func quotaSpawnArg(args jsonx.Value, key string) string {
	return mdTrim(rt.Trim(boardDisplay(args, key, "")), "\"")
}

func quotaSpawn(report *QuotaAudit, roles QuotaRoles, args jsonx.Value) {
	model := rt.AsciiLower(quotaSpawnArg(args, "Model"))
	role := quotaSpawnArg(args, "Role")
	kind := rt.AsciiLower(quotaSpawnArg(args, "TypeName"))
	light := model == "flash" || model == "flash_lite"
	reviewer := kind == "reviewer" || kind == "security-reviewer"
	report.SubagentSpawns++
	if light {
		report.LightModelSpawns++
	} else {
		report.InheritModelSpawns++
	}
	if !light && (reviewer || findRule(roles.Review, role, 0) != nil) {
		report.HeavyReviewerSpawns++
	}
	if reviewer || kind == "scout" || kind == "research" || kind == "teamwork" || findRule(roles.Overhead, role, 0) != nil {
		report.OverheadSpawns++
	} else {
		report.CodingSpawns++
	}
	if findRule(roles.Respawn, role, 0) != nil {
		report.RespawnHits++
	}
}

// Scan raw lines independently, so a malformed record still contributes to
// the step count and does not discard the valid tool calls in nearby rows.
func quotaSpawnLines(report *QuotaAudit, roles QuotaRoles, raw string) {
	for _, line := range rt.Lines(raw) {
		report.TotalSteps++
		if !strings.Contains(line, "\"invoke_subagent\"") {
			continue
		}
		row, err := jsonx.Parse(line)
		if err != nil {
			continue
		}
		found := row.Lookup("tool_calls")
		if found == nil {
			continue
		}
		var calls jsonx.Value = *found
		if calls.IsList() {
			items := calls.Items()
			for i := range len(items) {
				var call jsonx.Value = items[i]
				if boardDisplay(call, "name", "") != "invoke_subagent" {
					continue
				}
				v, _ := call.Get("args")
				quotaSpawn(report, roles, v)
			}
		}
	}
}

func quotaTraceRow(h *Host, dir, path string) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	v, _ := rt.FileName(rt.Replace(dir, "\\", "/"))
	fields.Insert("conversation", jsonx.String(v))
	subject := rt.Try(traceFindings(h, path, "antigravity"))
	if subject.Err == nil {
		if subject.Value.IsObject() {
			keys := subject.Value.Keys()
			values := subject.Value.Items()
			for i := range len(keys) {
				fields.Insert(keys[i], values[i])
			}
		}
	} else {
		errValue := subject.Err.(DbError)
		fields.Insert("parse_error", jsonx.String(errValue.Message))
	}
	v2, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return v2
}

func quotaWarnings(report *QuotaAudit) {
	n := report.SubagentSpawns
	if n > 0 {
		report.OverheadPct = math.Round(float64(report.OverheadSpawns)/float64(n)*1000.0) / 10.0
		report.InheritPct = math.Round(float64(report.InheritModelSpawns)/float64(n)*1000.0) / 10.0
	}
	if n > 12 {
		report.Warnings = append(report.Warnings, "HIGH_SUBAGENT_MULTIPLIER: "+strconv.Itoa(n)+" subagents spawned; enable lean/single-bundle mode and avoid /teamwork + deepmodebot stacking.")
	}
	if n >= 4 && report.OverheadPct > 75.0 {
		report.Warnings = append(report.Warnings, "OVERHEAD_DOMINATED: "+benchDisplay(report.OverheadPct)+"% ("+strconv.Itoa(report.OverheadSpawns)+"/"+strconv.Itoa(n)+") of spawns are orchestrator/scout/review overhead rather than coding workers.")
	}
	if n >= 3 && report.InheritPct > 70.0 {
		report.Warnings = append(report.Warnings, "HEAVY_MODEL_INHERITANCE: "+benchDisplay(report.InheritPct)+"% ("+strconv.Itoa(report.InheritModelSpawns)+"/"+strconv.Itoa(n)+") of subagents inherited the primary model; pin scouts, reviewers, and verifiers to flash_lite/flash.")
	}
	if report.HeavyReviewerSpawns > 0 {
		report.Warnings = append(report.Warnings, "HEAVY_REVIEWER_BURN: "+strconv.Itoa(report.HeavyReviewerSpawns)+" reviewer/verifier subagent(s) ran on inherit/pro instead of flash/flash_lite.")
	}
	if report.RespawnHits > 0 {
		report.Warnings = append(report.Warnings, "RESPAWN_TAX: "+strconv.Itoa(report.RespawnHits)+" _r2/_r3 retry/recovery spawns detected; write .scratch/quota-guard checkpoints and cap parallel worktrees at <=2.")
	}
}

func quotaAudit(h *Host, brain string, id *string) (QuotaAudit, error) {
	root, err := realPath(h, brain)
	if err != nil {
		root = brain
	}
	dirs, err := quotaTargets(h, root, id)
	if err != nil {
		return QuotaAudit{}, err
	}
	report := QuotaAudit{}
	roles := QuotaRoles{
		Overhead: compileRule("(?i)(?:^|[^A-Za-z0-9])(?:orchestrator|explorer|scout|reviewer|challenger|auditor|verifier|judge|sentinel|interviewer|monitor|heartbeat)(?:$|[^A-Za-z0-9])"),
		Review:   compileRule("(?i)(?:^|[^A-Za-z0-9])(?:reviewer|security-reviewer|verifier|panel|prosecutor|auditor|judge)(?:$|[^A-Za-z0-9])"),
		Respawn:  compileRule("(?i)(?:_[rR][2-9](?:$|[^A-Za-z0-9])|(?:^|[^A-Za-z0-9])round\\s*[2-9](?:$|[^A-Za-z0-9]))"),
	}
	bytesValue := 0
	for _, dir := range dirs {
		path := nativeJoin(dir, quotaLog)
		if !fileExists(h, path) {
			continue
		}
		report.ConversationsScanned++
		raw, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		bytesValue += len(raw)
		report.TraceFindings = append(report.TraceFindings, quotaTraceRow(h, dir, path))
		quotaSpawnLines(&report, roles, raw)
	}
	quotaWarnings(&report)
	report.TranscriptMb = math.Round(float64(bytesValue)/1048576.0*100.0) / 100.0
	return report, nil
}

func quotaAuditDecimal(n float64) string {
	text := benchDisplay(n)
	if strings.Contains(text, ".") {
		return text
	}
	return text + ".0"
}

func quotaAuditOutput(report QuotaAudit, json bool) string {
	if json {
		v, err := jsonx.Parse(jsonx.Encode(report))
		if err != nil {
			v = jsonx.Value{}
		}
		return prettyJSON(simJSON(v))
	}
	return "transcript_audit: convs=" + strconv.Itoa(report.ConversationsScanned) + " steps=" + strconv.Itoa(report.TotalSteps) + " mb=" + quotaAuditDecimal(report.TranscriptMb) + " spawns=" + strconv.Itoa(report.SubagentSpawns) + " overhead=" + quotaAuditDecimal(report.OverheadPct) + "% inherit=" + quotaAuditDecimal(report.InheritPct) + "%"
}

func quotaAuditCLI(h *Host, args []string) (byte, error) {
	var brain *string
	var id *string
	json := false
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			json = true
			continue
		}
		if flag != "--brain-dir" && flag != "--conv-id" {
			h.Stdio.Eprintln("audit-transcripts: unknown arg " + jsonx.Encode(flag))
			return 2, nil
		}
		if i == len(args) {
			h.Stdio.Eprintln("missing value for " + flag)
			return 2, nil
		}
		if flag == "--brain-dir" {
			brain = new(args[i])
		} else {
			id = new(args[i])
		}
		i++
	}
	if brain == nil {
		h.Stdio.Eprintln("audit-transcripts requires --brain-dir")
		return 2, nil
	}
	root := *brain
	report, err := quotaAudit(h, root, id)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("audit-transcripts: " + failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(quotaAuditOutput(report, json) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
