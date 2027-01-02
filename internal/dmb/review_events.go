package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rvRoundDecimal(value float64, digits int) float64 {
	v, err := rt.ParseFloat(rt.Fixed(value, digits))
	if err != nil {
		v = value
	}
	return v
}

func rvFindingBody(reply string) (string, error) {
	lower := rt.AsciiLower(reply)
	at := 0
	var found *string
	for at < len(lower) {
		offset, ok := rt.Find(lower[at:], "```json")
		if !ok {
			break
		}
		start := at + offset + 7
		v, ok2 := rt.Find(lower[start:], "```")
		if !ok2 {
			break
		}
		end := start + v
		if found != nil {
			return "", UsageError{Message: "expected exactly one fenced JSON block"}
		}
		found = new(rt.Trim(reply[start:end]))
		at = end + 3
	}
	found2 := found
	if found2 == nil {
		found2 = new(rt.Trim(reply))
	}
	return *found2, nil
}

func rvParseFindings(reply string) (jsonx.Value, error) {
	body, err := rvFindingBody(reply)
	if err != nil {
		return jsonx.Value{}, err
	}
	value, err := rvParse([]byte(body))
	if err != nil {
		return jsonx.Value{}, err
	}
	ok2 := !e2eFields(value, []string{"findings"})
	if !ok2 {
		v, _ := value.Get("findings")
		ok2 = !v.IsList()
	}
	if ok2 {
		return jsonx.Value{}, UsageError{Message: "expected object with only a findings array"}
	}
	for _, finding := range rulesRows(value, "findings") {
		for _, key := range []string{"id", "file", "claim", "evidence"} {
			if hookString(finding, key) == nil {
				return jsonx.Value{}, UsageError{Message: "finding fields must be strings"}
			}
		}
		v2, _ := finding.Get("line")
		if !evalInteger(v2) || !ciIn([]string{"P0", "P1", "P2"}, boardDisplay(finding, "severity", "")) {
			return jsonx.Value{}, UsageError{Message: "invalid finding line or severity"}
		}
	}
	v2, _ := value.Get("findings")
	return v2, nil
}

type RvEvents struct {
	Model       jsonx.Value
	Credential  jsonx.Value
	Reason      jsonx.Value
	Text        string
	Input       int
	Output      int
	Cost        float64
	UnsafeEvent *string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RvEvents) SetDefaults() {
	v.Model = jsonx.Value{}
	v.Credential = jsonx.Value{}
	v.Reason = jsonx.Value{}
}

func rvAddUsage(current int, value jsonx.Value) (int, error) {
	if value.IsNull() {
		return current, nil
	}
	found := value.AsInt()
	if found == nil {
		return 0, UsageError{Message: "invalid review token usage"}
	}
	amount := *found
	if amount > math.MaxInt-current {
		return 0, UsageError{Message: "review token usage overflow"}
	}
	return current + amount, nil
}

func rvEventUsage(parsed *RvEvents, usage jsonx.Value) error {
	cost, _ := usage.Get("cost")
	if !usage.IsNull() && !usage.IsObject() || !cost.IsNull() && !cost.IsObject() {
		return UsageError{Message: "invalid review usage object"}
	}
	for _, key := range []string{"input", "cacheRead", "cacheWrite"} {
		v, _ := usage.Get(key)
		v2, err := rvAddUsage(parsed.Input, v)
		if err != nil {
			return err
		}
		parsed.Input = v2
	}
	v, _ := usage.Get("output")
	v2, err := rvAddUsage(parsed.Output, v)
	if err != nil {
		return err
	}
	parsed.Output = v2
	total, _ := cost.Get("total")
	if !total.IsNull() {
		found := total.AsFloat()
		if found == nil {
			return UsageError{Message: "invalid review cost"}
		}
		amount := *found
		parsed.Cost += amount
		if amount < 0.0 || !rt.IsFinite(parsed.Cost) {
			return UsageError{Message: "invalid review cost"}
		}
	}
	return nil
}

