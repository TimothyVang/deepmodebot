package dmb

import (
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhbSetupSession struct {
	State  string
	Dir    string
	Login  string
	Force  bool
	Port   uint16
	Form   string
	Result string
	Error  string
}

func ghbSetupHTML(status uint16, body string) HttpResponse {
	return HttpResponse{Status: status, Body: body, ContentType: "text/html; charset=utf-8"}
}

// The shared HTTP query parser projects duplicate parameters onto one map entry.
// Reject ambiguous callback inputs before consulting that map.
func ghbSetupUnique(line string) bool {
	target, ok := rt.At(rt.Split(line, " "), 1)
	if !ok {
		return false
	}
	parts := rt.SplitN(target, "?", 2)
	if len(parts) < 2 {
		return true
	}
	var seen rt.Set[string]
	for _, pair := range rt.Split(parts[1], "&") {
		key := percentUnquote(rt.Replace(rt.SplitN(pair, "=", 2)[0], "+", " "))
		if key == "state" || key == "code" {
			if seen.Has(key) {
				return false
			}
			seen.Insert(key)
		}
	}
	return true
}

func ghbSetupReply(h *Host, session *GhbSetupSession, req HttpRequest, line string) HttpResponse {
	host, _ := req.Headers.Get("host")
	if host != "127.0.0.1:"+strconv.Itoa(int(session.Port)) && host != "localhost:"+strconv.Itoa(int(session.Port)) {
		return ghbSetupHTML(403, "forbidden")
	}
	if req.Method != "GET" {
		return ghbSetupHTML(405, "")
	}
	if req.Path == "/" || req.Path == "/start" {
		return ghbSetupHTML(200, session.Form)
	}
	if req.Path != "/callback" {
		return ghbSetupHTML(404, "")
	}
	ok3 := !ghbSetupUnique(line) || session.State == ""
	if !ok3 {
		v, _ := req.Query.Get("state")
		ok3 = v != session.State
	}
	if ok3 {
		return ghbSetupHTML(400, "state mismatch")
	}
	code, _ := req.Query.Get("code")
	if !ghbSetupSegment(code) {
		return ghbSetupHTML(400, "invalid or missing code")
	}
	session.State = ""
	value, err := ghbConvert(h, code)
	if err != nil {
		failure := err.(UsageError)
		session.Error = failure.Message
		return ghbSetupHTML(500, ghbSetupEscape(failure.Message))
	}
	v2, err := ghbSetupSave(h, value, session.Dir, session.Login, session.Force)
	if err != nil {
		failure := err.(UsageError)
		session.Error = failure.Message
		return ghbSetupHTML(500, ghbSetupEscape(failure.Message))
	}
	session.Result = v2
	url := ghbSetupEscape(boardDisplay(value, "html_url", "") + "/installations/new")
	return ghbSetupHTML(200, "<p>Created. Now install it: <a href='"+url+"'>"+url+"</a></p>")
}

func ghbSetupStep(h *Host, client *HttpClient, session *GhbSetupSession) (HttpProgress, error) {
	if h.Clock.Now()-client.Start > 5000000000 {
		return HttpProgressClose, nil
	}
	if len(client.Output) > 0 {
		v, err := httpWrite(h, client)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	v2, err := h.Net.RecvUpto(client.Fd, &client.Buf, 32768)
	if err != nil {
		return 0, err
	}
	if v2 == 0 {
		return HttpProgressClose, nil
	}
	var status uint16
	if len(client.Buf) > 65536 {
		status = 413
	} else {
		status = httpParse(&client.Frame, client.Buf, httpBodyLimit, false)
	}
	if status == 0 {
		return HttpProgressPending, nil
	}
	var reply HttpResponse
	if status != 200 {
		reply = ghbSetupHTML(status, "invalid request")
	} else {
		found := httpEnd(client.Buf, 0, false)
		if found == nil {
			return HttpProgressClose, nil
		}
		end := *found
		line, err := rt.Text(client.Buf[:end])
		if err != nil {
			return HttpProgressClose, nil
		}
		reply = ghbSetupReply(h, session, client.Frame.Req, line)
	}
	client.Output = httpWire(reply, "", client.Frame.Req.Method == "HEAD", false)
	client.FinalReply = true
	client.Start = h.Clock.Now()
	v3, err := httpWrite(h, client)
	if err != nil {
		return 0, err
	}
	return v3, nil
}

func ghbSetupPoll(h *Host, client *HttpClient, session *GhbSetupSession) HttpProgress {
	v, err := ghbSetupStep(h, client, session)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			v = HttpProgressPending
		} else if _, ok := err.(sys.IoError); ok {
			v = HttpProgressClose
		}
	}
	return v
}

func ghbSetupServe(h *Host, session *GhbSetupSession, brand jsonx.Value, app string, opts GhbSetupOptions) (byte, error) {
	sock, err := sys.ParseSocket("127.0.0.1:" + strconv.Itoa(int(opts.Port)))
	if err != nil {
		return 1, nil
	}
	listener, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("ghapp setup: bind error: " + gateMapError(failure.Kind))
		return 1, nil
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	v, err := h.Net.LocalPort(listener)
	if err != nil {
		return 0, err
	}
	session.Port = v
	session.Form = ghbSetupForm(brand, app, rt.Or(opts.Org, ""), session.Port, session.State)
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return 0, err
	}
	if err := h.Stdio.Write([]byte("open http://127.0.0.1:" + strconv.Itoa(int(session.Port)) + "/start and click 'Create GitHub App'\n")); err != nil {
		return 0, err
	}
	start := h.Clock.Now()
	var clients []HttpClient
	defer func() {
		rt.Each(clients, func(client HttpClient) { httpClose(h, client) })
	}()
	for (h.Clock.Now()-start)/1000000000 < opts.Timeout {
		i := 0
		for i < len(clients) {
			state := ghbSetupPoll(h, &clients[i], session)
			if session.State == "" {
				// Flush the one final reply without accepting another callback.
				for state == HttpProgressPending {
					h.Clock.Sleep(time.Duration(1) * time.Millisecond)
					state = ghbSetupPoll(h, &clients[i], session)
				}
				if !(session.Error == "") {
					h.Stdio.Eprintln("ghapp setup: " + session.Error)
					return 1, nil
				}
				if err := h.Stdio.Write([]byte(session.Result + "\n")); err != nil {
					return 0, err
				}
				return 0, nil
			}
			if state == HttpProgressPending {
				i++
				continue
			}
			client, ok := rt.SwapRemove(&clients, i)
			if !ok {
				break
			}
			httpClose(h, client)
		}
		if err := ghbSetupAccept(h, listener, &clients); err != nil {
			return 0, err
		}
	}
	h.Stdio.Eprintln("timed out waiting for GitHub's redirect")
	return 1, nil
}

func ghbSetupAccept(h *Host, listener *sys.File, clients *[]HttpClient) error {
	fd, err := h.Net.AcceptNonblocking(listener)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			var v2 int64
			if len(*clients) == 0 {
				v2 = 25
			} else {
				v2 = 1
			}
			h.Clock.Sleep(time.Duration(v2) * time.Millisecond)
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
		}
	}
	if len(*clients) >= 16 {
		h.Net.CloseQuiet(fd)
		return nil
	}
	*clients = append(*clients, HttpClient{
		Fd:     fd,
		Start:  h.Clock.Now(),
		Buf:    []byte(nil),
		Frame:  HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)},
		Output: []byte(nil),
	})
	return nil
}
