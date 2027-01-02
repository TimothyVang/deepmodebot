package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// A disconnected subscriber must not interrupt run persistence.
func httpEvent(h *Host, name, data string) {
	_ = h.Stdio.Write([]byte("event: " + name + "\ndata: " + data + "\n\n"))
}

func httpUpdateData(ev StreamEvent) string {
	var fields []string
	if !(ev.Command == "") {
		fields = append(fields, "\"command\":"+jsonx.Encode(ev.Command))
	}
	if ev.ExitCode != nil {
		fields = append(fields, "\"exit_code\":"+strconv.Itoa(int(*ev.ExitCode)))
	}
	if !(ev.FilePath == "") {
		fields = append(fields, "\"file_path\":"+jsonx.Encode(ev.FilePath))
	}
	fields = append(fields, "\"kind\":"+jsonx.Encode(ev.Kind))
	if !(ev.Raw == "") {
		fields = append(fields, "\"raw\":"+jsonx.Encode(ev.Raw))
	}
	if !(ev.SessionID == "") {
		fields = append(fields, "\"session_id\":"+jsonx.Encode(ev.SessionID))
	}
	if !(ev.Text == "") {
		fields = append(fields, "\"text\":"+jsonx.Encode(ev.Text))
	}
	fields = append(fields, "\"timestamp\":"+jsonx.Encode(ev.Timestamp))
	if ev.TokensIn != 0 {
		fields = append(fields, "\"tokens_in\":"+strconv.FormatInt(ev.TokensIn, 10))
	}
	if ev.TokensOut != 0 {
		fields = append(fields, "\"tokens_out\":"+strconv.FormatInt(ev.TokensOut, 10))
	}
	if !rt.Equal(ev.ToolInput, jsonx.Value{}) {
		fields = append(fields, "\"tool_input\":"+orderedJSON(ev.ToolInput))
	}
	if !(ev.ToolName == "") {
		fields = append(fields, "\"tool_name\":"+jsonx.Encode(ev.ToolName))
	}
	return "{" + strings.Join(fields, ",") + "}"
}

func httpGateData(decision GateDecision) string {
	fields := []string{"\"action\":" + jsonx.Encode(decision.Action)}
	if !(decision.Fingerprint == "") {
		fields = append(fields, "\"fingerprint\":"+jsonx.Encode(decision.Fingerprint))
	}
	fields = append(fields, "\"message\":"+jsonx.Encode(decision.Message))
	if !(len(decision.Results) == 0) {
		raw := jsonx.Encode(decision.Results)
		rows, err := jsonx.Parse(raw)
		if err != nil {
			rows = jsonx.Value{}
		}
		fields = append(fields, "\"results\":"+orderedJSON(rows))
	}
	if decision.Skipped {
		fields = append(fields, "\"skipped\":true")
	}
	return "{" + strings.Join(fields, ",") + "}"
}
