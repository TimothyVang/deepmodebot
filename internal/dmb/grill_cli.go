package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillDigest(h *Host, root string) (string, error) {
	v, err := proofRoot(h, root)
	if err != nil {
		return "", err
	}
	return proofTreeDigest(h, v), nil
}

type GrillArgs struct {
	Cmd      string
	Flags    rt.Map[string, string]
	Files    *[]string
	Commands []string
}

func grillRequired(opts GrillArgs, cmd string) error {
	f := opts.Flags
	if cmd == "answer" {
		for _, key := range []string{"--dir", "--id", "--status", "--answer"} {
			if !f.Has(key) {
				return DbError{Message: "answer requires --dir, --id, --status, --answer"}
			}
		}
	} else if cmd == "verdict" {
		if !f.Has("--dir") {
			return DbError{Message: "verdict requires --dir"}
		}
	} else {
		if cmd == "init" && (!f.Has("--root") || !f.Has("--slug")) {
			return DbError{Message: "init requires --root and --slug"}
		}
		if !f.Has("--root") {
			return DbError{Message: cmd + " requires --root"}
		}
	}
	return nil
}

func grillParse(cmd string, args []string) (GrillArgs, error) {
	var allowed []string
	switch cmd {
	case "check-diff":
		allowed = []string{"--root", "--base", "--staged", "--files"}
	case "init":
		allowed = []string{"--root", "--slug", "--phase", "--prompt", "--base", "--staged", "--files", "--force", "--refresh"}
	case "answer":
		allowed = []string{"--dir", "--id", "--status", "--answer", "--receipt"}
	case "verdict":
		allowed = []string{"--dir", "--strict", "--allow-stale"}
	case "sieve":
		allowed = []string{"--root", "--file", "--stdin"}
	case "bundle":
		allowed = []string{"--root", "--slug", "--role", "--mode", "--base", "--head", "--files", "--spec-file", "--check-cmd", "--claims-stdin", "--claims-file", "--confession", "--spec-rubric"}
	default:
		return GrillArgs{}, DbError{Message: "self-grill: unknown subcommand " + simDebug(cmd)}
	}
	opts := GrillArgs{Cmd: cmd, Flags: rt.Map[string, string]{}}
	var files []string
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag != "--json" && !slices.Contains(allowed, flag) {
			return GrillArgs{}, DbError{Message: cmd + ": unknown arg " + simDebug(flag)}
		}
		switch flag {
		case "--json", "--stdin", "--claims-stdin", "--staged", "--refresh", "--force", "--strict", "--allow-stale":
			opts.Flags.Insert(flag, "1")
		case "--files":
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				files = append(files, args[i])
				i++
			}
		default:
			val, ok := rt.At(args, i)
			if !ok {
				return GrillArgs{}, DbError{Message: "missing value for " + flag}
			}
			if flag == "--base" {
				if err := grillValidateBase(val); err != nil {
					return GrillArgs{}, err
				}
			}
			if flag == "--check-cmd" {
				opts.Commands = append(opts.Commands, val)
			} else {
				opts.Flags.Insert(flag, val)
			}
			i++
		}
	}
	if len(files) > 0 {
		opts.Files = new(files)
	}
	if err := grillRequired(opts, cmd); err != nil {
		return GrillArgs{}, err
	}
	return opts, nil
}

func grillInput(h *Host, f rt.Map[string, string], bundle bool) (string, error) {
	var v string
	if bundle {
		v = "--claims-stdin"
	} else {
		v = "--stdin"
	}
	if f.Has(v) {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return "", DbError{Message: "failed to read stdin"}
		}
		v2, err := rt.Text(bytesValue)
		if err != nil {
			return "", DbError{Message: "failed to read stdin: stream did not contain valid UTF-8"}
		}
		return v2, nil
	}
	var v3 string
	if bundle {
		v3 = "--claims-file"
	} else {
		v3 = "--file"
	}
	file, ok := f.Get(v3)
	if !ok {
		if bundle {
			return "", nil
		}
		return "[]", nil
	}
	v4, err := devRead(h, file)
	if err != nil {
		failure := err.(DbError)
		if bundle {
			return "", DbError{Message: "failed to read claims file: " + rt.Replace(failure.Message, file+": ", "")}
		}
		return "", DbError{Message: "failed to read " + failure.Message}
	}
	return v4, nil
}

