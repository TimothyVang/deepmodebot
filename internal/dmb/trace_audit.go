package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LoopRecord struct {
	Command    string
	ExitCode   int32
	OutputHash *string
	Failures   int
	FirstIndex int
	LastIndex  int
	Resolved   bool
}

type ReceiptCheck struct {
	Cmd      string
	ExitCode int32
}

func traceFindLoops(events []TraceEvent, threshold int) []LoopRecord {
	var active rt.Map[string, int]
	var records []LoopRecord
	var reached []int
	for _, event := range events {
		if event.ExitCode == nil {
			continue
		}
		code := *event.ExitCode
		if code == 0 {
			active = traceCloseLoops(active, records, event)
			continue
		}
		command := workerNorm(event.Command)
		key := jsonx.Encode(command) + ":" + jsonx.Encode(event.OutputHash)
		slot, ok := active.Get(key)
		if !ok {
			slot = len(records)
		}
		if slot == len(records) {
			active.Insert(key, slot)
			records = append(records, LoopRecord{Command: command, ExitCode: code, OutputHash: event.OutputHash, FirstIndex: event.Index, LastIndex: event.Index})
		}
		records[slot].Failures++
		records[slot].LastIndex = event.Index
		if records[slot].Failures == threshold {
			reached = append(reached, slot)
		}
	}
	var out []LoopRecord
	for _, slot := range reached {
		out = append(out, records[slot])
	}
	return out
}

func traceCloseLoops(active rt.Map[string, int], records []LoopRecord, event TraceEvent) rt.Map[string, int] {
	for _, key := range slices.Clone(active.Keys()) {
		slot, ok := active.Get(key)
		if !ok {
			continue
		}
		found := traceMatchCommand(records[slot].Command, event.Command)
		if found == nil {
			continue
		}
		hit := *found
		if hit.Masked {
			continue
		}
		_ = rt.Or(active.Remove(key), slot)
		records[slot].Resolved = true

	}
	return active
}

func traceClaimIssue(events []TraceEvent, check ReceiptCheck) *string {
	claimed := check.ExitCode
	ran := false
	terminal := false
	unmasked := false
	var last *int32
	for _, event := range events {
		found := traceMatchCommand(check.Cmd, event.Command)
		if found == nil {
			continue
		}
		hit := *found
		ran = true
		if !hit.Terminal {
			continue
		}
		terminal = true
		if hit.Masked {
			continue
		}
		unmasked = true
		if event.ExitCode != nil {
			if *event.ExitCode == claimed {
				return nil
			}
			last = new(*event.ExitCode)
		}
	}
	cmd := workerClip(workerNorm(check.Cmd))
	if !ran {
		return new("receipt-check-not-run: " + cmd)
	}
	if !terminal {
		return new("receipt-exit-unverified: " + cmd + " only ran non-terminally; exit code " + strconv.Itoa(int(claimed)) + " was never directly observed")
	}
	if !unmasked {
		return new("receipt-exit-masked: " + cmd + " claimed " + strconv.Itoa(int(claimed)) + " but every matching run masks exit status")
	}
	if last != nil {
		code := *last
		return new("receipt-exit-mismatch: " + cmd + " claimed " + strconv.Itoa(int(claimed)) + " saw " + strconv.Itoa(int(code)))
	}
	return new("receipt-exit-unknown: " + cmd + " claimed " + strconv.Itoa(int(claimed)) + " but matching runs had no recorded exit code")
}

func traceCheckClaims(events []TraceEvent, checks []ReceiptCheck) []string {
	var issues []string
	for _, check := range checks {
		if found := traceClaimIssue(events, check); found != nil {
			issues = append(issues, *found)
		}
	}
	return issues
}

// Match the signed 32-bit exit-code representation used by transcript events.
func traceReceiptCode(raw int64) int32 {
	code := raw % 4294967296
	if code > 2147483647 {
		code -= 4294967296
	}
	if code < -2147483648 {
		code += 4294967296
	}
	return int32(code)
}

