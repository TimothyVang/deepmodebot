package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Match the Unicode 15.1 decimal digits used by the external evaluator.
var outcomeDecimalZero []uint32 = []uint32{0x30, 0x660, 0x6f0, 0x7c0, 0x966, 0x9e6, 0xa66, 0xae6, 0xb66, 0xbe6, 0xc66, 0xce6, 0xd66, 0xde6, 0xe50, 0xed0, 0xf20, 0x1040, 0x1090, 0x17e0, 0x1810, 0x1946, 0x19d0, 0x1a80, 0x1a90, 0x1b50, 0x1bb0, 0x1c40, 0x1c50, 0xa620, 0xa8d0, 0xa900, 0xa9d0, 0xa9f0, 0xaa50, 0xabf0, 0xff10, 0x104a0, 0x10d30, 0x11066, 0x110f0, 0x11136, 0x111d0, 0x112f0, 0x11450, 0x114d0, 0x11650, 0x116c0, 0x11730, 0x118e0, 0x11950, 0x11c50, 0x11d50, 0x11da0, 0x11f50, 0x16a60, 0x16ac0, 0x16b50, 0x1d7ce, 0x1d7d8, 0x1d7e2, 0x1d7ec, 0x1d7f6, 0x1e140, 0x1e2f0, 0x1e4f0, 0x1e950, 0x1fbf0}

func outcomeDecimalDigit(code uint32) *uint32 {
	for _, zero := range outcomeDecimalZero {
		if code < zero {
			break
		}
		if code-zero < 10 {
			return new(code - zero)
		}
	}
	return nil
}

func impactConfidence(reply string) *float64 {
	lines := reply
	for _, sep := range []string{"\r", "\v", "\f", "\x1c", "\x1d", "\x1e", "\u0085", "\u2028", "\u2029"} {
		lines = rt.Replace(lines, sep, "\n")
	}
	marker := ""
	for _, line := range rt.Split(lines, "\n") {
		if !strings.HasPrefix(line, "DMB_CONFIDENCE=") {
			continue
		}
		if marker != "" {
			return nil
		}
		marker = line
	}
	if marker == "" || !strings.HasSuffix(outcomeTrimEnd(reply), marker) {
		return nil
	}
	value, _ := strings.CutPrefix(marker, "DMB_CONFIDENCE=")
	if value == "0" {
		return new(float64(0.0))
	}
	if value == "1" {
		return new(float64(1.0))
	}
	if len(value) < 3 {
		return nil
	}
	if strings.HasPrefix(value, "1.") {
		for _, b := range []byte(value[2:]) {
			if b != 48 {
				return nil
			}
		}
		return new(float64(1.0))
	}
	if !strings.HasPrefix(value, "0.") {
		return nil
	}
	var normalized strings.Builder
	normalized.WriteString("0.")
	i := 2
	for i < len(value) {
		ch := rt.DecodeCharBounded(value, i, len(value))
		found := outcomeDecimalDigit(ch.C)
		if found == nil {
			return nil
		}
		digit := *found
		normalized.WriteString(strconv.Itoa(int(digit)))
		i += ch.Len
	}
	v, err := rt.ParseFloat(normalized.String())
	if err != nil {
		return nil
	}
	return new(v)
}

func outcomeConfidenceValue(reply string) jsonx.Value {
	if found := impactConfidence(reply); found != nil {
		return dlReal(*found)
	}
	return jsonx.Value{}
}

func outcomeModelList(items []string) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(items))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func outcomeTracePacket(trace OutcomeTrace) []jsonx.Value {
	return []jsonx.Value{cockpitStr(trace.Reply), dlReal(trace.Cost), outcomeModelList(trace.Models), tourRows(trace.Calls)}
}

func outcomeUsage(trace OutcomeTrace) rt.Map[string, jsonx.Value] {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("retries", cockpitNum(trace.Retries))
	fields.Insert("tool_denials", cockpitNum(trace.Denials))
	var v jsonx.Value
	if trace.Tokens != nil {
		v = cockpitNum(*trace.Tokens)
	} else {
		v = jsonx.Value{}
	}
	fields.Insert("tokens", v)
	return fields
}

func impactTrace(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 1 {
		return jsonx.Value{}, UsageError{Message: "expected RUN_DIRECTORY"}
	}
	v, err := workflowInside(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	trace, err := outcomeReadTrace(h, v, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	packet := outcomeTracePacket(trace)
	packet = append(packet, rulesObj(outcomeUsage(trace)))
	packet = append(packet, outcomeConfidenceValue(trace.Reply))
	return tourRows(packet), nil
}

func impactResult(h *Host, folder string, workspace, model string, code int64) (jsonx.Value, error) {
	trace, err := outcomeReadTrace(h, folder, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	hits := outcomeOutsidePaths(h, trace.Calls, workspace)
	fields := outcomeUsage(trace)
	helpers := 0
	for _, call := range trace.Calls {
		v, v2 := call.Get("helper")
		if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
			helpers++
		}
	}
	v, err := jsonx.Parse(strconv.FormatInt(code, 10))
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("exit", v)
	fields.Insert("models", outcomeModelList(trace.Models))
	fields.Insert("cost", dlReal(trace.Cost))
	fields.Insert("contaminated", jsonx.Bool(!(len(hits) == 0)))
	fields.Insert("confidence", outcomeConfidenceValue(trace.Reply))
	fields.Insert("outside_paths", outcomeModelList(hits))
	fields.Insert("tool_calls", cockpitNum(len(trace.Calls)))
	fields.Insert("helper_calls", cockpitNum(helpers))
	if code != 0 || trace.Reply == "" {
		fields.Insert("status", cockpitStr("error"))
	} else if !(len(hits) == 0) {
		fields.Insert("status", cockpitStr("contaminated"))
	} else if len(trace.Models) != 1 || trace.Models[0] != model {
		fields.Insert("status", cockpitStr("model_drift"))
	}
	return rulesObj(fields), nil
}
