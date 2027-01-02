package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func relayTestCommand(h *Host, exe, token string, port uint16) sys.Command {
	env := []string{"DMB_RELAY_TOKEN=" + token}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		lower := rt.AsciiLower(key)
		if strings.HasPrefix(lower, "dmb_relay_") || lower == "dmb_invoked_as" {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd := sys.NewCommand(exe)
	if port == 0 {
		env = append(env, "DMB_RELAY_EPHEMERAL=1")
		cmd.Args = []string{"relay", "--serve-relay"}
	} else {
		env = append(env, "DMB_RELAY_PORT="+strconv.Itoa(int(port)))
		cmd.Args = []string{"relay", "--mcp"}
	}
	cmd.Env = new(env)
	return cmd
}

func relayTestPort(h *Host, server *sys.Child) (uint16, error) {
	bytesValue := []byte(nil)
	deadline := h.Clock.Now() + 5000000000
	for len(bytesValue) < 4096 {
		now := h.Clock.Now()
		if now >= deadline {
			break
		}
		count, err := server.ReadStdoutWithin(&bytesValue, deadline-now)
		if err != nil {
			break
		}
		if count == 0 {
			break
		}
		line, err := rt.Text(bytesValue)
		if err != nil {
			continue
		}
		if !strings.Contains(line, "\n") {
			continue
		}
		endpoint, err := jsonx.Parse(rt.Trim(line))
		if err != nil {
			break
		}
		v, _ := endpoint.Get("port")
		found := v.AsInt()
		if found == nil {
			break
		}
		port := *found
		if port > 0 && port <= 65535 && streamString(endpoint, []string{"url"}) == "http://127.0.0.1:"+strconv.Itoa(port) {
			return uint16(port), nil
		}
		break
	}
	return 0, UsageError{Message: "Expected a loopback endpoint announcement within five seconds"}
}

func relayTestAction(obs jsonx.Value, role, op string) (jsonx.Value, error) {
	for _, el := range rulesRows(obs, "elements") {
		if streamString(el, []string{"role"}) != role {
			continue
		}
		v, _ := obs.Get("targetId")
		v3 := rt.Tuple2[string, jsonx.Value]{A: "targetId", B: v}
		v2, _ := obs.Get("revision")
		v5 := rt.Tuple2[string, jsonx.Value]{A: "revision", B: v2}
		v4, _ := el.Get("id")
		fields := []rt.Tuple2[string, jsonx.Value]{v3, v5, rt.Tuple2[string, jsonx.Value]{A: "id", B: v4}, rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr(op)}}
		if op == "fill" {
			fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "value", B: cockpitStr("hello")})
		}
		return cockpitObject(fields), nil
	}
	return jsonx.Value{}, UsageError{Message: "Missing " + role}
}

func relayTestReplies(raw string, revision int) error {
	lines := rt.Split(rt.Trim(raw), "\n")
	invalid := UsageError{Message: "Expected MCP discovery and observation replies"}
	if len(lines) != 2 {
		return invalid
	}
	discovered := false
	observed := false
	for _, line := range lines {
		frame, err := jsonx.Parse(rt.Trim(line))
		if err != nil {
			return invalid
		}
		result, ok := frame.Get("result")
		if !ok {
			return invalid
		}
		if streamString(frame, []string{"jsonrpc"}) != "2.0" || streamString(result, []string{"resultType"}) != "result" {
			return invalid
		}
		v, _ := frame.Get("id")
		found := v.AsInt()
		if found == nil {
			return invalid
		}
		id := *found
		if id == 1 {
			discovered = streamString(result, []string{"protocolVersion"}) == "2026-07-28"
		} else if id == 2 {
			v2, _ := result.Get("isError")
			if !rt.Equal(v2.AsBool(), new(false)) {
				return invalid
			}
			v3, _ := result.Get("content")
			item, ok5 := v3.At(0)
			if !ok5 {
				return invalid
			}
			obs, err := jsonx.Parse(streamString(item, []string{"text"}))
			if err != nil {
				return invalid
			}
			ok7 := streamString(obs, []string{"text"}) == "Submitted: hello"
			if ok7 {
				v4, _ := obs.Get("revision")
				ok7 = rt.Equal(v4.AsInt(), new(revision))
			}
			observed = ok7
		}
	}
	if !discovered || !observed {
		return invalid
	}
	return nil
}

func relayTestMcp(h *Host, cmd sys.Command, target jsonx.Value, revision int) error {
	meta := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "io.modelcontextprotocol/protocolVersion", B: cockpitStr("2026-07-28")}, rt.Tuple2[string, jsonx.Value]{A: "io.modelcontextprotocol/clientCapabilities", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{})}})
	discovery := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "jsonrpc", B: cockpitStr("2.0")}, rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "method", B: cockpitStr("server/discover")}, rt.Tuple2[string, jsonx.Value]{A: "params", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "_meta", B: meta}})}})
	observe := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "jsonrpc", B: cockpitStr("2.0")}, rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitNum(2)}, rt.Tuple2[string, jsonx.Value]{A: "method", B: cockpitStr("tools/call")}, rt.Tuple2[string, jsonx.Value]{A: "params", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "_meta", B: meta}, rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr("demo_app_observe")}, rt.Tuple2[string, jsonx.Value]{A: "arguments", B: target}})}})
	frames := discovery.Encode() + "\n" + observe.Encode() + "\n"
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return UsageError{Message: "Cannot start relay MCP child"}
	}
	if err := child.WriteAll([]byte(frames)); err != nil {
		child.Abort()
		return UsageError{Message: "Cannot send MCP requests"}
	}
	child.CloseStdin()
	data, err := boundedStdout(h, child, 1048576, h.Clock.Now()+5000000000, "relay MCP")
	if err != nil {
		failure := err.(UsageError)
		child.Abort()
		return UsageError{Message: failure.Message}
	}
	status, err := child.CloseExit()
	if err != nil {
		return UsageError{Message: "Missing MCP exit status"}
	}
	if status != sys.ExitCode(0) {
		return UsageError{Message: "MCP child did not exit cleanly"}
	}
	v, _ := rt.Text(data)
	if err := relayTestReplies(v, revision); err != nil {
		return err
	}
	return nil
}

