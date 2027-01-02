package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var rvBindingFields []string = []string{"schema", "base", "head", "patch_sha256", "changed_paths", "context", "dependencies", "files"}

func rvHexID(value jsonx.Value, widths []int32) bool {
	found := value.AsString()
	if found == nil {
		return false
	}
	if !slices.Contains(widths, int32(len(*found))) {
		return false
	}
	for _, b := range []byte(*found) {
		if !(b >= 48 && b <= 57) && !(b >= 97 && b <= 102) {
			return false
		}
	}
	return true
}

func rvPortable(path string) (string, error) {
	invalid := UsageError{Message: "paths must be portable, canonical repository-relative files"}
	for _, b := range []byte(path) {
		if b < 32 || b == 92 || b == 58 || b == 60 || b == 62 || b == 34 || b == 124 || b == 63 || b == 42 {
			return "", invalid
		}
	}
	for _, part := range rt.Split(path, "/") {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || rt.AsciiLower(part) == ".git" || rvReserved(rt.Split(part, ".")[0]) {
			return "", invalid
		}
	}
	return path, nil
}

func rvValidBinding(binding jsonx.Value) bool {
	v, _ := binding.Get("schema")
	if !rt.Equal(v.AsInt(), new(1)) {
		return false
	}
	for _, key := range []string{"base", "head"} {
		v2, _ := binding.Get(key)
		if !rvHexID(v2, []int32{40, 64}) {
			return false
		}
	}
	v2, _ := binding.Get("patch_sha256")
	if !rvHexID(v2, []int32{64}) {
		return false
	}
	v3, _ := binding.Get("changed_paths")
	if !v3.IsList() {
		return false
	}
	items := v3.Items()
	for i := range len(items) {
		if items[i].AsString() == nil {
			return false
		}
	}
	for _, key2 := range []string{"context", "dependencies", "files"} {
		v4, _ := binding.Get(key2)
		if !v4.IsObject() {
			return false
		}
	}
	return true
}

func rvStaleFields(previous, current jsonx.Value) ([]string, error) {
	if !previous.IsObject() || !current.IsObject() {
		return nil, UsageError{Message: "incremental bindings must be objects"}
	}
	schema := len(ompKeys(previous)) != len(rvBindingFields) || len(ompKeys(current)) != len(rvBindingFields)
	var stale []string
	for _, key := range rvBindingFields {
		v, v2 := previous.Get(key)
		ok := rt.TryOK(v, v2, rt.NotFound{}).Err != nil
		if !ok {
			v3, v4 := current.Get(key)
			ok = rt.TryOK(v3, v4, rt.NotFound{}).Err != nil
		}
		if ok {
			schema = true
			stale = append(stale, key)
		} else {
			v5, _ := previous.Get(key)
			v6, _ := current.Get(key)
			if !evalJSONEqual(v5, v6) {
				stale = append(stale, key)
			}
		}
	}
	if !rvValidBinding(previous) || !rvValidBinding(current) {
		stale = append(stale, "invalid_binding")
	}
	if schema {
		stale = append(stale, "binding_schema")
	}
	return stale, nil
}

func rvUnchangedFile(previous, current jsonx.Value, path string) bool {
	v, _ := previous.Get("files")
	old, _ := v.Get(path)
	v2, _ := current.Get("files")
	newValue, _ := v2.Get(path)
	blob, _ := old.Get("head_blob")
	mode := boardDisplay(old, "head_mode", "")
	deps, _ := old.Get("dependencies")
	ok8 := rvHexID(blob, []int32{40, 64})
	if ok8 {
		v3, _ := newValue.Get("head_blob")
		ok8 = rt.Equal(blob, v3)
	}
	ok10 := ok8 && ciIn([]string{"100644", "100755"}, mode) && mode == boardDisplay(newValue, "head_mode", "") && deps.IsObject()
	if ok10 {
		v4, _ := newValue.Get("dependencies")
		ok10 = evalJSONEqual(deps, v4)
	}
	return ok10
}

