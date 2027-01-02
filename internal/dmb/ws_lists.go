package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func wsWorkspaceLine(item jsonx.Value) string {
	branch := wsPrField(item, "branch", "")
	if branch == "" {
		head := wsPrField(item, "head_sha", "")
		branch = "detached@" + head
	}
	dirty := "clean"
	v, _ := item.Get("is_dirty")
	if rt.Or(v.AsInt64(), 0) != 0 {
		v2, _ := item.Get("dirty_count")
		count := rt.Or(v2.AsInt64(), 0)
		dirty = "dirty(" + strconv.FormatInt(count, 10) + ")"
	}
	pr, _ := item.Get("pr")
	var suffix string
	v3, _ := pr.Get("number")
	if found := v3.AsInt64(); found != nil {
		suffix = " PR#" + strconv.FormatInt(*found, 10)
	} else {
		suffix = ""
	}
	path := wsPrField(item, "path", "")
	source := wsPrField(item, "source", "git")
	return path + " [" + branch + "] " + dirty + " (" + source + ")" + suffix
}

func wsPrLine(item jsonx.Value) string {
	var draft string
	v, _ := item.Get("is_draft")
	if rt.Or(v.AsInt64(), 0) != 0 {
		draft = "draft "
	} else {
		draft = ""
	}
	var bits []string
	for _, key := range []string{"merge_state", "review_decision", "checks_summary"} {
		value := wsPrField(item, key, "")
		if !(value == "") {
			bits = append(bits, value)
		}
	}
	var status string
	if len(bits) == 0 {
		status = wsPrField(item, "state", "OPEN")
	} else {
		status = strings.Join(bits, ", ")
	}
	v2, _ := item.Get("number")
	number := rt.Or(v2.AsInt64(), 0)
	head := wsPrField(item, "head_branch", "")
	base := wsPrField(item, "base_branch", "")
	title := wsPrField(item, "title", "")
	path := wsPrField(item, "worktree_path", "none")
	return "#" + strconv.FormatInt(number, 10) + " [" + draft + head + "->" + base + "] " + title + " | " + status + " | wt=" + path
}

func wsListOutput(items []jsonx.Value, prs, json bool) string {
	if json {
		var key string
		if prs {
			key = "prs"
		} else {
			key = "workspaces"
		}
		doc := "{\"count\":" + strconv.Itoa(len(items)) + ",\"" + key + "\":" + jsonx.Encode(items) + "}"
		return prettyJSON(doc) + "\n"
	}
	if len(items) == 0 {
		if prs {
			return "no open PRs indexed\n"
		}
		return "no workspaces indexed\n"
	}
	var out strings.Builder
	for _, item := range items {
		var v string
		if prs {
			v = wsPrLine(item)
		} else {
			v = wsWorkspaceLine(item)
		}
		out.WriteString(v)
		out.WriteString("\n")
	}
	return out.String()
}

func wsRefreshTrees(h *Host, db int, repo WsRepo, opts WsOpts) (err error) {
	plan := wsPrepareWorktrees(h, repo, opts.NoOrca, opts.UseGlobal, opts.Fast)
	{
		err := func() (err error) {
			if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					_ = execute(db, "ROLLBACK")
				}
			}()
			if _, _, err := wsApplyWorktrees(h, db, repo, plan); err != nil {
				return err
			}
			if err := execute(db, "COMMIT"); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	records := wsScanStates(h, repo.CheckoutRoot)
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if _, err := wsApplyStates(h, db, repo, records); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func wsRefreshPrs(h *Host, db int, repo WsRepo, opts WsOpts) (err error) {
	plan, err := wsPreparePrs(h, db, repo, opts.Offline, opts.ForcePrs)
	if err != nil {
		return err
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if _, _, err := wsApplyPrs(db, repo, plan); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func wsListRepo(h *Host, db int, info WsRepo, opts, sync WsOpts, prs, exists bool) (*string, error) {
	var key *string
	known := wsQueryHasRepo(db, info.RepoKey)
	// An explicit index may describe a different repository from the caller's checkout.
	if known || !(opts.DB != nil) {
		if !opts.AllRepos {
			key = new(info.RepoKey)
		}
		if prs {
			if !known {
				if err := wsUpsertRepo(h, db, info, true); err != nil {
					return nil, err
				}
			}
			if err := wsRefreshPrs(h, db, info, opts); err != nil {
				return nil, err
			}
		} else if exists {
			if known {
				if err := wsRefreshTrees(h, db, info, opts); err != nil {
					return nil, err
				}
			} else if _, err := wsSync(h, db, info, sync); err != nil {
				return nil, err
			}
		}
	}
	return key, nil
}

func wsLists(h *Host, opts WsOpts) (byte, error) {
	prs := opts.Cmd == "prs"
	v, ok := rt.At(opts.Positionals, 0)
	if !ok {
		v = "."
	}
	repo := wsRepo(h, v)
	file := wsDBPath(h, opts.DB, opts.UseGlobal, repo)
	exists, _ := h.Fs.Exists(file)
	var sync WsOpts
	if prs {
		sync = WsOpts{
			Offline:   opts.Offline,
			NoOrca:    true,
			ForcePrs:  opts.ForcePrs,
			UseGlobal: opts.UseGlobal,
			Fast:      true,
			MaxBytes:  1400,
			Limit:     15,
			Depth:     2,
			Days:      30.0,
			Format:    "text",
		}
	} else {
		sync = WsOpts{
			Offline:   true,
			NoOrca:    opts.NoOrca,
			UseGlobal: opts.UseGlobal,
			Fast:      opts.Fast,
			MaxBytes:  1400,
			Limit:     15,
			Depth:     2,
			Days:      30.0,
			Format:    "text",
		}
	}
	if !exists {
		err := func() (err error) {
			if repo == nil {
				return DbError{Message: "index DB does not exist: " + file}
			}
			init, err := wsOpen(h, file, false)
			if err != nil {
				return err
			}
			defer func() {
				SqliteClose(init)
			}()
			if _, err := wsSync(h, init, *repo, sync); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return 0, err
		}
	}
	db, err := wsOpen(h, file, false)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteClose(db)
	}()
	var key *string
	if repo != nil {
		v2, err := wsListRepo(h, db, *repo, opts, sync, prs, exists)
		if err != nil {
			return 0, err
		}
		key = v2
	}
	var items []jsonx.Value
	if prs {
		v3, err := wsCollectPrs(db, key)
		if err != nil {
			return 0, err
		}
		items = v3
	} else {
		v3, err := wsCollectWorkspaces(db, key)
		if err != nil {
			return 0, err
		}
		items = v3
	}
	if err := h.Stdio.Write([]byte(wsListOutput(items, prs, opts.AsJSON))); err != nil {
		return 0, err
	}
	return 0, nil
}