func grillLatest(h *Host, root string, summary jsonx.Value) {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("status", cockpitStr("PASS"))
	for _, key := range []string{"slug", "head_sha"} {
		v, _ := summary.Get(key)
		fields.Insert(key, v)
	}
	v, _ := summary.Get("live_tree_digest")
	fields.Insert("tree_digest", v)
	path := nativeJoin(root, ".scratch/self-grill/latest-pass.json")
	_ = boardAtomic(h, root, path, prettyJSON(jsonx.Encode(fields))+"\n")
}

func grillCandidates(raw string) ([]jsonx.Value, error) {
	val, err := jsonx.Parse(raw)
	if err != nil {
		val = jsonx.Value{}
	}
	var rows []jsonx.Value
	if val.IsList() {
		items := val.Items()

		for i := range len(items) {
			rows = append(rows, items[i])
		}
	} else if val.IsObject() {
		rows = rulesRows(val, "candidates")
	} else {
		return nil, DbError{Message: "expected JSON array or {\"candidates\": [...]}"}
	}
	return rows, nil
}

func grillExecute(h *Host, o GrillArgs) (jsonx.Value, error) {
	f := o.Flags
	root, _ := f.Get("--root")
	dir, _ := f.Get("--dir")
	v, v2 := f.Get("--base")
	base := rt.TryOK(v, v2, rt.NotFound{}).Option()
	switch o.Cmd {
	case "check-diff":
		v3, err := grillReport(h, root, base, f.Has("--staged"), o.Files)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	case "init":
		v3, _ := f.Get("--slug")
		v4, ok4 := f.Get("--phase")
		if !ok4 {
			v4 = "checks"
		}
		v6 := f.Has("--staged")
		v7 := f.Has("--force")
		v8 := f.Has("--refresh")
		v5, _ := f.Get("--prompt")
		v9, err := grillInit(h, root, v3, v4, base, v6, o.Files, v7, v8, v5)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v9, nil
	case "answer":
		v10, _ := f.Get("--id")
		v11, _ := f.Get("--status")
		v12, _ := f.Get("--answer")
		v13, _ := f.Get("--receipt")
		v14, err := grillAnswer(h, dir, v10, v11, rt.Tuple2[string, string]{A: v12, B: v13})
		if err != nil {
			return jsonx.Value{}, err
		}
		return v14, nil
	case "verdict":
		project, _, data, err := grillLoad(h, dir)
		if err != nil {
			return jsonx.Value{}, err
		}
		summary, err := grillVerdict(h, data, new(project), f.Has("--allow-stale"))
		if err != nil {
			return jsonx.Value{}, err
		}
		if boardDisplay(summary, "verdict", "") == "PASS" {
			grillLatest(h, project, summary)
		}
		return summary, nil
	case "sieve":
		raw, err := grillInput(h, f, false)
		if err != nil {
			return jsonx.Value{}, err
		}
		rows, err := grillCandidates(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		v15, err := grillSieve(h, root, rows)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v15, nil
	default:
		claims, err := grillInput(h, f, true)
		if err != nil {
			return jsonx.Value{}, err
		}
		mode := grillMode(f)
		if mode == "blind" {
			file, ok6 := f.Get("--spec-file")
			if !ok6 {
				return jsonx.Value{}, DbError{Message: "blind bundle needs --spec-file <frozen spec/acceptance bar>"}
			}
			v16, _ := f.Get("--confession")
			if !(v16 == "") || o.Files != nil {
				return jsonx.Value{}, DbError{Message: "blind bundle refuses --confession and --files: it holds only the spec, the BASE..HEAD diff and the commands"}
			}
			bytesValue, err := devBytes(h, file)
			if err != nil {
				failure := err.(DbError)
				return jsonx.Value{}, DbError{Message: "failed to read spec file: " + rt.Replace(failure.Message, file+": ", "")}
			}
			v17, ok8 := f.Get("--slug")
			if !ok8 {
				v17 = "blind"
			}
			v18, ok9 := f.Get("--head")
			if !ok9 {
				v18 = "HEAD"
			}
			v19, err := grillBlind(h, root, bytesValue, o.Commands, claims, v17, base, v18)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v19, nil
		}
		v20, err := grillBundle(h, root, o, claims)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v20, nil
	}
}

func grillMode(f rt.Map[string, string]) string {
	role, ok3 := f.Get("--role")
	if !ok3 {
		role = "prosecutor"
	}
	mode, ok5 := f.Get("--mode")
	if !ok5 {
		if role == "judge" || role == "verifier" {
			mode = "blind"
		} else {
			mode = "full"
		}
	}
	return mode
}

func jsonField(v jsonx.Value, key string) string {
	v2, _ := v.Get(key)
	return jsonx.Encode(v2)
}

func grillCLIText(cmd string, v jsonx.Value) string {
	size := boardDisplay(v, "measured_size", "none")
	questions := rulesRows(v, "questions")
	switch cmd {
	case "check-diff":
		var text strings.Builder
		text.WriteString("size=" + size + " files=" + jsonField(v, "file_count") + " lines=+" + jsonField(v, "lines_added") + "/-" + jsonField(v, "lines_deleted") + " sensitive=" + strconv.Itoa(len(visualStrings(v, "sensitive_paths"))) + " cross_family=" + jsonField(v, "recommend_cross_family_skeptic"))
		for _, q := range questions {
			text.WriteString("\n- [" + boardDisplay(q, "severity", "") + "] " + boardDisplay(q, "id", "") + ": " + boardDisplay(q, "prompt", ""))
		}
		return text.String()
	case "init":
		return "initialized " + boardDisplay(v, "dir", "") + " (" + strconv.Itoa(len(questions)) + " questions, size=" + size + ")"
	case "answer":
		return "recorded " + boardDisplay(v, "id", "") + " -> " + boardDisplay(v, "status", "")
	case "verdict":
		return "self-grill: " + boardDisplay(v, "verdict", "") + " (phase=" + boardDisplay(v, "phase", "") + ", open_critical=" + strconv.Itoa(len(rulesRows(v, "open_critical"))) + ", failed=" + strconv.Itoa(len(rulesRows(v, "failed"))) + ", blocked=" + strconv.Itoa(len(rulesRows(v, "blocked"))) + ", stale_tree=" + jsonField(v, "stale_tree") + ")"
	case "sieve":
		return "sieve: kept=" + jsonField(v, "kept_count") + "/" + jsonField(v, "input_count") + " dropped=" + jsonField(v, "dropped_count")
	default:
		return boardDisplay(v, "bundle_path", "") + "\n" + boardDisplay(v, "verifier_prompt", boardDisplay(v, "prosecutor_prompt", ""))
	}
}

func grillCLI(h *Host, args []string) (byte, error) {
	help := "self-grill <check-diff|init|answer|sieve|verdict|bundle>"
	cmd, ok := rt.At(args, 0)
	if !ok {
		h.Stdio.Eprintln("usage: " + help + " ...")
		return 2, nil
	}
	if cmd == "-h" || cmd == "--help" || cmd == "help" {
		if err := h.Stdio.Write([]byte(help + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts, err := grillParse(cmd, slices.Clone(args[1:len(args)]))
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	result, err := grillExecute(h, opts)
	if err != nil {
		failure := err.(DbError)
		if strings.HasPrefix(failure.Message, "blind bundle needs --spec-file") || strings.HasPrefix(failure.Message, "blind bundle refuses --confession") {
			h.Stdio.Eprintln(failure.Message)
		} else {
			h.Stdio.Eprintln(cmd + ": " + failure.Message)
		}
		return 2, nil
	}
	var out string
	if opts.Flags.Has("--json") {
		out = prettyJSON(orderedJSON(result))
	} else {
		out = grillCLIText(cmd, result)
	}
	if err := h.Stdio.Write([]byte(out + "\n")); err != nil {
		return 0, err
	}
	if opts.Flags.Has("--strict") && boardDisplay(result, "verdict", "") != "PASS" {
		return 2, nil
	}
	return 0, nil
}