func rvChangedPaths(binding jsonx.Value) (rt.Map[string, bool], error) {
	var paths rt.Map[string, bool]
	v, err := rvOptional(binding, "changed_paths")
	if err != nil {
		return rt.Map[string, bool]{}, err
	}
	for _, item := range v {
		v2, err := rvText(item, "changed path")
		if err != nil {
			return rt.Map[string, bool]{}, err
		}
		v3, err := rvPortable(v2)
		if err != nil {
			return rt.Map[string, bool]{}, err
		}
		paths.Insert(v3, true)
	}
	return paths, nil
}

func rvReviewMode(previous, current jsonx.Value, stale []string) string {
	if len(stale) == 0 {
		return "reuse"
	}
	v, _ := previous.Get("head")
	v2, _ := current.Get("base")
	if !rt.Equal(v, v2) {
		return "full"
	}
	for _, key := range []string{"schema", "context", "dependencies", "invalid_binding", "binding_schema"} {
		if slices.Contains(stale, key) {
			return "full"
		}
	}
	return "delta"
}

func rvCarried(item jsonx.Value, previous, current jsonx.Value) jsonx.Value {
	var finding rt.Map[string, jsonx.Value]
	for _, key := range []string{"id", "file", "line", "severity", "claim", "evidence"} {
		v, v2 := item.Get(key)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			finding.Insert(key, result.Value)
		}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "finding", B: rulesObj(finding)}
	v, _ := previous.Get("head")
	v4 := rt.Tuple2[string, jsonx.Value]{A: "source_head", B: v}
	v3, _ := current.Get("head")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v4, rt.Tuple2[string, jsonx.Value]{A: "target_head", B: v3}, rt.Tuple2[string, jsonx.Value]{A: "approval", B: jsonx.Bool(false)}})
}

func rvIncrementalReview(previous, current jsonx.Value, diagnostics []jsonx.Value) (jsonx.Value, error) {
	stale, err := rvStaleFields(previous, current)
	if err != nil {
		return jsonx.Value{}, err
	}
	oldPaths, err := rvChangedPaths(previous)
	if err != nil {
		return jsonx.Value{}, err
	}
	newPaths, err := rvChangedPaths(current)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, item := range diagnostics {
		file, _ := item.Get("file")
		if !item.IsObject() || !file.IsNull() && file.AsString() == nil {
			return jsonx.Value{}, UsageError{Message: "incremental diagnostics must be finding records with optional string file paths"}
		}
	}
	mode := rvReviewMode(previous, current, stale)
	var paths rt.Map[string, bool]
	if mode == "reuse" {
		paths = rt.Map[string, bool]{}
	} else {
		paths = newPaths
	}
	var carried []jsonx.Value
	if mode == "full" {
		for _, path := range slices.Clone(oldPaths.Keys()) {
			paths.Insert(path, true)
		}
	}
	if mode != "reuse" {
		for _, item2 := range diagnostics {
			found := hookString(item2, "file")
			if found == nil {
				continue
			}
			if mode == "delta" {
				if _, err := rvPortable(*found); err != nil {
					return jsonx.Value{}, err
				}
				if rvUnchangedFile(previous, current, *found) {
					carried = append(carried, rvCarried(item2, previous, current))
					continue
				}
			}
			paths.Insert(*found, true)
		}
	}
	review := slices.Clone(paths.Keys())
	rt.Sort(review)
	v2 := rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr(mode)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "stale_fields", B: modelList(stale)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "binding_sha256", B: cockpitStr(reviewScoreDigest(current))}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "carry_forward", B: tourRows(carried)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "review_paths", B: modelList(review)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "carry_votes", B: jsonx.Bool(false)}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "carry_approval", B: jsonx.Bool(false)}
	v, _ := current.Get("base")
	v10 := rt.Tuple2[string, jsonx.Value]{A: "review_base", B: v}
	v9, _ := current.Get("head")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, v7, v8, v10, rt.Tuple2[string, jsonx.Value]{A: "review_head", B: v9}}), nil
}

