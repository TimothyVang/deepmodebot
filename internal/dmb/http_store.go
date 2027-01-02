package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HttpItem struct {
	Namespace []string    `json:"namespace"`
	Key       string      `json:"key"`
	Value     jsonx.Value `json:"value"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpItem) SetDefaults() {
	v.Value = jsonx.Value{}
}

type HttpDataset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	DataType    string `json:"data_type"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type HttpExample struct {
	ID          string      `json:"id"`
	DatasetID   string      `json:"dataset_id"`
	Inputs      jsonx.Value `json:"inputs"`
	Outputs     jsonx.Value `json:"outputs"`
	Metadata    jsonx.Value `json:"metadata"`
	SourceRunID string      `json:"source_run_id,omitempty"`
	CreatedAt   string      `json:"created_at"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpExample) SetDefaults() {
	v.Inputs = jsonx.Value{}
	v.Outputs = jsonx.Value{}
	v.Metadata = jsonx.Value{}
}

type HttpFeedback struct {
	ID        string       `json:"id"`
	RunID     string       `json:"run_id"`
	Key       string       `json:"key"`
	Score     *float64     `json:"score,omitempty"`
	Value     *jsonx.Value `json:"value,omitempty"`
	Comment   string       `json:"comment,omitempty"`
	Source    string       `json:"source,omitempty"`
	CreatedAt string       `json:"created_at"`
}

type HttpCron struct {
	CronID      string      `json:"cron_id"`
	Name        string      `json:"name"`
	Schedule    string      `json:"schedule"`
	AssistantID string      `json:"assistant_id"`
	ThreadID    string      `json:"thread_id,omitempty"`
	Harness     string      `json:"harness"`
	Payload     jsonx.Value `json:"payload"`
	Enabled     bool        `json:"enabled"`
	LastRunAt   string      `json:"last_run_at,omitempty"`
	NextRunAt   string      `json:"next_run_at,omitempty"`
	CreatedAt   string      `json:"created_at"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpCron) SetDefaults() {
	v.Payload = jsonx.Value{}
}

func storeBadBody(body string) HttpResponse {
	if result := rt.Try(jsonx.Parse(body)); result.Err != nil {
		bad := result.Err.(jsonx.Bad)
		return httpError(400, guardJSONError(body, bad))
	}
	return httpError(400, "invalid request body")
}

func storeObject(value jsonx.Value) string {
	if value.IsNull() {
		return "{}"
	}
	return orderedJSON(value)
}

func storeReadValue(stmt int, col int32) jsonx.Value {
	v, err := jsonx.Parse(columnText(stmt, col))
	if err != nil {
		v2, err := jsonx.Parse("{}")
		if err != nil {
			v2 = jsonx.Value{}
		}
		v = v2
	}
	return v
}

func httpStoreItem(h *Host, db int, req HttpRequest) (HttpResponse, error) {
	if req.Method == "PUT" || req.Method == "POST" {
		if len(req.Body) > 8388608 {
			return httpError(400, "length limit exceeded"), nil
		}
		item, err := jsonx.Decode[HttpItem](req.Body)
		if err != nil {
			return storeBadBody(req.Body), nil
		}
		ns := strings.Join(item.Namespace, "/")
		now := traceIso(h.Clock.Wall())
		if err := executeBound(db, "INSERT INTO store_items(namespace,key,value_json,created_at,updated_at) VALUES (?1,?2,?3,?4,?4) ON CONFLICT(namespace,key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at", []Param{ParamText{ns}, ParamText{item.Key}, ParamText{storeObject(item.Value)}, ParamText{now}}); err != nil {
			return HttpResponse{}, err
		}
		return httpJSON(200, "{\"ok\":true}"), nil
	}
	if req.Method != "GET" {
		return httpError(405, "GET/PUT/POST required"), nil
	}
	ns, _ := req.Query.Get("namespace")
	key, _ := req.Query.Get("key")
	stmt, err := prepareBound(db, "SELECT value_json FROM store_items WHERE namespace=?1 AND key=?2", []Param{ParamText{ns}, ParamText{key}})
	if err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return HttpResponse{}, err
	}
	if !v {
		return httpError(404, "item not found"), nil
	}
	parts := rt.Split(ns, "/")
	value := orderedJSON(storeReadValue(stmt, 0))
	return httpJSON(200, "{\"key\":"+jsonx.Encode(key)+",\"namespace\":"+jsonx.Encode(parts)+",\"value\":"+value+"}"), nil
}

