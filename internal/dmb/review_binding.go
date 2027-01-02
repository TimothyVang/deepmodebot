package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvEvidence(h *Host, root, output string, result jsonx.Value) error {
	errorValue := UsageError{Message: "evidence output must remain under .scratch"}
	scratch, err := realPath(h, nativeJoin(root, ".scratch"))
	if err != nil {
		return errorValue
	}
	path, err := realPath(h, nativeJoin(root, output))
	if err != nil {
		return errorValue
	}
	ok := sameWorkspace(path, scratch)
	if !ok {
		v, _ := inside(h, path, scratch)
		ok = !v
	}
	ok2 := ok
	if !ok2 {
		v2, err := realPath(h, root)
		if err != nil {
			return errorValue
		}
		ok2 = sameWorkspace(scratch, v2)
	}
	ok3 := ok2
	if !ok3 {
		v3, _ := inside(h, scratch, root)
		ok3 = !v3
	}
	if ok3 {
		return errorValue
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return UsageError{Message: "missing output directory"}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	fd, err := h.Fs.Open(path, sys.OpenCreateNew)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte(prettyJSON(orderedJSON(result))+"\n")); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func rvBindingContext(items []jsonx.Value, base, head rt.Map[string, jsonx.Value]) (jsonx.Value, error) {
	var context rt.Map[string, jsonx.Value]
	for _, item := range items {
		v, err := rvText(item, "context path")
		if err != nil {
			return jsonx.Value{}, err
		}
		path, err := rvPortable(v)
		if err != nil {
			return jsonx.Value{}, err
		}
		if !base.Has(path) && !head.Has(path) {
			return jsonx.Value{}, UsageError{Message: "context input absent from both pinned trees: " + path}
		}
		if context.Has(path) {
			return jsonx.Value{}, UsageError{Message: "context must be a unique list of repository paths"}
		}
		v2, _ := base.Get(path)
		v4 := rt.Tuple2[string, jsonx.Value]{A: "base", B: v2}
		v3, _ := head.Get(path)
		pair := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, rt.Tuple2[string, jsonx.Value]{A: "head", B: v3}})
		context.Insert(path, pair)
	}
	return rulesObj(context), nil
}

func rvDeclared(spec jsonx.Value, base, head rt.Map[string, jsonx.Value]) (rt.Map[string, jsonx.Value], error) {
	var declared rt.Map[string, jsonx.Value]
	if spec.IsNull() {
		return declared, nil
	}
	if !spec.IsObject() {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "file_dependencies must map paths to dependency lists"}
	}
	for _, path := range ompKeys(spec) {
		if _, err := rvPortable(path); err != nil {
			return rt.Map[string, jsonx.Value]{}, err
		}
		if !base.Has(path) && !head.Has(path) {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "reviewed file absent from pinned trees: " + path}
		}
		var bindings rt.Map[string, jsonx.Value]
		v, _ := spec.Get(path)
		v2, err := rvArray(v, "file dependencies")
		if err != nil {
			return rt.Map[string, jsonx.Value]{}, err
		}
		for _, item := range v2 {
			v3, err := rvText(item, "dependency path")
			if err != nil {
				return rt.Map[string, jsonx.Value]{}, err
			}
			dep, err := rvPortable(v3)
			if err != nil {
				return rt.Map[string, jsonx.Value]{}, err
			}
			if !base.Has(dep) && !head.Has(dep) {
				return rt.Map[string, jsonx.Value]{}, UsageError{Message: "declared dependency absent from pinned trees: " + dep}
			}
			if bindings.Has(dep) {
				return rt.Map[string, jsonx.Value]{}, UsageError{Message: "file dependency paths must be unique lists"}
			}
			value, _ := head.Get(dep)
			bindings.Insert(dep, value)
		}
		declared.Insert(path, rulesObj(bindings))
	}
	return declared, nil
}

