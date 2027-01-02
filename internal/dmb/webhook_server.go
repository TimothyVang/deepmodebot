package dmb

import (
	"net/netip"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WebhookServer struct {
	Secret   string
	History  WebhookHistory
	Inflight int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WebhookServer) SetDefaults() {
	v.History = WebhookHistory{}
}

// Closing a socket with unread request bytes can reset the connection before
// the peer receives its response, especially when rejecting a large upload.
func webhookWrite(h *Host, client *HttpClient) (HttpProgress, error) {
	state, err := httpWrite(h, client)
	if err != nil {
		return 0, err
	}
	if client.FinalReply && client.Sent == len(client.Output) {
		if err := h.Net.ShutdownWrite(client.Fd); err != nil {
			return 0, err
		}
		client.Output = []byte(nil)
		client.Start = h.Clock.Now()
		return HttpProgressPending, nil
	}
	return state, nil
}

func webhookStep(h *Host, client *HttpClient, server *WebhookServer, queue *rt.Channel[string]) (HttpProgress, error) {
	if h.Clock.Now()-client.Start > 15000000000 {
		return HttpProgressClose, nil
	}
	if len(client.Output) > 0 {
		v, err := webhookWrite(h, client)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if client.FinalReply {
		// Bound the drain in time and bytes. No trailing data is dispatched.
		if h.Clock.Now()-client.Start >= 1000000000 || len(client.Buf) >= 2*webhookBodyLimit {
			return HttpProgressClose, nil
		}
		n, err := h.Net.RecvUpto(client.Fd, &client.Buf, 65536)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return HttpProgressClose, nil
		}
		return HttpProgressPending, nil
	}
	n2, err := h.Net.RecvUpto(client.Fd, &client.Buf, 65536)
	if err != nil {
		return 0, err
	}
	if n2 == 0 {
		return HttpProgressClose, nil
	}
	var code uint16
	if len(client.Buf) > webhookBodyLimit+1048576 {
		code = 413
	} else {
		code = httpParse(&client.Frame, client.Buf, webhookBodyLimit, true)
	}
	if code == 0 {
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
	var response HttpResponse
	if code == 200 {
		reply, line := webhookHandle(client.Frame.Req, server.Secret, &server.History, h.Clock.Now(), server.Inflight >= webhookQueue)
		if !(line == "") {
			queue.Send(line)
			server.Inflight++
		}
		response = reply
	} else if code == 413 {
		response = webhookText(413, "payload too large")
	} else {
		response = webhookText(code, "invalid HTTP request")
	}
	client.Output = httpWire(response, "", client.Frame.Req.Method == "HEAD", false)
	client.Buf = []byte(nil)
	client.Frame = HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	client.FinalReply = true
	client.Start = h.Clock.Now()
	v2, err := webhookWrite(h, client)
	if err != nil {
		return 0, err
	}
	return v2, nil
}

// Only one task writes stdout so a partial write cannot interleave two events.
func webhookLogger(h *Host, queue *rt.Channel[string], done *rt.Channel[bool]) {
	for {
		line, err := queue.Recv()
		if err != nil {
			break
		}
		ok := rt.TryUnit(h.Stdio.Write([]byte(line))).Err == nil
		done.Send(ok)
	}
}

func webhookCompletions(server *WebhookServer, done *rt.Channel[bool]) error {
	for {
		result := done.TryRecv()
		if result.Err != nil {
			break
		}
		if !result.Value {
			return sys.IoError{Kind: sys.BrokenPipe, Path: "stdout"}
		}
		server.Inflight--
	}
	return nil
}

func webhookPollClients(h *Host, clients *[]HttpClient, server *WebhookServer, queue *rt.Channel[string]) {
	i := 0
	for i < len(*clients) {
		state, err := webhookStep(h, &(*clients)[i], server, queue)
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

func webhookReceive(h *Host, listener *sys.File, secret string, queue *rt.Channel[string], done *rt.Channel[bool], parallel bool) error {
	signals := []sys.Signal{sys.SigInt}
	if sys.Target() != sys.Windows {
		signals = append(signals, sys.SigTerm)
	}
	watch, err := h.Signals.Open(signals)
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Signals.Close(watch)
	}()
	var clients []HttpClient
	defer func() {
		rt.Each(clients, func(client HttpClient) { httpClose(h, client) })
	}()
	server := WebhookServer{Secret: secret, History: WebhookHistory{}}
	stopping := false
	if err := h.Net.SetNonblocking(listener, true); err != nil {
		return err
	}
	for {
		v, err := h.Signals.TryRecv(watch)
		if err != nil {
			return err
		}
		if v != nil {
			stopping = true
		}
		if stopping && len(clients) == 0 {
			return nil
		}
		if err := webhookAdvance(h, queue, done, parallel, &clients, &server); err != nil {
			return err
		}
		if stopping {
			h.Clock.Sleep(time.Duration(2) * time.Millisecond)
			continue
		}
		client, err := h.Net.AcceptNonblocking(listener)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				var v2 int64
				if len(clients) == 0 {
					v2 = 20
				} else {
					v2 = 1
				}
				h.Clock.Sleep(time.Duration(v2) * time.Millisecond)
				continue
			}
			return err
		}
		if len(clients) >= 64 {
			h.Net.CloseQuiet(client)
			continue
		}
		clients = append(clients, HttpClient{
			Fd:     client,
			Start:  h.Clock.Now(),
			Buf:    []byte(nil),
			Frame:  HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)},
			Output: []byte(nil),
		})
	}
}

