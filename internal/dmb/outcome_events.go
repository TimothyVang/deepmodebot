package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type OutcomeTrace struct {
	Reply   string
	Cost    float64
	Models  []string
	Calls   []jsonx.Value
	Retries int
	Denials int
	Tokens  *int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OutcomeTrace) SetDefaults() {
	v.Tokens = new(0)
}

// Quantize to four decimal places using the exact binary mantissa, so a
// halfway decimal is rounded to even without first rounding cost*10000.
func outcomeRoundCost(cost float64) float64 {
	bits := int(math.Float64bits(math.Abs(cost)))
	exponent := bits >> 52
	if exponent >= 1071 {
		return cost
	}
	if exponent <= 1007 {
		return 0.0
	}
	shift := 1071 - exponent
	one := 1
	unit := one << shift
	scaled := (bits&0xfffffffffffff | 0x10000000000000) * 625
	whole := scaled >> shift
	rem := scaled & (unit - 1)
	if rem > unit/2 || rem == unit/2 && whole&1 != 0 {
		whole++
	}
	rounded, err := rt.ParseFloat(strconv.Itoa(whole) + "e-4")
	if err != nil {
		rounded = math.Abs(cost)
	}
	if cost < 0.0 {
		return -rounded
	}
	return rounded
}

func outcomeEventCost(value jsonx.Value) (float64, error) {
	if !simTruthy(value) {
		return 0.0, nil
	}
	if rt.Equal(value.AsBool(), new(true)) {
		return 1.0, nil
	}
	errorValue := UsageError{Message: "invalid event cost"}
	found := value.AsFloat()
	if found == nil {
		v, err := rt.ParseFloat(rt.Trim(rt.Or(value.AsString(), "")))
		if err != nil {
			return 0, errorValue
		}
		found = new(v)
	}
	cost := *found
	if !rt.IsFinite(cost) {
		return 0, errorValue
	}
	return cost, nil
}

func outcomeMessageTokens(usage jsonx.Value) *int {
	tokens, _ := usage.Get("totalTokens")
	total := 0
	if tokens.IsNull() {
		for _, name := range []string{"input", "output", "cacheRead", "cacheWrite"} {
			count, ok2 := usage.Get(name)
			if !ok2 {
				if strings.HasPrefix(name, "cache") {
					continue
				}
				return nil
			}
			found := count.AsInt()
			if found == nil {
				return nil
			}
			n := *found
			if n > math.MaxInt-total {
				return nil
			}
			total += n
		}
	} else {
		found := tokens.AsInt()
		if found == nil {
			return nil
		}
		total = *found
	}
	if total == 0 {
		return nil
	}
	return new(total)
}

