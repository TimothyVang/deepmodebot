package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type AttachOptions struct {
	Target   string
	Repo     string
	Prompt   string
	Harness  string
	Model    string
	Follow   bool
	JSON     bool
	Route    bool
	Gates    bool
	Interval int
	Help     bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *AttachOptions) SetDefaults() {
	v.Harness = "auto"
	v.Interval = 500
}

func attachValue(flag string, parts, args []string, i *int) (string, string, error) {
	var name string
	if flag == "--root" {
		name = "--repo"
	} else {
		name = flag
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

func attachOption(opts *AttachOptions, words *[]string, name, value string) error {
	switch name {
	case "--repo":
		opts.Repo = value
	case "--prompt":
		*words = append(*words, value)
	case "--model":
		opts.Model = value
	case "--harness":
		opts.Harness = rt.AsciiLower(rt.Trim(value))
	default:
		n, err := rt.ParseCount(value)
		if err != nil {
			return UsageError{Message: "invalid --interval-ms \"" + value + "\""}
		}
		if n < 100 {
			opts.Interval = 100
		} else if n > 5000 {
			opts.Interval = 5000
		} else {
			opts.Interval = n
		}
	}
	return nil
}

func parseAttach(args []string) (AttachOptions, error) {
	opts := AttachOptions{Harness: "auto", Interval: 500}
	var words []string
	i := 0
	for i < len(args) {
		raw := args[i]
		i++
		if raw == "--" {
			end := len(args)
			for j := i; j < end; j++ {
				words = append(words, args[j])
			}
			break
		}
		parts := rt.SplitN(raw, "=", 2)
		flag := parts[0]
		switch flag {
		case "--help", "-h":
			opts.Help = true
			return opts, nil
		case "-f", "--follow":
			opts.Follow = true
		case "--json", "-json":
			opts.JSON = true
		case "--latest":
			opts.Target = ""
		case "--force-gates":
			opts.Gates = true
		case "--route":
			opts.Route = true
		case "--repo", "--root", "--prompt", "--model", "--harness", "--interval-ms":
			name, value, err := attachValue(flag, parts, args, &i)
			if err != nil {
				return AttachOptions{}, err
			}
			if err := attachOption(&opts, &words, name, value); err != nil {
				return AttachOptions{}, err
			}
		default:
			if strings.HasPrefix(flag, "-") {
				return AttachOptions{}, UsageError{Message: "unknown flag \"" + flag + "\""}
			}
			if opts.Target == "" {
				opts.Target = flag
			} else {
				words = append(words, flag)
			}
		}
	}
	opts.Prompt = rt.Trim(strings.Join(words, " "))
	return opts, nil
}

func attachTarget(h *Host, cfg StudioConfig, opts AttachOptions, repo string) (string, error) {
	if !(opts.Target == "") && rt.Trim(opts.Target) == "" {
		return "", DbError{Message: "thread ID or prefix is required"}
	}
	v, err := lookupThread(h, cfg.DBPath, opts.Target, repo)
	if err != nil {
		return "", err
	}
	if v != nil {
		return *v, nil
	}
	v2, err := h.Fs.Exists(cfg.DBPath)
	if err != nil {
		return "", err
	}
	if v2 {
		var out string
		leave, err := func() (leave bool, err error) {
			db, err := openDB(cfg.DBPath, true)
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteClose(db)
			}()
			stmt, err := prepare(db, "SELECT thread_id FROM threads ORDER BY updated_at DESC LIMIT 1")
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteFinalize(stmt)
			}()
			v3, err := nextRow(db, stmt)
			if err != nil {
				return false, err
			}
			if v3 {
				out = columnText(stmt, 0)
				return true, nil
			}
			return false, nil
		}()
		if err != nil {
			return "", err
		}
		if leave {
			return out, nil
		}
	}
	return "", DbError{Message: "no threads found to attach"}
}

func messageTail(raw string) string {
	values, err := jsonx.Parse(raw)
	if err != nil {
		return ""
	}
	messages, ok := values.Get("messages")
	if !ok {
		return ""
	}
	if !messages.IsList() || messages.Len() == 0 {
		return ""
	}
	var start int
	if messages.Len() > 4 {
		start = messages.Len() - 4
	} else {
		start = 0
	}
	var text strings.Builder
	text.WriteString("  recent messages:\n")
	end := messages.Len()
	for i := start; i < end; i++ {
		found := messages.LookupAt(i)
		if found == nil {
			continue
		}
		var role string
		if found2 := found.Lookup("role"); found2 != nil {
			role = rt.Or(found2.AsString(), "msg")
		} else {
			role = "msg"
		}
		var rawContent string
		if found3 := found.Lookup("content"); found3 != nil {
			rawContent = rt.Or(found3.AsString(), "")
		} else {
			rawContent = ""
		}
		content := rt.Trim(rawContent)
		shown := firstChars(content, 200)
		var suffix string
		if len(shown) < len(content) {
			suffix = "..."
		} else {
			suffix = ""
		}
		text.WriteString("    [" + role + "] " + shown + suffix + "\n")
	}
	return text.String()
}

