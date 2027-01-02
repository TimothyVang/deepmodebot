package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type TracePayload struct {
	ID          string      `json:"id"`
	TraceID     string      `json:"trace_id"`
	ParentRunID string      `json:"parent_run_id"`
	SessionName string      `json:"session_name"`
	Name        string      `json:"name"`
	RunType     string      `json:"run_type"`
	DottedOrder string      `json:"dotted_order"`
	StartTime   jsonx.Value `json:"start_time"`
	EndTime     jsonx.Value `json:"end_time"`
	Inputs      jsonx.Value `json:"inputs"`
	Outputs     jsonx.Value `json:"outputs"`
	Extra       jsonx.Value `json:"extra"`
	Tags        []string    `json:"tags"`
	Error       string      `json:"error"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *TracePayload) SetDefaults() {
	v.StartTime = jsonx.Value{}
	v.EndTime = jsonx.Value{}
	v.Inputs = jsonx.Value{}
	v.Outputs = jsonx.Value{}
	v.Extra = jsonx.Value{}
}

type TraceBatch struct {
	Post  []TracePayload `json:"post"`
	Patch []TracePayload `json:"patch"`
}

type TraceQuery struct {
	Trace    string `json:"trace"`
	ThreadID string `json:"thread_id"`
	Query    string `json:"query"`
	IsRoot   bool   `json:"is_root"`
	Limit    int32  `json:"limit"`
}

func traceIso(tValue rt.Timestamp) string {
	raw := rt.FormatTime(tValue)
	var stamp strings.Builder
	stamp.WriteString(raw[:len(raw)-1])
	if !strings.Contains(stamp.String(), ".") {
		stamp.WriteString(".")
	}
	for len(stamp.String()) < 29 {
		stamp.WriteString("0")
	}
	return stamp.String() + "Z"
}

func traceTime(v jsonx.Value) string {
	if found := v.AsString(); found != nil {
		return *found
	}
	found2 := v.AsFloat()
	if found2 == nil {
		return ""
	}
	num := *found2
	if !(num > 0.0) || num > 9223372036854.0 {
		return ""
	}
	ms := num > 1000000000000.0
	if !ms && num > 9223372036.0 {
		return ""
	}
	var scale int64
	if ms {
		scale = 1000000
	} else {
		scale = 1000000000
	}
	return traceIso(rt.Timestamp{Ns: int64(num) * scale})
}

func traceLatency(start, end string) int64 {
	a, err := rt.ParseTime(start)
	if err != nil {
		return 0
	}
	b, err := rt.ParseTime(end)
	if err != nil {
		return 0
	}
	// Subtract whole seconds separately to keep extreme timestamps in range.
	seconds := b.Ns/1000000000 - a.Ns/1000000000
	nanos := b.Ns%1000000000 - a.Ns%1000000000
	ms := seconds*1000 + nanos/1000000
	if ms > 0 && nanos%1000000 < 0 {
		return ms - 1
	}
	if ms < 0 && nanos%1000000 > 0 {
		return ms + 1
	}
	return ms
}

func tracePrevious(db int, id string) (jsonx.Value, error) {
	stmt, err := prepareBound(db, "SELECT "+runColumns+" FROM runs WHERE id=?", []Param{ParamText{id}})
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !v {
		return jsonx.Value{}, nil
	}
	v2, err := jsonx.Parse(studioRow(stmt, runColumns, false))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return v2, nil
}

func traceField(value string, old jsonx.Value, key, fallback string) string {
	if !(value == "") {
		return value
	}
	v, _ := old.Get(key)
	prev := rt.Or(v.AsString(), "")
	if prev == "" {
		return fallback
	}
	return prev
}

func traceJSON(value, old jsonx.Value, key string) string {
	raw := orderedJSON(value)
	if raw != "null" && raw != "{}" {
		return raw
	}
	if found := old.Lookup(key); found != nil {
		return orderedJSON(*found)
	}
	return raw
}

func traceDBJSON(raw string) string {
	if raw == "null" {
		return "{}"
	}
	return raw
}

func traceSave(h *Host, db int, item TracePayload) (string, error) {
	v, err := traceStore(h, db, item, "")
	if err != nil {
		return "", err
	}
	return v, nil
}

func traceStore(h *Host, db int, item TracePayload, source string) (_ string, err error) {
	var id string
	if item.ID == "" {
		v, err := liveID(db)
		if err != nil {
			return "", err
		}
		id = v
	} else {
		id = item.ID
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	old, err := tracePrevious(db, id)
	if err != nil {
		return "", err
	}
	var meta jsonx.Value
	if source == "otel" {
		meta = jsonx.Value{}
	} else {
		v, _ := item.Extra.Get("metadata")
		meta = v
	}
	now := traceIso(h.Clock.Wall())
	var v2 string
	if item.TraceID == id {
		v2 = ""
	} else {
		v2 = item.TraceID
	}
	trace := traceField(v2, old, "trace_id", id)
	parent := traceField(item.ParentRunID, old, "parent_run_id", "")
	thread := traceField(streamString(meta, []string{"thread_id"}), old, "thread_id", "")
	var v3 string
	if item.SessionName == "default" {
		v3 = ""
	} else {
		v3 = item.SessionName
	}
	session := traceField(v3, old, "session_name", "default")
	name := traceField(item.Name, old, "name", "")
	kind := traceField(item.RunType, old, "run_type", "chain")
	harness := traceField(source, old, "harness", "langsmith-sdk")
	provider := traceField(streamString(meta, []string{"ls_provider"}), old, "provider", "")
	model := traceField(streamString(meta, []string{"ls_model_name"}), old, "model", "")
	start := traceField(traceTime(item.StartTime), old, "start_time", now)
	end := traceField(traceTime(item.EndTime), old, "end_time", "")
	errorValue := traceField(item.Error, old, "error", "")
	var status string
	if source == "otel" {
		status = "success"
	} else if !(errorValue == "") {
		status = "error"
	} else if !(end == "") {
		status = "success"
	} else {
		status = traceField("", old, "status", "running")
	}
	latency := traceLatency(start, end)
	inputs := traceJSON(item.Inputs, old, "inputs")
	outputs := traceJSON(item.Outputs, old, "outputs")
	extra := traceJSON(item.Extra, old, "extra")
	var tags string
	if len(item.Tags) == 0 && old.Lookup("tags") != nil {
		v4, _ := old.Get("tags")
		tags = v4.Encode()
	} else {
		tags = jsonx.Encode(item.Tags)
	}
	v5 := "INSERT OR IGNORE INTO sessions(id,name,created_at) VALUES (?,?,?)"
	v4, err := liveID(db)
	if err != nil {
		return "", err
	}
	if err := executeBound(db, v5, []Param{ParamText{v4}, ParamText{session}, ParamText{now}}); err != nil {
		return "", err
	}
	// The SDK can send a late patch. Keep the original identity and input columns.
	sql := "INSERT INTO runs(" + runColumns + ") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,0,0,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,harness=excluded.harness,provider=excluded.provider,model=excluded.model,end_time=excluded.end_time,latency_ms=CASE WHEN excluded.latency_ms>0 THEN excluded.latency_ms ELSE runs.latency_ms END,outputs_json=excluded.outputs_json,extra_json=excluded.extra_json,error=excluded.error"
	if err := executeBound(db, sql, []Param{ParamText{id}, ParamText{trace}, ParamText{parent}, ParamText{thread}, ParamText{session}, ParamText{name}, ParamText{kind}, ParamText{status}, ParamText{harness}, ParamText{provider}, ParamText{model}, ParamText{item.DottedOrder}, ParamText{start}, ParamText{end}, ParamInteger{latency}, ParamText{traceDBJSON(inputs)}, ParamText{traceDBJSON(outputs)}, ParamText{traceDBJSON(extra)}, ParamText{tags}, ParamText{errorValue}}); err != nil {
		return "", err
	}
	if !old.IsNull() {
		if err := executeBound(db, "DELETE FROM runs_fts WHERE rowid=(SELECT rowid FROM runs WHERE id=?)", []Param{ParamText{id}}); err != nil {
			return "", err
		}
		if SqliteChanges(db) == 0 {
			if err := executeBound(db, "DELETE FROM runs_fts WHERE id=?", []Param{ParamText{id}}); err != nil {
				return "", err
			}
		}
	}
	if err := executeBound(db, "INSERT INTO runs_fts(rowid,id,name,inputs_json,outputs_json,error,tags_json) SELECT rowid,id,?,?,?,?,? FROM runs WHERE id=?", []Param{ParamText{name}, ParamText{traceDBJSON(inputs)}, ParamText{traceDBJSON(outputs)}, ParamText{errorValue}, ParamText{tags}, ParamText{id}}); err != nil {
		return "", err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return "", err
	}
	// POST/PATCH return the merged request, before null JSON defaults are stored.
	parts := []string{"\"id\":" + jsonx.Encode(id), "\"trace_id\":" + jsonx.Encode(trace), "\"session_name\":" + jsonx.Encode(session), "\"name\":" + jsonx.Encode(name), "\"run_type\":" + jsonx.Encode(kind), "\"status\":" + jsonx.Encode(status), "\"start_time\":" + jsonx.Encode(start), "\"latency_ms\":" + strconv.FormatInt(latency, 10), "\"prompt_tokens\":0", "\"completion_tokens\":0", "\"total_tokens\":0", "\"inputs\":" + inputs, "\"outputs\":" + outputs, "\"extra\":" + extra, "\"tags\":" + tags}
	keys := []string{"parent_run_id", "thread_id", "harness", "provider", "model", "dotted_order", "end_time", "error"}
	values := []string{parent, thread, harness, provider, model, item.DottedOrder, end, errorValue}
	for i := range len(keys) {
		if !(values[i] == "") {
			parts = append(parts, "\""+keys[i]+"\":"+jsonx.Encode(values[i]))
		}
	}
	return "{" + strings.Join(parts, ",") + "}", nil
}

func traceList(db int, query rt.Map[string, string]) (string, error) {
	var sql strings.Builder
	sql.WriteString("SELECT " + runColumns + " FROM runs WHERE 1=1")
	var params []Param
	for _, field := range []string{"session_name", "trace_id", "thread_id", "harness", "run_type", "status"} {
		value, _ := query.Get(field)
		if !(value == "") {
			sql.WriteString(" AND " + field + "=?")
			params = append(params, ParamText{value})
		}
	}
	root, _ := query.Get("root_only")
	if root == "true" || root == "1" {
		sql.WriteString(" AND parent_run_id=''")
	}
	var terms []string
	v, _ := query.Get("q")
	for _, word := range rt.Fields(v) {
		escaped := rt.Replace(word, "\"", "\"\"")
		terms = append(terms, "\""+escaped+"\"")
	}
	if !(len(terms) == 0) {
		sql.WriteString(" AND id IN (SELECT id FROM runs_fts WHERE runs_fts MATCH ?)")
		params = append(params, ParamText{strings.Join(terms, " ")})
	}
	v2, _ := query.Get("limit")
	limit, _ := rt.ParseInt(v2, int32(math.MaxInt32))
	v3, _ := query.Get("offset")
	offset, _ := rt.ParseInt(v3, int32(math.MaxInt32))
	var v4 int64
	if limit <= 0 || limit > 500 {
		v4 = 100
	} else {
		v4 = int64(limit)
	}
	params = append(params, ParamInteger{v4})
	var v5 int64
	if offset < 0 {
		v5 = 0
	} else {
		v5 = int64(offset)
	}
	params = append(params, ParamInteger{v5})
	sql.WriteString(" ORDER BY start_time DESC LIMIT ? OFFSET ?")
	stmt, err := prepareBound(db, sql.String(), params)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []string
	for {
		v6, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v6 {
			break
		}
		rows = append(rows, studioRow(stmt, runColumns, true))
	}
	return "[" + strings.Join(rows, ",") + "]", nil
}

func traceBatch(h *Host, db int, req HttpRequest) HttpResponse {
	if req.Method != "POST" {
		return httpError(405, "POST required")
	}
	if len(req.Body) > 33554432 {
		return httpError(400, "length limit exceeded")
	}
	var raw string
	if req.Body == "" {
		raw = "{}"
	} else {
		raw = req.Body
	}
	batch, err := jsonx.Decode[TraceBatch](raw)
	if err != nil {
		return httpError(400, "invalid run batch")
	}
	accepted := 0
	for _, item := range batch.Post {
		if rt.Try(traceSave(h, db, item)).Err == nil {
			accepted++
		}
	}
	for _, item2 := range batch.Patch {
		if rt.Try(traceSave(h, db, item2)).Err == nil {
			accepted++
		}
	}
	return httpJSON(202, "{\"accepted\":"+strconv.Itoa(accepted)+"}")
}

func traceAccept(h *Host, db int, req HttpRequest, id string) (HttpResponse, error) {
	if len(req.Body) > 16777216 {
		return httpError(400, "length limit exceeded"), nil
	}
	item, err := jsonx.Decode[TracePayload](req.Body)
	if err != nil {
		return httpError(400, "invalid run payload"), nil
	}
	if !(id == "") {
		item.ID = id
	}
	v, err := traceSave(h, db, item)
	if err != nil {
		return HttpResponse{}, err
	}
	return httpJSON(202, v), nil
}

func httpTraceDetail(h *Host, db int, req HttpRequest) (*HttpResponse, error) {
	if !strings.HasPrefix(req.Path, "/runs/") {
		return nil, nil
	}
	id := req.Path[6:len(req.Path)]
	if strings.Contains(id, "/") {
		return nil, nil
	}
	if id == "" {
		return new(httpError(400, "missing run id")), nil
	}
	if req.Method == "PATCH" {
		v, err := traceAccept(h, db, req, id)
		if err != nil {
			return nil, err
		}
		return new(v), nil
	}
	if req.Method != "GET" {
		return new(httpError(405, "GET or PATCH required")), nil
	}
	record, err := tracePrevious(db, id)
	if err != nil {
		record = jsonx.Value{}
	}
	if record.IsNull() {
		return new(httpError(404, "run not found")), nil
	}
	var query rt.Map[string, string]
	query.Insert("trace_id", streamString(record, []string{"trace_id"}))
	query.Insert("limit", "500")
	children, err := traceList(db, query)
	if err != nil {
		children = "[]"
	}
	feedback, err := httpFeedbackList(db, id)
	if err != nil {
		feedback = "[]"
	}
	return new(httpJSON(200, "{\"run\":"+orderedJSON(record)+",\"trace_runs\":"+children+",\"feedback\":"+feedback+"}")), nil
}

func httpTraces(h *Host, server StudioMcp, req HttpRequest) (*HttpResponse, error) {
	db := server.DB
	if req.Path == "/info" {
		if req.Method != "GET" && req.Method != "HEAD" {
			return new(httpError(405, "GET required")), nil
		}
		return new(httpJSON(200, `{"version":"0.16.3-deepmode-local","batch_ingest_config":{"use_multipart_endpoint":true,"scale_up_qsize_trigger":1000,"scale_up_nthreads_limit":16,"size_limit":100,"size_limit_bytes":20971520},"instance_flags":{"deepmode_self_hosted":true,"keyless_localhost":true,"zstd_compression_enabled":true,"batch_ingest_zstd_enabled":true}}`)), nil
	}
	if req.Path == "/sessions" {
		var out *HttpResponse
		leave, err := func() (leave bool, err error) {
			cols := "id,name,description,created_at,metadata_json"
			stmt, err := prepare(db, "SELECT "+cols+" FROM sessions ORDER BY created_at DESC")
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			var rows []string
			for {
				v, err := nextRow(db, stmt)
				if err != nil {
					return false, err
				}
				if !v {
					break
				}
				rows = append(rows, studioRow(stmt, cols, false))
			}
			out = new(httpJSON(200, "["+strings.Join(rows, ",")+"]"))
			return true, nil
		}()
		if err != nil {
			return nil, err
		}
		if leave {
			return out, nil
		}
	}
	if req.Path == "/runs/batch" {
		return new(traceBatch(h, db, req)), nil
	}
	if req.Path == "/runs/query" {
		var body TraceQuery
		body = httpTraceQuery(req, body)
		var query rt.Map[string, string]
		query.Insert("trace_id", body.Trace)
		query.Insert("thread_id", body.ThreadID)
		query.Insert("q", body.Query)
		query.Insert("limit", strconv.Itoa(int(body.Limit)))
		if body.IsRoot {
			query.Insert("root_only", "true")
		}
		v2, err := traceList(db, query)
		if err != nil {
			return nil, err
		}
		return new(httpJSON(200, "{\"runs\":"+v2+"}")), nil
	}
	if req.Path == "/runs" {
		if req.Method == "POST" {
			v, err := traceAccept(h, db, req, "")
			if err != nil {
				return nil, err
			}
			return new(v), nil
		}
		if req.Method != "GET" {
			return new(httpError(405, "GET or POST required")), nil
		}
		v3, err := traceList(db, req.Query)
		if err != nil {
			return nil, err
		}
		return new(httpJSON(200, "{\"runs\":"+v3+"}")), nil
	}
	if req.Path == "/runs/multipart" {
		return new(traceMultipart(h, db, req)), nil
	}
	v, err := httpTraceDetail(h, db, req)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func httpTraceQuery(req HttpRequest, body TraceQuery) TraceQuery {
	if len(req.Body) > 4194304 {
		body = TraceQuery{}
	} else {
		v, err := jsonx.Decode[TraceQuery](req.Body)
		if err != nil {
			v = TraceQuery{}
		}
		body = v
	}
	return body
}
