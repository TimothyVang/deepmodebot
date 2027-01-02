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

type TraceEvent struct {
	Tool       string  `json:"tool,required"`
	Command    string  `json:"command,required"`
	ExitCode   *int32  `json:"exit_code"`
	OutputHash *string `json:"output_hash"`
	Index      int     `json:"index,required"`
}

type ParsedTranscript struct {
	Format         string       `json:"format,required"`
	Events         []TraceEvent `json:"events"`
	AssistantTexts []string     `json:"assistant_texts"`
}

func traceReadRows(h *Host, path string) ([]jsonx.Value, error) {
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		detail := gateMapError(failure.Kind)
		if failure.Kind == sys.NotFound {
			if sys.Target() == sys.Windows {
				detail = "The system cannot find the file specified. (os error 2)"
			} else {
				detail = "No such file or directory (os error 2)"
			}
		}
		return nil, DbError{Message: "cannot read transcript: " + detail}
	}
	raw, err := rt.Text(data)
	if err != nil {
		return nil, DbError{Message: "transcript is not valid UTF-8"}
	}
	if strings.HasPrefix(raw, "\ufeff") {
		raw = raw[3:len(raw)]
	}
	var rows []jsonx.Value
	n := 0
	for _, line := range rt.Split(raw, "\n") {
		n++
		if rt.Trim(line) == "" {
			continue
		}
		row, err := jsonx.Parse(line)
		if err != nil {
			return nil, DbError{Message: "transcript line " + strconv.Itoa(n) + " is not valid JSON"}
		}
		if !row.IsObject() {
			return nil, DbError{Message: "transcript line " + strconv.Itoa(n) + " is not a JSON object"}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, DbError{Message: "transcript is empty"}
	}
	return rows, nil
}

// Both consumers match a result to the most recent pending call with its ID.
// Keep the original exit width until the trace view applies its i32 policy.
type MessageCall struct {
	Tool       string
	Index      int
	Event      WorkerEvent
	Structured bool
}

type MessageLog struct {
	Calls   []MessageCall
	Texts   []string
	Pending rt.Map[string, rt.Tuple2[int, bool]]
}

func messageAssistant(log *MessageLog, msg jsonx.Value, index int, omp bool) {
	v, _ := msg.Get("content")
	if found := v.AsString(); found != nil {
		log.Texts = append(log.Texts, *found)
		return
	}
	for _, block := range rulesRows(msg, "content") {
		messageAssistantBlock(log, index, omp, block)
	}
}

func messageAssistantBlock(log *MessageLog, index int, omp bool, block jsonx.Value) {
	tag := wsStateText(block, "type")
	if tag == "text" {
		v2, _ := block.Get("text")
		if found2 := v2.AsString(); found2 != nil {
			log.Texts = append(log.Texts, *found2)
		}
		return
	}
	tool := wsStateText(block, "name")
	if omp && (tag != "toolCall" || tool != "bash") {
		return
	}
	if !omp && (tag != "tool_use" || tool != "Bash" && tool != "PowerShell") {
		return
	}
	var v3 string
	if omp {
		v3 = "arguments"
	} else {
		v3 = "input"
	}
	input, _ := block.Get(v3)
	v4, _ := input.Get("command")
	found2 := v4.AsString()
	if found2 == nil {
		return
	}
	command := *found2
	v5, _ := block.Get("id")
	if found3 := v5.AsString(); found3 != nil {
		ok7 := !omp
		if ok7 {
			v6, _ := input.Get("run_in_background")
			ok7 = rt.Or(v6.AsBool(), false)
		}
		background := ok7
		log.Pending.Insert(*found3, rt.Tuple2[int, bool]{A: len(log.Calls), B: background})
	}
	log.Calls = append(log.Calls, MessageCall{Tool: tool, Index: index, Event: WorkerEvent{Command: command}})
}

func messageResult(log *MessageLog, block jsonx.Value, omp, interrupted bool) {
	var v string
	if omp {
		v = "toolCallId"
	} else {
		v = "tool_use_id"
	}
	v2, _ := block.Get(v)
	found := v2.AsString()
	if found == nil {
		return
	}
	id := *found
	found2 := log.Pending.Remove(id)
	if found2 == nil {
		return
	}
	pos, background := (*found2).A, (*found2).B
	text := workerContent(block)
	log.Calls[pos].Event.Digest = workerDigest(text)
	if background || interrupted {
		return
	}
	log.Calls[pos].Event.Exit = workerExit(omp, block, text)
	ok4 := omp
	if ok4 {
		v3, _ := block.Get("details")
		v4, _ := v3.Get("exitCode")
		ok4 = v4.AsInt64() != nil
	}
	log.Calls[pos].Structured = ok4
}

func messageLog(rows []jsonx.Value, omp bool) MessageLog {
	log := MessageLog{}
	for index := range len(rows) {
		var row jsonx.Value = rows[index]
		kind := wsStateText(row, "type")
		if omp && kind != "message" {
			continue
		}
		msg, _ := row.Get("message")
		var role string
		if omp {
			role = wsStateText(msg, "role")
		} else {
			role = kind
		}
		if role == "assistant" {
			messageAssistant(&log, msg, index, omp)
		} else if omp && role == "toolResult" {
			messageResult(&log, msg, true, false)
		} else if !omp && role == "user" {
			result, _ := row.Get("toolUseResult")
			v, _ := result.Get("interrupted")
			interrupted := rt.Or(v.AsBool(), false)
			for _, block := range rulesRows(msg, "content") {
				if wsStateText(block, "type") == "tool_result" {
					messageResult(&log, block, false, interrupted)
				}
			}
		}
	}
	return log
}

