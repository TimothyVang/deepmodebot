package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

type ChatMessage struct {
	Role    string `json:"role,required"`
	Content string `json:"content,required"`
}

type CompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	MaxTokens   int32         `json:"max_tokens"`
	Temperature *float64      `json:"temperature"`
	Stream      bool          `json:"stream"`
}

type CompletionResult struct {
	Provider         string
	Model            string
	Text             string
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
}

type OpenAiJob struct {
	Responses bool              `json:"responses,required"`
	Request   CompletionRequest `json:"request,required"`
}

func httpOpenaiParse(body string, responses bool) (OpenAiJob, error) {
	if !responses {
		v, err := jsonx.Decode[CompletionRequest](body)
		if err != nil {
			return OpenAiJob{}, err
		}
		return OpenAiJob{Responses: false, Request: v}, nil
	}
	doc, err := jsonx.Parse(body)
	if err != nil {
		return OpenAiJob{}, err
	}
	var messages []ChatMessage
	input, _ := doc.Get("input")
	if found := input.AsString(); found != nil {
		messages = append(messages, ChatMessage{Role: "user", Content: *found})
	} else if input.IsList() {
		items := input.Items()
		for i := range len(items) {
			if !items[i].IsObject() {
				continue
			}
			role := boardDisplay(items[i], "role", "")
			if role == "" {
				role = "user"
			}
			messages = append(messages, ChatMessage{Role: role, Content: boardDisplay(items[i], "content", "")})
		}
	}
	return OpenAiJob{Responses: true, Request: CompletionRequest{Model: boardDisplay(doc, "model", ""), Messages: messages}}, nil
}

func httpOpenai(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, origin string) (HttpResponse, error) {
	if req.Method != "POST" {
		return httpError(405, "POST required"), nil
	}
	if len(req.Body) > 16777216 {
		return httpError(400, "length limit exceeded"), nil
	}
	job, err := httpOpenaiParse(req.Body, req.Path == "/v1/responses")
	if err != nil {
		bad := err.(jsonx.Bad)
		return httpError(400, guardJSONError(req.Body, bad)), nil
	}
	args, err := jsonx.Parse(jsonx.Encode(job))
	if err != nil {
		return httpError(400, "invalid completion request"), nil
	}
	v, err := liveID(server.DB)
	if err != nil {
		return HttpResponse{}, err
	}
	v2, err := httpSchedule(h, workers, server, "openai-"+v, args, "openai", origin, "")
	if err != nil {
		return HttpResponse{}, err
	}
	return v2, nil
}

func httpOpenaiInputs(req CompletionRequest) string {
	src := "{\"model\":" + jsonx.Encode(req.Model) + ",\"messages\":" + jsonx.Encode(req.Messages) + ",\"stream\":" + strconv.FormatBool(req.Stream)
	if req.MaxTokens != 0 {
		src += (",\"max_tokens\":" + strconv.Itoa(int(req.MaxTokens)))
	}
	if req.Temperature != nil {
		src += (",\"temperature\":" + jsonx.Encode(*req.Temperature))
	}
	src += "}"
	return src
}

func httpOpenaiTrace(h *Host, db int, req CompletionRequest, res CompletionResult, start string, elapsed int64) (err error) {
	id, err := liveID(db)
	if err != nil {
		return err
	}
	tags := []string{"gateway", res.Provider}
	if err := execute(db, "SAVEPOINT gateway_run"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK TO gateway_run; RELEASE gateway_run")
		}
	}()
	v2 := "INSERT OR IGNORE INTO sessions(id,name,created_at) VALUES (?,'provider-gateway',?)"
	v, err := liveID(db)
	if err != nil {
		return err
	}
	if err := executeBound(db, v2, []Param{ParamText{v}, ParamText{start}}); err != nil {
		return err
	}
	if err := executeBound(db, "INSERT INTO runs("+runColumns+") VALUES (?1,?1,'','','provider-gateway',?2,'llm','success','provider-gateway',?3,?4,'',?5,?6,?7,?8,?9,?10,?11,?12,'{}',?13,'')", []Param{ParamText{id}, ParamText{"gateway:" + res.Provider + "/" + res.Model}, ParamText{res.Provider}, ParamText{res.Model}, ParamText{start}, ParamText{traceIso(h.Clock.Wall())}, ParamInteger{elapsed}, ParamInteger{res.PromptTokens}, ParamInteger{res.CompletionTokens}, ParamInteger{res.TotalTokens}, ParamText{httpOpenaiInputs(req)}, ParamText{"{\"text\":" + jsonx.Encode(res.Text) + "}"}, ParamText{jsonx.Encode(tags)}}); err != nil {
		return err
	}
	if err := indexRun(db, id); err != nil {
		return err
	}
	if err := execute(db, "RELEASE gateway_run"); err != nil {
		return err
	}
	return nil
}

func httpOpenaiReply(job OpenAiJob, res CompletionResult, uuid string, now int64) string {
	suffix := firstChars(uuid, 12)
	model := jsonx.Encode(res.Provider + "/" + res.Model)
	text := jsonx.Encode(res.Text)
	if job.Responses {
		output := `[{"type":"message","role":"assistant","content":[{"type":"output_text","text":` + text + "}]}]"
		usage := "{\"input_tokens\":" + strconv.FormatInt(res.PromptTokens, 10) + ",\"output_tokens\":" + strconv.FormatInt(res.CompletionTokens, 10) + ",\"total_tokens\":" + strconv.FormatInt(res.TotalTokens, 10) + "}"
		return `{"id":"resp_` + suffix + `","object":"response","model":` + model + ",\"output_text\":" + text + ",\"output\":" + output + ",\"usage\":" + usage + "}"
	}
	common := `"id":"chatcmpl-` + suffix + `","created":` + strconv.FormatInt(now, 10) + ",\"model\":" + model
	message := `{"role":"assistant","content":` + text + "}"
	if job.Request.Stream {
		start := "{" + common + `,"object":"chat.completion.chunk","choices":[{"index":0,"delta":` + message + ",\"finish_reason\":null}]}"
		stop := "{" + common + `,"object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
		return "data: " + start + "\n\ndata: " + stop + `

data: [DONE]

`
	}
	usage := "{\"prompt_tokens\":" + strconv.FormatInt(res.PromptTokens, 10) + ",\"completion_tokens\":" + strconv.FormatInt(res.CompletionTokens, 10) + ",\"total_tokens\":" + strconv.FormatInt(res.TotalTokens, 10) + "}"
	return `{"object":"chat.completion",` + common + `,"choices":[{"index":0,"finish_reason":"stop","message":` + message + "}],\"usage\":" + usage + "}"
}

func httpOpenaiWorker(h *Host, server StudioMcp, raw string) (string, error) {
	job, err := jsonx.Decode[OpenAiJob](raw)
	if err != nil {
		return "", DbError{Message: "invalid completion request"}
	}
	start := h.Clock.Now()
	stamp := traceIso(h.Clock.Wall())
	result, err := providerComplete(h, server.DB, server.Cfg, job.Request)
	if err != nil {
		return "", err
	}
	if !job.Responses {
		elapsed := int64((h.Clock.Now() - start) / 1000000)
		_ = httpOpenaiTrace(h, server.DB, job.Request, result, stamp, elapsed)
	}
	v, err := liveID(server.DB)
	if err != nil {
		return "", err
	}
	return httpOpenaiReply(job, result, v, h.Clock.Wall().Ns/1000000000), nil
}