func relayTestLive(h *Host, exe, token string, port uint16) (int, error) {
	addr := "127.0.0.1:" + strconv.Itoa(int(port))
	head, _ := studioRequest(h, addr, "GET /healthz HTTP/1.1\r\nHost: "+addr+"\r\nConnection: close\r\n\r\n", 1500)
	if !strings.HasPrefix(head, "HTTP/1.1 401") {
		return 0, UsageError{Message: "Expected unauthenticated HTTP 401"}
	}
	targets, err := relayRemote(h, port, token, "targets", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))
	if err != nil {
		return 0, err
	}
	v, _ := targets.At(0)
	id := streamString(v, []string{"targetId"})
	if id == "" {
		return 0, UsageError{Message: "Missing relay target"}
	}
	target := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr(id)}})
	before, err := relayRemote(h, port, token, "observe", target)
	if err != nil {
		return 0, err
	}
	stale, err := relayTestAction(before, "button", "click")
	if err != nil {
		return 0, err
	}
	fill, err := relayTestAction(before, "textbox", "fill")
	if err != nil {
		return 0, err
	}
	if _, err := relayRemote(h, port, token, "act", fill); err != nil {
		return 0, err
	}
	subject := rt.Try(relayRemote(h, port, token, "act", stale))
	if subject.Err == nil {
		return 0, UsageError{Message: "Stale click succeeded"}
	}
	errValue := subject.Err.(UsageError)
	if !strings.Contains(errValue.Message, "STALE_REVISION") {
		return 0, errValue
	}
	next, err := relayRemote(h, port, token, "observe", target)
	if err != nil {
		return 0, err
	}
	click, err := relayTestAction(next, "button", "click")
	if err != nil {
		return 0, err
	}
	wait := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "textContains", B: cockpitStr("Submitted: hello")}, rt.Tuple2[string, jsonx.Value]{A: "timeoutMs", B: cockpitNum(0)}})
	initial, err := relayRemote(h, port, token, "waitFor", wait)
	if err != nil {
		return 0, err
	}
	v2, _ := initial.Get("matched")
	if !rt.Equal(v2.AsBool(), new(false)) {
		return 0, UsageError{Message: "waitFor matched before submit"}
	}
	pending := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "textContains", B: cockpitStr("Submitted: hello")}, rt.Tuple2[string, jsonx.Value]{A: "timeoutMs", B: cockpitNum(2000)}})
	jobs := []string{"act", "waitFor"}
	curl, err := netCurl(h)
	if err != nil {
		return 0, err
	}
	results := rt.ParMap(h.Tasks, jobs, func(op string) rt.Result[jsonx.Value, error] {
		var v3 jsonx.Value
		if op == "act" {
			v3 = click
		} else {
			v3 = pending
		}
		return rt.Try(relayRemoteCurl(h, curl, port, token, op, v3))
	})
	var acted jsonx.Value
	subject2 := results[0]
	if subject2.Err == nil {
		acted = subject2.Value
	} else {
		e := subject2.Err.(UsageError)
		return 0, e
	}
	var waited jsonx.Value
	subject3 := results[1]
	if subject3.Err == nil {
		waited = subject3.Value
	} else {
		e2 := subject3.Err.(UsageError)
		return 0, e2
	}
	v4, _ := acted.Get("revision")
	revision := rt.Or(v4.AsInt(), 0)
	ok5 := !mcpBool(acted, "ok") || !mcpBool(waited, "matched") || revision == 0
	if !ok5 {
		v5, _ := waited.Get("revision")
		ok5 = !rt.Equal(v5.AsInt(), new(revision))
	}
	if ok5 {
		return 0, UsageError{Message: "waitFor did not match the submitted revision"}
	}
	if err := relayTestMcp(h, relayTestCommand(h, exe, token, port), target, revision); err != nil {
		return 0, err
	}
	return revision, nil
}

func relayTestRun(h *Host) (int, error) {
	exe, err := studioExecutable(h)
	if err != nil {
		return 0, UsageError{Message: "Cannot resolve relay executable"}
	}
	random, err := h.Random.Bytes(32)
	if err != nil {
		return 0, UsageError{Message: "Cannot generate relay test token"}
	}
	token := hex.EncodeToString(random)
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	server, err := h.Process.Spawn(relayTestCommand(h, exe, token, 0), opts)
	if err != nil {
		return 0, UsageError{Message: "Cannot start loopback relay"}
	}
	port, err := relayTestPort(h, server)
	if err != nil {
		failure := err.(UsageError)
		server.Abort()
		return 0, UsageError{Message: failure.Message}
	}
	defer func() {
		server.Abort()
	}()
	v, err := relayTestLive(h, exe, token, port)
	if err != nil {
		return 0, err
	}
	return v, nil
}

func relaySelfTest(h *Host) (byte, error) {
	revision, err := relayTestRun(h)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("relay self-test: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte("OK: loopback + stale revision + waitFor; stdio server/discover 2026-07-28; Submitted: hello (revision " + strconv.Itoa(revision) + ")\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
