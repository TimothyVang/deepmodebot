package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type StudioMcp struct {
	Logins        PvLogins
	WebhookReplay HttpWebhookReplay
	DB            int
	Cfg           StudioConfig
	Bridge        rt.Map[string, BridgeServer]
	Workspaces    rt.Map[string, StudioWorkspace]
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *StudioMcp) SetDefaults() {
	v.Logins = PvLogins{}
	v.WebhookReplay = HttpWebhookReplay{}
}

func mcpBool(args jsonx.Value, key string) bool {
	v, _ := args.Get(key)
	return rt.Or(v.AsBool(), false)
}

func queryTraces(db int, args jsonx.Value) (string, error) {
	v, _ := args.Get("limit")
	limit := rt.Or(v.AsInt64(), 50)
	if limit <= 0 {
		limit = 50
	} else if limit > 500 {
		limit = 100
	}
	var params []Param
	var sql strings.Builder
	sql.WriteString("SELECT " + runColumns + " FROM runs WHERE 1=1")
	for _, field := range []string{"thread_id", "harness"} {
		value := streamString(args, []string{field})
		if !(value == "") {
			sql.WriteString(" AND " + field + "=?")
			params = append(params, ParamText{value})
		}
	}
	var terms []string
	for _, word := range rt.Fields(streamString(args, []string{"query"})) {
		escaped := rt.Replace(word, "\"", "\"\"")
		terms = append(terms, "\""+escaped+"\"")
	}
	if !(len(terms) == 0) {
		sql.WriteString(" AND id IN (SELECT id FROM runs_fts WHERE runs_fts MATCH ?)")
		params = append(params, ParamText{strings.Join(terms, " ")})
	}
	sql.WriteString(" ORDER BY start_time DESC LIMIT ?")
	params = append(params, ParamInteger{limit})
	stmt, err := prepareBound(db, sql.String(), params)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []string
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v2 {
			break
		}
		rows = append(rows, studioRow(stmt, runColumns, true))
	}
	return "[" + strings.Join(rows, ",") + "]", nil
}