// Blood keeps the original number token, so range checks never round through f64.
func rvCheckIntegers(value jsonx.Value) error {
	if value.IsNumber() {
		n := value.Text()

		if !strings.Contains(n, ".") && !strings.Contains(n, "e") && !strings.Contains(n, "E") {
			signed := rt.Try(rt.ParseInt(n, int64(math.MaxInt64))).Option()
			unsigned := rt.Try(rt.ParseCount(n)).Option()
			if signed != nil || unsigned != nil {
				return nil
			}
			return UsageError{Message: "incremental evidence contains an integer outside the supported lossless range"}
		}
	} else if value.IsList() {
		items := value.Items()

		for i := range len(items) {
			if err := rvCheckIntegers(items[i]); err != nil {
				return err
			}
		}
	} else if value.IsObject() {
		values := value.Items()
		for i := range len(values) {
			if err := rvCheckIntegers(values[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func rvParseIncremental(bytesValue []byte) (jsonx.Value, error) {
	value, err := rvParse(bytesValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := rvCheckIntegers(value); err != nil {
		return jsonx.Value{}, err
	}
	return value, nil
}

func rvIncrementalLoad(h *Host, root, path string) (jsonx.Value, error) {
	bytesValue, err := wfRead(h, nativeJoin(root, path))
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := rvParseIncremental(bytesValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func rvDiagnostics(value jsonx.Value) ([]jsonx.Value, error) {
	if value.IsNull() {
		return []jsonx.Value{}, nil
	}
	v, err := rvArray(value, "incremental diagnostics")
	if err != nil {
		return nil, err
	}
	return v, nil
}

func rvIncremental(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) == 1 && args[0] == "--stdin" {
		bytesValue, err := rvStdin(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		packet, err := rvParseIncremental(bytesValue)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, _ := packet.Get("previous")
		v2, _ := packet.Get("binding")
		v3, _ := packet.Get("findings")
		v4, err := rvDiagnostics(v3)
		if err != nil {
			return jsonx.Value{}, err
		}
		v5, err := rvIncrementalReview(v, v2, v4)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v5, nil
	}
	var flags rt.Map[string, string]
	i := 0
	for i+1 < len(args) {
		flag := args[i]
		if !ciIn([]string{"--previous", "--binding", "--findings", "--out"}, flag) || flags.Has(flag) {
			return jsonx.Value{}, UsageError{Message: "unexpected or repeated argument: " + flag}
		}
		flags.Insert(flag, args[i+1])
		i += 2
	}
	if i != len(args) {
		return jsonx.Value{}, UsageError{Message: "expected a value after each option"}
	}
	v, ok := flags.Get("--previous")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "--previous FILE is required"}
	}
	previous, err := rvIncrementalLoad(h, root, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, ok2 := flags.Get("--binding")
	if !ok2 {
		return jsonx.Value{}, UsageError{Message: "--binding FILE is required"}
	}
	current, err := rvIncrementalLoad(h, root, v2)
	if err != nil {
		return jsonx.Value{}, err
	}
	var diagnostics []jsonx.Value
	v3, v4 := flags.Get("--findings")
	if result := rt.TryOK(v3, v4, rt.NotFound{}); result.Err == nil {
		v5, err := rvIncrementalLoad(h, root, result.Value)
		if err != nil {
			return jsonx.Value{}, err
		}
		v6, err := rvDiagnostics(v5)
		if err != nil {
			return jsonx.Value{}, err
		}
		diagnostics = v6
	}
	result2, err := rvIncrementalReview(previous, current, diagnostics)
	if err != nil {
		return jsonx.Value{}, err
	}
	v7, v8 := flags.Get("--out")
	if result3 := rt.TryOK(v7, v8, rt.NotFound{}); result3.Err == nil {
		if err := rvEvidence(h, root, result3.Value, result2); err != nil {
			return jsonx.Value{}, err
		}
	}
	return result2, nil
}
