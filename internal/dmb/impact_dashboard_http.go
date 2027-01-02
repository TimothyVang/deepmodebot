package dmb

import (
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func impactDashboardReply(h *Host, cfg ImpactDashboard, req HttpRequest) HttpResponse {
	plain := "text/plain; charset=utf-8"
	if req.Method != "GET" {
		return HttpResponse{Status: 405, ContentType: plain, Body: "Read-only dashboard"}
	}
	authority := "127.0.0.1:" + strconv.Itoa(int(cfg.Port))
	origin := "http://" + authority
	v, _ := req.Headers.Get("host")
	ok3 := v != authority
	if !ok3 {
		v2, ok2 := req.Headers.Get("origin")
		if !ok2 {
			v2 = origin
		}
		ok3 = v2 != origin
	}
	if ok3 {
		return HttpResponse{Status: 403, ContentType: plain, Body: "Local origin required"}
	}
	if req.Path == "/favicon.ico" {
		return HttpResponse{Status: 204, ContentType: plain}
	}
	if req.Path == "/api/state" {
		return HttpResponse{ContentType: "application/json; charset=utf-8", Body: impactDashboardSnapshot(h, cfg), Status: 200}
	}
	var name string
	var mime string
	switch req.Path {
	case "/":
		name, mime = "index.html", "text/html"
	case "/dashboard.css":
		name, mime = "dashboard.css", "text/css"
	case "/dashboard.js":
		name, mime = "dashboard.js", "text/javascript"
	default:
		return HttpResponse{Status: 404, ContentType: plain, Body: "Not found"}
	}
	text, err := packageAsset(h, "evals/impact/dashboard/"+name)
	if err != nil {
		return HttpResponse{Status: 500, ContentType: plain, Body: "Dashboard asset unavailable"}
	}
	return HttpResponse{ContentType: mime + "; charset=utf-8", Body: text, Status: 200}
}

func impactDashboardStep(h *Host, client *HttpClient, cfg ImpactDashboard) (HttpProgress, error) {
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
	if status == 200 {
		reply = impactDashboardReply(h, cfg, client.Frame.Req)
	} else {
		reply = httpError(status, "invalid request")
	}
	client.Output = httpWire(reply, "", client.Frame.Req.Method == "HEAD", true)
	client.FinalReply = true
	client.Start = h.Clock.Now()
	v3, err := httpWrite(h, client)
	if err != nil {
		return 0, err
	}
	return v3, nil
}

func impactDashboardClients(h *Host, clients *[]HttpClient, cfg ImpactDashboard) {
	i := 0
	for i < len(*clients) {
		state, err := impactDashboardStep(h, &(*clients)[i], cfg)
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
		client, ok := rt.SwapRemove(clients, i)
		if !ok {
			break
		}
		httpClose(h, client)
	}
}

func impactDashboardServe(h *Host, cfg *ImpactDashboard) (string, error) {
	shutdown, err := studioSignals(h)
	if err != nil {
		return "", err
	}
	defer func() {
		studioSignalClose(h, shutdown)
	}()
	addr, err := sys.ParseSocket("127.0.0.1:" + strconv.Itoa(int(cfg.Port)))
	if err != nil {
		return "", nil
	}
	listener, err := h.Net.Listen(addr, sys.ListenOptions{})
	if err != nil {
		return "", err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	v, err := h.Net.LocalPort(listener)
	if err != nil {
		return "", err
	}
	cfg.Port = v
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return "", err
	}
	banner := "Impact operator dashboard: http://127.0.0.1:" + strconv.Itoa(int(cfg.Port)) + "/\n"
	if err := h.Stdio.Write([]byte(banner)); err != nil {
		return "", err
	}
	var clients []HttpClient
	defer func() {
		rt.Each(clients, func(client HttpClient) { httpClose(h, client) })
	}()
	for {
		v2, err := h.Signals.TryRecv(shutdown)
		if err != nil {
			return "", err
		}
		if v2 != nil {
			break
		}
		impactDashboardClients(h, &clients, *cfg)
		fd, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				var v3 int64
				if len(clients) == 0 {
					v3 = 25
				} else {
					v3 = 1
				}
				h.Clock.Sleep(time.Duration(v3) * time.Millisecond)
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", sys.IoError{Kind: failure2.Kind, Path: failure2.Path}
			}
		}
		if len(clients) >= 16 {
			h.Net.CloseQuiet(fd)
			continue
		}
		clients = append(clients, HttpClient{
			Fd:     fd,
			Start:  h.Clock.Now(),
			Buf:    []byte(nil),
			Frame:  HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)},
			Output: []byte(nil),
		})
	}
	return banner, nil
}

func impactDashboardRun(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return 0, "impact dashboard --id ID [ID ...] [--store FILE] [--port PORT]\n", "", slices.Clone(cmd)
	}
	cfg, err := impactDashboardOptions(root, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "impact dashboard: " + failure.Message + "\n", slices.Clone(cmd)
	}
	{
		h := h.Clone()
		h.Signals = sys.LiveSignals()
		banner, err := impactDashboardServe(h, &cfg)
		if err != nil {
			failure := err.(sys.IoError)
			return 2, "", "impact dashboard: " + gateMapError(failure.Kind) + "\n", slices.Clone(cmd)
		}
		return 0, banner, "", slices.Clone(cmd)
	}
}
