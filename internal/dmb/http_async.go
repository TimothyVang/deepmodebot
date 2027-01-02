package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type HttpJob struct {
	Cfg  StudioConfig `json:"cfg,required"`
	ID   string       `json:"id,required"`
	Args string       `json:"args,required"`
	Mode string       `json:"mode,required"`
	Cron string       `json:"cron,required"`
}

type HttpWorker struct {
	Thread       string
	ID           string
	Handles      []*sys.Child
	Pending      *HttpJob
	Sequence     int
	Mode         string
	Cron         string
	Origin       string
	Sockets      []*sys.File
	Buffer       []byte
	Decoder      EventDecoder
	Written      int
	Done         bool
	Disconnected bool
	LastWrite    int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpWorker) SetDefaults() {
	v.Decoder = EventDecoder{Partial: []byte(nil)}
}

func httpBackground(h *Host, job HttpJob) (string, error) {
	if job.Mode == "bridge" {
		v, err := bridgeWorker(h, job.Args)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	db, err := openDB(job.Cfg.DBPath, false)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;"); err != nil {
		return "", err
	}
	if job.Mode == "async" && job.Cron == "@arena" {
		v, err := httpArenaWorker(h, db, job)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if job.Mode == "eval" {
		spec, err := jsonx.Decode[EvalSpec](job.Args)
		if err != nil {
			return "", DbError{Message: "invalid evaluation request"}
		}
		v2, err := evalRun(h, db, job.Cfg, spec)
		if err != nil {
			return "", err
		}
		return v2, nil
	}
	server := StudioMcp{DB: db, Cfg: rt.Clone(job.Cfg), Logins: PvLogins{}, WebhookReplay: HttpWebhookReplay{}}
	if job.Mode == "openai" {
		v3, err := httpOpenaiWorker(h, server, job.Args)
		if err != nil {
			return "", err
		}
		return v3, nil
	}
	args, err := jsonx.Parse(job.Args)
	if err != nil {
		return "", DbError{Message: "invalid background run"}
	}
	result := rt.Try(mcpRun(h, server, args, job.ID, true))
	if !(job.Cron == "") {
		if err := executeBound(db, "UPDATE schedules SET last_run_at=?1 WHERE id=?2", []Param{ParamText{liveStamp(h)}, ParamText{job.Cron}}); err != nil {
			return "", err
		}
	}
	if result.Err == nil {
		return result.Value, nil
	}
	errValue := result.Err.(DbError)
	return "", errValue
}

func httpJobCLI(h *Host) byte {
	data, err := h.Stdio.ReadAll(33554432)
	if err != nil {
		return 1
	}
	raw, err := rt.Text(data)
	if err != nil {
		return 1
	}
	job, err := jsonx.Decode[HttpJob](raw)
	if err != nil {
		return 1
	}
	if job.ID == "" || job.Cfg.DBPath == "" {
		return 1
	}
	result, err := httpBackground(h, job)
	if err != nil {
		failure := err.(DbError)
		if job.Mode == "openai" {
			_ = h.Stdio.Write([]byte("502\n{\"error\":{\"message\":" + jsonx.Encode(failure.Message) + "}}"))
			return 1
		}
		if job.Mode == "bridge" {
			_ = h.Stdio.Write([]byte("502\n" + httpError(502, failure.Message).Body))
			return 1
		}
		if job.Mode == "eval" {
			_ = h.Stdio.Write([]byte("400\n" + httpError(400, failure.Message).Body))
			return 1
		}
		errorValue := httpError(500, failure.Message)
		httpEvent(h, "error", errorValue.Body)
		if job.Mode == "wait" {
			_ = h.Stdio.Write([]byte("500\n" + errorValue.Body))
		}
		if failure.Message != "run cancelled" {
			h.Stdio.Eprintln("Studio run " + job.ID + " failed: " + failure.Message)
		}
		return 1
	}
	if httpWaitMode(job.Mode) {
		if err := h.Stdio.Write([]byte("200\n" + result)); err != nil {
			return 1
		}
	}
	return 0
}

func httpStartJob(h *Host, job HttpJob) (*sys.Child, error) {
	v, err := studioExecutable(h)
	if err != nil {
		return nil, err
	}
	cmd := sys.NewCommand(v)
	cmd.Args = []string{"__studio-run"}
	cmd.TimeoutNs = 1800000000000
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Inherit, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return nil, DbError{Message: "cannot launch Studio run"}
	}
	payload := jsonx.Encode(job)
	if rt.TryUnit(child.WriteAll([]byte(payload))).Err != nil {
		child.Abort()
		return nil, DbError{Message: "cannot send Studio run"}
	}
	child.CloseStdin()
	return child, nil
}

