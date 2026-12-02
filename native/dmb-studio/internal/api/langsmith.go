package api

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"deepmodebot/dmb-studio/internal/store"
	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"
)

// handleLangSmithInfo satisfies langsmith.Client._get_info() with zero API key on localhost.
func (s *Server) handleLangSmithInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version": "0.16.3-deepmode-local",
		"batch_ingest_config": map[string]any{
			"use_multipart_endpoint": true,
			"scale_up_qsize_trigger": 1000,
			"scale_up_nthreads_limit": 16,
			"size_limit":             100,
			"size_limit_bytes":       20971520,
		},
		"instance_flags": map[string]any{
			"deepmode_self_hosted":      true,
			"keyless_localhost":         true,
			"zstd_compression_enabled":  true,
			"batch_ingest_zstd_enabled": true,
		},
	})
}

type langsmithRunPayload struct {
	ID          string          `json:"id"`
	TraceID     string          `json:"trace_id"`
	ParentRunID string          `json:"parent_run_id"`
	SessionName string          `json:"session_name"`
	Name        string          `json:"name"`
	RunType     string          `json:"run_type"`
	DottedOrder string          `json:"dotted_order"`
	StartTime   any             `json:"start_time"`
	EndTime     any             `json:"end_time"`
	Inputs      json.RawMessage `json:"inputs"`
	Outputs     json.RawMessage `json:"outputs"`
	Extra       json.RawMessage `json:"extra"`
	Tags        []string        `json:"tags"`
	Error       string          `json:"error"`
}

func (p langsmithRunPayload) toRecord() *store.RunRecord {
	rec := &store.RunRecord{
		ID:          p.ID,
		TraceID:     p.TraceID,
		ParentRunID: p.ParentRunID,
		SessionName: p.SessionName,
		Name:        p.Name,
		RunType:     p.RunType,
		DottedOrder: p.DottedOrder,
		StartTime:   coerceTimeString(p.StartTime),
		EndTime:     coerceTimeString(p.EndTime),
		Inputs:      p.Inputs,
		Outputs:     p.Outputs,
		Extra:       p.Extra,
		Tags:        p.Tags,
		Error:       p.Error,
	}
	if len(p.Extra) > 0 {
		var ex map[string]any
		if json.Unmarshal(p.Extra, &ex) == nil {
			if meta, ok := ex["metadata"].(map[string]any); ok {
				if tid, ok := meta["thread_id"].(string); ok && tid != "" {
					rec.ThreadID = tid
				}
				if m, ok := meta["ls_model_name"].(string); ok && m != "" {
					rec.Model = m
				}
				if prov, ok := meta["ls_provider"].(string); ok && prov != "" {
					rec.Provider = prov
				}
			}
		}
	}
	if rec.Harness == "" {
		rec.Harness = "langsmith-sdk"
	}
	return rec
}

func coerceTimeString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t > 1e12 {
			return time.UnixMilli(int64(t)).UTC().Format(time.RFC3339Nano)
		}
		if t > 0 {
			return time.Unix(int64(t), 0).UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}

