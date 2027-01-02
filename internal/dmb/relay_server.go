package dmb

import (
	"net/netip"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RelayConnection struct {
	Client   HttpClient
	Waiting  jsonx.Value
	Deadline int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RelayConnection) SetDefaults() {
	v.Waiting = jsonx.Value{}
}

func relayClose(h *Host, conn RelayConnection) {
	httpClose(h, conn.Client)
}

func relayBad(message string) HttpResponse {
	return httpJSON(400, `{"ok":false,"error":`+jsonx.Encode(message)+"}")
}

func relayDeadline(args jsonx.Value, now int) int {
	v, _ := args.Get("timeoutMs")
	return now + min(rt.Or(relayDemoInteger(v), 5000), 60000)*1000000
}

func relayRpc(app *RelayDemo, conn *RelayConnection, op string, args jsonx.Value, now int) *HttpResponse {
	result, err := relayDispatch(app, op, args)
	if err != nil {
		failure := err.(UsageError)
		return new(relayBad(failure.Message))
	}
	if op == "waitFor" && !mcpBool(result, "matched") {
		if conn.Waiting.IsNull() {
			conn.Deadline = relayDeadline(args, now)
			conn.Waiting = args
		}
		if now < conn.Deadline {
			return nil
		}
	}
	return new(httpJSON(200, `{"ok":true,"result":`+result.Encode()+"}"))
}

func relayRequest(app *RelayDemo, conn *RelayConnection, token string, pid uint32, now int) *HttpResponse {
	auth, _ := conn.Client.Frame.Req.Headers.Get("authorization")
	if !rt.SameSecret([]byte(auth), []byte("Bearer "+token)) {
		return new(webhookText(401, "unauthorized"))
	}
	method := conn.Client.Frame.Req.Method
	path := conn.Client.Frame.Req.Path
	if method == "GET" && path == "/healthz" {
		return new(httpJSON(200, `{"ok":true,"app":"demo-app","pid":`+strconv.Itoa(int(pid))+"}"))
	}
	if method != "POST" || path != "/rpc" {
		return new(webhookText(404, "not found"))
	}
	body, err := jsonx.Parse(conn.Client.Frame.Req.Body)
	if err != nil {
		return new(relayBad("Invalid JSON"))
	}
	v2 := boardDisplay(body, "op", "")
	v, _ := body.Get("args")
	return relayRpc(app, conn, v2, v, now)
}

func relayReceive(h *Host, client *HttpClient) (uint16, error) {
	v, err := h.Net.RecvUpto(client.Fd, &client.Buf, 65536)
	if err != nil {
		return 0, err
	}
	if v == 0 {
		return 499, nil
	}
	if len(client.Buf) > 2097152 {
		return 413, nil
	}
	status := httpParse(&client.Frame, client.Buf, 1048576, false)
	if status == 0 && !client.SentContinue && client.Frame.Offset > 0 {
		v2, _ := client.Frame.Req.Headers.Get("expect")
		if rt.AsciiLower(v2) == "100-continue" {
			client.Output = append(client.Output, "HTTP/1.1 100 Continue\r\n\r\n"...)
			client.SentContinue = true
		}
	}
	return status, nil
}

func relayStep(h *Host, conn *RelayConnection, app *RelayDemo, token string, pid uint32) (HttpProgress, error) {
	now := h.Clock.Now()
	if now-conn.Client.Start > 65000000000 {
		return HttpProgressClose, nil
	}
	if len(conn.Client.Output) > 0 {
		v, err := httpWrite(h, &conn.Client)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	var reply *HttpResponse
	if conn.Waiting.IsNull() {
		status, err := relayReceive(h, &conn.Client)
		if err != nil {
			return 0, err
		}
		if status == 499 {
			return HttpProgressClose, nil
		}
		if status == 0 {
			return HttpProgressPending, nil
		}
		conn.Client.Buf = []byte(nil)
		conn.Client.Start = now
		if status != 200 {
			reply = new(httpError(status, "invalid HTTP request"))
		} else {
			reply = relayRequest(app, conn, token, pid, now)
		}
	} else {
		var args jsonx.Value = conn.Waiting
		reply = relayRpc(app, conn, "waitFor", args, now)
	}
	conn.Client.Frame = HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if reply == nil {
		return HttpProgressPending, nil
	}
	conn.Client.Output = httpWire(*reply, "", false, false)
	conn.Client.FinalReply = true
	v2, err := httpWrite(h, &conn.Client)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

func relayPoll(h *Host, connections *[]RelayConnection, app *RelayDemo, token string, pid uint32) {
	i := 0
	for i < len(*connections) {
		progress, err := relayStep(h, &(*connections)[i], app, token, pid)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				progress = HttpProgressPending
			} else if _, ok := err.(sys.IoError); ok {
				progress = HttpProgressClose
			}
		}
		if progress == HttpProgressPending {
			i++
			continue
		}
		conn, ok := rt.SwapRemove(connections, i)
		if !ok {
			break
		}
		relayClose(h, conn)
	}
}

func relayEndpoint(h *Host, pid uint32, port uint16) (_ string, err error) {
	if rt.Or(h.Env.Var("DMB_RELAY_EPHEMERAL"), "") == "1" {
		return "", nil
	}
	dir := homeDir(h)
	for _, name := range []string{".dmb-relays", "demo-app"} {
		dir = nativeJoin(dir, name)
		if result := rt.TryUnit(h.Fs.CreateDirMode(dir, 448)); result.Err != nil {
			errValue := result.Err.(sys.IoError)
			if errValue.Kind != sys.Exists {
				return "", errValue
			}
		}
		v, err := h.Fs.Lstat(dir)
		if err != nil {
			return "", err
		}
		if v.Kind != sys.KindDir {
			return "", sys.IoError{Kind: sys.Exists, Path: dir}
		}
	}
	path := nativeJoin(dir, strconv.Itoa(int(pid))+"-"+strconv.Itoa(int(port)))
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Remove(path)
		}
	}()
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte("{\"pid\":"+strconv.Itoa(int(pid))+",\"port\":"+strconv.Itoa(int(port))+`,"app":"demo-app","tokenRequired":true}`)); err != nil {
		return "", err
	}
	return path, nil
}

