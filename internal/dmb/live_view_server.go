package dmb

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const lvBodyLimit int = 12582912

const lvIdle int = 43200000

type LvConnection struct {
	Client HttpClient
	Run    string
	Asked  string
}

func lvClose(h *Host, conn LvConnection) {
	httpClose(h, conn.Client)
}

func lvWaits(conn LvConnection) bool {
	return !(conn.Run == "") || !(conn.Asked == "")
}

func lvFrames(client *HttpClient, frames []string) {
	for _, frame := range frames {
		client.Output = append(client.Output, ("data: " + frame + "\n\n")...)
	}
}

func lvFlush(h *Host, connections *[]LvConnection, app *LvView, log string) {
	if len(app.Frames) == 0 && app.Finish == "" {
		return
	}
	for i := range len(*connections) {
		if (*connections)[i].Run == "" || (*connections)[i].Client.FinalReply {
			continue
		}
		lvFrames(&(*connections)[i].Client, app.Frames)
		if app.Finish == "" {
			continue
		}
		run := (*connections)[i].Run
		lvFrames(&(*connections)[i].Client, []string{lvRun(*app, run, app.Finish)})
		(*connections)[i].Client.FinalReply = true
	}
	if !(len(app.Frames) == 0) {
		if result := rt.Try(h.Fs.OpenMode(log, sys.OpenAppend, 384)); result.Err == nil {
			_ = h.Fs.WriteAll(result.Value, []byte(strings.Join(app.Frames, "\n")+"\n"))
			_ = h.Fs.Close(result.Value)
		}
	}
	app.Frames = []string{}
	app.Finish = ""
}

func lvPage(html string) []byte {
	out := []byte(nil)
	out = append(out, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\nReferrer-Policy: no-referrer\r\nX-Content-Type-Options: nosniff\r\n"...)
	out = append(out, "Content-Security-Policy: default-src 'self'; script-src 'self' 'unsafe-inline' https://cdn.jsdelivr.net; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'\r\n"...)
	out = append(out, ("Content-Length: " + strconv.Itoa(len(html)) + "\r\n\r\n")...)
	out = append(out, html...)
	return out
}

func lvAuthorized(req HttpRequest, token string) bool {
	given, _ := req.Headers.Get("x-live-view-token")
	if given == "" && req.Method == "GET" && req.Path == "/" {
		v, _ := req.Query.Get("t")
		given = v
	}
	return rt.SameSecret([]byte(given), []byte(token))
}

func lvStart(conn *LvConnection, app *LvView, body jsonx.Value) *HttpResponse {
	v, _ := conn.Client.Frame.Req.Headers.Get("accept")
	if !strings.Contains(v, "text/event-stream") {
		return new(httpError(406, "send Accept: text/event-stream"))
	}
	thread := boardDisplay(body, "threadId", app.Thread)
	if thread != app.Thread {
		return new(httpError(409, "this page belongs to another session"))
	}
	if err := lvResume(app, body); err != nil {
		failure := err.(UsageError)
		return new(httpError(400, failure.Message))
	}
	conn.Run = boardDisplay(body, "runId", "")
	if conn.Run == "" {
		conn.Run = lvID(app, "run")
	}
	conn.Client.Output = append(conn.Client.Output, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Type: text/event-stream\r\nCache-Control: no-store\r\n\r\n"...)
	lvFrames(&conn.Client, lvCatchUp(*app, conn.Run))
	conn.Client.FinalReply = app.Question != nil
	return nil
}

func lvRequest(conn *LvConnection, app *LvView, token, html string) *HttpResponse {
	method := conn.Client.Frame.Req.Method
	path := conn.Client.Frame.Req.Path
	if !lvAuthorized(conn.Client.Frame.Req, token) {
		return new(httpError(401, "open the page with the link from `dmb live-view open`"))
	}
	if method == "GET" && path == "/" {
		conn.Client.Output = lvPage(html)
		return nil
	}
	if method == "GET" && path == "/health" {
		var waiting string
		if app.Question != nil {
			waiting = app.Question.ID
		} else {
			waiting = ""
		}
		return new(httpJSON(200, `{"ok":true,"threadId":`+jsonx.Encode(app.Thread)+",\"waiting\":"+lvOptional(waiting)+"}"))
	}
	if method != "POST" {
		return new(httpError(404, "not found"))
	}
	body, err := jsonx.Parse(conn.Client.Frame.Req.Body)
	if err != nil {
		return new(httpError(400, "the body must be JSON"))
	}
	if path == "/agui" {
		return lvStart(conn, app, body)
	}
	if !strings.HasPrefix(path, "/act/") {
		return new(httpError(404, "not found"))
	}
	name := path[5:len(path)]
	if name == "ask" {
		v, err := lvAsk(app, body)
		if err != nil {
			failure := err.(UsageError)
			return new(httpError(409, failure.Message))
		}
		conn.Asked = v
		return nil
	}
	if err := lvAct(app, name, body); err != nil {
		failure := err.(UsageError)
		return new(httpError(400, failure.Message))
	}
	return new(httpJSON(200, "{\"ok\":true}"))
}

// A closed page or an interrupted `ask` shows up as an end of input.
func lvGone(h *Host, client *HttpClient) (bool, error) {
	n, err := h.Net.RecvUpto(client.Fd, &client.Buf, 1024)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			return false, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return false, sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
		}
	}
	client.Buf = []byte(nil)
	return n == 0, nil
}