func httpDatasets(h *Host, db int, req HttpRequest) (HttpResponse, error) {
	if req.Method == "POST" {
		row, err := jsonx.Decode[HttpDataset](req.Body)
		if err != nil {
			return storeBadBody(req.Body), nil
		}
		if row.Name == "" {
			return httpError(400, "name required"), nil
		}
		if row.ID == "" {
			v, err := liveID(db)
			if err != nil {
				return HttpResponse{}, err
			}
			row.ID = v
		}
		if row.DataType == "" {
			row.DataType = "kv"
		}
		row.CreatedAt = traceIso(h.Clock.Wall())
		row.UpdatedAt = row.CreatedAt
		if err := executeBound(db, "INSERT INTO datasets(id,name,description,data_type,created_at,updated_at) VALUES (?1,?2,?3,?4,?5,?5)", []Param{ParamText{row.ID}, ParamText{row.Name}, ParamText{row.Description}, ParamText{row.DataType}, ParamText{row.CreatedAt}}); err != nil {
			failure := err.(DbError)
			return httpError(409, "create_dataset: "+failure.Message), nil
		}
		return httpJSON(200, jsonx.Encode(row)), nil
	}
	stmt, err := prepare(db, "SELECT id,name,description,data_type,created_at,updated_at FROM datasets ORDER BY created_at DESC")
	if err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []HttpDataset
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return HttpResponse{}, err
		}
		if !v {
			break
		}
		rows = append(rows, HttpDataset{
			ID:          columnText(stmt, 0),
			Name:        columnText(stmt, 1),
			Description: columnText(stmt, 2),
			DataType:    columnText(stmt, 3),
			CreatedAt:   columnText(stmt, 4),
			UpdatedAt:   columnText(stmt, 5),
		})
	}
	return httpJSON(200, jsonx.Encode(rows)), nil
}

func httpExamples(h *Host, db int, req HttpRequest) (HttpResponse, error) {
	if req.Method == "POST" {
		row, err := jsonx.Decode[HttpExample](req.Body)
		if err != nil {
			return storeBadBody(req.Body), nil
		}
		if row.ID == "" {
			v, err := liveID(db)
			if err != nil {
				return HttpResponse{}, err
			}
			row.ID = v
		}
		if row.CreatedAt == "" {
			row.CreatedAt = traceIso(h.Clock.Wall())
		}
		if err := executeBound(db, "INSERT INTO examples(id,dataset_id,inputs_json,outputs_json,metadata_json,source_run_id,created_at) VALUES (?1,?2,?3,?4,?5,?6,?7)", []Param{ParamText{row.ID}, ParamText{row.DatasetID}, ParamText{storeObject(row.Inputs)}, ParamText{storeObject(row.Outputs)}, ParamText{storeObject(row.Metadata)}, ParamText{row.SourceRunID}, ParamText{row.CreatedAt}}); err != nil {
			failure := err.(DbError)
			return httpError(500, "create_example: "+failure.Message), nil
		}
		return httpJSON(200, jsonx.Encode(row)), nil
	}
	id, ok := req.Query.Get("dataset")
	if !ok {
		v, _ := req.Query.Get("dataset_id")
		id = v
	}
	stmt, err := prepareBound(db, "SELECT id,dataset_id,inputs_json,outputs_json,metadata_json,source_run_id,created_at FROM examples WHERE dataset_id=?1 ORDER BY created_at ASC", []Param{ParamText{id}})
	if err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []HttpExample
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return HttpResponse{}, err
		}
		if !v2 {
			break
		}
		rows = append(rows, HttpExample{
			ID:          columnText(stmt, 0),
			DatasetID:   columnText(stmt, 1),
			Inputs:      storeReadValue(stmt, 2),
			Outputs:     storeReadValue(stmt, 3),
			Metadata:    storeReadValue(stmt, 4),
			SourceRunID: columnText(stmt, 5),
			CreatedAt:   columnText(stmt, 6),
		})
	}
	return httpJSON(200, jsonx.Encode(rows)), nil
}

func httpFeedbackList(db int, runID string) (string, error) {
	sql := "SELECT id,run_id,key,score,value_json,comment,source,created_at,score IS NULL FROM feedback"
	var params []Param
	if !(runID == "") {
		sql += " WHERE run_id=?1"
		params = append(params, ParamText{runID})
	}
	sql += " ORDER BY created_at DESC LIMIT 200"
	stmt, err := prepareBound(db, sql, params)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []HttpFeedback
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v {
			break
		}
		value, _ := jsonx.Decode[*jsonx.Value](columnText(stmt, 4))
		v3 := columnText(stmt, 0)
		v4 := columnText(stmt, 1)
		v5 := columnText(stmt, 2)
		var v2 *float64
		if SqliteNumber(stmt, 8) == 0 {
			v2 = new(SqliteReal(stmt, 3))
		} else {
			v2 = nil
		}
		rows = append(rows, HttpFeedback{
			ID:        v3,
			RunID:     v4,
			Key:       v5,
			Score:     v2,
			Value:     value,
			Comment:   columnText(stmt, 5),
			Source:    columnText(stmt, 6),
			CreatedAt: columnText(stmt, 7),
		})
	}
	return jsonx.Encode(rows), nil
}