func relayServe(h *Host, token string) (byte, error) {
	shutdown, err := studioSignals(h)
	if err != nil {
		return 0, err
	}
	defer func() {
		studioSignalClose(h, shutdown)
	}()
	found := parseAddress(h, "127.0.0.1:0")
	if found == nil {
		return 1, nil
	}
	var sock netip.AddrPort = *found
	listener, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		return 0, err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return 0, err
	}
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		return 0, err
	}
	var pid uint32
	if sys.Target() == sys.Windows {
		pid = LoopPidWin()
	} else {
		pid = uint32(LoopPidPosix())
	}
	file, err := relayEndpoint(h, pid, port)
	if err != nil {
		return 0, err
	}
	defer func() {
		if !(file == "") {
			_ = h.Fs.Remove(file)
		}
	}()
	if err := h.Stdio.Write([]byte(`{"url":"http://127.0.0.1:` + strconv.Itoa(int(port)) + `","port":` + strconv.Itoa(int(port)) + ",\"endpointFile\":" + jsonx.Encode(file) + "}\n")); err != nil {
		return 0, err
	}
	app := RelayDemo{Revision: 1}
	var connections []RelayConnection
	defer func() {
		rt.Each(connections, func(conn RelayConnection) { relayClose(h, conn) })
	}()
	for {
		v, err := h.Signals.TryRecv(shutdown)
		if err != nil {
			return 0, err
		}
		if v != nil {
			break
		}
		relayPoll(h, &connections, &app, token, pid)
		fd, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				h.Clock.Sleep(time.Duration(5) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return 0, sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if len(connections) >= 64 {
			h.Net.CloseQuiet(fd)
			continue
		}
		connections = append(connections, RelayConnection{
			Client: HttpClient{
				Fd:     fd,
				Start:  h.Clock.Now(),
				Buf:    []byte(nil),
				Frame:  HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)},
				Output: []byte(nil),
			},
			Waiting: jsonx.Value{},
		})
	}
	return 0, nil
}
