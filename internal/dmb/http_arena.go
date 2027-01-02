package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HttpArenaSpec struct {
	Label   string `json:"label"`
	Harness string `json:"harness"`
	Model   string `json:"model"`
}

type HttpArenaRequest struct {
	Prompt         string          `json:"prompt"`
	RepoRoot       string          `json:"repo_root"`
	ForceCodeGates bool            `json:"force_code_gates"`
	Candidates     []HttpArenaSpec `json:"candidates"`
}

type HttpArenaCandidate struct {
	Index            int           `json:"index,required"`
	Label            string        `json:"label,required"`
	Harness          string        `json:"harness,required"`
	Model            string        `json:"model,omitempty"`
	ThreadID         string        `json:"thread_id"`
	RunID            string        `json:"run_id,omitempty"`
	Worktree         string        `json:"worktree,omitempty"`
	BaseCommit       string        `json:"base_commit,omitempty"`
	Status           string        `json:"status"`
	Answer           string        `json:"answer,omitempty"`
	Error            string        `json:"error,omitempty"`
	Diff             string        `json:"diff,omitempty"`
	DiffLines        int           `json:"diff_lines"`
	GatesPassed      int           `json:"gates_passed"`
	GatesTotal       int           `json:"gates_total"`
	Verdicts         []jsonx.Value `json:"verdicts,omitempty"`
	DurationMs       int           `json:"duration_ms"`
	Score            float64       `json:"score"`
	AcceptancePassed bool          `json:"acceptance_passed"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpArenaCandidate) SetDefaults() {
	v.Status = "running"
}

type HttpArenaMatch struct {
	ID          string               `json:"id,required"`
	Prompt      string               `json:"prompt,required"`
	RepoRoot    string               `json:"repo_root,required"`
	Status      string               `json:"status"`
	WinnerIndex int32                `json:"winner_index"`
	MergedIndex *int                 `json:"merged_index,omitempty"`
	Candidates  []HttpArenaCandidate `json:"candidates"`
	CreatedAt   string               `json:"created_at,required"`
	FinishedAt  string               `json:"finished_at,omitempty"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpArenaMatch) SetDefaults() {
	v.Status = "running"
	v.WinnerIndex = -1
}

type HttpArenaTask struct {
	ID         string   `json:"id,required"`
	Base       string   `json:"base,required"`
	Acceptance []string `json:"acceptance,required"`
	Verifier   string   `json:"verifier,required"`
	Force      bool     `json:"force,required"`
	Index      *int     `json:"index"`
}

type HttpArenaMerge struct {
	CandidateIndex int `json:"candidate_index"`
}

func httpArenaRequest(raw string) (HttpArenaRequest, error) {
	if len(raw) > 4194304 {
		return HttpArenaRequest{}, DbError{Message: "length limit exceeded"}
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return HttpArenaRequest{}, DbError{Message: guardJSONError(raw, bad)}
	}
	if doc.IsObject() {
		keys := doc.Keys()
		allowed := []string{"prompt", "repo_root", "force_code_gates", "candidates"}
		for i := range len(keys) {
			if !slices.Contains(allowed, keys[i]) {
				return HttpArenaRequest{}, DbError{Message: "unknown field " + keys[i]}
			}
		}
	}
	req, err := jsonx.Decode[HttpArenaRequest](raw)
	if err != nil {
		return HttpArenaRequest{}, DbError{Message: "invalid arena request"}
	}
	if rt.Trim(req.Prompt) == "" {
		return HttpArenaRequest{}, DbError{Message: "prompt is required"}
	}
	if len(req.Candidates) == 0 {
		return HttpArenaRequest{}, DbError{Message: "at least one candidate is required"}
	}
	if len(req.Candidates) > 8 {
		return HttpArenaRequest{}, DbError{Message: "too many candidates (" + strconv.Itoa(len(req.Candidates)) + "); maximum is 8"}
	}
	return req, nil
}

func httpArenaInitial(req HttpArenaRequest, id string, root, stamp string) HttpArenaMatch {
	rec := HttpArenaMatch{ID: id, Prompt: req.Prompt, RepoRoot: root, CreatedAt: stamp, Status: "running", WinnerIndex: -1}
	for _, c := range req.Candidates {
		var label string
		if !(c.Label == "") {
			label = c.Label
		} else if c.Model == "" {
			label = c.Harness
		} else {
			label = c.Harness + " / " + c.Model
		}
		index := len(rec.Candidates)
		rec.Candidates = append(rec.Candidates, HttpArenaCandidate{Index: index, Label: label, Harness: c.Harness, Model: c.Model, Status: "running"})
	}
	return rec
}