func httpFeedback(h *Host, db int, req HttpRequest) (HttpResponse, error) {
	if req.Method != "POST" {
		v, _ := req.Query.Get("run_id")
		v2, err := httpFeedbackList(db, v)
		if err != nil {
			return HttpResponse{}, err
		}
		return httpJSON(200, v2), nil
	}
	row, err := jsonx.Decode[HttpFeedback](req.Body)
	if err != nil {
		return storeBadBody(req.Body), nil
	}
	if row.ID == "" {
		v, err := liveID(db)
		if err != nil {
			return HttpResponse{}, err
		}
		row.ID = v
	}
	if row.CreatedAt == "" {
		row.CreatedAt = traceIso(h.Clock.Wall())
	}
	if row.Source == "" {
		row.Source = "api"
	}
	var score Param
	if row.Score != nil {
		score = ParamReal{*row.Score}
	} else {
		score = ParamNull{}
	}
	var value string
	if row.Value != nil {
		value = orderedJSON(*row.Value)
	} else {
		value = "null"
	}
	if err := executeBound(db, "INSERT INTO feedback(id,run_id,key,score,value_json,comment,source,created_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)", []Param{ParamText{row.ID}, ParamText{row.RunID}, ParamText{row.Key}, score, ParamText{value}, ParamText{row.Comment}, ParamText{row.Source}, ParamText{row.CreatedAt}}); err != nil {
		failure := err.(DbError)
		return httpError(500, "create_feedback: "+failure.Message), nil
	}
	return httpJSON(200, jsonx.Encode(row)), nil
}

func httpCrons(h *Host, db int, req HttpRequest) (HttpResponse, error) {
	if req.Method == "POST" {
		row, err := jsonx.Decode[HttpCron](req.Body)
		if err != nil {
			return storeBadBody(req.Body), nil
		}
		if row.CronID == "" {
			v, err := liveID(db)
			if err != nil {
				return HttpResponse{}, err
			}
			row.CronID = v
		}
		if row.CreatedAt == "" {
			row.CreatedAt = traceIso(h.Clock.Wall())
		}
		row.Enabled = true
		// A conflict refreshes the timing state only. The original payload remains in place.
		if err := executeBound(db, "INSERT INTO schedules(id,name,cron_expr,assistant_id,thread_id,harness,payload_json,enabled,last_run_at,next_run_at,created_at) VALUES (?1,?2,?3,?4,?5,?6,?7,1,?8,?9,?10) ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled,last_run_at=excluded.last_run_at,next_run_at=excluded.next_run_at", []Param{ParamText{row.CronID}, ParamText{row.Name}, ParamText{row.Schedule}, ParamText{row.AssistantID}, ParamText{row.ThreadID}, ParamText{row.Harness}, ParamText{storeObject(row.Payload)}, ParamText{row.LastRunAt}, ParamText{row.NextRunAt}, ParamText{row.CreatedAt}}); err != nil {
			failure := err.(DbError)
			return httpError(500, "save_schedule: "+failure.Message), nil
		}
		return httpJSON(200, jsonx.Encode(row)), nil
	}
	v, err := httpSchedules(db)
	if err != nil {
		return HttpResponse{}, err
	}
	return httpJSON(200, jsonx.Encode(v)), nil
}

func httpSchedules(db int) ([]HttpCron, error) {
	stmt, err := prepare(db, "SELECT id,name,cron_expr,assistant_id,thread_id,harness,payload_json,enabled,last_run_at,next_run_at,created_at FROM schedules ORDER BY created_at DESC")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []HttpCron
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		rows = append(rows, HttpCron{
			CronID:      columnText(stmt, 0),
			Name:        columnText(stmt, 1),
			Schedule:    columnText(stmt, 2),
			AssistantID: columnText(stmt, 3),
			ThreadID:    columnText(stmt, 4),
			Harness:     columnText(stmt, 5),
			Payload:     storeReadValue(stmt, 6),
			Enabled:     SqliteNumber(stmt, 7) != 0,
			LastRunAt:   columnText(stmt, 8),
			NextRunAt:   columnText(stmt, 9),
			CreatedAt:   columnText(stmt, 10),
		})
	}
	return rows, nil
}

func httpStore(h *Host, server StudioMcp, req HttpRequest) (*HttpResponse, error) {
	db := server.DB
	if req.Path == "/store" || req.Path == "/store/items" {
		v, err := httpStoreItem(h, db, req)
		if err != nil {
			return nil, err
		}
		return new(v), nil
	}
	var limit int
	switch req.Path {
	case "/crons":
		limit = 2097152
	case "/datasets", "/examples", "/feedback":
		limit = 4194304
	default:
		return nil, nil
	}
	if req.Method == "POST" && len(req.Body) > limit {
		return new(httpError(400, "length limit exceeded")), nil
	}
	var result HttpResponse
	switch req.Path {
	case "/crons":
		v, err := httpCrons(h, db, req)
		if err != nil {
			return nil, err
		}
		result = v
	case "/datasets":
		v2, err := httpDatasets(h, db, req)
		if err != nil {
			return nil, err
		}
		result = v2
	case "/examples":
		v3, err := httpExamples(h, db, req)
		if err != nil {
			return nil, err
		}
		result = v3
	default:
		v4, err := httpFeedback(h, db, req)
		if err != nil {
			return nil, err
		}
		result = v4
	}
	return new(result), nil
}