func httpSchedule(h *Host, workers *[]HttpWorker, server StudioMcp, thread string, args jsonx.Value, mode string, origin, cron string) (HttpResponse, error) {
	if server.Cfg.DBPath == ":memory:" && mode != "bridge" {
		return httpError(503, "background runs require a file-backed database"), nil
	}
	if len(*workers) >= 32 {
		return httpError(503, "too many active runs"), nil
	}
	sequence := 0
	for i := range len(*workers) {
		if (*workers)[i].Thread == thread && (*workers)[i].Sequence >= sequence {
			sequence = (*workers)[i].Sequence + 1
		}
	}
	id, err := liveID(server.DB)
	if err != nil {
		return HttpResponse{}, err
	}
	job := HttpJob{Cfg: rt.Clone(server.Cfg), ID: id, Args: orderedJSON(args), Mode: mode, Cron: cron}
	var pending *HttpJob
	var handles []*sys.Child
	if sequence == 0 {
		child, err := httpStartJob(h, job)
		if err != nil {
			return HttpResponse{}, err
		}
		var active []*sys.Child
		active = append(active, child)
		handles = active
	} else {
		pending = new(job)
		handles = []*sys.Child{}
	}
	var buffer []byte
	if mode == "stream" {
		buffer = httpWire(HttpResponse{ContentType: "text/event-stream", Status: 200}, origin, false, false)
	} else {
		buffer = []byte(nil)
	}
	*workers = append(*workers, HttpWorker{
		Thread:    thread,
		ID:        id,
		Handles:   handles,
		Pending:   pending,
		Sequence:  sequence,
		Mode:      mode,
		Origin:    origin,
		Sockets:   []*sys.File{},
		Cron:      cron,
		Buffer:    buffer,
		LastWrite: h.Clock.Now(),
		Decoder:   EventDecoder{Partial: []byte(nil)},
	})
	return httpJSON(202, `{"run_id":"`+id+`","thread_id":`+jsonx.Encode(thread)+`,"status":"pending","created_at":"`+liveStamp(h)+"\"}"), nil
}

func httpCancelRun(h *Host, workers []HttpWorker, db int, thread, id string) (_ bool, err error) {
	for i := range len(workers) {
		var out bool
		leave, err := func() (leave bool, err error) {
			if workers[i].ID != id || workers[i].Thread != thread {
				return false, nil
			}
			if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
				return false, err
			}
			defer func() {
				if err != nil {
					_ = execute(db, "ROLLBACK")
				}
			}()
			stamp := liveStamp(h)
			if err := executeBound(db, "UPDATE runs SET status='error',error='run cancelled',end_time=?1 WHERE id=?2 AND thread_id=?3 AND status='running' AND parent_run_id=''", []Param{ParamText{stamp}, ParamText{id}, ParamText{thread}}); err != nil {
				return false, err
			}
			changed := SqliteChanges(db) == 1
			if changed {
				if err := executeBound(db, "UPDATE threads SET status='idle',updated_at=?1 WHERE thread_id=?2 AND status='busy'", []Param{ParamText{stamp}, ParamText{thread}}); err != nil {
					return false, err
				}
			}
			if err := execute(db, "COMMIT"); err != nil {
				return false, err
			}
			out = changed
			return true, nil
		}()
		if err != nil {
			return false, err
		}
		if leave {
			return out, nil
		}
	}
	return false, nil
}

func httpQueueEval(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, origin string) (*HttpResponse, error) {
	if req.Method != "POST" {
		return new(httpError(405, "POST required")), nil
	}
	if len(req.Body) > 2097152 {
		return new(httpError(400, "length limit exceeded")), nil
	}
	spec, err := jsonx.Decode[EvalSpec](req.Body)
	if err != nil {
		bad := err.(jsonx.Bad)
		return new(httpError(400, guardJSONError(req.Body, bad))), nil
	}
	args, err := jsonx.Parse(jsonx.Encode(spec))
	if err != nil {
		return new(httpError(400, "invalid evaluation request")), nil
	}
	v, err := liveID(server.DB)
	if err != nil {
		return nil, err
	}
	key := "eval-" + v
	v2, err := httpSchedule(h, workers, server, key, args, "eval", origin, "")
	if err != nil {
		return nil, err
	}
	return new(v2), nil
}

