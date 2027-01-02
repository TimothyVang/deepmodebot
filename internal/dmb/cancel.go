package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CancelOptions struct {
	Target string
	Addr   string
	Force  bool
	JSON   bool
	Help   bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CancelOptions) SetDefaults() {
	v.Addr = "127.0.0.1:8765"
}

func validStudioAddr(addr string) bool {
	if rt.Try(sys.ParseSocket(addr)).Err == nil {
		return true
	}
	parts := rt.Split(addr, ":")
	if len(parts) != 2 || parts[0] == "" || strings.HasPrefix(parts[0], "-") || strings.Contains(parts[0], "..") {
		return false
	}
	for _, b := range []byte(parts[0]) {
		if !rt.IsASCIIAlnum(b) && b != 45 && b != 95 && b != 46 {
			return false
		}
	}
	for _, b2 := range []byte(parts[1]) {
		if b2 < 48 || b2 > 57 {
			return false
		}
	}
	port := rt.Try(rt.ParseUint(parts[1], uint16(math.MaxUint16))).Option()
	return port != nil
}

func parseCancel(args []string) (CancelOptions, error) {
	opts := CancelOptions{Addr: "127.0.0.1:8765"}
	i := 0
	v, _ := rt.At(args, 0)
	if v == "help" {
		opts.Help = true
		return opts, nil
	}
	for i < len(args) {
		parts := rt.SplitN(args[i], "=", 2)
		flag := parts[0]
		i++
		switch flag {
		case "--help", "-h":
			opts.Help = true
			return opts, nil
		case "--json", "-json":
			opts.JSON = true
		case "--force-local":
			opts.Force = true
		case "--addr", "-addr":
			if len(parts) > 1 {
				opts.Addr = parts[1]
			} else {
				v2, ok2 := rt.At(args, i)
				if !ok2 {
					return CancelOptions{}, UsageError{Message: "flag --addr requires a value"}
				}
				opts.Addr = v2
				i++
			}
		default:
			if strings.HasPrefix(flag, "-") {
				return CancelOptions{}, UsageError{Message: "unknown flag \"" + flag + "\""}
			}
			if !(opts.Target == "") {
				return CancelOptions{}, UsageError{Message: "unexpected argument \"" + flag + "\""}
			}
			opts.Target = flag
		}
	}
	if opts.Target == "" {
		return CancelOptions{}, UsageError{Message: "thread ID or prefix is required"}
	}
	if !validStudioAddr(opts.Addr) {
		return CancelOptions{}, UsageError{Message: "invalid --addr: invalid bind address \"" + opts.Addr + "\""}
	}
	return opts, nil
}

func safeStudioID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	for _, b := range []byte(id) {
		if !rt.IsASCIIAlnum(b) && b != 45 && b != 95 && b != 46 {
			return false
		}
	}
	return true
}

func cancelRemote(h *Host, addr string, thread, id string) bool {
	if !safeStudioID(thread) || !safeStudioID(id) {
		return false
	}
	token := rt.Trim(rt.Or(h.Env.Var("DMB_STUDIO_TOKEN"), ""))
	if strings.Contains(token, "\r") || strings.Contains(token, "\n") {
		return false
	}
	var auth string
	if token == "" {
		auth = ""
	} else {
		auth = "Authorization: Bearer " + token + "\r\n"
	}
	request := "POST /threads/" + thread + "/runs/" + id + "/cancel HTTP/1.1\r\nHost: " + addr + "\r\n" + auth + "Content-Length: 0\r\nConnection: close\r\n\r\n"
	head, _ := studioRequest(h, addr, request, 3000)
	if !strings.HasPrefix(head, "HTTP/1.1 ") && !strings.HasPrefix(head, "HTTP/1.0 ") {
		return false
	}
	if len(head) < 12 {
		return false
	}
	code, _ := rt.ParseUint(head[9:12], uint16(math.MaxUint16))
	return code >= 200 && code < 300
}