func lvReply(conn *LvConnection, reply HttpResponse) {
	conn.Client.Output = httpWire(reply, "", false, false)
	conn.Client.FinalReply = true
}

func lvStep(h *Host, conn *LvConnection, app *LvView, token, html string) (HttpProgress, error) {
	if lvWaits(*conn) {
		v, err := lvGone(h, &conn.Client)
		if err != nil {
			return 0, err
		}
		if v {
			return HttpProgressClose, nil
		}
	}
	if !lvWaits(*conn) && h.Clock.Now()-conn.Client.Start > 30000000000 {
		return HttpProgressClose, nil
	}
	if len(conn.Client.Output) > 268435456 {
		return HttpProgressClose, nil
	}
	if len(conn.Client.Output) > 0 {
		v2, err := httpWrite(h, &conn.Client)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if !(conn.Run == "") {
		return HttpProgressPending, nil
	}
	if !(conn.Asked == "") {
		found := app.Answers.Remove(conn.Asked)
		if found == nil {
			return HttpProgressPending, nil
		}
		answer := *found
		lvReply(conn, httpJSON(200, answer))
		return HttpProgressPending, nil
	}
	v3, err := h.Net.RecvUpto(conn.Client.Fd, &conn.Client.Buf, 65536)
	if err != nil {
		return 0, err
	}
	if v3 == 0 {
		return HttpProgressClose, nil
	}
	var status uint16
	if len(conn.Client.Buf) > lvBodyLimit+65536 {
		status = 413
	} else {
		status = httpParse(&conn.Client.Frame, conn.Client.Buf, lvBodyLimit, false)
	}
	if status == 0 {
		return HttpProgressPending, nil
	}
	conn.Client.Buf = []byte(nil)
	var reply *HttpResponse
	if status == 200 {
		reply = lvRequest(conn, app, token, html)
	} else {
		reply = new(httpError(status, "invalid HTTP request"))
	}
	conn.Client.Frame = HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if reply != nil {
		lvReply(conn, *reply)
	} else if !lvWaits(*conn) {
		conn.Client.FinalReply = true
	}
	return HttpProgressPending, nil
}

func lvPoll(h *Host, connections *[]LvConnection, app *LvView, token string, html, log string) bool {
	i := 0
	busy := false
	app.Now = int(h.Clock.Wall().Ns) / 1000000
	if app.Question != nil && app.Now >= app.Question.Expires {
		lvCancel(app, "timeout")
	}
	for i < len(*connections) {
		progress, err := lvStep(h, &(*connections)[i], app, token, html)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				progress = HttpProgressPending
			} else if _, ok := err.(sys.IoError); ok {
				progress = HttpProgressClose
			}
		}
		lvFlush(h, connections, app, log)
		if progress == HttpProgressPending {
			busy = busy || !lvWaits((*connections)[i]) || len((*connections)[i].Client.Output) > 0
			i++
			continue
		}
		if app.Question != nil && app.Question.ID == (*connections)[i].Asked {
			lvCancel(app, "interrupted")
		}
		conn, ok := rt.SwapRemove(connections, i)
		if !ok {
			break
		}
		lvClose(h, conn)
	}
	return busy
}