func httpQueueRun(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, origin string, parts []string) (*HttpResponse, error) {
	if len(parts) == 6 && parts[5] == "cancel" {
		if req.Method != "POST" {
			return new(HttpResponse{Status: 405, ContentType: ""}), nil
		}
		ok, err := httpCancelRun(h, *workers, server.DB, parts[2], parts[4])
		if err != nil {
			return nil, err
		}
		return new(httpJSON(200, "{\"cancelled\":"+strconv.FormatBool(ok)+",\"run_id\":"+jsonx.Encode(parts[4])+"}")), nil
	}
	var mode string
	if len(parts) == 4 {
		mode = "async"
	} else if len(parts) == 5 && (parts[4] == "wait" || parts[4] == "stream") {
		mode = parts[4]
	} else {
		return nil, nil
	}
	if req.Method != "POST" {
		if mode == "async" {
			return nil, nil
		}
		return new(HttpResponse{Status: 405, ContentType: ""}), nil
	}
	if len(req.Body) > 8388608 {
		return new(httpError(400, "length limit exceeded")), nil
	}
	var v string
	if req.Body == "" {
		v = "{}"
	} else {
		v = req.Body
	}
	doc, err := jsonx.Parse(v)
	if err != nil {
		bad := err.(jsonx.Bad)
		return new(httpError(400, guardJSONError(req.Body, bad))), nil
	}
	v2, err := httpSchedule(h, workers, server, parts[2], httpRunArgs(parts[2], doc), mode, origin, "")
	if err != nil {
		return nil, err
	}
	return new(v2), nil
}

func httpAsync(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, origin string) (*HttpResponse, error) {
	v, err := httpArena(h, workers, server, req, origin)
	if err != nil {
		return nil, err
	}
	if v != nil {
		return new(*v), nil
	}
	if req.Path == "/v1/chat/completions" || req.Path == "/v1/responses" {
		v2, err := httpOpenai(h, workers, server, req, origin)
		if err != nil {
			return nil, err
		}
		return new(v2), nil
	}
	if req.Path == "/api/studio/mcp/tools" || req.Path == "/api/studio/mcp/call" {
		v3, err := httpBridgeRequest(h, workers, server, req, origin)
		if err != nil {
			return nil, err
		}
		return new(v3), nil
	}
	if req.Path == "/api/evals/run" || req.Path == "/api/studio/evals/run" {
		v4, err := httpQueueEval(h, workers, server, req, origin)
		if err != nil {
			return nil, err
		}
		return v4, nil
	}
	if !strings.HasPrefix(req.Path, "/threads/") {
		return nil, nil
	}
	parts := rt.Split(req.Path, "/")
	if len(parts) == 4 && parts[3] == "steer" && !(parts[2] == "") {
		v5, err := httpSteer(h, workers, server, req, parts[2], origin)
		if err != nil {
			return nil, err
		}
		return new(v5), nil
	}
	if len(parts) == 3 && req.Method == "DELETE" {
		for i := range len(*workers) {
			if (*workers)[i].Thread == parts[2] {
				(*workers)[i].Pending = nil
				if _, err := httpCancelRun(h, *workers, server.DB, parts[2], (*workers)[i].ID); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	}
	if len(parts) < 4 || parts[2] == "" || parts[3] != "runs" {
		return nil, nil
	}
	v6, err := httpQueueRun(h, workers, server, req, origin, parts)
	if err != nil {
		return nil, err
	}
	return v6, nil
}

type HttpSteer struct {
	Action  string `json:"action"`
	RunID   string `json:"run_id"`
	Message string `json:"message"`
	Harness string `json:"harness"`
	Model   string `json:"model"`
}

func httpSteer(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, thread, origin string) (HttpResponse, error) {
	if req.Method != "POST" {
		return HttpResponse{Status: 405, ContentType: ""}, nil
	}
	if len(req.Body) > 2097152 {
		return httpError(400, "length limit exceeded"), nil
	}
	input, err := jsonx.Decode[HttpSteer](req.Body)
	if err != nil {
		bad := err.(jsonx.Bad)
		return httpError(400, guardJSONError(req.Body, bad)), nil
	}
	ok := !(input.RunID == "")
	if ok {
		v, err := httpCancelRun(h, *workers, server.DB, thread, input.RunID)
		if err != nil {
			return HttpResponse{}, err
		}
		ok = v
	}
	cancelled := ok
	fields := "\"cancelled\":" + strconv.FormatBool(cancelled) + ",\"thread_id\":" + jsonx.Encode(thread)
	if input.Action == "cancel" {
		return httpJSON(200, "{"+fields+"}"), nil
	}
	if !(rt.Trim(input.Message) == "") {
		prompt := "[Live Steering Override] " + input.Message
		args, err := jsonx.Parse("{\"prompt\":" + jsonx.Encode(prompt) + ",\"harness\":" + jsonx.Encode(input.Harness) + ",\"model\":" + jsonx.Encode(input.Model) + "}")
		if err != nil {
			return httpError(400, "invalid steering request"), nil
		}
		accepted, err := httpSchedule(h, workers, server, thread, httpRunArgs(thread, args), "async", origin, "")
		if err != nil {
			return HttpResponse{}, err
		}
		if accepted.Status != 202 {
			return accepted, nil
		}
	}
	return httpJSON(202, "{\"steered\":true,"+fields+"}"), nil
}