func (s *Server) handleRunsBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	var body struct {
		Post  []langsmithRunPayload `json:"post"`
		Patch []langsmithRunPayload `json:"patch"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	count := 0
	for _, item := range body.Post {
		if err := s.Store.UpsertRun(r.Context(), item.toRecord()); err == nil {
			count++
		}
	}
	for _, item := range body.Patch {
		if err := s.Store.UpsertRun(r.Context(), item.toRecord()); err == nil {
			count++
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": count})
}

func (s *Server) handleRunsMultipart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "POST required"})
		return
	}
	ct := r.Header.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
		s.handleRunsBatch(w, r)
		return
	}
	var bodyReader io.Reader = io.LimitReader(r.Body, 32<<20)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "zstd") {
		zr, zErr := zstd.NewReader(io.LimitReader(r.Body, 16<<20))
		if zErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid zstd stream"})
			return
		}
		defer zr.Close()
		bodyReader = io.LimitReader(zr, 32<<20)
	}
	mr := multipart.NewReader(bodyReader, params["boundary"])
	runsByID := map[string]*langsmithRunPayload{}
	partCount := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "malformed multipart payload: " + err.Error()})
			return
		}
		partCount++
		if partCount > 500 {
			_ = part.Close()
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "too many multipart parts"})
			return
		}
		name := part.FormName()
		raw, _ := io.ReadAll(io.LimitReader(part, 8<<20))
		_ = part.Close()
		// LangSmith multipart names look like: "post.<uuid>", "patch.<uuid>", "post.<uuid>.inputs", "post.<uuid>.outputs"
		segs := strings.Split(name, ".")
		if len(segs) < 2 {
			continue
		}
		id := segs[1]
		cur := runsByID[id]
		if cur == nil {
			cur = &langsmithRunPayload{ID: id}
			runsByID[id] = cur
		}
		if len(segs) == 2 {
			_ = json.Unmarshal(raw, cur)
			if cur.ID == "" {
				cur.ID = id
			}
		} else if len(segs) >= 3 {
			switch segs[2] {
			case "inputs":
				cur.Inputs = json.RawMessage(raw)
			case "outputs":
				cur.Outputs = json.RawMessage(raw)
			case "extra":
				cur.Extra = json.RawMessage(raw)
			}
		}
	}
	accepted := 0
	for _, p := range runsByID {
		if err := s.Store.UpsertRun(r.Context(), p.toRecord()); err == nil {
			accepted++
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": accepted})
}

func (s *Server) handleRunsRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var item langsmithRunPayload
		if err := decodeBody(r, &item); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		rec := item.toRecord()
		if err := s.Store.UpsertRun(r.Context(), rec); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, rec)
	case http.MethodGet:
		q := r.URL.Query()
		lim, _ := strconv.Atoi(q.Get("limit"))
		off, _ := strconv.Atoi(q.Get("offset"))
		runs, err := s.Store.ListRuns(r.Context(), store.RunFilter{
			SessionName: q.Get("session_name"),
			TraceID:     q.Get("trace_id"),
			ThreadID:    q.Get("thread_id"),
			Harness:     q.Get("harness"),
			RunType:     q.Get("run_type"),
			Status:      q.Get("status"),
			RootOnly:    q.Get("root_only") == "true" || q.Get("root_only") == "1",
			Query:       q.Get("q"),
			Limit:       lim,
			Offset:      off,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or POST required"})
	}
}

func (s *Server) handleRunByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/runs/")
	id = strings.TrimPrefix(id, "/runs/")
	id = strings.Trim(id, "/")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing run id"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		rec, err := s.Store.GetRun(r.Context(), id)
		if err != nil || rec == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "run not found"})
			return
		}
		children, _ := s.Store.ListRuns(r.Context(), store.RunFilter{TraceID: rec.TraceID, Limit: 500})
		fb, _ := s.Store.ListFeedback(r.Context(), id)
		writeJSON(w, http.StatusOK, map[string]any{"run": rec, "trace_runs": children, "feedback": fb})
	case http.MethodPatch:
		var item langsmithRunPayload
		if err := decodeBody(r, &item); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		item.ID = id
		rec := item.toRecord()
		if err := s.Store.UpsertRun(r.Context(), rec); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, rec)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET or PATCH required"})
	}
}

func (s *Server) handleRunsQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Trace    string `json:"trace"`
		ThreadID string `json:"thread_id"`
		Query    string `json:"query"`
		IsRoot   bool   `json:"is_root"`
		Limit    int    `json:"limit"`
	}
	_ = decodeBody(r, &body)
	runs, err := s.Store.ListRuns(r.Context(), store.RunFilter{
		TraceID:  body.Trace,
		ThreadID: body.ThreadID,
		Query:    body.Query,
		RootOnly: body.IsRoot,
		Limit:    body.Limit,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.Store.ListSessions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (s *Server) handleDatasets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var d store.DatasetRecord
		if err := decodeBody(r, &d); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if d.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name required"})
			return
		}
		if err := s.Store.CreateDataset(r.Context(), &d); err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, d)
	default:
		list, err := s.Store.ListDatasets(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}

func (s *Server) handleExamples(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var e store.ExampleRecord
		if err := decodeBody(r, &e); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := s.Store.CreateExample(r.Context(), &e); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, e)
	default:
		dsID := r.URL.Query().Get("dataset")
		if dsID == "" {
			dsID = r.URL.Query().Get("dataset_id")
		}
		list, err := s.Store.ListExamples(r.Context(), dsID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}

func (s *Server) handleFeedback(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var fb store.FeedbackRecord
		if err := decodeBody(r, &fb); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := s.Store.CreateFeedback(r.Context(), &fb); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, fb)
	default:
		list, err := s.Store.ListFeedback(r.Context(), r.URL.Query().Get("run_id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, list)
	}
}

// handleOTLPTraces ingests OpenTelemetry OTLP/HTTP JSON traces (LANGSMITH_TRACING_MODE=otel).
func (s *Server) handleOTLPTraces(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					TraceID           string `json:"traceId"`
					SpanID            string `json:"spanId"`
					ParentSpanID      string `json:"parentSpanId"`
					Name              string `json:"name"`
					StartTimeUnixNano any    `json:"startTimeUnixNano"`
					EndTimeUnixNano   any    `json:"endTimeUnixNano"`
					Attributes        []struct {
						Key   string         `json:"key"`
						Value map[string]any `json:"value"`
					} `json:"attributes"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := decodeBody(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	ingested := 0
	for _, rs := range payload.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				attrs := map[string]any{}
				for _, a := range sp.Attributes {
					attrs[a.Key] = a.Value
				}
				ex, _ := json.Marshal(attrs)
				id := sp.SpanID
				if id == "" {
					id = uuid.NewString()
				}
				tid := sp.TraceID
				if tid == "" {
					tid = id
				}
				_ = s.Store.UpsertRun(r.Context(), &store.RunRecord{
					ID:          id,
					TraceID:     tid,
					ParentRunID: sp.ParentSpanID,
					SessionName: "otel",
					Name:        sp.Name,
					RunType:     "chain",
					Status:      "success",
					Harness:     "otel",
					StartTime:   store.NowISO(),
					EndTime:     store.NowISO(),
					Extra:       ex,
					Tags:        []string{"otel"},
				})
				ingested++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"partialSuccess": map[string]any{}, "ingested": ingested})
}
