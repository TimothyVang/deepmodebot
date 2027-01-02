package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HttpCreateThread struct {
	AssistantID string      `json:"assistant_id"`
	Harness     string      `json:"harness"`
	Model       string      `json:"model"`
	RepoRoot    string      `json:"repo_root"`
	SandboxTier string      `json:"sandbox_tier"`
	Metadata    jsonx.Value `json:"metadata"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpCreateThread) SetDefaults() {
	v.Metadata = jsonx.Value{}
}

type HttpCopyThread struct {
	CheckpointID string `json:"checkpoint_id"`
	Harness      string `json:"harness"`
	Model        string `json:"model"`
}

func httpThreadList(db int, columns, id string) (HttpResponse, error) {
	var params []Param
	if columns != threadColumns {
		params = append(params, ParamText{id})
	}
	var sql string
	if columns == threadColumns {
		sql = "SELECT " + threadColumns + " FROM threads ORDER BY updated_at DESC LIMIT 100"
	} else if columns == checkpointColumns {
		sql = "SELECT " + checkpointColumns + " FROM checkpoints WHERE thread_id=?1 ORDER BY turn_index DESC,created_at DESC"
	} else {
		sql = "SELECT " + runColumns + " FROM runs WHERE thread_id=?1 AND parent_run_id='' ORDER BY start_time DESC LIMIT 100"
	}
	stmt, err := prepareBound(db, sql, params)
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
		rows = append(rows, studioRow(stmt, columns, false))
	}
	return httpJSON(200, "["+strings.Join(rows, ",")+"]"), nil
}

func httpGetThread(db int, id string, state bool) (HttpResponse, error) {
	stmt, err := prepareBound(db, "SELECT "+threadColumns+" FROM threads WHERE thread_id=?1", []Param{ParamText{id}})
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
		return httpError(404, "thread not found"), nil
	}
	if !state {
		return httpJSON(200, studioRow(stmt, threadColumns, false)), nil
	}
	cp, err := prepareBound(db, "SELECT checkpoint_id FROM checkpoints WHERE thread_id=?1 ORDER BY turn_index DESC,created_at DESC LIMIT 1", []Param{ParamText{id}})
	if err != nil {
		return HttpResponse{}, err
	}
	defer func() {
		SqliteFinalize(cp)
	}()
	var latest string
	v2, err := nextRow(db, cp)
	if err != nil {
		return HttpResponse{}, err
	}
	if v2 {
		latest = columnText(cp, 0)
	} else {
		latest = ""
	}
	metadata, err := jsonx.Parse(columnText(stmt, 9))
	if err != nil {
		v3, err := jsonx.Parse("{}")
		if err != nil {
			v3 = jsonx.Value{}
		}
		metadata = v3
	}
	values, err := jsonx.Parse(columnText(stmt, 10))
	if err != nil {
		v4, err := jsonx.Parse("{\"messages\":[]}")
		if err != nil {
			v4 = jsonx.Value{}
		}
		values = v4
	}
	checkpoint := "{\"checkpoint_id\":" + jsonx.Encode(latest) + ",\"thread_id\":" + jsonx.Encode(id) + "}"
	stamp := jsonx.Encode(columnText(stmt, 12))
	return httpJSON(200, "{\"checkpoint\":"+checkpoint+",\"created_at\":"+stamp+",\"metadata\":"+orderedJSON(metadata)+`,"next":[],"values":`+orderedJSON(values)+"}"), nil
}

func httpThreadRepo(h *Host, cfg StudioConfig, requested string) (string, error) {
	base := rt.Trim(cfg.RepoRoot)
	if rt.Trim(requested) == "" {
		return base, nil
	}
	if strings.HasPrefix(rt.Trim(requested), "-") {
		return "", DbError{Message: "invalid repo path"}
	}
	if base == "" {
		return "", DbError{Message: "no repo_root configured on server"}
	}
	v, err := sandboxRepo(h, base, requested)
	if err != nil {
		return "", err
	}
	return v, nil
}

func httpStoreThread(h *Host, server StudioMcp, opts HttpCreateThread, values string) (HttpResponse, error) {
	var tier string
	if opts.SandboxTier == "" {
		tier = server.Cfg.DefaultSandbox
	} else {
		tier = opts.SandboxTier
	}
	if tier == "ssh" && !sshAllowed(h) {
		return HttpResponse{}, DbError{Message: "ssh sandbox tier is disabled; set DEEPMODE_STUDIO_ALLOW_SSH=1 or allow_ssh_sandbox=true to opt in"}
	}
	if !ciIn([]string{"none", "local", "worktree", "docker", "ssh"}, tier) {
		return HttpResponse{}, DbError{Message: "unsupported sandbox tier \"" + tier + "\""}
	}
	var assistant string
	if opts.AssistantID == "" {
		assistant = "deepmode-worker"
	} else {
		assistant = opts.AssistantID
	}
	var harness string
	if opts.Harness == "" {
		harness = server.Cfg.DefaultHarness
	} else {
		harness = opts.Harness
	}
	if harness == "" {
		harness = "auto"
	}
	var repo string
	if tier == "ssh" {
		repo = rt.Trim(opts.RepoRoot)
	} else {
		v, err := httpThreadRepo(h, server.Cfg, opts.RepoRoot)
		if err != nil {
			return HttpResponse{}, err
		}
		repo = v
	}
	id, err := liveID(server.DB)
	if err != nil {
		return HttpResponse{}, err
	}
	var sb LiveSandbox
	if tier == "none" || repo == "" && tier != "ssh" {
		sb = LiveSandbox{RootPath: repo, BaseCommit: ""}
	} else {
		v2, err := createSandbox(h, repo, tier, id)
		if err != nil {
			failure := err.(DbError)
			return HttpResponse{}, DbError{Message: "create " + tier + " sandbox: " + failure.Message}
		}
		sb = v2
	}
	stamp := liveStamp(h)
	var metadata string
	if rt.Equal(opts.Metadata, jsonx.Value{}) {
		metadata = "{}"
	} else {
		metadata = orderedJSON(opts.Metadata)
	}
	if err := executeBound(server.DB, "INSERT INTO threads(thread_id,assistant_id,harness,model,repo_root,worktree_path,base_commit,metadata_json,values_json,created_at,updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?10)", []Param{ParamText{id}, ParamText{assistant}, ParamText{harness}, ParamText{opts.Model}, ParamText{repo}, ParamText{sb.RootPath}, ParamText{sb.BaseCommit}, ParamText{metadata}, ParamText{values}, ParamText{stamp}}); err != nil {
		errValue := err.(DbError)
		boxDockerRemove(h, sb.ContainerID)
		return HttpResponse{}, errValue
	}
	response, err := httpGetThread(server.DB, id, false)
	if err != nil {
		errValue2 := err.(DbError)
		boxDockerRemove(h, sb.ContainerID)
		return HttpResponse{}, errValue2
	}
	response.Sandbox = new(sb)
	return response, nil
}

func httpCopyThread(h *Host, server StudioMcp, id, body string) (HttpResponse, error) {
	var args HttpCopyThread
	if len(body) > 2097152 {
		args = HttpCopyThread{}
	} else {
		v, err := jsonx.Decode[HttpCopyThread](body)
		if err != nil {
			v = HttpCopyThread{}
		}
		args = v
	}
	row, err := forkSource(server.DB, id, args.CheckpointID)
	if err != nil {
		return HttpResponse{}, err
	}
	origin := ForkOrigin{ForkedFromCheckpoint: args.CheckpointID, ForkedFromThread: id}
	var v2 string
	if args.Harness == "" {
		v2 = row.Harness
	} else {
		v2 = args.Harness
	}
	var v3 string
	if args.Model == "" {
		v3 = row.Model
	} else {
		v3 = args.Model
	}
	v4, err := jsonx.Parse(jsonx.Encode(origin))
	if err != nil {
		v4 = jsonx.Value{}
	}
	opts := HttpCreateThread{AssistantID: row.Assistant, RepoRoot: row.Repo, Harness: v2, Model: v3, Metadata: v4}
	v5, err := httpStoreThread(h, server, opts, row.Values)
	if err != nil {
		return HttpResponse{}, err
	}
	return v5, nil
}

func httpCreateThread(h *Host, server StudioMcp, req HttpRequest) (*HttpResponse, error) {
	if req.Method != "POST" {
		return new(httpError(405, "GET or POST required")), nil
	}
	if len(req.Body) > 4194304 {
		return new(httpError(400, "length limit exceeded")), nil
	}
	var opts HttpCreateThread
	if req.Body == "" {
		opts = HttpCreateThread{Metadata: jsonx.Value{}}
	} else {
		v, err := jsonx.Decode[HttpCreateThread](req.Body)
		if err != nil {
			bad := err.(jsonx.Bad)
			return new(httpError(400, guardJSONError(req.Body, bad))), nil
		}
		opts = v
	}
	if opts.SandboxTier != "ssh" && !(opts.RepoRoot == "") {
		v2, err := httpThreadRepo(h, server.Cfg, opts.RepoRoot)
		if err != nil {
			failure := err.(DbError)
			return new(httpError(403, failure.Message)), nil
		}
		opts.RepoRoot = v2
	}
	v3, err := httpStoreThread(h, server, opts, "{\"messages\":[]}")
	if err != nil {
		return nil, err
	}
	return new(v3), nil
}

func httpThreads(h *Host, server StudioMcp, req HttpRequest) (*HttpResponse, error) {
	if req.Path == "/threads/search" || req.Path == "/threads" && req.Method == "GET" {
		v, err := httpThreadList(server.DB, threadColumns, "")
		if err != nil {
			return nil, err
		}
		return new(v), nil
	}
	if req.Path == "/threads" {
		v, err := httpCreateThread(h, server, req)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
	if !strings.HasPrefix(req.Path, "/threads/") {
		return nil, nil
	}
	parts := rt.Split(req.Path, "/")
	if len(parts) < 3 || len(parts) > 4 || parts[2] == "" {
		return nil, nil
	}
	id := parts[2]
	if len(parts) == 3 {
		return httpThreadByID(server, req, id)
	}
	subject := parts[3]
	switch subject {
	case "state":
		v2, err := httpGetThread(server.DB, id, true)
		if err != nil {
			return nil, err
		}
		return new(v2), nil
	case "history":
		v3, err := httpThreadList(server.DB, checkpointColumns, id)
		if err != nil {
			return nil, err
		}
		return new(v3), nil
	case "copy":
		if req.Method != "POST" {
			return new(HttpResponse{Status: 405, ContentType: ""}), nil
		}
		response, err := httpCopyThread(h, server, id, req.Body)
		if err != nil {
			switch failure := err.(type) {
			case DbError:
				response = httpError(400, failure.Message)
			}
		}
		return new(response), nil
	case "runs":
		if req.Method == "POST" {
			return nil, nil
		}
		if req.Method != "GET" {
			return new(httpError(405, "GET or POST required")), nil
		}
		v4, err := httpThreadList(server.DB, runColumns, id)
		if err != nil {
			v4 = httpJSON(200, "[]")
		}
		return new(v4), nil
	default:
		return nil, nil
	}
}

func httpThreadByID(server StudioMcp, req HttpRequest, id string) (*HttpResponse, error) {
	if req.Method == "GET" {
		v2, err := httpGetThread(server.DB, id, false)
		if err != nil {
			return nil, err
		}
		return new(v2), nil
	}
	if req.Method != "DELETE" {
		return new(httpError(405, "GET or DELETE required")), nil
	}
	if err := executeBound(server.DB, "DELETE FROM threads WHERE thread_id=?1", []Param{ParamText{id}}); err != nil {
		return nil, err
	}
	return new(httpJSON(200, "{\"deleted\":"+jsonx.Encode(id)+"}")), nil
}
