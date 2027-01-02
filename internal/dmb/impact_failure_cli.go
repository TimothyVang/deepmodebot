package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func failureFlags(action string, args []string) (rt.Map[string, string], error) {
	if action == "register-runner" {
		v, err := producerFlags(args)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		return v, nil
	}
	var flags []string
	for _, arg := range args {
		if arg == "--live" && ciIn([]string{"confirm", "replay"}, action) {
			continue
		}
		flags = append(flags, arg)
	}
	var allowed []string
	switch action {
	case "ingest":
		allowed = []string{"project", "event"}
	case "ingest-artifact":
		allowed = []string{"project", "artifact"}
	case "confirm":
		allowed = []string{"task", "oracle", "artifact"}
	case "replay":
		allowed = []string{"task", "artifact"}
	case "link-escape":
		allowed = []string{"task", "project", "commit", "merged-ref"}
	case "export":
		allowed = []string{"task", "output"}
	default:
		return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
	}
	var optional []string
	if action == "ingest-artifact" {
		optional = []string{}
	} else {
		optional = []string{"artifact", "merged-ref"}
	}
	values, err := impactStoreFlags(action, flags, allowed, optional)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	if slices.Contains(args, "--live") {
		values.Insert("--live", "true")
	}
	if !values.Has("--authorize") {
		return rt.Map[string, string]{}, UsageError{Message: "PermissionError"}
	}
	return values, nil
}

func failureExport(h *Host, db int, id, output string) (jsonx.Value, error) {
	row, _, err := failureLoad(db, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := row.Red == ""
	if !ok {
		v, err := regressionChecked(h, row, row.Baseline)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = regressionJSON(v) != row.Red
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	// The database receipt and the standalone verifier have separate identities.
	v2, err := packageAsset(h, "native/data/regression/main.go")
	if err != nil {
		return jsonx.Value{}, err
	}
	template := rt.Replace(v2, "\r\n", "\n")
	digest := regressionHash(template)
	if digest != "17e1fc68609f7edc575947503c68b6a8a2da6ff9b9f3842f8c48180145e40034" {
		return jsonx.Value{}, UsageError{Message: "Invalid regression verifier"}
	}
	v4, err := rt.ParentPathIn(rt.HostFlavor(), output)
	if err != nil {
		v4 = "."
	}
	if err := f2pMkdir(h, v4); err != nil {
		return jsonx.Value{}, err
	}
	if err := freezeNewDir(h, output); err != nil {
		return jsonx.Value{}, UsageError{Message: "FileExistsError"}
	}
	if err := workflowWriteNew(h, nativeJoin(output, "main.go"), []byte(template)); err != nil {
		return jsonx.Value{}, err
	}
	if err := workflowWriteNew(h, nativeJoin(output, "oracle.json"), []byte(row.Oracle)); err != nil {
		return jsonx.Value{}, err
	}
	if err := workflowWriteNew(h, nativeJoin(output, "baseline.json"), []byte(row.Baseline)); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "verifier_sha", B: cockpitStr(digest)}, rt.Tuple2[string, jsonx.Value]{A: "oracle_sha", B: cockpitStr(regressionHash(row.Oracle))}, rt.Tuple2[string, jsonx.Value]{A: "usage", B: cockpitStr("go run main.go <fresh-artifact.json>")}}), nil
}