func followGates(h *Host, db int, id string, seen *rt.Map[string, bool]) error {
	stmt, err := prepareBound(db, "SELECT id,gate_name,attempt,ok FROM (SELECT id,gate_name,attempt,ok,created_at FROM gate_verdicts WHERE thread_id=?1 ORDER BY created_at DESC LIMIT 50) ORDER BY created_at ASC", []Param{ParamText{id}})
	if err != nil {
		return err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return err
		}
		if !v {
			break
		}
		key := columnText(stmt, 0)
		v2, _ := seen.Get(key)
		if v2 {
			continue
		}
		seen.Insert(key, true)
		var mark string
		if SqliteNumber(stmt, 3) != 0 {
			mark = "OK"
		} else {
			mark = "FAIL"
		}
		h.Stdio.Eprintln("[gate] [" + mark + "] " + columnText(stmt, 1) + " (attempt " + columnText(stmt, 2) + ")")
	}
	return nil
}

func attachSnapshot(h *Host, db int, id string, opts AttachOptions, last *string, seen *rt.Map[string, bool]) (string, error) {
	stmt, err := prepareBound(db, "SELECT status,harness,values_json FROM threads WHERE thread_id=?1", []Param{ParamText{id}})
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
		return "", DbError{Message: "thread " + firstChars(id, 8) + " no longer exists"}
	}
	status := columnText(stmt, 0)
	if opts.Follow && !opts.JSON {
		if status != *last {
			h.Stdio.Eprintln("[attach] thread=" + firstChars(id, 8) + " status=" + status + " harness=" + columnText(stmt, 1))
			*last = status
		}
		if err := followGates(h, db, id, seen); err != nil {
			return "", err
		}
	}
	if !opts.Follow || status != "busy" {
		v2, err := snapshot(db, id, opts.JSON)
		if err != nil {
			return "", err
		}
		if err := h.Stdio.Write([]byte(v2)); err != nil {
			return "", err
		}
		if !opts.Follow && !opts.JSON {
			if err := h.Stdio.Write([]byte(messageTail(columnText(stmt, 2)))); err != nil {
				return "", err
			}
		}
	}
	return status, nil
}

func inspectThread(h *Host, db int, id string, opts AttachOptions) (byte, error) {
	var watches []*sys.Watcher
	defer func() {
		rt.Each(watches, func(watch *sys.Watcher) { studioSignalClose(h, watch) })
	}()
	if opts.Follow {
		v, err := studioSignals(h)
		if err != nil {
			return 0, err
		}
		watches = append(watches, v)
	}
	var seen rt.Map[string, bool]
	last := ""
	for {
		state, err := attachSnapshot(h, db, id, opts, &last, &seen)
		if err != nil {
			return 0, err
		}
		if !opts.Follow || state != "busy" {
			if state == "error" {
				return 1, nil
			}
			return 0, nil
		}
		v2, err := h.Signals.Wait(watches[0], new(opts.Interval*1000000))
		if err != nil {
			return 0, err
		}
		if v2 != nil {
			if !opts.JSON {
				h.Stdio.Eprintln("[attach] detached from thread " + firstChars(id, 8))
			}
			return 0, nil
		}
	}
}

func attachCLI(h *Host, args []string, studio bool) (byte, error) {
	opts, err := parseAttach(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmode attach: " + failure.Message)
		return 2, nil
	}
	if opts.Help {
		if err := h.Stdio.Write([]byte("Usage: deepmode attach [thread-id|prefix] [--follow|-f] [--repo DIR] [--json] [--prompt TEXT | -- <follow-up>]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var repo string
	if rt.Trim(opts.Repo) == "" {
		v, err := realPath(h, ".")
		if err != nil {
			return 0, err
		}
		repo = v
	} else {
		repo = rt.Trim(opts.Repo)
	}
	cfg := studioConfig(h, repo)
	v, err := func() (byte, error) {
		id, err := attachTarget(h, cfg, opts, repo)
		if err != nil {
			return 0, err
		}
		if !(opts.Prompt == "") {
			forward := []string{"--thread", id, "--harness", opts.Harness}
			if !(opts.Model == "") {
				forward = append(forward, "--model")
				forward = append(forward, opts.Model)
			}
			if !(opts.Repo == "") {
				forward = append(forward, "--repo")
				forward = append(forward, opts.Repo)
			}
			var v string
			if opts.Route {
				v = "--route"
			} else {
				v = "--no-route"
			}
			forward = append(forward, v)
			if opts.Gates {
				forward = append(forward, "--force-gates")
			}
			if opts.JSON {
				forward = append(forward, "--json")
			}
			forward = append(forward, "--")
			forward = append(forward, opts.Prompt)
			v2, err := runCLI(h, forward, studio)
			if err != nil {
				return 0, err
			}
			return v2, nil
		}
		db, err := openDB(cfg.DBPath, true)
		if err != nil {
			return 0, err
		}
		defer func() {
			SqliteClose(db)
		}()
		{
			h := h.Clone()
			h.Signals = sys.LiveSignals()
			v3, err := inspectThread(h, db, id, opts)
			if err != nil {
				return 0, err
			}
			return v3, nil
		}
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("deepmode attach: " + failure.Message)
			v = 1
		case sys.IoError:
			return 0, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		}
	}
	return v, nil
}
