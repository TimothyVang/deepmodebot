package dmb

import (
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type PtViewer struct {
	Port  uint16
	Urls  []string
	Repo  string
	Limit int
	Data  jsonx.Value
}

func ptViewerStatus(req HttpRequest, port uint16) uint16 {
	if !ciIn([]string{"/", "/index.html", "/api/threads"}, req.Path) {
		return 404
	}
	if req.Method != "GET" && req.Method != "HEAD" {
		return 405
	}
	host, _ := req.Headers.Get("host")
	if host != "127.0.0.1:"+strconv.Itoa(int(port)) && host != "localhost:"+strconv.Itoa(int(port)) {
		return 403
	}
	return 200
}

func ptViewerWire(req HttpRequest, reply HttpResponse) []byte {
	head := req.Method == "HEAD"
	if reply.Status != 200 {
		return httpWire(reply, "", head, false)
	}
	out := []byte(nil)
	out = append(out, ("HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Type: " + reply.ContentType + "\r\nCache-Control: no-store\r\nContent-Length: " + strconv.Itoa(len(reply.Body)) + "\r\n\r\n")...)
	if !head {
		out = append(out, reply.Body...)
	}
	return out
}

func ptViewerReply(h *Host, viewer *PtViewer, req HttpRequest) HttpResponse {
	status := ptViewerStatus(req, viewer.Port)
	if status != 200 {
		var body string
		if status == 403 {
			body = "forbidden"
		} else {
			body = ""
		}
		return HttpResponse{Status: status, Body: body, ContentType: "text/plain; charset=utf-8"}
	}
	if req.Path == "/api/threads" {
		threads, errorsValue := ptGather(h, viewer.Urls, viewer.Repo, viewer.Limit)
		viewer.Data = ptPayload(h, threads, errorsValue, true)
		return httpJSON(200, orderedJSON(viewer.Data))
	}
	body, err := ptHTML(h, viewer.Data)
	if err != nil {
		failure := err.(UsageError)
		return httpError(500, failure.Message)
	}
	return HttpResponse{Body: body, ContentType: "text/html; charset=utf-8", Status: 200}
}

func ptViewerStep(h *Host, client *HttpClient, viewer *PtViewer) (HttpProgress, error) {
	if h.Clock.Now()-client.Start > 15000000000 {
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
	req := client.Frame.Req
	var reply HttpResponse
	if status == 200 {
		reply = ptViewerReply(h, viewer, req)
	} else {
		reply = httpError(status, "invalid HTTP request")
	}
	client.Output = ptViewerWire(req, reply)
	client.FinalReply = true
	client.Start = h.Clock.Now()
	v3, err := httpWrite(h, client)
	if err != nil {
		return 0, err
	}
	return v3, nil
}

func ptServe(h *Host, port uint16, urls []string, repo string, limit int, data jsonx.Value) (byte, error) {
	address := "127.0.0.1:" + strconv.Itoa(int(port))
	sock, err := sys.ParseSocket(address)
	if err != nil {
		h.Stdio.Eprintln("arena: invalid address " + address)
		return 1, nil
	}
	listener, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("arena: cannot listen on " + address + ": " + gateMapError(failure.Kind))
		return 1, nil
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	bound, err := h.Net.LocalPort(listener)
	if err != nil {
		return 0, err
	}
	viewer := PtViewer{Port: bound, Urls: slices.Clone(urls), Repo: repo, Limit: limit, Data: data}
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return 0, err
	}
	if err := h.Stdio.Write([]byte("arena: serving http://127.0.0.1:" + strconv.Itoa(int(bound)) + "/ (Ctrl+C stops)\n")); err != nil {
		return 0, err
	}
	var clients []HttpClient
	defer func() {
		rt.Each(clients, func(client HttpClient) { httpClose(h, client) })
	}()
	for {
		i := 0
		for i < len(clients) {
			state, err := ptViewerStep(h, &clients[i], &viewer)
			if err != nil {
				if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
					state = HttpProgressPending
				} else if _, ok := err.(sys.IoError); ok {
					state = HttpProgressClose
				}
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
		if err := ptAcceptClients(h, listener, &clients); err != nil {
			return 0, err
		}
	}
}

func ptAcceptClients(h *Host, listener *sys.File, clients *[]HttpClient) error {
	fd, err := h.Net.AcceptNonblocking(listener)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			var v int64
			if len(*clients) == 0 {
				v = 25
			} else {
				v = 1
			}
			h.Clock.Sleep(time.Duration(v) * time.Millisecond)
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
		}
	}
	if len(*clients) >= 64 {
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
