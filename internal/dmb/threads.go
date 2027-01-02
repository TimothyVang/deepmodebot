package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const threadColumns string = "thread_id,assistant_id,status,harness,model,repo_root,worktree_path,base_commit,native_session_id,metadata_json,values_json,created_at,updated_at"

const runColumns string = "id,trace_id,parent_run_id,thread_id,session_name,name,run_type,status,harness,provider,model,dotted_order,start_time,end_time,latency_ms,prompt_tokens,completion_tokens,total_tokens,inputs_json,outputs_json,extra_json,tags_json,error"

const checkpointColumns string = "checkpoint_id,thread_id,parent_checkpoint_id,turn_index,git_commit,harness,model,values_json,metadata_json,created_at"

const gateColumns string = "id,run_id,thread_id,attempt,gate_name,ok,exit_code,fingerprint,problems_json,output,created_at"

func prettyJSON(raw string) string {
	v, err := jsonx.Pretty(raw)
	if err != nil {
		v = raw
	}
	return v
}

// Rust stores free-form JSON objects in ordered maps, including objects
// nested inside message arrays. Keep array order and sort the decoded keys.
func orderedJSON(value jsonx.Value) string {
	var parts []string
	if value.IsObject() {
		keys := value.Keys()
		values := value.Items()
		var index rt.Map[string, int]
		var names []string
		for i := range len(keys) {
			if index.Lookup(keys[i]) == nil {
				names = append(names, keys[i])
			}
			index.Insert(keys[i], i)
		}
		rt.Sort(names)
		for _, name := range names {
			i, ok := index.Get(name)
			if !ok {
				continue
			}
			parts = append(parts, jsonx.Encode(name)+":"+orderedJSON(values[i]))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			parts = append(parts, orderedJSON(items[i]))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	return value.Encode()
}

// The schema stores nested documents as text. Decode each column separately
// so a malformed optional document cannot corrupt the surrounding response.
func studioOptionalColumn(key, columns string) bool {
	switch key {
	case "native_session_id", "parent_run_id", "parent_checkpoint_id", "git_commit", "finished_at", "dotted_order", "end_time", "error":
		return true
	case "provider":
		return columns != quotaColumns && columns != experimentColumns
	case "thread_id":
		return columns == runColumns
	case "harness", "model":
		return columns == runColumns || columns == checkpointColumns
	default:
		return false
	}
}

func studioRow(stmt int, columns string, sorted bool) string {
	fields := rt.Split(columns, ",")
	var pairs []string
	for i := range len(fields) {
		key := fields[i]
		raw := columnText(stmt, int32(i))
		optional := studioOptionalColumn(key, columns)
		if optional && raw == "" {
			continue
		}
		var value string
		switch key {
		case "ok":
			value = jsonx.Encode(SqliteNumber(stmt, int32(i)) != 0)
		case "id":
			if columns == quotaColumns {
				value = jsonx.Encode(SqliteNumber(stmt, 0))
			} else {
				value = jsonx.Encode(raw)
			}
		case "blocked_until_ms", "attempt", "exit_code", "turn_index", "latency_ms", "prompt_tokens", "completion_tokens", "total_tokens":
			value = jsonx.Encode(SqliteNumber(stmt, int32(i)))
		case "problems_json", "tags_json":
			items, _ := jsonx.Decode[[]string](raw)
			value = jsonx.Encode(items)
		case "summary_json", "metadata_json", "values_json", "inputs_json", "outputs_json", "extra_json":
			var fallback string
			if key == "values_json" && columns == threadColumns {
				fallback = "{\"messages\":[]}"
			} else {
				fallback = "{}"
			}
			if result := rt.Try(jsonx.Parse(raw)); result.Err == nil {
				value = orderedJSON(result.Value)
			} else {
				value = fallback
			}
		default:
			value = jsonx.Encode(raw)
		}
		name := rt.Replace(key, "_json", "")
		pairs = append(pairs, "\""+name+"\":"+value)
	}
	if sorted {
		rt.Sort(pairs)
	}
	return "{" + strings.Join(pairs, ",") + "}"
}

func threadsList(h *Host, db int, opts ThreadOptions) (string, error) {
	stmt, err := prepareBound(db, "SELECT "+threadColumns+" FROM threads ORDER BY updated_at DESC LIMIT ?1", []Param{ParamInteger{int64(opts.Limit)}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var target string
	if rt.Trim(opts.Repo) == "" {
		target = ""
	} else {
		v, err := normCompareKey(h, opts.Repo)
		if err != nil {
			return "", err
		}
		target = v
	}
	var rows []string
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return "", err
		}
		if !v2 {
			break
		}
		repo := columnText(stmt, 5)
		if !(target == "") {
			ok := repo == ""
			if !ok {
				v3, err := normCompareKey(h, repo)
				if err != nil {
					return "", err
				}
				ok = v3 != target
			}
			if ok {
				continue
			}
		}
		if opts.JSON {
			rows = append(rows, studioRow(stmt, threadColumns, opts.Status))
			continue
		}
		id := firstChars(columnText(stmt, 0), 8)
		status := padField(columnText(stmt, 2), 8)
		harness := padField(columnText(stmt, 3), 8)
		stamp := firstChars(columnText(stmt, 12), 19)
		parts := rt.Split(rt.Replace(repo, "\\", "/"), "/")
		base := repo
		for _, part := range parts {
			if !(part == "") {
				base = part
			}
		}
		rows = append(rows, "  "+id+"  "+status+"  "+harness+"  "+stamp+"  "+base+"\n")
	}
	if opts.JSON {
		data := prettyJSON("[" + strings.Join(rows, ",") + "]")
		return data + "\n", nil
	}
	return strings.Join(rows, ""), nil
}

func snapshot(db int, id string, json bool) (string, error) {
	thread, err := prepareBound(db, "SELECT "+threadColumns+" FROM threads WHERE thread_id=?1", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(thread)
	}()
	v, err := nextRow(db, thread)
	if err != nil {
		return "", err
	}
	if !v {
		return "", DbError{Message: "thread \"" + id + "\" not found"}
	}
	check, err := prepareBound(db, "SELECT "+checkpointColumns+", count(*) OVER () FROM checkpoints WHERE thread_id=?1 ORDER BY turn_index DESC,created_at DESC LIMIT 1", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(check)
	}()
	hasCheck, err := nextRow(db, check)
	if err != nil {
		return "", err
	}
	var count int64
	if hasCheck {
		count = SqliteNumber(check, 10)
	} else {
		count = 0
	}
	var latest string
	if hasCheck {
		latest = studioRow(check, checkpointColumns, true)
	} else {
		latest = "null"
	}
	var text strings.Builder
	text.WriteString("Thread " + id + "  status=" + columnText(thread, 2) + "  harness=" + columnText(thread, 3) + "  model=" + columnText(thread, 4) + "\n")
	text.WriteString("  repo:        " + columnText(thread, 5) + "\n  worktree:    " + columnText(thread, 6) + "\n  checkpoints: " + strconv.FormatInt(count, 10) + "\n")
	var runs []string
	run, err := prepareBound(db, "SELECT "+runColumns+" FROM runs WHERE thread_id=?1 AND parent_run_id='' ORDER BY start_time DESC LIMIT 10", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(run)
	}()
	for {
		v2, err := nextRow(db, run)
		if err != nil {
			return "", err
		}
		if !v2 {
			break
		}
		if len(runs) == 0 {
			text.WriteString("  recent runs:\n")
		}
		if len(runs) < 5 {
			tokens := padField(columnText(run, 17), 6)
			text.WriteString("    " + firstChars(columnText(run, 0), 8) + "  " + padField(columnText(run, 7), 8) + "  tokens=" + tokens + "  " + firstChars(columnText(run, 12), 19) + "\n")
		}
		runs = append(runs, studioRow(run, runColumns, true))
	}
	var verdicts []string
	gate, err := prepareBound(db, "SELECT "+gateColumns+" FROM gate_verdicts WHERE thread_id=?1 ORDER BY created_at DESC LIMIT 20", []Param{ParamText{id}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(gate)
	}()
	for {
		v2, err := nextRow(db, gate)
		if err != nil {
			return "", err
		}
		if !v2 {
			break
		}
		if len(verdicts) == 0 {
			text.WriteString("  latest gate verdicts:\n")
		}
		if len(verdicts) < 8 {
			var mark string
			if SqliteNumber(gate, 5) != 0 {
				mark = "OK  "
			} else {
				mark = "FAIL"
			}
			text.WriteString("    [" + mark + "] " + columnText(gate, 4) + " (attempt " + columnText(gate, 3) + ", exit " + columnText(gate, 6) + ")\n")
		}
		verdicts = append(verdicts, studioRow(gate, gateColumns, true))
	}
	if !json {
		return text.String(), nil
	}
	row := studioRow(thread, threadColumns, true)
	raw := "{\"checkpoint_count\":" + strconv.FormatInt(count, 10) + ",\"gate_verdicts\":[" + strings.Join(verdicts, ",") + "],\"latest_checkpoint\":" + latest + ",\"runs\":[" + strings.Join(runs, ",") + "],\"thread\":" + row + "}"
	return prettyJSON(raw) + "\n", nil
}

type ThreadOptions struct {
	Action string
	Repo   string
	Target string
	Limit  int32
	JSON   bool
	Addr   string
	Status bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ThreadOptions) SetDefaults() {
	v.Action = "list"
	v.Limit = 50
	v.Addr = "127.0.0.1:8765"
}

func threadFlag(parts []string, status bool, args []string, i *int) (string, string, error) {
	flag := parts[0]
	var name string
	switch flag {
	case "--root":
		name = "--repo"
	case "-addr":
		name = "--addr"
	default:
		name = flag
	}
	if !status && (name == "--addr" || name == "--thread") {
		return "", "", UsageError{Message: "unknown flag \"" + flag + "\""}
	}
	var value string
	if len(parts) > 1 {
		value = parts[1]
	} else {
		next, ok := rt.At(args, *i)
		if !ok {
			return "", "", UsageError{Message: "flag " + name + " requires a value"}
		}
		*i++
		value = next
	}
	return name, value, nil
}

func threadOption(opts *ThreadOptions, name, value string) error {
	if name == "--limit" {
		n, err := rt.ParseInt(value, int32(math.MaxInt32))
		if err != nil {
			return UsageError{Message: "invalid --limit \"" + value + "\""}
		}
		if n < 1 || n > 200 {
			return UsageError{Message: "--limit out of range: " + strconv.Itoa(int(n))}
		}
		opts.Limit = n
	} else if name == "--addr" {
		opts.Addr = value
	} else if name == "--thread" {
		opts.Target = value
	} else {
		opts.Repo = value
	}
	return nil
}

func parseThreads(args []string, status bool) (ThreadOptions, error) {
	var v int32
	if status {
		v = 15
	} else {
		v = 50
	}
	opts := ThreadOptions{Status: status, Limit: v, Action: "list", Addr: "127.0.0.1:8765"}
	i := 0
	first, _ := rt.At(args, 0)
	if !status && (first == "list" || first == "show" || first == "delete" || first == "help") {
		opts.Action = first
		i = 1
	}
	for i < len(args) {
		parts := rt.SplitN(args[i], "=", 2)
		i++
		flag := parts[0]
		switch flag {
		case "-h", "--help":
			opts.Action = "help"
			return opts, nil
		case "--json", "-json":
			opts.JSON = true
		case "--repo", "--root", "--limit", "--thread", "--addr", "-addr":
			name, value, err := threadFlag(parts, status, args, &i)
			if err != nil {
				return ThreadOptions{}, err
			}
			if err := threadOption(&opts, name, value); err != nil {
				return ThreadOptions{}, err
			}
		default:
			if strings.HasPrefix(flag, "-") {
				return ThreadOptions{}, UsageError{Message: "unknown flag \"" + flag + "\""}
			}
			if !(opts.Target == "") {
				return ThreadOptions{}, UsageError{Message: "unexpected argument \"" + flag + "\""}
			}
			opts.Target = flag
		}
	}
	return opts, nil
}

func readThreads(h *Host, opts ThreadOptions) (string, error) {
	var repo string
	if opts.Repo == "" {
		v, err := realPath(h, ".")
		if err != nil {
			return "", err
		}
		repo = v
	} else {
		repo = opts.Repo
	}
	cfg := studioConfig(h, repo)
	// Both status and threads boot Studio, even on the first empty listing.
	db, err := openStudioDB(h, cfg.DBPath)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	if opts.Action != "list" {
		if rt.Trim(opts.Target) == "" {
			return "", DbError{Message: "thread ID or prefix is required"}
		}
		v, err := lookupThread(h, cfg.DBPath, opts.Target, repo)
		if err != nil {
			return "", err
		}
		if v == nil {
			return "", DbError{Message: "thread ID or prefix is required"}
		}
		id := *v
		if opts.Action == "delete" {
			// A standalone CLI has no in-process workers or sandbox handles.
			// The Studio store retains run and checkpoint history separately.
			if err := executeBound(db, "DELETE FROM threads WHERE thread_id=?1", []Param{ParamText{id}}); err != nil {
				return "", err
			}
			if opts.JSON {
				return `{"deleted":true,"thread_id":` + jsonx.Encode(id) + "}\n", nil
			}
			return "Deleted thread " + id + "\n", nil
		}
		v2, err := snapshot(db, id, opts.JSON)
		if err != nil {
			return "", err
		}
		return v2, nil
	}
	v3, err := threadsList(h, db, opts)
	if err != nil {
		return "", err
	}
	return v3, nil
}

func threadsCLI(h *Host, args []string) (byte, error) {
	opts, err := parseThreads(args, false)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmode threads: " + failure.Message)
		return 2, nil
	}
	if opts.Action == "help" {
		if err := h.Stdio.Write([]byte("Usage: deepmode threads [list|show <id>|delete <id>] [--repo DIR] [--limit N] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	output, err := readThreads(h, opts)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			var suffix string
			if opts.Action == "list" {
				suffix = ""
			} else {
				suffix = " " + opts.Action
			}
			h.Stdio.Eprintln("deepmode threads" + suffix + ": " + failure.Message)
			return 1, nil
		case sys.IoError:
			return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		default:
			panic("unreachable")
		}
	}
	if err := h.Stdio.Write([]byte(output)); err != nil {
		return 0, err
	}
	return 0, nil
}
