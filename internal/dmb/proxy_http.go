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

type ProxySetup struct {
	Rules jsonx.Value `json:"rules,required"`
	Token string      `json:"token,required"`
}

func proxySetup(raw string) *ProxySetup {
	config, err := jsonx.Decode[ProxySetup](raw)
	if err != nil {
		return nil
	}
	if !config.Rules.IsObject() {
		return nil
	}
	if len(config.Token) != 48 {
		return nil
	}
	for _, b := range []byte(config.Token) {
		if !(rt.HexNibble(b) != nil) {
			return nil
		}
	}
	return new(config)
}

// Feed only the normalized header to Studio's frame decoder, then resume on
// the original bytes so absolute targets and binary bodies are never decoded.
func proxyHead(frame *HttpFrame, text string) uint16 {
	lines := rt.Split(text, "\r\n")
	start := rt.Split(lines[0], " ")
	if len(start) != 3 || !proxyValidKey(start[0]) {
		return 400
	}
	if rt.AsciiLower(start[0]) == "connect" {
		return 405
	}
	target := start[1]
	absolute := strings.HasPrefix(rt.AsciiLower(target), "https://")
	if !absolute && !strings.HasPrefix(target, "/") {
		return 400
	}
	if !proxyValidValue(target) {
		return 400
	}
	var keys rt.Set[string]
	head := []byte(nil)
	head = append(head, (start[0] + " / " + start[2] + "\r\n")...)
	end := len(lines)
	for i := 1; i < end; i++ {
		row := rt.SplitN(lines[i], ":", 2)
		if len(row) != 2 || !proxyValidKey(row[0]) {
			return 400
		}
		if !keys.Insert(rt.AsciiLower(row[0])) {
			return 400
		}
		head = append(head, lines[i]...)
		head = append(head, "\r\n"...)
	}
	head = append(head, "\r\n"...)
	code := httpParse(frame, head, proxyLimit, true)
	if code != 0 && code != 200 {
		return code
	}
	frame.Offset = len(text) + 4
	if absolute {
		if keys.Has("x-dmb-target-url") {
			return 400
		}
		frame.Req.Headers.Insert("x-dmb-target-url", target)
	} else {
		frame.Req.Path = target
	}
	return 0
}

func proxyParse(frame *HttpFrame, data []byte) uint16 {
	if len(data) > proxyLimit+1048576 {
		return 413
	}
	if frame.Offset == 0 {
		found := httpEnd(data, 0, true)
		if found == nil {
			if len(data) > 32768 {
				return 431
			}
			return 0
		}
		end := *found
		if end > 32768 {
			return 431
		}
		text, err := rt.Text(data[:end])
		if err != nil {
			return 400
		}
		status := proxyHead(frame, text)
		if status != 0 {
			return status
		}
	}
	return httpParse(frame, data, proxyLimit, true)
}

func proxyStep(h *Host, client *HttpClient, config ProxySetup) (HttpProgress, error) {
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
	v2, err := h.Net.RecvUpto(client.Fd, &client.Buf, 65536)
	if err != nil {
		return 0, err
	}
	if v2 == 0 {
		return HttpProgressClose, nil
	}
	status := proxyParse(&client.Frame, client.Buf)
	if status == 0 {
		if !client.SentContinue && client.Frame.Offset > 0 {
			v3, _ := client.Frame.Req.Headers.Get("expect")
			if rt.AsciiLower(v3) == "100-continue" {
				client.Output = append(client.Output, "HTTP/1.1 100 Continue\r\n\r\n"...)
				client.SentContinue = true
				v4, err := httpWrite(h, client)
				if err != nil {
					return 0, err
				}
				return v4, nil
			}
		}
		return HttpProgressPending, nil
	}
	client.Buf = []byte(nil)
	if status == 200 {
		client.Output = proxyForward(h, config.Rules, config.Token, client.Frame.Req)
	} else {
		client.Output = httpWire(httpError(status, "invalid HTTP request"), "", false, false)
	}
	client.Frame = HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	client.FinalReply = true
	client.Start = h.Clock.Now()
	v3, err := httpWrite(h, client)
	if err != nil {
		return 0, err
	}
	return v3, nil
}

func proxyClients(h *Host, clients *[]HttpClient, config ProxySetup) {
	i := 0
	for i < len(*clients) {
		state, err := proxyStep(h, &(*clients)[i], config)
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

func proxyChild(h *Host) byte {
	input, err := h.Stdio.ReadAll(1048576)
	if err != nil {
		return 1
	}
	v, _ := rt.Text(input)
	found := proxySetup(v)
	if found == nil {
		return 1
	}
	config := *found
	found2 := parseAddress(h, "127.0.0.1:0")
	if found2 == nil {
		return 1
	}
	var addr netip.AddrPort = *found2
	listener, err := h.Net.Listen(addr, sys.ListenOptions{})
	if err != nil {
		return 1
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return 1
	}
	port, err := h.Net.LocalPort(listener)
	if err != nil {
		return 1
	}
	if err := h.Stdio.Write([]byte(strconv.Itoa(int(port)) + "\n")); err != nil {
		return 1
	}
	var clients []HttpClient
	defer func() {
		rt.Each(clients, func(client HttpClient) { httpClose(h, client) })
	}()
	// A broken stdout pipe also ends the listener after abrupt parent exit.
	heartbeat := h.Clock.Now()
	for {
		if h.Clock.Now()-heartbeat >= 1000000000 {
			if err := h.Stdio.Write([]byte("\n")); err != nil {
				return 1
			}
			heartbeat = h.Clock.Now()
		}
		proxyClients(h, &clients, config)
		fd, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				var delay int64
				if len(clients) == 0 {
					delay = 25
				} else {
					delay = 1
				}
				h.Clock.Sleep(time.Duration(delay) * time.Millisecond)
				continue
			}
			if _, ok := err.(sys.IoError); ok {
				return 1
			}
		}
		if len(clients) >= 8 {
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
}
