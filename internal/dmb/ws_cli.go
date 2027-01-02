package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wsOptionValue(opts *WsOpts, key, value string) error {
	switch key {
	case "--db":
		opts.DB = new(value)
	case "--format":
		opts.Format = value
		if rt.AsciiLower(value) == "json" {
			opts.AsJSON = true
		}
	case "--days":
		v, err := rt.ParseFloat(value)
		if err != nil {
			return DbError{Message: "invalid --days"}
		}
		opts.Days = v
	default:
		n, err := rt.ParseCount(value)
		if err != nil {
			return DbError{Message: "invalid " + key}
		}
		if key == "--max-bytes" {
			opts.MaxBytes = n
		}
		if key == "--limit" {
			opts.Limit = n
		}
		if key == "--depth" {
			opts.Depth = n
		}
	}
	return nil
}

func wsParse(args []string) (WsOpts, error) {
	opts := WsOpts{MaxBytes: 1400, Limit: 15, Depth: 2, Days: 30.0, Format: "text"}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if !strings.HasPrefix(arg, "-") {
			if opts.Cmd == "" {
				opts.Cmd = arg
			} else {
				opts.Positionals = append(opts.Positionals, arg)
			}
			continue
		}
		switch arg {
		case "--json":
			opts.AsJSON = true
			continue
		case "--global":
			opts.UseGlobal = true
			continue
		case "--offline":
			opts.Offline = true
			continue
		case "--no-orca":
			opts.NoOrca = true
			continue
		case "--force-prs":
			opts.ForcePrs = true
			continue
		case "--fast":
			opts.Fast = true
			continue
		case "--all-repos":
			opts.AllRepos = true
			continue
		case "--no-sync":
			opts.NoSync = true
			continue
		default:
		}
		pair := rt.SplitN(arg, "=", 2)
		key := pair[0]
		keys := []string{"--db", "--format", "--max-bytes", "--limit", "--days", "--depth"}
		if !slices.Contains(keys, key) {
			return WsOpts{}, DbError{Message: "unknown flag: " + arg}
		}
		var value string
		if len(pair) > 1 {
			value = pair[1]
		} else {
			next, ok := rt.At(args, i)
			if !ok {
				return WsOpts{}, DbError{Message: key + " requires a value"}
			}
			i++
			value = next
		}
		if err := wsOptionValue(&opts, key, value); err != nil {
			return WsOpts{}, err
		}
	}
	if opts.Cmd == "" {
		return WsOpts{}, DbError{Message: "usage: workspace-map <sync|build|overview|query|workspaces|worktrees|prs|prune|status|symbols> ..."}
	}
	if opts.Cmd == "overview" {
		opts.ForcePrs = false
	}
	return opts, nil
}

type WsOverview struct {
	Repo         string        `json:"repo,required"`
	RepoKey      string        `json:"repo_key,required"`
	Branch       string        `json:"branch,required"`
	Checkout     string        `json:"checkout,required"`
	MainCheckout string        `json:"main_checkout,required"`
	DBPath       string        `json:"db_path,required"`
	DBSizeKb     float64       `json:"db_size_kb,required"`
	Sync         WsStats       `json:"sync,required"`
	Docs         []string      `json:"docs,required"`
	Entrypoints  []string      `json:"entrypoints,required"`
	VerifySkills []string      `json:"verify_skills,required"`
	Workspaces   []jsonx.Value `json:"workspaces,required"`
	Prs          []jsonx.Value `json:"prs,required"`
	ProjectState []jsonx.Value `json:"project_state,required"`
	OverviewText string        `json:"overview_text,required"`
}

func wsOverview(h *Host, repo WsRepo, path string, opts WsOpts) (_ WsOverview, err error) {
	db, err := wsOpen(h, path, false)
	if err != nil {
		return WsOverview{}, err
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	s, err := wsSync(h, db, repo, opts)
	if err != nil {
		return WsOverview{}, err
	}
	docs, err := wsRoles(db, repo, "doc")
	if err != nil {
		return WsOverview{}, err
	}
	entries, err := wsRoles(db, repo, "entrypoint")
	if err != nil {
		return WsOverview{}, err
	}
	skills, err := wsRoles(db, repo, "verify-skill")
	if err != nil {
		return WsOverview{}, err
	}
	trees, err := wsCollectWorkspaces(db, new(repo.RepoKey))
	if err != nil {
		return WsOverview{}, err
	}
	prs, err := wsCollectPrs(db, new(repo.RepoKey))
	if err != nil {
		return WsOverview{}, err
	}
	states, err := wsCollectStates(db, new(repo.RepoKey))
	if err != nil {
		return WsOverview{}, err
	}
	SqliteClose(db)
	kb := wsKb(h, path)
	summary := wsRender(repo, s, kb, docs, entries, skills, trees, prs, states, opts.MaxBytes)
	return WsOverview{
		Repo:         s.Repo,
		RepoKey:      s.RepoKey,
		Branch:       s.Branch,
		Checkout:     s.Checkout,
		MainCheckout: s.MainCheckout,
		DBPath:       wsDisplay(wsReal(h, path)),
		DBSizeKb:     kb,
		Sync:         s,
		Docs:         docs,
		Entrypoints:  entries,
		VerifySkills: skills,
		Workspaces:   trees,
		Prs:          prs,
		ProjectState: states,
		OverviewText: summary,
	}, nil
}

type WsStatus struct {
	Exists          bool    `json:"exists,required"`
	DBPath          string  `json:"db_path,required"`
	DBSizeKb        float64 `json:"db_size_kb"`
	Repo            string  `json:"repo"`
	Branch          string  `json:"branch"`
	TotalFiles      int     `json:"total_files"`
	TotalSymbols    int     `json:"total_symbols"`
	WorkspacesCount int     `json:"workspaces_count"`
	PrsCount        int     `json:"prs_count"`
}

func wsCountRows(db int, table, key string) (int, error) {
	stmt, err := prepareBound(db, "SELECT count(*) FROM "+table+" WHERE repo_key=?", []Param{ParamText{key}})
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return 0, err
	}
	if v {
		return int(SqliteNumber(stmt, 0)), nil
	}
	return 0, nil
}