// Only the private record authorizes merges. The public Store is client-writable.
func httpArenaSave(h *Host, db int, rec HttpArenaMatch) error {
	raw := jsonx.Encode(rec)
	if err := executeBound(db, "INSERT OR REPLACE INTO studio_arena(id,record) VALUES(?1,?2)", []Param{ParamText{rec.ID}, ParamText{raw}}); err != nil {
		return err
	}
	if err := executeBound(db, "INSERT INTO store_items(namespace,key,value_json,created_at,updated_at) VALUES ('arena_match',?1,?2,?3,?4) ON CONFLICT(namespace,key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at", []Param{ParamText{rec.ID}, ParamText{raw}, ParamText{rec.CreatedAt}, ParamText{liveStamp(h)}}); err != nil {
		return err
	}
	return nil
}

func httpArenaRead(db int, id string) (HttpArenaMatch, error) {
	stmt, err := prepareBound(db, "SELECT record FROM studio_arena WHERE id=?1", []Param{ParamText{id}})
	if err != nil {
		return HttpArenaMatch{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return HttpArenaMatch{}, err
	}
	if !v {
		return HttpArenaMatch{}, DbError{Message: "arena match \"" + id + "\" not found"}
	}
	v2, err := jsonx.Decode[HttpArenaMatch](columnText(stmt, 0))
	if err != nil {
		return HttpArenaMatch{}, DbError{Message: "invalid arena match"}
	}
	return v2, nil
}

func httpArenaList(db int, id string) (HttpResponse, error) {
	sql := "WITH records(priority,doc) AS (SELECT 0,record FROM studio_arena UNION ALL SELECT 1,value_json FROM store_items WHERE namespace='arena_match' AND json_valid(value_json) UNION ALL SELECT 2,j.value FROM store_items s, json_each(CASE WHEN s.namespace='arena' AND s.key='index' AND json_valid(s.value_json) THEN s.value_json ELSE '[]' END) j WHERE j.type='object'), ranked AS (SELECT doc, row_number() OVER(PARTITION BY json_extract(doc,'$.id') ORDER BY priority) AS n FROM records WHERE json_extract(doc,'$.id')!=''), recent AS (SELECT doc FROM ranked WHERE n=1 AND (?1='' OR json_extract(doc,'$.id')=?1) ORDER BY json_extract(doc,'$.status')='running' DESC,json_extract(doc,'$.created_at') DESC,json_extract(doc,'$.id') DESC LIMIT 64) SELECT doc FROM recent ORDER BY json_extract(doc,'$.created_at') DESC"
	stmt, err := prepareBound(db, sql, []Param{ParamText{id}})
	if err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return HttpResponse{}, err
		}
		if !v {
			break
		}
		raw := columnText(stmt, 0)
		if rt.Try(jsonx.Decode[HttpArenaMatch](raw)).Err != nil {
			continue
		}
		if !(id == "") {
			return httpJSON(200, raw), nil
		}
		rows = append(rows, raw)
	}
	if !(id == "") {
		return httpError(404, "arena match not found"), nil
	}
	return httpJSON(200, "{\"matches\":["+strings.Join(rows, ",")+"]}"), nil
}