func webhookAdvance(h *Host, queue *rt.Channel[string], done *rt.Channel[bool], parallel bool, clients *[]HttpClient, server *WebhookServer) error {
	if parallel {
		if err := webhookCompletions(server, done); err != nil {
			return err
		}
	}
	webhookPollClients(h, clients, server, queue)
	if !parallel {
		for {
			result := queue.TryRecv()
			if result.Err != nil {
				break
			}
			if err := h.Stdio.Write([]byte(result.Value)); err != nil {
				return err
			}
			server.Inflight--
		}
	}
	return nil
}

func webhookServe(h *Host, listener *sys.File, secret string) error {
	queue := rt.NewChannel[string](webhookQueue)
	done := rt.NewChannel[bool](webhookQueue)
	defer func() {
		queue.Release()
		done.Release()
	}()
	if h.Tasks.Width() <= 1 {
		if err := webhookReceive(h, listener, secret, queue, done, false); err != nil {
			return err
		}
		return nil
	}
	var result rt.Result[struct{}, error]
	{
		worker := rt.Start(func() { webhookLogger(h, queue, done) })
		status := rt.TryUnit(webhookReceive(h, listener, secret, queue, done, true))
		queue.Close()
		worker.Join()
		result = status
	}
	if result.Err != nil {
		errorValue := result.Err.(sys.IoError)
		return errorValue
	}
	return nil
}

func ghWebhook(h *Host, args []string) (byte, error) {
	flags, err := netFlags(args, []string{"addr", "secret-env"}, []string{})
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-net webhook: " + failure.Message)
		return 1, nil
	}
	if flags.Has("help") {
		if err := h.Stdio.Write([]byte("Usage: dmb-net webhook [--addr 127.0.0.1:8787] [--secret-env DMB_WEBHOOK_SECRET]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	addr, ok := flags.Get("addr")
	if !ok {
		addr = "127.0.0.1:8787"
	}
	key, ok2 := flags.Get("secret-env")
	if !ok2 {
		key = "DMB_WEBHOOK_SECRET"
	}
	secret := rt.Or(h.Env.Var(key), "")
	if rt.Trim(secret) == "" {
		h.Stdio.Eprintln("dmb-net webhook: missing webhook secret in env " + key + " (fail-closed)")
		return 1, nil
	}
	found := parseAddress(h, addr)
	if found == nil {
		h.Stdio.Eprintln("dmb-net webhook: failed to bind " + addr + ": invalid socket address")
		return 1, nil
	}
	var sock netip.AddrPort = *found
	listener, err := h.Net.Listen(sock, sys.ListenOptions{})
	if err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("dmb-net webhook: failed to bind " + addr + ": " + gateMapError(failure.Kind))
		return 1, nil
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	if err := h.Stdio.Write([]byte("dmb-net webhook listening on " + addr + "\n")); err != nil {
		return 0, err
	}
	{
		h := h.Clone()
		h.Signals = sys.LiveSignals()
		if err := webhookServe(h, listener, secret); err != nil {
			failure := err.(sys.IoError)
			h.Stdio.Eprintln("dmb-net webhook: webhook server error: " + gateMapError(failure.Kind))
			return 1, nil
		}
	}
	return 0, nil
}