func activeRuns(db int, id string) ([]string, error) {
	stmt, err := prepareBound(db, "SELECT id FROM runs WHERE thread_id=?1 AND parent_run_id='' AND status='running' ORDER BY start_time DESC LIMIT 10", []Param{ParamText{id}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var ids []string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		ids = append(ids, columnText(stmt, 0))
	}
	return ids, nil
}

func threadStatus(db int, id string) (string, error) {
	stmt, err := prepareBound(db, "SELECT status FROM threads WHERE thread_id=?1", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return "", err
	}
	if !v {
		return "", DbError{Message: "thread \"" + id + "\" not found"}
	}
	return columnText(stmt, 0), nil
}

func cancelLocal(h *Host, db int, id string, runs []string) (_ bool, err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return false, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	stamp := rt.FormatTime(h.Clock.Wall())
	updated := false
	for _, run := range runs {
		if err := executeBound(db, "UPDATE runs SET status='error',error='cancelled locally via deepmode cancel --force-local',end_time=?1 WHERE id=?2 AND thread_id=?3 AND status='running' AND parent_run_id=''", []Param{ParamText{stamp}, ParamText{run}, ParamText{id}}); err != nil {
			return false, err
		}
		if SqliteChanges(db) != 0 {
			updated = true
		}
	}
	if err := executeBound(db, "UPDATE threads SET status='idle',updated_at=?1 WHERE thread_id=?2 AND status='busy'", []Param{ParamText{stamp}, ParamText{id}}); err != nil {
		return false, err
	}
	if SqliteChanges(db) != 0 {
		updated = true
	}
	if err := execute(db, "COMMIT"); err != nil {
		return false, err
	}
	return updated, nil
}

type CancelResult struct {
	LocalUpdated    bool   `json:"local_updated,required"`
	OK              bool   `json:"ok,required"`
	RemoteCancelled bool   `json:"remote_cancelled,required"`
	Status          string `json:"status,required"`
	ThreadID        string `json:"thread_id,required"`
}

func cancelThread(h *Host, opts CancelOptions) (CancelResult, error) {
	root, err := realPath(h, ".")
	if err != nil {
		return CancelResult{}, err
	}
	cfg := studioConfig(h, root)
	v, err := lookupThread(h, cfg.DBPath, opts.Target, root)
	if err != nil {
		return CancelResult{}, err
	}
	if v == nil {
		return CancelResult{}, DbError{Message: "thread ID or prefix is required"}
	}
	id := *v
	db, err := openDB(cfg.DBPath, !opts.Force)
	if err != nil {
		return CancelResult{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	status, err := threadStatus(db, id)
	if err != nil {
		return CancelResult{}, err
	}
	runs, err := activeRuns(db, id)
	if err != nil {
		return CancelResult{}, err
	}
	remote := !(len(runs) == 0) && cancelRemote(h, opts.Addr, id, runs[0])
	ok := opts.Force && !remote
	if ok {
		v2, err := cancelLocal(h, db, id, runs)
		if err != nil {
			return CancelResult{}, err
		}
		ok = v2
	}
	local := ok
	if local {
		v3, err := threadStatus(db, id)
		if err != nil {
			return CancelResult{}, err
		}
		status = v3
	}
	ok2 := remote || local || status != "busy"
	return CancelResult{LocalUpdated: local, OK: ok2, RemoteCancelled: remote, Status: status, ThreadID: id}, nil
}

func cancelCLI(h *Host, args []string) (byte, error) {
	opts, err := parseCancel(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmode cancel: " + failure.Message)
		return 2, nil
	}
	if opts.Help {
		if err := h.Stdio.Write([]byte("Usage: deepmode cancel <thread-id|prefix> [--addr HOST:PORT] [--force-local] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	result, err := cancelThread(h, opts)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("deepmode cancel: " + failure.Message)
			return 1, nil
		case sys.IoError:
			return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	id := result.ThreadID
	if opts.JSON {
		if err := h.Stdio.Write([]byte(jsonx.Encode(result) + "\n")); err != nil {
			return 0, err
		}
	} else if result.RemoteCancelled {
		if err := h.Stdio.Write([]byte("Cancelled active run(s) on thread " + id + " via Studio daemon.\n")); err != nil {
			return 0, err
		}
	} else if result.LocalUpdated {
		if err := h.Stdio.Write([]byte("Marked stale thread " + id + " cancelled locally.\n")); err != nil {
			return 0, err
		}
	} else if result.OK {
		if err := h.Stdio.Write([]byte("Thread " + id + " is already " + result.Status + ".\n")); err != nil {
			return 0, err
		}
	} else {
		h.Stdio.Eprintln("Thread " + id + " is busy and Studio daemon at http://" + opts.Addr + " did not cancel it. Re-run with --force-local if the worker exited uncleanly.")
	}
	if result.OK {
		return 0, nil
	}
	return 1, nil
}
