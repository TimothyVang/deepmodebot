package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const lessonReadyNs int = 60000000000

const lessonRequestNs int = 30000000000

const lessonCloseNs int = 5000000000

func lessonsToolsFrame() string {
	schema := `{"type":"object","properties":{"query":{"type":"string"},"domain":{"type":"string"},"limit":{"type":"integer"}},"required":["query"]}`
	text := "Search the red team and CTF lessons by keyword and optional domain."
	return `{"type":"set_host_tools","id":"1","tools":[{"name":"red_team_lessons_search","description":"` + text + `","parameters":` + schema + ",\"hidden\":false}]}\n"
}

func lessonsReply(msg jsonx.Value, stage string) (*jsonx.Value, error) {
	v, _ := msg.Get("type")
	kind := rt.Or(v.AsString(), "")
	if stage == "ready" {
		if kind == "ready" {
			return new(msg), nil
		}
		return nil, nil
	}
	ok3 := kind != "response"
	if !ok3 {
		v2, _ := msg.Get("command")
		ok3 = rt.Or(v2.AsString(), "") != stage
	}
	if ok3 {
		return nil, nil
	}
	v3, _ := msg.Get("success")
	if v3.Encode() == "true" {
		v4, _ := msg.Get("data")
		return new(v4), nil
	}
	v5, _ := msg.Get("error")
	detail := rt.Or(v5.AsString(), "omp rejected the request")
	return nil, UsageError{Message: stage + " failed: " + detail}
}

func lessonsRead(h *Host, child *sys.Child, reader *FrameReader, stage string, deadline int) (bool, error) {
	now := h.Clock.Now()
	if now >= deadline {
		return false, UsageError{Message: stage + " failed: timed out"}
	}
	reader.Offset = 0
	reader.Chunk = reader.Chunk[:0]
	read, err := child.ReadStdoutWithin(&reader.Chunk, deadline-now)
	if err != nil {
		failure := err.(sys.IoError)
		var detail string
		if failure.Kind == sys.TimedOut {
			detail = "timed out"
		} else {
			detail = gateMapError(failure.Kind)
		}
		return false, UsageError{Message: stage + " failed: " + detail}
	}
	return read == 0, nil
}

func lessonsFrame(h *Host, child *sys.Child, reader *FrameReader, stage string, wait int) (jsonx.Value, error) {
	deadline := h.Clock.Now() + wait
	state := FrameState{Data: []byte(nil)}
	eof := false
	for {
		next, err := consumeFrame(reader, &state, eof, maxStdioFrameBytes)
		if err != nil {
			failure := err.(DbError)
			return jsonx.Value{}, UsageError{Message: stage + " failed: " + failure.Message}
		}
		if next != nil {
			state = FrameState{Data: []byte(nil)}
			msg, err := jsonx.Parse(next.Raw)
			if err != nil {
				continue
			}
			v, err := lessonsReply(msg, stage)
			if err != nil {
				return jsonx.Value{}, err
			}
			if v != nil {
				return *v, nil
			}
			continue
		}
		if eof {
			return jsonx.Value{}, UsageError{Message: stage + " failed: omp closed its output"}
		}
		v2, err := lessonsRead(h, child, reader, stage, deadline)
		if err != nil {
			return jsonx.Value{}, err
		}
		eof = v2
	}
}

func lessonsSend(child *sys.Child, stage, frame string) error {
	if err := child.WriteAll([]byte(frame)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: stage + " failed: " + gateMapError(failure.Kind)}
	}
	return nil
}

func lessonsState(h *Host, child *sys.Child) (jsonx.Value, error) {
	reader := FrameReader{Chunk: []byte(nil)}
	if _, err := lessonsFrame(h, child, &reader, "ready", lessonReadyNs); err != nil {
		return jsonx.Value{}, err
	}
	if err := lessonsSend(child, "set_host_tools", lessonsToolsFrame()); err != nil {
		return jsonx.Value{}, err
	}
	if _, err := lessonsFrame(h, child, &reader, "set_host_tools", lessonRequestNs); err != nil {
		return jsonx.Value{}, err
	}
	if err := lessonsSend(child, "get_state", "{\"type\":\"get_state\",\"id\":\"2\"}\n"); err != nil {
		return jsonx.Value{}, err
	}
	state, err := lessonsFrame(h, child, &reader, "get_state", lessonRequestNs)
	if err != nil {
		return jsonx.Value{}, err
	}
	child.CloseStdin()
	deadline := h.Clock.Now() + lessonCloseNs
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return state, nil
		}
		reader.Chunk = reader.Chunk[:0]
		read, err := child.ReadStdoutWithin(&reader.Chunk, deadline-now)
		if err != nil {
			return state, nil
		}
		if read == 0 {
			return state, nil
		}
	}
}

func lessonsProbe(h *Host) (string, error) {
	var found *string
	if sys.Target() == sys.Windows {
		found = proofPathProgram(h, "omp")
	} else {
		found = sys.Which(h.Env, h.Fs, "omp", sys.AllowScripts)
	}
	if found == nil {
		return "", UsageError{Message: "omp executable not found in PATH"}
	}
	cmd, err := ompCommand(h, *found, []string{"--mode", "rpc", "--no-session", "--no-skills", "--no-rules", "--no-title", "--no-ui"})
	if err != nil {
		return "", err
	}
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Inherit, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "rpc spawn failed: " + gateMapError(failure.Kind)}
	}
	state, err := lessonsState(h, child)
	if err != nil {
		failure := err.(UsageError)
		child.Abort()
		return "", UsageError{Message: failure.Message}
	}
	child.Abort()
	return state.Encode(), nil
}