func failureLink(h *Host, db int, id, project string, opts rt.Map[string, string]) (jsonx.Value, error) {
	commit, _ := opts.Get("commit")
	branch, ok2 := opts.Get("merged-ref")
	if !ok2 {
		branch = "refs/heads/main"
	}
	if !wfPinnedCommit(commit) && !e2eHex64(commit) {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if !strings.HasPrefix(branch, "refs/heads/") && !strings.HasPrefix(branch, "refs/remotes/") || strings.Contains(branch, "..") {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	for c := range rt.Chars(branch) {
		if c >= 128 || !wordChar(c) && c != 46 && c != 47 && c != 45 {
			return jsonx.Value{}, UsageError{Message: "ValueError"}
		}
	}
	row, _, err := failureLoad(db, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := transferProject(h, project)
	if err != nil {
		return jsonx.Value{}, err
	}
	if row.Project != v || row.Red == "" {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	data, err := rvGitBounded(h, project, []string{"rev-parse", "--verify", branch + "^{commit}"}, 1024, 10)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	v2, _ := rt.Text(data)
	head := rt.Trim(v2)
	if !wfPinnedCommit(head) && !e2eHex64(head) {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if _, err := rvGitBounded(h, project, []string{"merge-base", "--is-ancestor", commit, head}, 1024, 10); err != nil {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if err := executeBound(db, "INSERT OR IGNORE INTO escapes VALUES (?,?,?,?)", []Param{ParamText{id}, ParamText{commit}, ParamText{head}, ParamText{branch}}); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "escaped_commit", B: cockpitStr(commit)}, rt.Tuple2[string, jsonx.Value]{A: "merged_head", B: cockpitStr(head)}, rt.Tuple2[string, jsonx.Value]{A: "merged_ref", B: cockpitStr(branch)}}), nil
}

func failureExecute(h *Host, root string, store, action string, opts rt.Map[string, string]) (_ jsonx.Value, err error) {
	v, ok := opts.Get("project")
	if !ok {
		v = "."
	}
	project := nativeJoin(root, v)
	var artifact string
	v2, v3 := opts.Get("artifact")
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		artifact = nativeJoin(root, result.Value)
	} else {
		artifact = ""
	}
	ingest := action == "ingest" || action == "ingest-artifact"
	if ingest {
		var out jsonx.Value
		leave, err := func() (leave bool, err error) {
			var input jsonx.Value
			if action == "ingest" {
				v4, _ := opts.Get("event")
				v5, err := transferFile(h, nativeJoin(root, v4), 1048576)
				if err != nil {
					return false, err
				}
				input = v5
			} else {
				v4, err := transferFile(h, artifact, 1048576)
				if err != nil {
					return false, err
				}
				v5, err := failureAdapt(v4)
				if err != nil {
					return false, err
				}
				input = v5
			}
			v6, err := transferProject(h, project)
			if err != nil {
				return false, err
			}
			event, err := failureEvent(h, v6, input)
			if err != nil {
				return false, err
			}
			v7, err := rt.ParentPathIn(rt.HostFlavor(), store)
			if err != nil {
				v7 = "."
			}
			if err := f2pMkdir(h, v7); err != nil {
				return false, err
			}
			db, err := openDB(store, false)
			if err != nil {
				return false, err
			}
			defer func() {
				SqliteClose(db)
			}()
			if err := execute(db, "PRAGMA foreign_keys=ON; PRAGMA busy_timeout=10000"); err != nil {
				return false, err
			}
			v8, err := failureInsert(h, db, event)
			if err != nil {
				return false, err
			}
			v9, err := regressionParse(v8)
			if err != nil {
				return false, err
			}
			out = v9
			return true, nil
		}()
		if err != nil {
			return jsonx.Value{}, err
		}
		if leave {
			return out, nil
		}
	}
	if !fileExists(h, store) {
		return jsonx.Value{}, UsageError{Message: "FileNotFoundError"}
	}
	db, err := openDB(store, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA foreign_keys=ON; PRAGMA busy_timeout=10000"); err != nil {
		return jsonx.Value{}, err
	}
	v4, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return jsonx.Value{}, err
	}
	if v4 != 1 {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	id, _ := opts.Get("task")
	if action == "export" {
		v5, _ := opts.Get("output")
		v6, err := failureExport(h, db, id, nativeJoin(root, v5))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v6, nil
	}
	if action == "link-escape" {
		v7, err := failureLink(h, db, id, project, opts)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v7, nil
	}
	if action == "replay" {
		// Invalidate old success even if the new candidate cannot be read or verified.
		if err := executeBound(db, "UPDATE tasks SET green=NULL WHERE id=? AND red IS NOT NULL", []Param{ParamText{id}}); err != nil {
			return jsonx.Value{}, err
		}
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	var v8 string
	if opts.Has("--live") {
		v8 = store
	} else {
		v8 = ""
	}
	input := FailureInput{Artifact: artifact, LiveStore: v8}
	var result2 jsonx.Value
	switch action {
	case "register-runner":
		v9, err := producerRegister(h, db, id, root, project, opts)
		if err != nil {
			return jsonx.Value{}, err
		}
		result2 = v9
	case "confirm":
		v10, _ := opts.Get("oracle")
		v11, err := failureConfirm(h, db, id, nativeJoin(root, v10), input)
		if err != nil {
			return jsonx.Value{}, err
		}
		result2 = v11
	default:
		v12, err := failureReplay(h, db, id, input)
		if err != nil {
			return jsonx.Value{}, err
		}
		result2 = v12
	}
	if err := execute(db, "COMMIT"); err != nil {
		return jsonx.Value{}, err
	}
	return result2, nil
}

func failureCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	store, i := impactFailureOption(args, 1, "--store")
	action, _ := rt.At(args, i)
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		var flags string
		switch action {
		case "ingest":
			flags = "--project DIR --event FILE"
		case "ingest-artifact":
			flags = "--project DIR --artifact FILE"
		case "register-runner":
			flags = "--task ID --project DIR --argv FILE --harness FILE [--harness FILE ...]"
		case "confirm":
			flags = "--task ID --oracle FILE [--artifact FILE | --live]"
		case "replay":
			flags = "--task ID [--artifact FILE | --live]"
		case "link-escape":
			flags = "--task ID --project DIR --commit SHA [--merged-ref REF]"
		default:
			flags = "--task ID --output DIR"
		}
		return 0, "impact failures --store DB " + action + " --authorize " + flags + "\n", "", slices.Clone(cmd)
	}
	result, err := func() (jsonx.Value, error) {
		if store == nil {
			return jsonx.Value{}, UsageError{Message: "ValueError"}
		}
		file := *store
		opts, err := failureFlags(action, slices.Clone(args[(i+1):len(args)]))
		if err != nil {
			return jsonx.Value{}, err
		}
		v, err := failureExecute(h, root, nativeJoin(root, file), action, opts)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			return 2, "", `{"error":"` + impactFailureError(failure.Message) + `","operation":"` + action + "\"}\n", slices.Clone(cmd)
		case UsageError:
			var kind string
			if ciIn([]string{"ValueError", "PermissionError", "FileExistsError", "FileNotFoundError", "JSONDecodeError", "UnicodeDecodeError"}, failure.Message) {
				kind = failure.Message
			} else {
				kind = "OSError"
			}
			return 2, "", `{"error":"` + kind + `","operation":"` + action + "\"}\n", slices.Clone(cmd)
		default:
			panic("unreachable")
		}
	}
	var code int32
	v2, _ := result.Get("passed")
	if rt.Equal(v2.AsBool(), new(false)) {
		code = 1
	} else {
		code = 0
	}
	return code, regressionJSON(result) + "\n", "", slices.Clone(cmd)
}
