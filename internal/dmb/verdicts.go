package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type GateResult struct {
	Name     string   `json:"name,required"`
	OK       bool     `json:"ok"`
	ExitCode int32    `json:"exit_code"`
	Output   string   `json:"output"`
	Problems []string `json:"problems,omitempty"`
}

type GateDecision struct {
	Action      string       `json:"action,required"`
	Skipped     bool         `json:"skipped"`
	Message     string       `json:"message"`
	Fingerprint string       `json:"fingerprint,omitempty"`
	Results     []GateResult `json:"results,omitempty"`
}

// Keep serialization order identical to the Studio fingerprint input.
type FailureKey struct {
	N string   `json:"n,required"`
	C int32    `json:"c,required"`
	P []string `json:"p,required"`
}

func gateFingerprint(results []GateResult) string {
	var keys []FailureKey
	for _, r := range results {
		if r.OK {
			continue
		}
		problems := slices.Clone(r.Problems)
		rt.Sort(problems)
		keys = append(keys, FailureKey{N: r.Name, C: r.ExitCode, P: problems})
	}
	digest := hex.EncodeToString(rt.SHA256([]byte(jsonx.Encode(keys))))
	return digest[:16]
}

func gateFailures(results []GateResult) []string {
	var lines []string
	for _, r := range results {
		if r.OK {
			continue
		}
		if len(r.Problems) == 0 {
			out := rt.Trim(r.Output)
			start := 0
			if len(out) > 400 {
				start = len(out) - 400
				for start < len(out) && rt.FloorCharBoundary(out, start) != start {
					start++
				}
			}
			lines = append(lines, "- ["+r.Name+"] exited "+strconv.Itoa(int(r.ExitCode))+": "+out[start:len(out)])
		} else {
			for _, p := range r.Problems {
				lines = append(lines, "- ["+r.Name+"] "+p)
			}
		}
	}
	return lines
}

func decideGates(results []GateResult, prior []string, rejections int32, maxRejections, stallLimit int32) GateDecision {
	lines := gateFailures(results)
	if len(lines) == 0 {
		return GateDecision{Action: "allow", Message: "All Deepmode gates passed.", Results: rt.Clone(results)}
	}
	fingerprint := gateFingerprint(results)
	var repeats int32 = 1
	for _, prev := range prior {
		if prev == fingerprint {
			repeats++
		}
	}
	summary := strings.Join(lines, "\n")
	var reason string
	if repeats >= stallLimit {
		reason = "identical gate failure repeated"
	} else if rejections+1 >= maxRejections {
		reason = "rejection cap " + strconv.Itoa(int(maxRejections)) + " reached"
	} else {
		reason = ""
	}
	if !(reason == "") {
		return GateDecision{
			Action:      "stop",
			Fingerprint: fingerprint,
			Results:     rt.Clone(results),
			Message:     "DEEPMODE GATE STOPPED (" + reason + "). Work is NOT verified. Unresolved:\n" + summary,
		}
	}
	return GateDecision{
		Action:      "retry",
		Fingerprint: fingerprint,
		Results:     rt.Clone(results),
		Message:     "Deepmode completion gate rejected this turn. Fix the issues below and re-run verification:\n" + summary,
	}
}

func receiptAssignment(token string) bool {
	for i := range len(token) {
		b := token[i]
		if b == 61 {
			return i > 0
		}
		if b != 95 && !(b >= 65 && b <= 90) && !(b >= 97 && b <= 122) && !(i > 0 && b >= 48 && b <= 57) {
			return false
		}
	}
	return false
}

func receiptEscapable(quote, next uint32) bool {
	if quote == 39 {
		return false
	}
	if quote == 34 {
		return next == 34 || next == 92 || next == 36 || next == 96
	}
	switch next {
	case 39, 34, 59, 38, 124, 35, 92:
		return true
	default:
		return rt.IsSpace(next)
	}
}

// A receipt ignores display-only commands and leading environment assignments.
// Unlike worker checks it stops at the first fallback and keeps single '&' literal.
func receiptCommand(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	subject := rt.AsciiLower(tokens[0])
	switch subject {
	case "echo", "printf", "true", ":", "rem":
		return false
	default:
		return true
	}
}

func receiptSeparator(command string, i int) bool {
	subject := command[i]
	switch subject {
	case 10, 13, 59, 124:
		return true
	case 38:
		return i+1 < len(command) && command[i+1] == 38
	default:
		return false
	}
}

// Leave the boundary for the caller. Unterminated quotes consume the rest
// of the input, preserving the receipt parser's permissive behavior.
func receiptCharacter(c uint32, command string, i *int, quote *uint32, token *string) bool {
	if *quote != 0 {
		if c == *quote {
			*quote = 0
		} else {
			*token += string(rune(c))
		}
	} else if c == 34 || c == 39 {
		if c == 34 {
			*quote = 34
		} else {
			*quote = 39
		}
	} else {
		if c == 35 && *token == "" {
			for *i < len(command) && command[*i] != 10 {
				*i++
			}
			return false
		}
		*token += string(rune(c))
	}
	return true
}

