package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type BridgeServer struct {
	Command string                 `json:"command"`
	Args    []string               `json:"args"`
	Env     rt.Map[string, string] `json:"env"`
	URL     string                 `json:"url"`
	Name    string                 `json:"name"`
	Source  string                 `json:"source"`
}

const bridgeTimeoutNs int = 20000000000

func bridgeEnv(h *Host, cfg BridgeServer) ([]string, error) {
	var vars []string
	var replaced rt.Map[string, int]
	for _, key := range cfg.Env.Keys() {
		found := cfg.Env.Lookup(key)
		if found == nil {
			continue
		}
		value := *found
		if key == "" || strings.Contains(key, "=") || strings.Contains(key, "\x00") || strings.Contains(value, "\x00") {
			return nil, DbError{Message: "start mcp " + cfg.Name + ": invalid environment variable"}
		}
		normalized := childKey(key)
		if found2 := replaced.Lookup(normalized); found2 != nil {
			vars[*found2] = key + "=" + value
		} else {
			replaced.Insert(normalized, len(vars))
			vars = append(vars, key+"="+value)
		}
	}
	for _, pair := range h.Env.Entries() {
		key2, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childScrub(key2, false) || replaced.Lookup(childKey(key2)) != nil {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		vars = append(vars, key2+"="+value)
	}
	return vars, nil
}

func bridgeInitialize() string {
	info := `{"name":"deepmode-studio","version":"` + dmbVersion + "\"}"
	return framedPayload(`{"id":1,"jsonrpc":"2.0","method":"initialize","params":{"capabilities":{},"clientInfo":`+info+`,"protocolVersion":"2025-11-25"}}`, false)
}

func bridgeStdioRequest(method string, params jsonx.Value, headers bool) string {
	notice := framedPayload(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`, headers)
	call := framedPayload(`{"id":2,"jsonrpc":"2.0","method":`+jsonx.Encode(method)+",\"params\":"+orderedJSON(params)+"}", headers)
	return notice + call
}

func bridgeID(msg jsonx.Value) string {
	found := msg.Lookup("id")
	if found == nil {
		return ""
	}
	if found.IsNumber() {
		return found.Encode()
	}
	return rt.Or(found.AsString(), "")
}

func bridgeExchange(h *Host, child *sys.Child, cfg BridgeServer, method string, params jsonx.Value, deadline int) (jsonx.Value, error) {
	if err := child.WriteAll([]byte(bridgeInitialize())); err != nil {
		return jsonx.Value{}, err
	}
	reader := FrameReader{Chunk: []byte(nil)}
	state := FrameState{Data: []byte(nil)}
	initialized := false
	eof := false
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return jsonx.Value{}, DbError{Message: "mcp " + cfg.Name + " timed out waiting for " + method}
		}
		next, err := consumeFrame(&reader, &state, eof, maxStdioFrameBytes)
		if err != nil {
			failure := err.(DbError)
			return jsonx.Value{}, DbError{Message: "mcp " + cfg.Name + " frame read error: " + failure.Message}
		}
		if next == nil {
			if eof {
				return jsonx.Value{}, DbError{Message: "mcp " + cfg.Name + " closed before responding to " + method}
			}
			reader.Offset = 0
			reader.Chunk = reader.Chunk[:0]
			v, err := child.ReadStdoutWithin(&reader.Chunk, deadline-now)
			if err != nil {
				return jsonx.Value{}, err
			}
			eof = v == 0
			continue
		}
		state = FrameState{Data: []byte(nil)}
		msg, err := jsonx.Parse(next.Raw)
		if err != nil {
			continue
		}
		id := bridgeID(msg)
		if id != "2" && (initialized || id != "1") {
			continue
		}
		if found := msg.Lookup("error"); found != nil {
			v2, _ := found.Get("message")
			detail := rt.Or(v2.AsString(), "unknown")
			var stage string
			if id == "1" {
				stage = " initialize"
			} else {
				stage = ""
			}
			return jsonx.Value{}, DbError{Message: "mcp " + cfg.Name + stage + " error: " + detail}
		}
		if id == "2" {
			v3, _ := msg.Get("result")
			return v3, nil
		}
		initialized = true
		if err := child.WriteAll([]byte(bridgeStdioRequest(method, params, next.Headers))); err != nil {
			return jsonx.Value{}, err
		}
	}
}

func bridgeCall(h *Host, cfg BridgeServer, method string, params jsonx.Value) (jsonx.Value, error) {
	cmd := sys.NewCommand(cfg.Command)
	cmd.Args = slices.Clone(cfg.Args)
	v, err := bridgeEnv(h, cfg)
	if err != nil {
		return jsonx.Value{}, err
	}
	cmd.Env = new(v)
	cmd.TimeoutNs = bridgeTimeoutNs
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	deadline := h.Clock.Now() + bridgeTimeoutNs
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "start mcp " + cfg.Name + ": cannot spawn process"}
	}
	result, err := bridgeExchange(h, child, cfg, method, params, deadline)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			child.Abort()
			return jsonx.Value{}, DbError{Message: failure.Message}
		case sys.IoError:
			child.Abort()
			if failure.Kind == sys.TimedOut {
				return jsonx.Value{}, DbError{Message: "mcp " + cfg.Name + " timed out waiting for " + method}
			}
			return jsonx.Value{}, DbError{Message: "mcp " + cfg.Name + " frame read error: process I/O failed"}
		default:
			panic("unreachable")
		}
	}
	// Each request owns the server process and its descendants, even on success.
	child.Abort()
	return result, nil
}
