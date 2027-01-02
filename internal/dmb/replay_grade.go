package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func replaySkip(text string, start int) int {
	at := start
	for at < len(text) {
		ch := rt.DecodeCharBounded(text, at, len(text))
		if !rt.IsSpace(ch.C) && !(ch.C >= 28 && ch.C <= 31) {
			break
		}
		at += ch.Len
	}
	return at
}

// Replace complete timing records only. Preserve the original whitespace before
// the label and the last line separator, as in the multiline reference pattern.
func replayTiming(text string, start int) *rt.Tuple2[int, int] {
	at := replaySkip(text, start)
	if strings.HasPrefix(text[at:], "# ") {
		at += 2
	}
	if !strings.HasPrefix(text[at:], "duration_ms") {
		return nil
	}
	at += 11
	if at < len(text) && text[at] == 58 {
		at++
	}
	labelEnd := at
	at = replaySkip(text, at)
	if at == labelEnd {
		return nil
	}
	number := at
	for at < len(text) {
		c := text[at]
		if c != 46 && !(c >= 48 && c <= 57) {
			break
		}
		at++
	}
	if at == number {
		return nil
	}
	end := replaySkip(text, at)
	if end == len(text) {
		return new(rt.Tuple2[int, int]{A: labelEnd, B: end})
	}
	for end > at {
		end--
		if text[end] == 10 {
			return new(rt.Tuple2[int, int]{A: labelEnd, B: end})
		}
	}
	return nil
}

func replayHashOutput(stdout string) string {
	var normalized strings.Builder
	start := 0
	for start < len(stdout) {
		if found := replayTiming(stdout, start); found != nil {
			normalized.WriteString(stdout[start:found.A])
			normalized.WriteString(" <elapsed>")
			start = found.B
		}
		next, ok := rt.Find(stdout[start:], "\n")
		if !ok {
			normalized.WriteString(stdout[start:])
			break
		}
		normalized.WriteString(stdout[start : start+next+1])
		start += next + 1
	}
	return hex.EncodeToString(rt.SHA256([]byte(rt.Replace(cqJSONAscii(normalized.String()), "\x7f", "\\u007f"))))
}

func replayGrade(result jsonx.Value, baseline *rt.Tuple2[jsonx.Value, jsonx.Value]) (jsonx.Value, error) {
	if baseline != nil {
		v, err := outcomeVerdict(result, baseline.A, baseline.B)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	rows := rulesRows(result, "results")
	var passing []string
	var failed []string
	for _, row := range rows {
		v, _ := row.Get("name")
		found := v.AsString()
		if found == nil {
			return jsonx.Value{}, UsageError{Message: "missing TAP result name"}
		}
		name := *found
		if mcpBool(row, "ok") {
			passing = append(passing, name)
		} else {
			failed = append(failed, name)
		}
	}
	rt.Sort(passing)
	rt.Sort(failed)
	v, _ := result.Get("pass")
	v3 := rt.Tuple2[string, jsonx.Value]{A: "passed", B: v}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "total", B: cockpitNum(len(rows))}
	v2, _ := result.Get("exit")
	v6 := rt.Tuple2[string, jsonx.Value]{A: "exit", B: v2}
	v5, err := jsonx.Parse(jsonx.Encode(passing))
	if err != nil {
		v5 = jsonx.Value{}
	}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "passing", B: v5}
	v7, err := jsonx.Parse(jsonx.Encode(failed))
	if err != nil {
		v7 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v4, v6, v8, rt.Tuple2[string, jsonx.Value]{A: "failed", B: v7}}), nil
}

func replayGradePacket(packet jsonx.Value) (jsonx.Value, error) {
	v, _ := packet.Get("result")
	result, err := outcomeTap(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	baseline, _ := packet.Get("baseline")
	if baseline.IsNull() {
		v2, err := replayGrade(result, nil)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	if !baseline.IsList() {
		return jsonx.Value{}, UsageError{Message: "expected baseline and oracle"}
	}
	items := baseline.Items()
	if len(items) != 2 {
		return jsonx.Value{}, UsageError{Message: "expected baseline and oracle"}
	}
	v3, err := outcomeTap(items[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	v4, err := replayGrade(result, new(rt.Tuple2[jsonx.Value, jsonx.Value]{A: v3, B: items[1]}))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}