func lvLoop(h *Host, listener *sys.File, app *LvView, token string, html, log string) error {
	shutdown, err := studioSignals(h)
	if err != nil {
		return err
	}
	defer func() {
		studioSignalClose(h, shutdown)
	}()
	var connections []LvConnection
	defer func() {
		rt.Each(connections, func(conn LvConnection) { lvClose(h, conn) })
	}()
	used := h.Clock.Now()
	for {
		v, err := h.Signals.TryRecv(shutdown)
		if err != nil {
			return err
		}
		if v != nil {
			break
		}
		busy := lvPoll(h, &connections, app, token, html, log)
		if app.Stop && !busy {
			return nil
		}
		if !(len(connections) == 0) {
			used = h.Clock.Now()
		} else if h.Clock.Now()-used > lvIdle*1000000 {
			return nil
		}
		fd, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				var v2 int64
				if busy {
					v2 = 1
				} else {
					v2 = 25
				}
				h.Clock.Sleep(time.Duration(v2) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if len(connections) >= 64 {
			h.Net.CloseQuiet(fd)
			continue
		}
		connections = append(connections, LvConnection{Client: HttpClient{
			Fd:     fd,
			Start:  h.Clock.Now(),
			Buf:    []byte(nil),
			Frame:  HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)},
			Output: []byte(nil),
		}})
	}
	return nil
}

func lvServe(h *Host, root string) error {
	html, err := packageAsset(h, "native/data/live-view/viewer.html")
	if err != nil {
		failure := err.(DbError)
		return UsageError{Message: failure.Message}
	}
	token, err := leaseToken(h)
	if err != nil {
		return err
	}
	found := parseAddress(h, "127.0.0.1:0")
	if found == nil {
		return UsageError{Message: "no loopback address"}
	}
	var sock netip.AddrPort = *found
	listener, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		return err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return err
	}
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		return err
	}
	dir, err := lvFolder(h, root)
	if err != nil {
		return err
	}
	file := nativeJoin(dir, "session.json")
	_ = h.Fs.Remove(file)
	fd, err := h.Fs.OpenMode(file, sys.OpenCreateNew, 384)
	if err != nil {
		return err
	}
	wrote := rt.TryUnit(h.Fs.WriteAll(fd, []byte("{\"port\":"+strconv.Itoa(int(port))+`,"token":"`+token+"\"}\n")))
	_ = h.Fs.Close(fd)
	if wrote.Err != nil {
		errValue := wrote.Err.(sys.IoError)
		return errValue
	}
	defer func() {
		if found2 := lvSession(h, root); found2 != nil && found2.Token == token {
			_ = h.Fs.Remove(file)
		}
	}()
	if err := h.Stdio.Write([]byte("http://127.0.0.1:" + strconv.Itoa(int(port)) + "/?t=" + token + "\n")); err != nil {
		return err
	}
	app := LvView{Thread: "thread_" + firstChars(token, 12)}
	if err := lvLoop(h, listener, &app, token, html, nativeJoin(dir, "events.jsonl")); err != nil {
		return err
	}
	return nil
}
