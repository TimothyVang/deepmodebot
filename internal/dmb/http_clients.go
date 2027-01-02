package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type HttpClient struct {
	Fd           *sys.File
	Start        int
	Buf          []byte
	Frame        HttpFrame
	Output       []byte
	Sent         int
	SentContinue bool
	Subscribed   bool
	FinalReply   bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpClient) SetDefaults() {
	v.Buf = []byte(nil)
	v.Frame = HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	v.Output = []byte(nil)
}

type HttpProgress int

const (
	HttpProgressPending HttpProgress = iota
	HttpProgressClose
	HttpProgressTransfer
)

var httpProgressNames = [...]string{"Pending", "Close", "Transfer"}

func (v HttpProgress) String() string      { return "HttpProgress." + httpProgressNames[v] }
func (v HttpProgress) EnumNames() []string { return httpProgressNames[:] }

func httpClose(h *Host, client HttpClient) {
	h.Net.CloseQuiet(client.Fd)
}

func httpWrite(h *Host, client *HttpClient) (HttpProgress, error) {
	n, err := h.Net.SendFrom(client.Fd, client.Output, client.Sent)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return HttpProgressClose, nil
	}
	client.Sent += n
	if client.Sent == len(client.Output) {
		if client.FinalReply {
			return HttpProgressClose, nil
		}
		client.Output = []byte(nil)
		client.Sent = 0
	}
	return HttpProgressPending, nil
}

func httpStep(h *Host, client *HttpClient, workers *[]HttpWorker, server *StudioMcp, token string, events []string) (HttpProgress, error) {
	if client.Subscribed {
		v, err := globalSend(h, client, events)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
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
	n, err := h.Net.RecvUpto(client.Fd, &client.Buf, 65536)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return HttpProgressClose, nil
	}
	var status uint16
	if len(client.Buf) > httpBodyLimit+1048576 {
		status = 413
	} else {
		status = httpParse(&client.Frame, client.Buf, httpBodyLimit, false)
	}
	if status == 0 {
		if !client.SentContinue && client.Frame.Offset > 0 {
			v2, _ := client.Frame.Req.Headers.Get("expect")
			if rt.AsciiLower(v2) == "100-continue" {
				client.Output = append(client.Output, "HTTP/1.1 100 Continue\r\n\r\n"...)
				client.SentContinue = true
				v3, err := httpWrite(h, client)
				if err != nil {
					return 0, err
				}
				return v3, nil
			}
		}
		return HttpProgressPending, nil
	}
	client.Buf = []byte(nil)
	if status != 200 {
		client.Output = httpWire(httpError(status, "invalid HTTP request"), "", false, false)
	} else if client.Frame.Req.Path == "/api/studio/events" {
		globalSubscribe(h, client, server.Cfg.BindAddr, token)
	} else {
		found := httpDispatch(h, workers, server, &client.Frame.Req, token)
		if found == nil {
			return HttpProgressTransfer, nil
		}
		client.Output = *found
	}
	client.Frame = HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	client.FinalReply = !client.Subscribed
	client.Start = h.Clock.Now()
	v2, err := httpWrite(h, client)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

// Each socket advances at most one read and one write per pass. Only waiting
// and streaming requests transfer the connection to a background run.
func httpClients(h *Host, clients *[]HttpClient, workers *[]HttpWorker, server *StudioMcp, token string, events []string) {
	i := 0
	for i < len(*clients) {
		state, err := httpStep(h, &(*clients)[i], workers, server, token, events)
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
		if state == HttpProgressTransfer {
			last := len(*workers) - 1
			(*workers)[last].Sockets = append((*workers)[last].Sockets, client.Fd)
		} else {
			httpClose(h, client)
		}
	}
}
