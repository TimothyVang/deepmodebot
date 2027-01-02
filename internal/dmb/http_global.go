package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Worker stdout starts with zero or more SSE frames. A wait request also
// returns an HTTP status line and JSON after the final frame. Split on bytes
// before decoding so arbitrary pipe reads cannot split a Unicode scalar.
type EventDecoder struct {
	Partial  []byte
	Newline  bool
	Response bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *EventDecoder) SetDefaults() {
	v.Partial = []byte(nil)
}

func globalFrame(h *Host, thread string, run, raw string) string {
	split, ok := rt.Find(raw, "\ndata: ")
	if !ok {
		return ""
	}
	if !strings.HasPrefix(raw, "event: ") || split <= 7 || !strings.HasSuffix(raw, "\n\n") {
		return ""
	}
	name := raw[7:split]
	data := raw[split+7 : len(raw)-2]
	timeValue := traceIso(h.Clock.Wall())
	return "event: " + name + "\ndata: {\"event\":" + jsonx.Encode(name) + ",\"thread_id\":" + jsonx.Encode(thread) + ",\"run_id\":" + jsonx.Encode(run) + ",\"data\":" + data + `,"timestamp":"` + timeValue + "\"}\n\n"
}

func globalDecode(h *Host, state *EventDecoder, thread, run string, bytesValue []byte, events *[]string) int {
	if state.Response {
		return 0
	}
	start := 0
	for i := range len(bytesValue) {
		if i == start && len(state.Partial) == 0 && bytesValue[i] != 101 {
			state.Response = true
			return i
		}
		if bytesValue[i] == 10 && state.Newline {
			state.Partial = append(state.Partial, bytesValue[start:i+1]...)
			event := globalFrame(h, thread, run, rt.Lossy(state.Partial))
			if !(event == "") {
				*events = append(*events, event)
			}
			state.Partial = state.Partial[:0]
			start = i + 1
			state.Newline = false
		} else {
			state.Newline = bytesValue[i] == 10
		}
	}
	state.Partial = append(state.Partial, bytesValue[start:len(bytesValue)]...)
	return len(bytesValue)
}

func globalSubscribe(h *Host, client *HttpClient, addr, token string) {
	req := client.Frame.Req
	early, origin := httpAccess(req, addr, token)
	reply := HttpResponse{ContentType: "text/event-stream", Status: 200}
	if early != nil {
		reply = *early
	} else if req.Method == "GET" {
		client.Subscribed = true
	} else if req.Method != "HEAD" {
		reply = HttpResponse{Status: 405, ContentType: ""}
	}
	client.Output = httpWire(reply, origin, req.Method == "HEAD", false)
	client.Start = h.Clock.Now()
}

func globalSend(h *Host, client *HttpClient, events []string) (HttpProgress, error) {
	now := h.Clock.Now()
	for _, event := range events {
		if len(client.Output)+len(event) > 8388608 {
			return HttpProgressClose, nil
		}
		client.Output = append(client.Output, event...)
	}
	if len(client.Output) == 0 && now-client.Start >= 15000000000 {
		client.Output = append(client.Output, ":\n\n"...)
	}
	if len(client.Output) > 0 {
		if now-client.Start >= 30000000000 {
			return HttpProgressClose, nil
		}
		status, err := httpWrite(h, client)
		if err != nil {
			return 0, err
		}
		client.Start = now
		return status, nil
	}
	return HttpProgressPending, nil
}
