package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func transferFlags(action string, args []string) (rt.Map[string, string], error) {
	var allowed []string
	switch action {
	case "recommend":
		allowed = []string{"project", "lane"}
	case "intake":
		allowed = []string{"project", "failure-store", "candidate", "lesson", "lane", "task"}
	case "export":
		allowed = []string{"project", "failure-store", "candidate", "bundle", "output"}
	case "import":
		allowed = []string{"project", "failure-store", "candidate", "bundle", "source-project", "source-store"}
	default:
		return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
	}
	var optional []string
	if action == "recommend" {
		optional = []string{"project"}
	} else {
		optional = []string{}
	}
	v, err := impactStoreFlags(action, args, allowed, optional)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	return v, nil
}

func impactStoreFlags(action string, args []string, allowed, optional []string) (rt.Map[string, string], error) {
	var values rt.Map[string, string]
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--authorize" && action != "recommend" || arg == "--authorize-source" && action == "import" {
			values.Insert(arg, "true")
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
		}
		pair := rt.SplitN(arg[2:], "=", 2)
		if !slices.Contains(allowed, pair[0]) {
			return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
		}
		var value string
		if len(pair) == 2 {
			value = pair[1]
		} else {
			if i == len(args) || strings.HasPrefix(args[i], "--") {
				return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
			}
			i++
			value = args[i-1]
		}
		values.Insert(pair[0], value)
	}
	for _, key := range allowed {
		if slices.Contains(optional, key) && !values.Has(key) {
			continue
		}
		v, _ := values.Get(key)
		if v == "" {
			return rt.Map[string, string]{}, UsageError{Message: "ValueError"}
		}
	}
	return values, nil
}

func transferConfig(root string, store, action string, args []string) (TransferConfig, error) {
	values, err := transferFlags(action, args)
	if err != nil {
		return TransferConfig{}, err
	}
	if action != "recommend" && !values.Has("--authorize") {
		return TransferConfig{}, UsageError{Message: "PermissionError"}
	}
	if action == "import" && !values.Has("--authorize-source") {
		return TransferConfig{}, UsageError{Message: "PermissionError"}
	}
	lane, ok := values.Get("lane")
	if !ok {
		lane = "general"
	}
	if !transferLane(lane) || store == "" {
		return TransferConfig{}, UsageError{Message: "ValueError"}
	}
	v2 := nativeJoin(root, store)
	v, ok2 := values.Get("project")
	if !ok2 {
		v = "."
	}
	v4 := nativeJoin(root, v)
	v3, _ := values.Get("lesson")
	v5, _ := values.Get("task")
	v6, ok5 := values.Get("failure-store")
	if !ok5 {
		v6 = "."
	}
	v8 := nativeJoin(root, v6)
	v7, ok6 := values.Get("candidate")
	if !ok6 {
		v7 = "."
	}
	v10 := nativeJoin(root, v7)
	v9, ok7 := values.Get("bundle")
	if !ok7 {
		v9 = "."
	}
	v12 := nativeJoin(root, v9)
	v11, ok8 := values.Get("output")
	if !ok8 {
		v11 = "."
	}
	v14 := nativeJoin(root, v11)
	v13, ok9 := values.Get("source-store")
	if !ok9 {
		v13 = "."
	}
	v16 := nativeJoin(root, v13)
	v15, ok10 := values.Get("source-project")
	if !ok10 {
		v15 = "."
	}
	return TransferConfig{
		Action:        action,
		Store:         v2,
		Project:       v4,
		Lane:          lane,
		Lesson:        v3,
		Task:          v5,
		Failures:      v8,
		Candidate:     v10,
		Bundle:        v12,
		Output:        v14,
		SourceStore:   v16,
		SourceProject: nativeJoin(root, v15),
	}, nil
}

func transferExecute(h *Host, cfg TransferConfig) (jsonx.Value, error) {
	if cfg.Action == "recommend" {
		v, err := transferRecommend(h, cfg.Store, cfg.Project, cfg.Lane)
		if err != nil {
			return jsonx.Value{}, err
		}
		return outcomeModelList(v), nil
	}
	v2, err := func() (jsonx.Value, error) {
		v, err := transferRecord(h, cfg)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}()
	if err != nil {
		if failure, ok := err.(DbError); ok {
			return jsonx.Value{}, UsageError{Message: impactFailureError(failure.Message)}
		}
		if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.Exists {
			return jsonx.Value{}, UsageError{Message: "FileExistsError"}
		}
		if _, ok := err.(sys.IoError); ok {
			return jsonx.Value{}, UsageError{Message: "OSError"}
		}
		return jsonx.Value{}, err
	}
	return v2, nil
}

func transferCLI(h *Host, root string, args, cmd []string) (int32, string, string, []string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		usage := "impact transfer --store FILE recommend --lane LANE [--project DIR]\n"
		usage += "impact transfer --store FILE intake --authorize --project DIR --failure-store DB --candidate FILE --lesson NAME --lane LANE --task ID\n"
		usage += "impact transfer --store FILE export --authorize --project DIR --failure-store DB --candidate FILE --bundle FILE --output FILE\n"
		usage += "impact transfer --store FILE import --authorize --project DIR --failure-store DB --candidate FILE --bundle FILE --authorize-source --source-project DIR --source-store DB\n"
		return 0, usage, "", slices.Clone(cmd)
	}
	store, i := impactFailureOption(args, 1, "--store")
	if i >= len(args) || store == nil {
		return 2, "", "require --store FILE and an action\n", slices.Clone(cmd)
	}
	action := args[i]
	result, err := func() (jsonx.Value, error) {
		cfg, err := transferConfig(root, rt.Or(store, ""), action, slices.Clone(args[(i+1):len(args)]))
		if err != nil {
			return jsonx.Value{}, err
		}
		v, err := transferExecute(h, cfg)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		errValue := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}, rt.Tuple2[string, jsonx.Value]{A: "operation", B: cockpitStr(action)}})
		return 2, "", impactCanonical(errValue, false, false) + "\n", slices.Clone(cmd)
	}
	return 0, impactCanonical(result, false, false) + "\n", "", slices.Clone(cmd)
}