func traceMessageExit(exit *int64, structured bool) *int32 {
	if exit == nil {
		return nil
	}
	code := *exit
	if code >= -2147483648 && code <= 2147483647 {
		return new(int32(code))
	}
	// Structured OMP status is cast from i64. Textual captures must themselves fit i32.
	if !structured {
		return nil
	}
	low := code % 4294967296
	if low > 2147483647 {
		low -= 4294967296
	}
	if low < -2147483648 {
		low += 4294967296
	}
	return new(int32(low))
}

func traceMessages(rows []jsonx.Value, fmtValue string) ParsedTranscript {
	log := messageLog(rows, fmtValue == "omp")
	var events []TraceEvent
	for _, call := range log.Calls {
		var outputHash *string
		if call.Event.Digest == "" {
			outputHash = nil
		} else {
			outputHash = new(call.Event.Digest)
		}
		exitCode := traceMessageExit(call.Event.Exit, call.Structured)
		events = append(events, TraceEvent{Tool: call.Tool, Command: call.Event.Command, Index: call.Index, OutputHash: outputHash, ExitCode: exitCode})
	}
	return ParsedTranscript{Format: fmtValue, Events: events, AssistantTexts: log.Texts}
}

func tracePlanner(row jsonx.Value) bool {
	v, _ := row.Get("tool_calls")
	return v.IsList() || wsStateText(row, "source") == "MODEL" && wsStateText(row, "type") == "PLANNER_RESPONSE"
}

func traceBatchResult(content string, status, marker Pattern) *rt.Tuple2[int32, string] {
	lines := rt.Split(content, "\n")
	for i := range len(lines) {
		found := findRule(status, lines[i], 0)
		if found == nil {
			continue
		}
		code, err := rt.ParseInt(found.Groups[1], int32(math.MaxInt32))
		if err != nil {
			code = 1
		}
		var start int
		end := len(lines)
		found2 := false
		for j := i + 1; j < end; j++ {
			if j+1 < len(lines) && findRule(marker, lines[j], 0) != nil {
				start = j + 1
				found2 = true
				break
			}
		}
		if !found2 {
			start = i + 1
		}
		return new(rt.Tuple2[int32, string]{A: code, B: workerDigest(strings.Join(slices.Clone(lines[start:len(lines)]), "\n"))})
	}
	return nil
}

func traceBatchResults(rows []jsonx.Value, index *int, status, marker Pattern) []rt.Tuple2[int32, string] {
	var results []rt.Tuple2[int32, string]
	for *index < len(rows) && !tracePlanner(rows[*index]) {
		content, _ := rows[*index].Get("content")
		if found := content.AsString(); found != nil {
			if found2 := traceBatchResult(*found, status, marker); found2 != nil {
				results = append(results, *found2)
			}
		}
		*index++
	}
	return results
}

func traceAntigravity(rows []jsonx.Value) ParsedTranscript {
	parsed := ParsedTranscript{Format: "antigravity"}
	status := compileRule(`^Command exited with code (-?\d+)\.?[ \t]*$`)
	marker := compileRule("^Command output:[ \\t]*\\r?$")
	index := 0
	for index < len(rows) {
		var row jsonx.Value = rows[index]
		callIndex := index
		index++
		if !tracePlanner(row) {
			continue
		}
		v, _ := row.Get("content")
		if found := v.AsString(); found != nil {
			parsed.AssistantTexts = append(parsed.AssistantTexts, *found)
		}
		v2, _ := row.Get("tool_calls")
		if !v2.IsList() {
			continue
		}
		start := len(parsed.Events)
		for _, call := range rulesRows(row, "tool_calls") {
			if wsStateText(call, "name") != "run_command" {
				continue
			}
			args, _ := call.Get("args")
			v3, _ := args.Get("CommandLine")
			found2 := v3.AsString()
			if found2 == nil {
				continue
			}
			command := *found2
			parsed.Events = append(parsed.Events, TraceEvent{Tool: "run_command", Command: command, Index: callIndex})
		}
		results := traceBatchResults(rows, &index, status, marker)
		// Batch results lack IDs. Only a one-to-one count permits positional association.
		if len(results) == len(parsed.Events)-start {
			for j := range len(results) {
				pair := results[j]
				code, digest := pair.A, pair.B
				parsed.Events[start+j].ExitCode = new(code)
				parsed.Events[start+j].OutputHash = new(digest)
			}
		}
	}
	return parsed
}

func traceParse(h *Host, path, fmtValue string) (ParsedTranscript, error) {
	if !ciIn([]string{"auto", "omp", "claude", "antigravity"}, fmtValue) {
		return ParsedTranscript{}, DbError{Message: "unknown transcript format: " + fmtValue}
	}
	rows, err := traceReadRows(h, path)
	if err != nil {
		return ParsedTranscript{}, err
	}
	resolved, err := workerFormat(rows, fmtValue)
	if err != nil {
		failure := err.(UsageError)
		return ParsedTranscript{}, DbError{Message: rt.Replace(failure.Message, "--transcript-format", "--format")}
	}
	if resolved == "antigravity" {
		return traceAntigravity(rows), nil
	}
	return traceMessages(rows, resolved), nil
}
