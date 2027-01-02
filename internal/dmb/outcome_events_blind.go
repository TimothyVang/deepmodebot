package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type BlindedTranscript struct {
	Reply   string `json:"reply,required"`
	Actions string `json:"actions,required"`
}

func outcomeEscapePattern(text string) string {
	var escaped strings.Builder
	i := 0
	for i < len(text) {
		next := i + rt.DecodeChar(text, i).Len
		ch := text[i:next]
		if strings.Contains("\\.^$|?*+()[]{}", ch) {
			escaped.WriteString("\\")
		}
		escaped.WriteString(ch)
		i = next
	}
	return escaped.String()
}

func outcomeBlinding(folder, task string) (rt.Map[string, Pattern], error) {
	if folder == "" || !outcomeSlug(task) {
		return rt.Map[string, Pattern]{}, UsageError{Message: "expected a project directory and task slug"}
	}
	unc := strings.HasPrefix(folder, "\\\\") || strings.HasPrefix(folder, "//")
	path := outcomeEscapePattern(folder)
	if unc || len(folder) > 1 && folder[1] == 58 {
		var parts []string
		for _, part := range rt.Split(rt.Replace(folder, "\\", "/"), "/") {
			if !(part == "") {
				parts = append(parts, outcomeEscapePattern(part))
			}
		}
		var prefixValue string
		if unc {
			prefixValue = "[/\\\\]{2,}"
		} else {
			prefixValue = ""
		}
		path = prefixValue + strings.Join(parts, "[/\\\\]+")
	}
	var rules rt.Map[string, Pattern]
	rules.Insert("paths", compileRule("(?i)"+path))
	rules.Insert("candidate", compileRule("(?i)\\b"+outcomeEscapePattern(task)+"-\\d+\\b"))
	rules.Insert("panel", compileRule("(?i)light[ -]?panel[ -]?"))
	rules.Insert("mode", compileRule("(?i)deep[ -]?mode"))
	rules.Insert("book", compileRule("(?i)\\bplaybook(s?)\\b"))
	rules.Insert("skill", compileRule("(?i)(?:\\.omp[/\\\\]+(?:\\.[/\\\\]+)*skills|skill://)[^\\s\"'`<>]*"))
	return rules, nil
}

func outcomeHint(rules rt.Map[string, Pattern], value jsonx.Value) bool {
	if value.IsString() {
		text := value.Text()
		return matches(rules, "skill", text)
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			if outcomeHint(rules, items[i]) {
				return true
			}
		}
	}
	if value.IsObject() {
		keys := value.Keys()
		values := value.Items()
		for i := range len(keys) {
			if matches(rules, "skill", keys[i]) || outcomeHint(rules, values[i]) {
				return true
			}
		}
	}
	return false
}

func outcomeScrub(rules rt.Map[string, Pattern], raw string) string {
	text := replaceMatches(rules, "paths", raw, "<project>")
	text = replaceMatches(rules, "candidate", text, "<project>")
	text = replaceMatches(rules, "panel", text, "")
	text = replaceMatches(rules, "mode", text, "the workflow")
	var out strings.Builder
	start := 0
	for _, hit := range captures(rules, "book", text) {
		out.WriteString(text[start:hit.Start])
		out.WriteString("checklist" + hit.Groups[1])
		start = hit.End
	}
	out.WriteString(text[start:len(text)])
	return out.String()
}

func outcomeRender(rules rt.Map[string, Pattern], trace OutcomeTrace) BlindedTranscript {
	var actions strings.Builder
	for _, call := range trace.Calls {
		args, _ := call.Get("args")
		name := rt.Or(hookString(call, "name"), "None")
		if matches(rules, "skill", name) || outcomeHint(rules, args) {
			continue
		}
		var mainValue jsonx.Value = args
		for _, key := range []string{"command", "path", "pattern", "input"} {
			value, _ := args.Get(key)
			if simTruthy(value) {
				mainValue = value
				break
			}
		}
		found := mainValue.AsString()
		if found == nil {
			found = new(impactCanonical(mainValue, false, false))
		}
		raw := *found
		v, v2 := call.Get("helper")
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			actions.WriteString("[helper] ")
		}
		actions.WriteString(rt.Replace(rt.Replace(outcomeScrub(rules, name), "\r", " "), "\n", " "))
		actions.WriteString(": ")
		actions.WriteString(rt.Replace(rt.Replace(firstChars(outcomeScrub(rules, raw), 400), "\r", " "), "\n", " "))
		actions.WriteString("\n")
	}
	if actions.String() == "" {
		actions.Reset()
		actions.WriteString("\n")
	}
	redacted := replaceMatches(rules, "skill", trace.Reply, "<skill>")
	return BlindedTranscript{Reply: outcomeScrub(rules, redacted) + "\n", Actions: actions.String()}
}

func outcomeCollectionTrace(h *Host, folder string, candidate, task string) (OutcomeTrace, BlindedTranscript, error) {
	if !wsIsDir(h, folder) {
		return OutcomeTrace{}, BlindedTranscript{}, UsageError{Message: "missing run directory: " + folder}
	}
	trace, err := outcomeReadTrace(h, folder, false)
	if err != nil {
		return OutcomeTrace{}, BlindedTranscript{}, err
	}
	v, err := outcomeBlinding(candidate, task)
	if err != nil {
		return OutcomeTrace{}, BlindedTranscript{}, err
	}
	transcript := outcomeRender(v, trace)
	return trace, transcript, nil
}

func outcomeReadRun(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 1 && len(args) != 3 {
		return jsonx.Value{}, UsageError{Message: "expected RUN_DIRECTORY [CANDIDATE_DIRECTORY TASK]"}
	}
	folder, _ := realPath(h, nativeJoin(root, args[0]))
	ok := !wsIsDir(h, folder)
	if !ok {
		v, _ := inside(h, folder, root)
		ok = !v
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "run directory must be within the repository"}
	}
	trace, err := outcomeReadTrace(h, folder, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	packet := outcomeTracePacket(trace)
	if len(args) == 3 {
		v2, err := outcomeBlinding(args[1], args[2])
		if err != nil {
			return jsonx.Value{}, err
		}
		transcript := outcomeRender(v2, trace)
		packet = append(packet, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "reply", B: cockpitStr(transcript.Reply)}, rt.Tuple2[string, jsonx.Value]{A: "actions", B: cockpitStr(transcript.Actions)}}))
	}
	return tourRows(packet), nil
}