func outcomeToolCall(part jsonx.Value, helper *string) jsonx.Value {
	args, _ := part.Get("arguments")
	if !simTruthy(args) {
		v, _ := part.Get("input")
		args = v
	}
	if !simTruthy(args) {
		args = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("args", args)
	v2, _ := part.Get("name")
	fields.Insert("name", v2)
	if helper != nil {
		fields.Insert("helper", cockpitStr(*helper))
	}
	return rulesObj(fields)
}

func outcomeUsageTokens(trace *OutcomeTrace, usage jsonx.Value, observe bool) {
	if observe && trace.Tokens != nil {
		total := *trace.Tokens
		trace.Tokens = nil
		if found := outcomeMessageTokens(usage); found != nil && *found <= math.MaxInt-total {
			trace.Tokens = new(total + *found)
		}
	}
}

func outcomeAbsorb(trace *OutcomeTrace, event jsonx.Value, helper *string, observe bool) (float64, error) {
	if !event.IsObject() {
		if observe {
			trace.Tokens = nil
		}
		return 0.0, nil
	}
	kind := rt.Or(hookString(event, "type"), "")
	if observe {
		if kind == "auto_retry_start" || kind == "retry_start" {
			trace.Retries++
		}
		if kind == "tool_denied" || kind == "permission_denied" {
			trace.Denials++
		}
	}
	if kind != "message_end" && kind != "message" {
		return 0.0, nil
	}
	msg, _ := event.Get("message")
	if !rt.Equal(hookString(msg, "role"), new("assistant")) {
		return 0.0, nil
	}
	usage, _ := msg.Get("usage")
	outcomeUsageTokens(trace, usage, observe)
	provider := rt.Or(hookString(msg, "provider"), "None")
	model := rt.Or(hookString(msg, "model"), "None")
	id := provider + "/" + model
	if !slices.Contains(trace.Models, id) {
		trace.Models = append(trace.Models, id)
	}
	v, _ := usage.Get("cost")
	v2, _ := v.Get("total")
	cost, err := outcomeEventCost(v2)
	if err != nil {
		return 0, err
	}
	var text strings.Builder
	for _, part := range rulesRows(msg, "content") {
		tag := rt.Or(hookString(part, "type"), "")
		if tag == "text" && helper == nil {
			text.WriteString(rt.Or(hookString(part, "text"), ""))
		}
		if tag == "toolCall" || tag == "tool_use" {
			trace.Calls = append(trace.Calls, outcomeToolCall(part, helper))
		}
	}
	if !(outcomeTrim(text.String()) == "") {
		trace.Reply = text.String()
	}
	return cost, nil
}

func outcomeEventChunk(trace *OutcomeTrace, line *[]byte, chunk []byte, n int, path string, helper *string, observe bool, cost *float64) error {
	start := 0
	for i := range n + 1 {
		if i < n && chunk[i] != 10 {
			continue
		}
		var end int
		if i < n {
			end = i + 1
		} else {
			end = i
		}
		if len(*line)+end-start > 33554432 {
			return UsageError{Message: path + ": event line exceeds 32 MiB"}
		}
		*line = append(*line, chunk[start:end]...)
		start = end
		if i == n && n != 0 || len(*line) == 0 {
			continue
		}
		event, err := jsonx.Parse(rt.Lossy(*line))
		if err != nil {
			event = jsonx.Value{}
		}
		v, err := outcomeAbsorb(trace, event, helper, observe)
		if err != nil {
			return err
		}
		*cost += v
		*line = (*line)[:0]
	}
	return nil
}

func outcomeEventsFile(h *Host, trace *OutcomeTrace, path string, helper *string, observe bool) error {
	file, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		failure := err.(sys.IoError)
		if !observe && failure.Kind == sys.NotFound {
			return nil
		}
		return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(file)
	}()
	var cost float64
	chunk := []byte(nil)
	line := []byte(nil)
	for {
		chunk = chunk[:0]
		n, err := h.Fs.ReadSomeMax(file, &chunk, 65536)
		if err != nil {
			failure := err.(sys.IoError)
			return UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
		if err := outcomeEventChunk(trace, &line, chunk, n, path, helper, observe, &cost); err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	rounded := outcomeRoundCost(cost)
	if helper != nil {
		trace.Cost = outcomeRoundCost(trace.Cost + rounded)
	} else {
		trace.Cost = rounded
	}
	return nil
}

func outcomeHelpers(h *Host, folder string) ([]string, error) {
	sessions, err := workflowInside(h, folder, "sessions")
	if err != nil {
		return nil, err
	}
	return outcomeHelperPaths(h, sessions)
}

func outcomeHelperPaths(h *Host, sessions string) ([]string, error) {
	if !wsIsDir(h, sessions) {
		return nil, nil
	}
	paths, err := outcomeListHelperPaths(h, sessions)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: failure.Path + ": " + gateMapError(failure.Kind)}
	}
	if sys.Target() == sys.Windows {
		slices.SortStableFunc(paths, func(a string, b string) int {
			return gatePathOrder(httpCatalogLower(rt.Replace(a, "\\", "/")), httpCatalogLower(rt.Replace(b, "\\", "/")))
		})
	} else {
		slices.SortStableFunc(paths, gatePathOrder)
	}
	return paths, nil
}

func outcomeListHelperPaths(h *Host, sessions string) ([]string, error) {
	dirs, err := h.Fs.List(sessions)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, session := range dirs {
		if session.Kind != sys.KindDir {
			continue
		}
		dir := nativeJoin(sessions, session.Name)
		entries, err := h.Fs.List(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Kind != sys.KindFile {
				continue
			}
			name := entry.Name
			if sys.Target() == sys.Windows {
				name = rt.AsciiLower(name)
			}
			if strings.HasSuffix(name, ".jsonl") {
				paths = append(paths, nativeJoin(dir, entry.Name))
			}
		}
	}
	return paths, nil
}

func outcomeReadTrace(h *Host, folder string, observe bool) (OutcomeTrace, error) {
	trace := OutcomeTrace{Tokens: new(0)}
	v, err := workflowInside(h, folder, "events.jsonl")
	if err != nil {
		return OutcomeTrace{}, err
	}
	if err := outcomeEventsFile(h, &trace, v, nil, observe); err != nil {
		return OutcomeTrace{}, err
	}
	v2, err := outcomeHelpers(h, folder)
	if err != nil {
		return OutcomeTrace{}, err
	}
	for _, path := range v2 {
		file, err := rt.FileNameIn(rt.HostFlavor(), path)
		if err != nil {
			return OutcomeTrace{}, UsageError{Message: "invalid helper name"}
		}
		var name string
		if len(file) == 6 {
			name = file
		} else {
			name = file[:len(file)-6]
		}
		if err := outcomeEventsFile(h, &trace, path, new(name), observe); err != nil {
			return OutcomeTrace{}, err
		}
	}
	rt.Sort(trace.Models)
	trace.Reply = outcomeTrim(trace.Reply)
	if rt.Equal(trace.Tokens, new(0)) {
		trace.Tokens = nil
	}
	return trace, nil
}