func httpArenaStart(h *Host, workers *[]HttpWorker, server StudioMcp, body, origin string) (_ HttpResponse, err error) {
	req, err := httpArenaRequest(body)
	if err != nil {
		return HttpResponse{}, err
	}
	root, err := httpThreadRepo(h, server.Cfg, req.RepoRoot)
	if err != nil {
		failure := err.(DbError)
		return httpError(403, failure.Message), nil
	}
	if root == "" || strings.HasPrefix(root, "-") {
		return HttpResponse{}, DbError{Message: "a valid repository is required for arena"}
	}
	repo, err := sandboxRepo(h, "", root)
	if err != nil {
		return HttpResponse{}, err
	}
	v, err := sandboxRepo(h, "", server.Cfg.RepoRoot)
	if err != nil {
		return HttpResponse{}, err
	}
	if repo != v {
		return HttpResponse{}, DbError{Message: "arena repository must match the configured repository"}
	}
	found := h.Env.Var("DMB_ARENA_ACCEPTANCE_JSON")
	if found == nil {
		return HttpResponse{}, DbError{Message: "DMB_ARENA_ACCEPTANCE_JSON must configure an independent acceptance command"}
	}
	raw := *found
	acceptance, err := jsonx.Decode[[]string](raw)
	if err != nil {
		return HttpResponse{}, DbError{Message: "invalid DMB_ARENA_ACCEPTANCE_JSON: expected string array"}
	}
	verifier, err := httpArenaIdentity(h, repo, acceptance)
	if err != nil {
		return HttpResponse{}, err
	}
	base := httpArenaHead(h, repo)
	if base == "" {
		return HttpResponse{}, DbError{Message: "repository must have a committed base"}
	}
	v2, err := liveID(server.DB)
	if err != nil {
		return HttpResponse{}, err
	}
	rec := httpArenaInitial(req, v2, repo, liveStamp(h))
	task := HttpArenaTask{ID: rec.ID, Base: base, Acceptance: acceptance, Verifier: verifier, Force: req.ForceCodeGates}
	args, err := jsonx.Parse(jsonx.Encode(task))
	if err != nil {
		return HttpResponse{}, DbError{Message: "invalid arena task"}
	}
	if err := execute(server.DB, "BEGIN IMMEDIATE"); err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		if err != nil {
			_ = execute(server.DB, "ROLLBACK")
		}
	}()
	if err := httpArenaSave(h, server.DB, rec); err != nil {
		return HttpResponse{}, err
	}
	response, err := httpSchedule(h, workers, server, "arena-"+rec.ID, args, "async", origin, "@arena")
	if err != nil {
		return HttpResponse{}, err
	}
	if response.Status != 202 {
		if err := execute(server.DB, "ROLLBACK"); err != nil {
			return HttpResponse{}, err
		}
		return response, nil
	}
	if err := execute(server.DB, "COMMIT"); err != nil {
		return HttpResponse{}, err
	}
	return httpJSON(202, jsonx.Encode(rec)), nil
}

func httpArena(h *Host, workers *[]HttpWorker, server StudioMcp, req HttpRequest, origin string) (*HttpResponse, error) {
	prefixValue, ok := httpArenaPrefix(req)
	if !ok {
		return nil, nil
	}
	if err := execute(server.DB, "CREATE TABLE IF NOT EXISTS studio_arena(id TEXT PRIMARY KEY,record TEXT NOT NULL)"); err != nil {
		return nil, err
	}
	get := req.Method == "GET" || req.Method == "HEAD"
	if req.Path == prefixValue || req.Path == prefixValue+"/run" {
		if req.Path == prefixValue && get {
			v, err := httpArenaList(server.DB, "")
			if err != nil {
				return nil, err
			}
			return new(v), nil
		}
		if req.Method != "POST" {
			return new(httpError(405, "GET or POST required")), nil
		}
		v2, err := httpArenaStart(h, workers, server, req.Body, origin)
		if err != nil {
			switch failure := err.(type) {
			case DbError:
				v2 = httpError(400, failure.Message)
			}
		}
		return new(v2), nil
	}
	parts := rt.Split(req.Path[len(prefixValue)+1:len(req.Path)], "/")
	if len(parts) == 0 || parts[0] == "" {
		return nil, nil
	}
	if len(parts) == 1 {
		if !get {
			return new(httpError(405, "GET required")), nil
		}
		v, err := httpArenaList(server.DB, parts[0])
		if err != nil {
			return nil, err
		}
		return new(v), nil
	}
	if len(parts) != 2 || parts[1] != "merge" {
		return nil, nil
	}
	if req.Method != "POST" {
		return new(httpError(405, "POST required")), nil
	}
	if len(req.Body) > 1048576 {
		return new(httpError(400, "length limit exceeded")), nil
	}
	merge, err := jsonx.Decode[HttpArenaMerge](req.Body)
	if err != nil {
		return new(httpError(400, "invalid merge request")), nil
	}
	msg, err := httpArenaMerge(h, server, parts[0], merge.CandidateIndex)
	if err != nil {
		failure := err.(DbError)
		return new(httpError(409, failure.Message)), nil
	}
	return new(httpJSON(200, `{"ok":true,"message":`+jsonx.Encode(msg)+"}")), nil
}

func httpArenaPrefix(req HttpRequest) (string, bool) {
	var prefixValue string
	if strings.HasPrefix(req.Path, "/api/studio/") {
		prefixValue = "/api/studio/arena"
	} else {
		prefixValue = "/api/arena"
	}
	if req.Path != prefixValue && !strings.HasPrefix(req.Path, prefixValue+"/") {
		return "", false
	}
	return prefixValue, true
}