func rvEventObserve(parsed *RvEvents, message jsonx.Value, model string, credentials []string) error {
	mismatch := "observed model or credential identity missing/mismatched"
	found := hookString(message, "provider")
	if found == nil {
		return UsageError{Message: mismatch}
	}
	provider := *found
	found2 := hookString(message, "model")
	if found2 == nil {
		return UsageError{Message: mismatch}
	}
	id := *found2
	credential := boardDisplay(message, "credentialId", "")
	if provider+"/"+id != model || credential == "" {
		return UsageError{Message: mismatch}
	}
	if !slices.Contains(credentials, credential) {
		return UsageError{Message: "model response did not use an approved OAuth credential"}
	}
	if parsed.Credential.IsString() {
		prior := parsed.Credential.Text()
		if true && prior != credential {
			return UsageError{Message: "OAuth credential changed within one case"}
		}
	}
	parsed.Model = cockpitStr(model)
	parsed.Credential = cockpitStr(credential)
	v, _ := message.Get("stopReason")
	parsed.Reason = v
	v2, _ := message.Get("usage")
	if err := rvEventUsage(parsed, v2); err != nil {
		return err
	}
	v3, _ := message.Get("content")
	if !v3.IsList() {
		return UsageError{Message: "invalid assistant content"}
	}
	items := v3.Items()
	parsed.Text = ""
	for i := range len(items) {
		found3 := hookString(items[i], "type")
		if found3 == nil {
			return UsageError{Message: "untyped assistant content part"}
		}
		kind := *found3
		if kind == "text" {
			found4 := hookString(items[i], "text")
			if found4 == nil {
				return UsageError{Message: "invalid assistant text part"}
			}
			parsed.Text += *found4
		}
	}
	return nil
}

func rvEventParse(stdout, model string, credentials []string) (RvEvents, error) {
	parsed := RvEvents{Model: jsonx.Value{}, Credential: jsonx.Value{}, Reason: jsonx.Value{}}
	for _, line := range rt.Split(stdout, "\n") {
		if rt.Trim(line) == "" {
			continue
		}
		event, err := jsonx.Parse(line)
		if err != nil {
			return RvEvents{}, UsageError{Message: "omp emitted malformed JSON events"}
		}
		found := hookString(event, "type")
		if found == nil {
			return RvEvents{}, UsageError{Message: "omp emitted an event without a type"}
		}
		kind := *found
		message, _ := event.Get("message")
		if strings.HasPrefix(kind, "tool_") {
			parsed.UnsafeEvent = new("reviewer attempted tool access")
		}
		for _, part := range rulesRows(message, "content") {
			if boardDisplay(part, "type", "") == "toolCall" {
				parsed.UnsafeEvent = new("reviewer attempted tool access")
			}
		}
		if boardDisplay(message, "role", "") == "fileMention" {
			parsed.UnsafeEvent = new("omp attached a file mention to the prompt")
		}
		if kind == "message_end" {
			found2 := hookString(message, "role")
			if found2 == nil {
				return RvEvents{}, UsageError{Message: "omp message_end has no role"}
			}
			role := *found2
			if role == "assistant" {
				if err := rvEventObserve(&parsed, message, model, credentials); err != nil {
					return RvEvents{}, err
				}
			}
		}
	}
	return parsed, nil
}

func rvEvents(row *jsonx.Value, stdout, model string, credentials []string, exit int64) error {
	parsed, err := rvEventParse(stdout, model, credentials)
	if err != nil {
		return err
	}
	fields := decisionFields(*row)
	fields.Insert("model_observed", parsed.Model)
	fields.Insert("credential_id", parsed.Credential)
	fields.Insert("stop_reason", parsed.Reason)
	fields.Insert("usage_cost", outcomeJudgeReal(rvRoundDecimal(parsed.Cost, 6)))
	fields.Insert("usage_tokens", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "input", B: cockpitNum(parsed.Input)}, rt.Tuple2[string, jsonx.Value]{A: "output", B: cockpitNum(parsed.Output)}}))
	*row = rulesObj(fields)
	if parsed.UnsafeEvent != nil {
		return UsageError{Message: *parsed.UnsafeEvent}
	}
	if parsed.Model.IsNull() {
		return UsageError{Message: "omp produced no completed assistant response"}
	}
	if exit != 0 {
		return UsageError{Message: "omp exited " + strconv.FormatInt(exit, 10)}
	}
	if !rt.Equal(parsed.Reason.AsString(), new("stop")) {
		return UsageError{Message: "omp stopped with " + orderedJSON(parsed.Reason) + "; partial output rejected"}
	}
	findings, err := rvParseFindings(parsed.Text)
	if err != nil {
		failure := err.(UsageError)
		return UsageError{Message: "malformed JSON: " + failure.Message}
	}
	fields.Insert("findings", findings)
	fields.Insert("status", cockpitStr("valid"))
	*row = rulesObj(fields)
	return nil
}
