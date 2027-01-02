package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const quotaColumns string = "id,harness,provider,model,kind,blocked_until_ms,detail,created_at"

const experimentColumns string = "id,name,dataset_id,harness,provider,model,status,summary_json,created_at,finished_at"

func dashboardRows(db int, columns, thread string) (string, error) {
	var stmt int
	if columns == gateColumns {
		v, err := prepareBound(db, "SELECT "+gateColumns+" FROM gate_verdicts WHERE ?1='' OR thread_id=?1 ORDER BY created_at DESC LIMIT 100", []Param{ParamText{thread}})
		if err != nil {
			return "", err
		}
		stmt = v
	} else if columns == quotaColumns {
		v, err := prepare(db, "SELECT "+quotaColumns+" FROM quota_events ORDER BY id DESC LIMIT 100")
		if err != nil {
			return "", err
		}
		stmt = v
	} else {
		v, err := prepare(db, "SELECT "+experimentColumns+" FROM experiments ORDER BY created_at DESC LIMIT 100")
		if err != nil {
			return "", err
		}
		stmt = v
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
		rows = append(rows, studioRow(stmt, columns, false))
	}
	return "[" + strings.Join(rows, ",") + "]", nil
}

func dashboardDiff(h *Host, dir, base string) string {
	if dir == "" || strings.HasPrefix(dir, "-") {
		return ""
	}
	if !rt.Equal(gitText(h, dir, []string{"rev-parse", "--is-inside-work-tree"}), new("true")) {
		return ""
	}
	cmd := sys.NewCommand("git")
	cmd.Cwd = dir
	cmd.Args = []string{"diff"}
	valid := len(base) >= 7 && len(base) <= 64
	for _, b := range []byte(base) {
		if !rt.IsASCIIHexDigit(b) {
			valid = false
			break
		}
	}
	if valid {
		cmd.Args = append(cmd.Args, base)
	}
	cmd.Args = append(cmd.Args, "--")
	result, err := h.Process.Run(cmd)
	if err != nil {
		return ""
	}
	if result.Stdout == "" {
		return result.Stderr
	}
	return result.Stdout
}

func dashboardRoute(h *Host, db int, req HttpRequest) (*HttpResponse, error) {
	var key string
	switch req.Path {
	case "/api/studio/gates":
		key = "verdicts"
	case "/api/studio/quotas":
		key = "events"
	case "/api/studio/experiments", "/api/evals":
		key = "experiments"
	default:
		if !strings.HasPrefix(req.Path, "/api/studio/threads/") || !strings.HasSuffix(req.Path, "/diff") {
			return nil, nil
		}
		parts := rt.Split(req.Path, "/")
		if len(parts) != 6 || parts[4] == "" {
			return nil, nil
		}
		key = "diff"
	}
	if req.Method != "GET" {
		return new(HttpResponse{Status: 405, ContentType: ""}), nil
	}
	if key == "diff" {
		var out *HttpResponse
		leave, err := func() (leave bool, err error) {
			id := rt.Split(req.Path, "/")[4]
			stmt, err := prepareBound(db, "SELECT worktree_path,base_commit FROM threads WHERE thread_id=?1", []Param{ParamText{id}})
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			v, err := nextRow(db, stmt)
			if err != nil {
				return false, err
			}
			if !v {
				out = new(httpError(404, "thread not found"))
				return true, nil
			}
			dir := columnText(stmt, 0)
			base := columnText(stmt, 1)
			diff := dashboardDiff(h, dir, base)
			out = new(httpJSON(200, "{\"thread_id\":"+jsonx.Encode(id)+",\"base_commit\":"+jsonx.Encode(base)+",\"worktree\":"+jsonx.Encode(dir)+",\"diff\":"+jsonx.Encode(diff)+"}"))
			return true, nil
		}()
		if err != nil {
			return nil, err
		}
		if leave {
			return out, nil
		}
	}
	var rows string
	switch key {
	case "verdicts":
		v, _ := req.Query.Get("thread_id")
		v2, err := dashboardRows(db, gateColumns, v)
		if err != nil {
			return nil, err
		}
		rows = v2
	case "events":
		v3, err := dashboardRows(db, quotaColumns, "")
		if err != nil {
			v3 = "[]"
		}
		rows = v3
	default:
		v4, err := dashboardRows(db, experimentColumns, "")
		if err != nil {
			v4 = "[]"
		}
		rows = v4
	}
	return new(httpJSON(200, "{\""+key+"\":"+rows+"}")), nil
}