func wsStatus(h *Host, path string, info *WsRepo, json bool) string {
	exists, err := func() (bool, error) {
		v, err := h.Fs.Stat(path)
		if err != nil {
			return false, err
		}
		return v.Kind == sys.KindFile, nil
	}()
	if err != nil {
		switch err.(type) {
		case sys.IoError:
			exists = false
		}
	}
	s := WsStatus{Exists: exists, DBPath: wsDisplay(wsReal(h, path))}
	if info != nil {
		s.Repo = info.Name
		s.Branch = info.CurrentBranch
		if exists {
			db, _ := wsOpen(h, path, true)
			if db != 0 {
				func() {
					defer func() {
						SqliteClose(db)
					}()
					files, syms, err := wsCounts(db, *info)
					if err != nil {
						files, syms = 0, 0
					}
					s.TotalFiles = files
					s.TotalSymbols = syms
					v2, _ := wsCountRows(db, "workspaces", info.RepoKey)
					s.WorkspacesCount = v2
					v3, _ := wsCountRows(db, "prs", info.RepoKey)
					s.PrsCount = v3
				}()
			}
		}
	}
	s.DBSizeKb = wsKb(h, path)
	if json {
		return prettyJSON(jsonx.Encode(s))
	}
	if !exists {
		return "workspace-map: not initialized (" + s.DBPath + ")"
	}
	return "workspace-map: " + s.DBPath + " (" + strconv.Itoa(s.TotalFiles) + " files, " + strconv.Itoa(s.TotalSymbols) + " symbols, " + strconv.Itoa(s.WorkspacesCount) + " worktrees, " + strconv.Itoa(s.PrsCount) + " prs, " + wsOne(s.DBSizeKb) + " KB)"
}

func wsReport(h *Host, opts WsOpts) (string, error) {
	root, ok := rt.At(opts.Positionals, 0)
	if !ok {
		root = "."
	}
	info := wsRepo(h, root)
	path := wsDBPath(h, opts.DB, opts.UseGlobal, info)
	if opts.Cmd == "status" {
		return wsStatus(h, path, info, opts.AsJSON), nil
	}
	if info == nil {
		return "", DbError{Message: "not inside a git repository: " + root}
	}
	repo := *info
	if opts.Cmd == "overview" {
		o, err := wsOverview(h, repo, path, opts)
		if err != nil {
			return "", err
		}
		if opts.AsJSON {
			return prettyJSON(jsonx.Encode(o)), nil
		}
		return o.OverviewText, nil
	}
	var s WsStats
	{
		err := func() (err error) {
			db, err := wsOpen(h, path, false)
			if err != nil {
				return err
			}
			defer func() {
				SqliteClose(db)
			}()
			v, err := wsSync(h, db, repo, opts)
			if err != nil {
				return err
			}
			s = v
			return nil
		}()
		if err != nil {
			return "", err
		}
	}
	kb := wsKb(h, path)
	if opts.AsJSON {
		raw := jsonx.Encode(s)
		name := jsonx.Encode(wsDisplay(wsReal(h, path)))
		return prettyJSON(raw[:len(raw)-1] + ",\"db_path\":" + name + ",\"db_size_kb\":" + rt.ShowFloat(kb) + "}"), nil
	}
	return "synced " + s.Repo + " [" + s.Branch + "]: " + strconv.Itoa(s.FilesIndexed) + " indexed, " + strconv.Itoa(s.FilesSkipped) + " skipped, " + strconv.Itoa(s.FilesRemoved) + " removed (" + strconv.Itoa(s.TotalFiles) + " files, " + strconv.Itoa(s.TotalSymbols) + " symbols, " + strconv.Itoa(s.WorkspacesCount) + " worktrees, " + strconv.Itoa(s.PrsCount) + " prs, " + strconv.Itoa(s.ProjectStates) + " states) | db " + wsOne(kb) + " KB in " + rt.ShowFloat(s.ElapsedMs) + "ms", nil
}

func wsCLI(h *Host, args []string) (byte, error) {
	v5, err := func() (byte, error) {
		opts, err := wsParse(args)
		if err != nil {
			return 0, err
		}
		switch opts.Cmd {
		case "sync", "build", "overview", "status":
			report, err := wsReport(h, opts)
			if err != nil {
				return 0, err
			}
			if err := h.Stdio.Write([]byte(report + "\n")); err != nil {
				return 0, err
			}
			return 0, nil
		case "query", "symbols":
			v, err := wsQuery(h, opts)
			if err != nil {
				return 0, err
			}
			return v, nil
		case "workspaces", "worktrees", "prs":
			v2, err := wsLists(h, opts)
			if err != nil {
				return 0, err
			}
			return v2, nil
		case "prune":
			v3, err := wsPrune(h, opts)
			if err != nil {
				return 0, err
			}
			return v3, nil
		case "intel":
			v4, err := intelCLI(h, opts)
			if err != nil {
				return 0, err
			}
			return v4, nil
		default:
			return 0, DbError{Message: "unknown workspace-map subcommand: " + opts.Cmd}
		}
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("workspace-map: " + failure.Message)
			v5 = 1
		default:
			return 0, err
		}
	}
	return v5, nil
}