func registerThread(h *Host, server *StudioMcp, id, tier string, sb LiveSandbox) (string, error) {
	stmt, err := prepareBound(server.DB, "SELECT "+threadColumns+" FROM threads WHERE thread_id=?1", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(server.DB, stmt)
	if err != nil {
		return "", err
	}
	if !v {
		return "", DbError{Message: "thread \"" + id + "\" not found"}
	}
	dir := columnText(stmt, 6)
	if tier != "none" && !(dir == "") {
		if err := studioRegister(h, server, id, columnText(stmt, 5), tier, sb); err != nil {
			return "", err
		}
	}
	return studioRow(stmt, threadColumns, true), nil
}

func mcpCreate(h *Host, server *StudioMcp, args jsonx.Value) (string, error) {
	requested := streamString(args, []string{"repo_root"})
	tier := streamString(args, []string{"sandbox_tier"})
	harness := streamString(args, []string{"harness"})
	if tier == "" {
		tier = server.Cfg.DefaultSandbox
	}
	if harness == "" {
		harness = server.Cfg.DefaultHarness
	}
	root := server.Cfg.RepoRoot
	if tier == "ssh" {
		root = rt.Trim(requested)
	} else if !(requested == "") {
		if root == "" {
			return "", DbError{Message: "no repo_root configured on server"}
		}
		v, err := sandboxRepo(h, root, requested)
		if err != nil {
			return "", err
		}
		root = v
	}
	id, err := liveID(server.DB)
	if err != nil {
		return "", err
	}
	var sb LiveSandbox
	if root == "" && tier != "ssh" {
		if !ciIn([]string{"none", "local", "worktree", "docker"}, tier) {
			return "", DbError{Message: "unsupported sandbox tier \"" + tier + "\""}
		}
		sb = LiveSandbox{RootPath: "", BaseCommit: ""}
	} else {
		v2, err := createSandbox(h, root, tier, id)
		if err != nil {
			return "", err
		}
		sb = v2
	}
	stamp := liveStamp(h)
	if err := executeBound(server.DB, "INSERT INTO threads(thread_id,harness,model,repo_root,worktree_path,base_commit,created_at,updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?7)", []Param{ParamText{id}, ParamText{harness}, ParamText{streamString(args, []string{"model"})}, ParamText{root}, ParamText{sb.RootPath}, ParamText{sb.BaseCommit}, ParamText{stamp}}); err != nil {
		errValue := err.(DbError)
		boxDockerRemove(h, sb.ContainerID)
		return "", errValue
	}
	v3, err := registerThread(h, server, id, tier, sb)
	if err != nil {
		errValue2 := err.(DbError)
		boxDockerRemove(h, sb.ContainerID)
		return "", errValue2
	}
	return v3, nil
}

// Revalidate persisted paths before resuming a thread. A worktree may be stored
// outside the repository, but only under its configured, thread-specific name.
func sameWorkspace(dir, expected string) bool {
	if sys.Target() == sys.Windows {
		return fenceCase(rt.Replace(dir, "\\", "/")) == fenceCase(rt.Replace(expected, "\\", "/"))
	}
	return dir == expected
}

func mcpWorkspace(h *Host, cfg StudioConfig, tValue LiveThread, name string) (string, error) {
	if cfg.RepoRoot == "" {
		return "", DbError{Message: "no repo_root configured on server"}
	}
	root, err := sandboxRepo(h, "", tValue.Repo)
	if err != nil {
		return "", err
	}
	v, _ := inside(h, root, cfg.RepoRoot)
	if !v {
		return "", DbError{Message: "repo path outside configured workspace root"}
	}
	dir, err := sandboxRepo(h, "", tValue.Dir)
	if err != nil {
		return "", err
	}
	if sameWorkspace(dir, root) {
		return dir, nil
	}
	parent := cfg.WorktreesDir
	if parent == "" {
		marker, err := h.Fs.Exists(nativeJoin(root, ".git"))
		if err != nil {
			marker = true
		}
		var base string
		if marker {
			base = root
		} else {
			base = deepmodebotHome(h)
		}
		var path string
		if marker {
			path = ".deepmodebot/worktrees"
		} else {
			path = "worktrees"
		}
		v2, err := sandboxRepo(h, base, path)
		if err != nil {
			return "", err
		}
		parent = v2
	} else {
		v2, err := sandboxRepo(h, "", parent)
		if err != nil {
			return "", err
		}
		parent = v2
	}
	var v3 string
	if name == "" {
		v4, err := sandboxName(tValue.ID)
		if err != nil {
			return "", err
		}
		v3 = v4
	} else {
		v3 = name
	}
	expected := nativeJoin(parent, v3)
	if !sameWorkspace(dir, expected) {
		return "", DbError{Message: "unexpected thread workspace"}
	}
	return dir, nil
}

func mcpRun(h *Host, server StudioMcp, args jsonx.Value, runID string, sse bool) (string, error) {
	thread := streamString(args, []string{"thread_id"})
	opts := RunCliOpts{
		Thread:     thread,
		Prompt:     streamString(args, []string{"prompt"}),
		Harness:    streamString(args, []string{"harness"}),
		Model:      streamString(args, []string{"model"}),
		ForceGates: mcpBool(args, "force_code_gates"),
		Stream:     false,
	}
	plan := DryRun{
		ThreadID:           new(thread),
		Repo:               server.Cfg.RepoRoot,
		Stream:             false,
		Route:              nil,
		Model:              opts.Model,
		RequestedHarness:   opts.Harness,
		ForceGates:         opts.ForceGates,
		MaxAttempts:        server.Cfg.MaxIterations,
		SandboxTier:        server.Cfg.DefaultSandbox,
		EffectiveExtraArgs: []string{},
		DryRun:             true,
		ThreadMode:         "create",
	}
	tValue, err := liveThread(h, server.DB, plan, opts, plan.Repo)
	if err != nil {
		return "", err
	}
	v, err := mcpWorkspace(h, server.Cfg, tValue, "")
	if err != nil {
		return "", err
	}
	tValue.Dir = v
	if opts.Harness == "" {
		plan.RequestedHarness = tValue.Harness
	}
	chooseHarness(&plan, server.Cfg, detectHarnesses(h, server.Cfg))
	var id string
	if runID == "" {
		v2, err := liveID(server.DB)
		if err != nil {
			return "", err
		}
		id = v2
	} else {
		id = runID
	}
	if _, err := executeLive(h, server.DB, tValue, id, opts, plan, server.Cfg, sse, false); err != nil {
		return "", err
	}
	stmt, err := prepareBound(server.DB, "SELECT "+runColumns+" FROM runs WHERE id=?1", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v2, err := nextRow(server.DB, stmt)
	if err != nil {
		return "", err
	}
	if !v2 {
		return "", DbError{Message: "missing run record"}
	}
	return studioRow(stmt, runColumns, true), nil
}

func studioTool(h *Host, server *StudioMcp, name string, args jsonx.Value) (string, error) {
	if server.DB == 0 {
		v, err := openStudioDB(h, server.Cfg.DBPath)
		if err != nil {
			switch failure := err.(type) {
			case sys.IoError:
				return "", DbError{Message: "cannot open Studio database: " + failure.Path}
			default:
				return "", err
			}
		}
		server.DB = v
	}
	switch name {
	case "thread_create":
		v, err := mcpCreate(h, server, args)
		if err != nil {
			return "", err
		}
		return v, nil
	case "thread_run":
		v2, err := mcpRun(h, *server, args, "", false)
		if err != nil {
			return "", err
		}
		return v2, nil
	case "thread_fork":
		tier := server.Cfg.DefaultSandbox
		id, sb, err := mcpFork(h, server.DB, args, server.Cfg.RepoRoot, tier)
		if err != nil {
			return "", err
		}
		v3, err := registerThread(h, server, id, tier, sb)
		if err != nil {
			errValue := err.(DbError)
			boxDockerRemove(h, sb.ContainerID)
			return "", errValue
		}
		return v3, nil
	case "trace_query":
		v4, err := queryTraces(server.DB, args)
		if err != nil {
			return "", err
		}
		return v4, nil
	case "providers_list":
		v5, err := listProviders(h, server.Cfg, mcpBool(args, "connected_only"))
		if err != nil {
			return "", err
		}
		return jsonx.Encode(v5), nil
	case "sandbox_exec":
		key := streamString(args, []string{"name"})
		ws, ok := server.Workspaces.Get(key)
		if !ok {
			return "", DbError{Message: "sandbox \"" + key + "\" not found"}
		}
		v6, err := mcpExec(h, ws, streamString(args, []string{"command"}), 0)
		if err != nil {
			return "", err
		}
		return v6, nil
	default:
		return "", DbError{Message: "unknown tool \"" + name + "\""}
	}
}