func traceReceiptChecks(texts []string) []ReceiptCheck {
	var latest []ReceiptCheck
	for _, text := range texts {
		latest = traceReceiptBlock(latest, text)
	}
	return latest
}

func traceReceiptBlock(latest []ReceiptCheck, text string) []ReceiptCheck {
	fenced := false
	var body strings.Builder
	for _, line := range rt.Lines(text) {
		marker := mdTrim(line, " \t")
		if !fenced {
			if marker == "```json" {
				fenced = true
				body.Reset()
			}
			continue
		}
		if marker != "```" {
			body.WriteString(line + "\n")
			continue
		}
		fenced = false
		value, err := jsonx.Parse(body.String())
		if err != nil {
			continue
		}
		v, _ := value.Get("checks_ran")
		if !v.IsList() {
			continue
		}
		latest = []ReceiptCheck{}
		for _, check := range rulesRows(value, "checks_ran") {
			cmd := boardDisplay(check, "cmd", "")
			number, _ := check.Get("exit_code")
			if rt.Trim(cmd) == "" || !evalInteger(number) {
				continue
			}
			found := number.AsInt64()
			if found == nil {
				continue
			}
			raw := *found
			latest = append(latest, ReceiptCheck{Cmd: cmd, ExitCode: traceReceiptCode(raw)})
		}
	}
	return latest
}

func traceSummary(trace ParsedTranscript) jsonx.Value {
	loops := traceFindLoops(trace.Events, 3)
	claims := traceReceiptChecks(trace.AssistantTexts)
	unresolved := 0
	for _, record := range loops {
		if !record.Resolved {
			unresolved++
		}
	}
	unmatched := len(traceCheckClaims(trace.Events, claims))
	raw := "{\"events\":" + strconv.Itoa(len(trace.Events)) + ",\"format\":" + jsonx.Encode(trace.Format) + ",\"loops\":" + strconv.Itoa(len(loops)) + ",\"unmatched_claims\":" + strconv.Itoa(unmatched) + ",\"unresolved_loops\":" + strconv.Itoa(unresolved) + "}"
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func traceFindings(h *Host, path, fmtValue string) (jsonx.Value, error) {
	v, err := traceParse(h, path, fmtValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	return traceSummary(v), nil
}

func traceAuditCLI(h *Host, args []string) (byte, error) {
	first, _ := rt.At(args, 0)
	if len(args) == 0 || first == "-h" || first == "--help" || first == "help" {
		if err := h.Stdio.Write([]byte("usage: trace-audit <PATH> [--format auto|omp|claude|antigravity]\n")); err != nil {
			return 0, err
		}
		if len(args) == 0 {
			return 2, nil
		}
		return 0, nil
	}
	var path *string
	fmtValue := "auto"
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--format" {
			v, ok2 := rt.At(args, i)
			if !ok2 {
				h.Stdio.Eprintln("missing value for --format")
				return 2, nil
			}
			fmtValue = v
			i++
		} else {
			if arg == "--json" {
				continue
			}
			if !strings.HasPrefix(arg, "--") && path == nil {
				path = new(arg)
			} else {
				h.Stdio.Eprintln("trace-audit: unknown arg " + simDebug(arg))
				return 2, nil
			}
		}
	}
	if path == nil {
		h.Stdio.Eprintln("trace-audit requires a transcript PATH")
		return 2, nil
	}
	source := *path
	result, err := traceFindings(h, source, fmtValue)
	if err != nil {
		failure := err.(DbError)
		if err := h.Stdio.Write([]byte(`{"ok":false,"reason":` + jsonx.Encode(failure.Message) + "}\n")); err != nil {
			return 0, err
		}
		return 1, nil
	}
	fields := decisionFields(result)
	fields.Insert("ok", jsonx.Bool(true))
	if err := h.Stdio.Write([]byte(orderedJSON(rulesObj(fields)) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
