package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func producerFlags(args []string) (rt.Map[string, string], error) {
	var rest []string
	var harnesses []string
	i := 0
	for i < len(args) {
		if args[i] == "--harness" {
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
			}
			harnesses = append(harnesses, args[i+1])
			i += 2
			continue
		}
		if strings.HasPrefix(args[i], "--harness=") {
			harnesses = append(harnesses, args[i][10:])
		} else {
			rest = append(rest, args[i])
		}
		i++
	}
	opts, err := impactStoreFlags("register-runner", rest, []string{"task", "project", "argv"}, []string{})
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	if !opts.Has("--authorize") {
		return rt.Map[string, string]{}, UsageError{Message: "PermissionError"}
	}
	if len(harnesses) == 0 {
		return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
	}
	opts.Insert("harnesses", jsonx.Encode(harnesses))
	return opts, nil
}

func producerExecutable(path string) error {
	if !rt.IsAbsolute(path) {
		return UsageError{Message: "ValueError"}
	}
	v, _ := rt.FileNameIn(rt.HostFlavor(), path)
	name := rt.AsciiLower(v)
	v2, ok := rt.FindLast(name, ".")
	if !ok {
		v2 = len(name)
	}
	stem := name[:v2]
	if ciIn([]string{"cmd", "powershell", "pwsh", "bash", "sh", "zsh"}, stem) || strings.HasSuffix(name, ".bat") || strings.HasSuffix(name, ".cmd") {
		return UsageError{Message: "ValueError"}
	}
	return nil
}

func producerCheck(h *Host, plan jsonx.Value, projectID string) ([]string, error) {
	project := boardDisplay(plan, "project", "")
	v, err := transferProject(h, project)
	if err != nil {
		return nil, err
	}
	if v != projectID {
		return nil, UsageError{Message: "ValueError"}
	}
	argv, err := outcomeJudgeStrings(plan, "argv")
	if err != nil {
		return nil, err
	}
	if len(argv) == 0 || len(argv) > 64 {
		return nil, UsageError{Message: "ValueError"}
	}
	for _, arg := range argv {
		if regressionLen(arg) > 4096 || strings.Contains(arg, "\x00") {
			return nil, UsageError{Message: "ValueError"}
		}
	}
	if err := producerExecutable(argv[0]); err != nil {
		return nil, err
	}
	files, _ := plan.Get("identities")
	names := ompKeys(files)
	if len(names) < 2 || !slices.Contains(names, argv[0]) {
		return nil, UsageError{Message: "ValueError"}
	}
	for _, path := range names {
		if path != argv[0] {
			v2, _ := inside(h, path, project)
			if !v2 || !slices.Contains(argv, path) {
				return nil, UsageError{Message: "ValueError"}
			}
		}
		ok2 := wsReal(h, path) != path || !fileExists(h, path)
		if !ok2 {
			v3, err := wfFileHash(h, path)
			if err != nil {
				return nil, err
			}
			ok2 = v3 != boardDisplay(files, path, "")
		}
		if ok2 {
			return nil, UsageError{Message: "ValueError"}
		}
	}
	return argv, nil
}

func producerRegister(h *Host, db int, id string, root, project string, opts rt.Map[string, string]) (jsonx.Value, error) {
	row, _, err := failureLoad(db, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := !(row.Red == "")
	if !ok {
		v, err := transferProject(h, project)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = row.Project != v
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	v2, _ := opts.Get("argv")
	data, err := transferFile(h, nativeJoin(root, v2), 1048576)
	if err != nil {
		return jsonx.Value{}, err
	}
	argv, err := jsonx.Decode[[]string](data.Encode())
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if len(argv) == 0 || len(argv) > 64 {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if err := producerExecutable(argv[0]); err != nil {
		return jsonx.Value{}, err
	}
	exe := wsReal(h, argv[0])
	if err := producerExecutable(exe); err != nil {
		return jsonx.Value{}, err
	}
	argv[0] = exe
	var files rt.Map[string, jsonx.Value]
	v3, err := wfFileHash(h, exe)
	if err != nil {
		return jsonx.Value{}, err
	}
	files.Insert(exe, cockpitStr(v3))
	v4, _ := opts.Get("harnesses")
	harnesses, err := jsonx.Decode[[]string](v4)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	for _, name := range harnesses {
		path := wsReal(h, nativeJoin(root, name))
		v5, _ := inside(h, path, project)
		if !v5 || !slices.Contains(slices.Clone(argv[1:len(argv)]), path) || !fileExists(h, path) {
			return jsonx.Value{}, UsageError{Message: "ValueError"}
		}
		v6, err := wfFileHash(h, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		files.Insert(path, cockpitStr(v6))
	}
	plan := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "project", B: cockpitStr(wsReal(h, project))}, rt.Tuple2[string, jsonx.Value]{A: "argv", B: outcomeModelList(argv)}, rt.Tuple2[string, jsonx.Value]{A: "identities", B: rulesObj(files)}})
	if _, err := producerCheck(h, plan, row.Project); err != nil {
		return jsonx.Value{}, err
	}
	text := regressionJSON(plan)
	if err := executeBound(db, "UPDATE tasks SET producer=? WHERE id=? AND red IS NULL", []Param{ParamText{text}, ParamText{id}}); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "producer_sha", B: cockpitStr(regressionHash(text))}}), nil
}