func receiptEscape(command string, i *int, quote uint32, token *string) bool {
	if *i < len(command) {
		next := rt.DecodeChar(command, *i)
		if receiptEscapable(quote, next.C) {
			*token += string(rune(next.C))
			*i += next.Len
			return true
		}
	}
	return false
}

func receiptWord(command string, i *int) string {
	token := ""
	var quote uint32
	for *i < len(command) {
		decoded := rt.DecodeChar(command, *i)
		c := decoded.C
		if quote == 0 && (receiptSeparator(command, *i) || rt.IsSpace(c)) {
			break
		}
		*i += decoded.Len
		if c == 92 && receiptEscape(command, i, quote, &token) {
			continue
		}
		if !receiptCharacter(c, command, i, &quote, &token) {
			break
		}
	}
	return token
}

func receiptSegments(command string) [][]string {
	var parts [][]string
	var tokens []string
	i := 0
	for i < len(command) {
		token := receiptWord(command, &i)
		if !(token == "") && (!(len(tokens) == 0) || !receiptAssignment(token)) {
			tokens = append(tokens, token)
		}
		if i == len(command) {
			break
		}
		if !receiptSeparator(command, i) {
			i += rt.DecodeChar(command, i).Len
			continue
		}
		if receiptCommand(tokens) {
			parts = append(parts, tokens)
		}
		tokens = []string{}
		separator := command[i]
		i++
		if separator == 124 && i < len(command) && command[i] == 124 {
			break
		}
		if separator == 38 {
			i++
		}
	}
	if receiptCommand(tokens) {
		parts = append(parts, tokens)
	}
	return parts
}

func receiptMatches(actual, claim [][]string) bool {
	if len(claim) == 0 || len(claim) > len(actual) {
		return false
	}
	for start := range len(actual) - len(claim) + 1 {
		found := true
		for j := range len(claim) {
			seg := actual[start+j]
			if len(seg) < len(claim[j]) {
				found = false
				break
			}
			for k := range len(claim[j]) {
				if seg[k] != claim[j][k] {
					found = false
					break
				}
			}
			if !found {
				break
			}
		}
		if found {
			return true
		}
	}
	return false
}

// Match the guard's line delimiters. Only spaces and tabs may pad a fence.
func receiptFence(line, marker string) bool {
	end := len(line)
	if end > 0 && line[end-1] == 13 {
		end--
	}
	start := 0
	for start < end && (line[start] == 32 || line[start] == 9) {
		start++
	}
	for end > start && (line[end-1] == 32 || line[end-1] == 9) {
		end--
	}
	return line[start:end] == marker
}

func receiptChecks(text string) *[]jsonx.Value {
	insideValue := false
	var body strings.Builder
	var result *[]jsonx.Value
	for _, line := range rt.Split(text, "\n") {
		if !insideValue {
			if receiptFence(line, "```json") {
				insideValue = true
				body.Reset()
			}
		} else if receiptFence(line, "```") {
			insideValue = false
			doc, err := jsonx.Parse(body.String())
			if err != nil {
				continue
			}
			found := doc.Lookup("checks_ran")
			if found == nil {
				continue
			}
			var list []jsonx.Value
			if found.IsList() {
				items := found.Items()
				for i := range len(items) {
					list = append(list, items[i])
				}
			}
			result = new(list)
		} else {
			body.WriteString(line)
			body.WriteString("\n")
		}
	}
	return result
}

func receiptSuccess(events []StreamEvent, i int) bool {
	if found := events[i].ExitCode; found != nil {
		return *found == 0
	}
	end := len(events)
	for j := i + 1; j < end; j++ {
		if events[j].Kind == "tool_call" {
			break
		}
		if events[j].Kind == "tool_result" {
			if found2 := events[j].ExitCode; found2 != nil {
				return *found2 == 0
			}
		}
	}
	return false
}

func checkTraceReceipt(events []StreamEvent, finalText string) GateResult {
	found := receiptChecks(finalText)
	if found == nil {
		return GateResult{Name: "trace", OK: true, Output: `{"ok":true,"note":"no receipt block"}`}
	}
	var executed [][][]string
	for i := range len(events) {
		event := events[i]
		if event.Kind == "tool_call" && !(event.Command == "") && receiptSuccess(events, i) {
			executed = append(executed, receiptSegments(event.Command))
		}
	}
	var problems []string
	for _, item := range *found {
		var key string
		if item.Lookup("cmd") != nil {
			key = "cmd"
		} else {
			key = "command"
		}
		found2 := item.Lookup(key)
		if found2 == nil {
			continue
		}
		raw := rt.Or(found2.AsString(), "")
		normalized := strings.Join(rt.Fields(raw), " ")
		if normalized == "" {
			continue
		}
		claim := receiptSegments(raw)
		var found3 bool
		found4 := false
		for _, actual := range executed {
			if receiptMatches(actual, claim) {
				found3 = true
				found4 = true
				break
			}
		}
		if !found4 {
			found3 = false
		}
		if !found3 {
			problems = append(problems, "receipt-check-not-run: "+normalized)
		}
	}
	if len(problems) == 0 {
		return GateResult{Name: "trace", OK: true, Output: "{\"ok\":true}"}
	}
	return GateResult{Name: "trace", ExitCode: 1, Output: strings.Join(problems, "\n"), Problems: problems}
}