func rvBindingFiles(spec jsonx.Value, base, head rt.Map[string, jsonx.Value]) (jsonx.Value, []string, error) {
	declared, err := rvDeclared(spec, base, head)
	if err != nil {
		return jsonx.Value{}, nil, err
	}
	paths := slices.Clone(base.Keys())
	for _, path := range slices.Clone(head.Keys()) {
		if !base.Has(path) {
			paths = append(paths, path)
		}
	}
	rt.Sort(paths)
	var files rt.Map[string, jsonx.Value]
	var changed []string
	for _, path2 := range paths {
		before, _ := base.Get(path2)
		after, _ := head.Get(path2)
		if !rt.Equal(before, after) {
			changed = append(changed, path2)
		}
		v, _ := before.Get("blob")
		v3 := rt.Tuple2[string, jsonx.Value]{A: "base_blob", B: v}
		v2, _ := after.Get("blob")
		v5 := rt.Tuple2[string, jsonx.Value]{A: "head_blob", B: v2}
		v4, _ := before.Get("mode")
		v7 := rt.Tuple2[string, jsonx.Value]{A: "base_mode", B: v4}
		v6, _ := after.Get("mode")
		v9 := rt.Tuple2[string, jsonx.Value]{A: "head_mode", B: v6}
		v8, _ := declared.Get(path2)
		files.Insert(path2, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v5, v7, v9, rt.Tuple2[string, jsonx.Value]{A: "dependencies", B: v8}}))
	}
	return rulesObj(files), changed, nil
}

func rvBindOptions(args []string) (rt.Map[string, string], []jsonx.Value, error) {
	var flags rt.Map[string, string]
	var context []jsonx.Value
	i := 0
	for i+1 < len(args) {
		flag := args[i]
		if flag == "--context" {
			context = append(context, cockpitStr(args[i+1]))
		} else if ciIn([]string{"--repo", "--base", "--head", "--dependencies", "--file-dependencies", "--out"}, flag) {
			if flags.Has(flag) {
				return rt.Map[string, string]{}, nil, UsageError{Message: "repeated argument: " + flag}
			}
			flags.Insert(flag, args[i+1])
		} else {
			return rt.Map[string, string]{}, nil, UsageError{Message: "unexpected argument: " + flag}
		}
		i += 2
	}
	if i != len(args) {
		return rt.Map[string, string]{}, nil, UsageError{Message: "expected a value after each option"}
	}
	for _, key := range []string{"--repo", "--base", "--head", "--dependencies"} {
		if !flags.Has(key) {
			return rt.Map[string, string]{}, nil, UsageError{Message: key + " is required"}
		}
	}
	return flags, context, nil
}

func rvBindChange(h *Host, root string, args []string) (jsonx.Value, error) {
	flags, items, err := rvBindOptions(args)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := flags.Get("--repo")
	repo := nativeJoin(root, v)
	base, _ := flags.Get("--base")
	head, _ := flags.Get("--head")
	v2, _ := flags.Get("--dependencies")
	deps, err := rvLoad(h, nativeJoin(root, v2))
	if err != nil {
		return jsonx.Value{}, err
	}
	errorValue := UsageError{Message: "dependencies must map names to exact nonempty version or digest bindings"}
	if !deps.IsObject() {
		return jsonx.Value{}, errorValue
	}
	for _, key := range ompKeys(deps) {
		if key == "" || rt.Or(hookString(deps, key), "") == "" {
			return jsonx.Value{}, errorValue
		}
	}
	var spec jsonx.Value = jsonx.Value{}
	v3, v4 := flags.Get("--file-dependencies")
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		v5, err := rvLoad(h, nativeJoin(root, result.Value))
		if err != nil {
			return jsonx.Value{}, err
		}
		spec = v5
	}
	before, err := rvBindingTree(h, repo, base)
	if err != nil {
		return jsonx.Value{}, err
	}
	after, err := rvBindingTree(h, repo, head)
	if err != nil {
		return jsonx.Value{}, err
	}
	context, err := rvBindingContext(items, before, after)
	if err != nil {
		return jsonx.Value{}, err
	}
	files, changed, err := rvBindingFiles(spec, before, after)
	if err != nil {
		return jsonx.Value{}, err
	}
	sha, err := rvPatchSha(h, repo, base, head)
	if err != nil {
		return jsonx.Value{}, err
	}
	result2 := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(base)}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(head)}, rt.Tuple2[string, jsonx.Value]{A: "patch_sha256", B: cockpitStr(sha)}, rt.Tuple2[string, jsonx.Value]{A: "changed_paths", B: modelList(changed)}, rt.Tuple2[string, jsonx.Value]{A: "context", B: context}, rt.Tuple2[string, jsonx.Value]{A: "dependencies", B: deps}, rt.Tuple2[string, jsonx.Value]{A: "files", B: files}})
	v6, v7 := flags.Get("--out")
	if result3 := rt.TryOK(v6, v7, rt.NotFound{}); result3.Err == nil {
		if err := rvEvidence(h, root, result3.Value, result2); err != nil {
			return jsonx.Value{}, err
		}
	}
	return result2, nil
}
