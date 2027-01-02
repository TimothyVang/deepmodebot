package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// The Studio receiver owns this bounded FIFO. Unlike /webhook, its IDs
// are optional and each channel has an independent replay namespace.
const httpWebhookCap int = 4096

type HttpWebhookReplay struct {
	Keys  rt.Set[string]
	Queue []rt.Tuple2[string, int]
	First int
}

func httpWebhookForget(history *HttpWebhookReplay) {
	history.Keys.Remove(history.Queue[history.First].A)
	history.First = (history.First + 1) % httpWebhookCap
}

func httpWebhookRecord(history *HttpWebhookReplay, source, id string, body []byte, now int) bool {
	for !(history.Keys.Len() == 0) {
		when := history.Queue[history.First].B
		if now < when || now-when < webhookTtl {
			break
		}
		httpWebhookForget(history)
	}
	keys := []string{"body:" + source + ":" + hex.EncodeToString(rt.SHA256(body))}
	if !(id == "") {
		keys = append(keys, "id:"+source+":"+id)
	}
	for _, key := range keys {
		if history.Keys.Has(key) {
			return false
		}
	}
	for _, key2 := range keys {
		if history.Keys.Len() == httpWebhookCap {
			httpWebhookForget(history)
		}
		index := (history.First + history.Keys.Len()) % httpWebhookCap
		history.Keys.Insert(key2)
		if index == len(history.Queue) {
			history.Queue = append(history.Queue, rt.Tuple2[string, int]{A: key2, B: now})
		} else {
			history.Queue[index] = rt.Tuple2[string, int]{A: key2, B: now}
		}
	}
	return true
}

func httpWebhookPrompt(obj jsonx.Value) string {
	prompt := streamString(obj, []string{"prompt"})
	if !(prompt == "") {
		return prompt
	}
	v, _ := obj.Get("comment")
	v2, _ := v.Get("body")
	if found := v2.AsString(); found != nil {
		return *found
	}
	v3, _ := obj.Get("event")
	return streamString(v3, []string{"text"})
}

func httpWebhookStart(h *Host, workers *[]HttpWorker, server *StudioMcp, prompt string) string {
	v, err := jsonx.Parse(`{"source":"webhook"}`)
	if err != nil {
		v = jsonx.Value{}
	}
	opts := HttpCreateThread{AssistantID: "deepmode-worker", Harness: server.Cfg.DefaultHarness, SandboxTier: "worktree", Metadata: v}
	created, err := httpStoreThread(h, *server, opts, "{\"messages\":[]}")
	if err != nil {
		return ""
	}
	v2, err := jsonx.Parse(created.Body)
	if err != nil {
		v2 = jsonx.Value{}
	}
	thread := streamString(v2, []string{"thread_id"})
	if thread == "" {
		return ""
	}
	request := HttpRequest{Method: "POST", Path: "/threads", Body: jsonx.Encode(opts), Raw: []byte(nil)}
	if rt.TryUnit(httpWorkspace(h, server, request, created)).Err != nil {
		h.Stdio.Eprintln("Studio webhook: could not register worktree")
	}
	input, err := jsonx.Parse("{\"prompt\":" + jsonx.Encode(prompt) + "}")
	if err != nil {
		return thread
	}
	scheduled, err := httpSchedule(h, workers, *server, thread, httpRunArgs(thread, input), "async", "", "")
	if err != nil {
		h.Stdio.Eprintln("Studio webhook: scheduling failed")
		return thread
	}
	if scheduled.Status != 202 {
		h.Stdio.Eprintln("Studio webhook: scheduling declined")
	}
	return thread
}

func httpWebhook(h *Host, workers *[]HttpWorker, server *StudioMcp, req HttpRequest) HttpResponse {
	parts := rt.Split(req.Path, "/")
	if len(parts) != 3 || parts[1] != "webhooks" || parts[2] == "" {
		return HttpResponse{Status: 404, ContentType: ""}
	}
	if req.Method != "POST" {
		return HttpResponse{Status: 405, ContentType: ""}
	}
	source := parts[2]
	secret := rt.Trim(rt.Or(h.Env.Var("DMB_WEBHOOK_SECRET"), ""))
	if secret == "" {
		return httpError(503, "webhook endpoint disabled: DMB_WEBHOOK_SECRET is not configured")
	}
	if len(req.Raw) > 4194304 {
		return httpError(413, "webhook payload too large")
	}
	v, _ := req.Headers.Get("x-hub-signature-256")
	header := rt.Trim(v)
	if !webhookSignature(secret, header, req.Raw) {
		return httpError(401, "invalid webhook signature")
	}
	delivery, ok2 := req.Headers.Get("x-github-delivery")
	if !ok2 {
		v2, ok3 := req.Headers.Get("x-delivery-id")
		if !ok3 {
			v3, _ := req.Headers.Get("x-webhook-id")
			v2 = v3
		}
		delivery = v2
	}
	if !httpWebhookRecord(&server.WebhookReplay, source, rt.Trim(delivery), req.Raw, h.Clock.Now()) {
		return httpError(409, "duplicate or replayed webhook")
	}
	v3, _ := rt.Text(req.Raw)
	obj, err := jsonx.Parse(v3)
	if err != nil {
		obj = jsonx.Value{}
	}
	challenge := streamString(obj, []string{"challenge"})
	if !(challenge == "") {
		return httpJSON(200, "{\"challenge\":"+jsonx.Encode(challenge)+"}")
	}
	stamp := cockpitStr(liveStamp(h))
	trace := TracePayload{
		SessionName: "webhooks",
		Name:        "webhook:" + source,
		RunType:     "chain",
		StartTime:   stamp,
		EndTime:     stamp,
		Inputs:      obj,
		Tags:        []string{"webhook", source},
		Outputs:     jsonx.Value{},
		Extra:       jsonx.Value{},
	}
	if rt.Try(traceStore(h, server.DB, trace, "webhook")).Err != nil {
		h.Stdio.Eprintln("Studio webhook: could not store trace")
	}
	prompt := httpWebhookPrompt(obj)
	var thread string
	if strings.Contains(rt.AsciiLower(prompt), "@deepmodebot") {
		thread = httpWebhookStart(h, workers, server, prompt)
	} else {
		thread = ""
	}
	return httpJSON(202, `{"accepted":true,"source":`+jsonx.Encode(source)+",\"thread_id\":"+jsonx.Encode(thread)+"}")
}
