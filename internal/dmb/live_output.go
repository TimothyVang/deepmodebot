package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LiveResult struct {
	Answer       string
	Error        string
	GateVerdicts []string
	Harness      string
	Model        string
	Provider     string
	Route        *RunRoute
	RunID        string
	Status       string
	ThreadID     string
	TotalTokens  int64
	WorktreePath string
}

func truncateChars(text string, limit int) string {
	prefixValue := firstChars(text, limit)
	if len(prefixValue) < len(text) {
		return prefixValue + "..."
	}
	return prefixValue
}

func updateLine(event StreamEvent) string {
	if event.Kind == "tool_call" {
		var tool string
		if event.ToolName == "" {
			tool = "tool"
		} else {
			tool = event.ToolName
		}
		var detail string
		if event.Command == "" {
			detail = event.FilePath
		} else {
			detail = event.Command
		}
		if detail == "" {
			return "[tool] " + tool
		}
		return "[tool] " + tool + " " + truncateChars(detail, 120)
	}
	if event.Kind == "status" && !(rt.Trim(event.Text) == "") {
		return "[status] " + truncateChars(rt.Trim(event.Text), 160)
	}
	return ""
}

func showUpdate(h *Host, event StreamEvent) {
	line := updateLine(event)
	if !(line == "") {
		h.Stdio.Eprintln(line)
	}
}

func gateLine(decision GateDecision) string {
	passed := 0
	var failed []string
	for _, result := range decision.Results {
		if result.OK {
			passed++
		} else {
			failed = append(failed, result.Name)
		}
	}
	var note string
	if len(failed) == 0 {
		note = ""
	} else {
		note = ", failed: " + strings.Join(failed, ", ")
	}
	return "[gate] action=" + decision.Action + " (" + strconv.Itoa(passed) + "/" + strconv.Itoa(len(decision.Results)) + " ok" + note + ")"
}

func showGate(h *Host, attempt int32, decision GateDecision) {
	h.Stdio.Eprintln(gateLine(decision))
}

// Verdict rows are already encoded by the Studio store. Keep them as JSON objects.
func resultJSON(result LiveResult) string {
	parts := []string{"\"answer\":" + jsonx.Encode(result.Answer), "\"error\":" + jsonx.Encode(result.Error), "\"gate_verdicts\":[" + strings.Join(result.GateVerdicts, ",") + "]", "\"harness\":" + jsonx.Encode(result.Harness), "\"model\":" + jsonx.Encode(result.Model), "\"ok\":" + jsonx.Encode(result.Status == "success"), "\"provider\":" + jsonx.Encode(result.Provider), "\"route\":" + jsonx.Encode(result.Route), "\"run_id\":" + jsonx.Encode(result.RunID), "\"status\":" + jsonx.Encode(result.Status), "\"thread_id\":" + jsonx.Encode(result.ThreadID), "\"total_tokens\":" + strconv.FormatInt(result.TotalTokens, 10), "\"worktree_path\":" + jsonx.Encode(result.WorktreePath)}
	return prettyJSON("{" + strings.Join(parts, ",") + "}")
}

func emitResult(h *Host, result LiveResult, json bool) (byte, error) {
	ok := result.Status == "success"
	if json {
		if err := h.Stdio.Write([]byte(resultJSON(result) + "\n")); err != nil {
			return 0, err
		}
	} else {
		if ok || !(result.Answer == "") && result.Answer != result.Error {
			if err := h.Stdio.Write([]byte(result.Answer + "\n")); err != nil {
				return 0, err
			}
		}
		if !ok {
			var errorValue string
			if result.Error == "" {
				errorValue = "run failed verification gates"
			} else {
				errorValue = result.Error
			}
			h.Stdio.Eprintln("deepmode run failed (thread=" + firstChars(result.ThreadID, 8) + ", run=" + firstChars(result.RunID, 8) + "): " + errorValue)
		}
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}

type LiveError struct {
	Error    string    `json:"error,required"`
	OK       bool      `json:"ok"`
	Route    *RunRoute `json:"route"`
	RunID    string    `json:"run_id,required"`
	Status   string    `json:"status"`
	ThreadID string    `json:"thread_id,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LiveError) SetDefaults() {
	v.Status = "error"
}

func emitError(h *Host, threadID string, runID, errorValue string, route *RunRoute, json bool) (byte, error) {
	if json {
		data := LiveError{ThreadID: threadID, RunID: runID, Error: errorValue, Route: rt.Clone(route), Status: "error"}
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(data)) + "\n")); err != nil {
			return 0, err
		}
	} else {
		h.Stdio.Eprintln("deepmode run: " + errorValue)
	}
	return 1, nil
}
