package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func e2eHex64(text string) bool {
	if len(text) != 64 {
		return false
	}
	for i := range len(text) {
		c := text[i]
		if !(c >= 48 && c <= 57) && !(c >= 97 && c <= 102) {
			return false
		}
	}
	return true
}

func e2ePath(h *Host, dir, relative string) (string, error) {
	if relative == "" || strings.Contains(relative, "\\") || strings.Contains(relative, ":") {
		return "", DbError{Message: "artifact path must be a literal relative POSIX path"}
	}
	parts := rt.Split(relative, "/")
	for _, part := range parts {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "", DbError{Message: "unsafe artifact path"}
		}
		for c := range rt.Chars(part) {
			if c < 32 || c == 60 || c == 62 || c == 34 || c == 124 || c == 63 || c == 42 || c == 35 || c == 37 {
				return "", DbError{Message: "unsafe artifact path"}
			}
		}
		end, ok := rt.Find(part, ".")
		if !ok {
			end = len(part)
		}
		if e2eReserved(part[:end]) {
			return "", DbError{Message: "reserved artifact path"}
		}
	}
	root, err := boardReal(h, dir)
	if err != nil {
		return "", err
	}
	path := root
	for _, part2 := range parts {
		path = nativeJoin(path, part2)
		if cqSymlink(h, path) {
			return "", DbError{Message: "linked artifact paths are forbidden"}
		}
	}
	resolved, err := boardReal(h, path)
	if err != nil {
		return "", DbError{Message: "artifact is missing or escapes bundle"}
	}
	v, _ := inside(h, resolved, root)
	if !v || !fileExists(h, resolved) {
		return "", DbError{Message: "artifact is missing or escapes bundle"}
	}
	return resolved, nil
}

func e2eBytes(h *Host, path string) ([]byte, error) {
	raw, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: gateMapError(failure.Kind)}
	}
	return raw, nil
}

func e2eDescriptor(h *Host, dir, relative string) (jsonx.Value, error) {
	v, err := e2ePath(h, dir, relative)
	if err != nil {
		return jsonx.Value{}, err
	}
	data, err := e2eBytes(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	hash := hex.EncodeToString(rt.SHA256(data))
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("path", cockpitStr(relative))
	fields.Insert("sha256", cockpitStr(hash))
	return rulesObj(fields), nil
}

func e2eWriteNew(h *Host, dir string, name, text string) error {
	path := nativeJoin(dir, name)
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: "cannot seal " + name + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	if err := h.Fs.WriteAll(fd, []byte(text+"\n")); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func e2eSeal(h *Host, dir string, manifest jsonx.Value) (string, error) {
	payload := orderedJSON(manifest)
	hash := hex.EncodeToString(rt.SHA256([]byte(payload)))
	if err := e2eWriteNew(h, dir, "manifest.json", payload); err != nil {
		return "", err
	}
	if err := e2eWriteNew(h, dir, "manifest.sha256", hash); err != nil {
		return "", err
	}
	return hash, nil
}

type E2eBundle struct {
	Root string
	Seen rt.Map[string, jsonx.Value]
}

func e2ePng(bytesValue []byte) bool {
	magic := []byte{137, 80, 78, 71, 13, 10, 26, 10}
	if len(bytesValue) < 8 {
		return false
	}
	for i := range 8 {
		if bytesValue[i] != magic[i] {
			return false
		}
	}
	return true
}

func e2eArt(h *Host, ctx *E2eBundle, descriptor jsonx.Value, nullable, png bool) (string, error) {
	if nullable && descriptor.IsNull() {
		return "", nil
	}
	if !e2eFields(descriptor, []string{"path", "sha256"}) {
		return "", DbError{Message: "invalid artifact descriptor"}
	}
	v, _ := descriptor.Get("path")
	found := v.AsString()
	if found == nil {
		return "", DbError{Message: "invalid artifact descriptor"}
	}
	hash := boardDisplay(descriptor, "sha256", "")
	if !e2eHex64(hash) {
		return "", DbError{Message: "invalid artifact digest"}
	}
	path, err := e2ePath(h, ctx.Root, *found)
	if err != nil {
		return "", err
	}
	folded := rt.AsciiLower(*found)
	if found2 := ctx.Seen.Lookup(folded); found2 != nil {
		if !sameJSON(*found2, descriptor) {
			return "", DbError{Message: "aliased artifact path"}
		}
	} else {
		ctx.Seen.Insert(folded, descriptor)
	}
	data, err := e2eBytes(h, path)
	if err != nil {
		return "", err
	}
	if hex.EncodeToString(rt.SHA256(data)) != hash {
		return "", DbError{Message: "artifact hash mismatch: " + *found}
	}
	if png && !e2ePng(data) {
		return "", DbError{Message: "screenshot/frame is not PNG"}
	}
	return path, nil
}

func e2eManifestState(manifest jsonx.Value) (string, error) {
	v, _ := manifest.Get("schema_version")
	if e2eInt(v, 1, 1) == nil {
		return "", DbError{Message: "unsupported manifest schema"}
	}
	state := boardDisplay(manifest, "state", "")
	if !ciIn([]string{"passed", "failed", "unavailable"}, state) {
		return "", DbError{Message: "invalid capture state"}
	}
	v2, _ := manifest.Get("limitations")
	if !v2.IsList() {
		return "", DbError{Message: "limitations required"}
	}
	items := v2.Items()
	for i := range len(items) {
		if items[i].AsString() == nil {
			return "", DbError{Message: "limitations required"}
		}
	}
	return state, nil
}

func e2eProvenance(h *Host, ctx *E2eBundle, manifest jsonx.Value) (string, error) {
	tool, _ := manifest.Get("capture_tool")
	hash := boardDisplay(tool, "sha256", "")
	ok3 := !e2eHex64(hash)
	if !ok3 {
		v, _ := tool.Get("browser_version")
		ok3 = e2eText(v, 8192) == nil
	}
	if ok3 {
		return "", DbError{Message: "capture tool provenance required"}
	}
	v2, v3 := tool.Get("source")
	if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
		if _, err := e2eArt(h, ctx, result.Value, false, false); err != nil {
			return "", err
		}
		if boardDisplay(result.Value, "sha256", "") != hash {
			return "", DbError{Message: "capture source hash mismatch"}
		}
	}
	for _, item := range rulesRows(manifest, "artifacts") {
		if _, err := e2eArt(h, ctx, item, false, false); err != nil {
			return "", err
		}
	}
	target, _ := manifest.Get("recorded_target_id")
	if target.IsNull() {
		return "", nil
	}
	found := e2eText(target, 256)
	if found == nil {
		return "", DbError{Message: "invalid recorded tab identity"}
	}
	return *found, nil
}

func e2eObservations(obs, expected jsonx.Value, target string, origins []string) error {
	if target == "" || boardDisplay(obs, "target_id", "") != target {
		return DbError{Message: "step differs from recorded tab"}
	}
	origin, _ := e2eOrigin(boardDisplay(obs, "url", ""))
	if !(len(rulesRows(obs, "errors")) == 0) || !slices.Contains(origins, origin) {
		return DbError{Message: "passed step has errors or disallowed URL"}
	}
	v, _ := obs.Get("assertions")
	if !v.IsList() {
		return DbError{Message: "incomplete assertions"}
	}
	items := v.Items()
	specs := e2eSpecs(expected)
	if len(items) != len(specs) {
		return DbError{Message: "incomplete assertions"}
	}
	for i := range len(items) {
		var row jsonx.Value = items[i]
		v2, _ := row.Get("expected")
		ok4 := !evalJSONEqual(v2, specs[i]) || !mcpBool(row, "passed")
		if !ok4 {
			v4 := specs[i]
			v3, _ := row.Get("actual")
			ok4 = !e2ePasses(v4, v3)
		}
		if ok4 {
			return DbError{Message: "passed step contains a failed assertion"}
		}
	}
	return nil
}

func e2eRecordedSteps(h *Host, ctx *E2eBundle, manifest, scenario jsonx.Value, target string) (bool, error) {
	originals := rulesRows(scenario, "steps")
	v, _ := manifest.Get("steps")
	if !v.IsList() {
		return false, DbError{Message: "invalid recorded steps"}
	}
	items := v.Items()
	if len(items) > len(originals) {
		return false, DbError{Message: "invalid recorded steps"}
	}
	origins := cockpitStrings(scenario, "allowed_origins")
	var last int64
	allPassed := len(items) == len(originals)
	for i := range len(items) {
		var step jsonx.Value = items[i]
		var original jsonx.Value = originals[i]
		for _, key := range []string{"id", "action", "expected"} {
			v2, _ := step.Get(key)
			v3, _ := original.Get(key)
			if !evalJSONEqual(v2, v3) {
				return false, DbError{Message: "step differs from pinned scenario"}
			}
		}
		status := boardDisplay(step, "status", "")
		if status != "passed" && status != "failed" {
			return false, DbError{Message: "invalid step status"}
		}
		v2, _ := step.Get("started_ms")
		found := e2eInt(v2, last, 3600000)
		if found == nil {
			return false, DbError{Message: "invalid step timing"}
		}
		start := *found
		v3, _ := step.Get("ended_ms")
		found2 := e2eInt(v3, start, 3600000)
		if found2 == nil {
			return false, DbError{Message: "invalid step timing"}
		}
		last = *found2
		failed := status == "failed"
		v4, _ := step.Get("screenshot")
		if _, err := e2eArt(h, ctx, v4, failed, true); err != nil {
			return false, err
		}
		v5, _ := step.Get("snapshot")
		if _, err := e2eArt(h, ctx, v5, failed, false); err != nil {
			return false, err
		}
		obs, _ := step.Get("observations")
		if !obs.IsObject() {
			return false, DbError{Message: "step observations required"}
		}
		if failed {
			allPassed = false
		} else {
			v6, _ := original.Get("expected")
			if err := e2eObservations(obs, v6, target, origins); err != nil {
				return false, err
			}
		}
	}
	return allPassed, nil
}

type E2eSampling struct {
	Complete bool
	Interval int64
	Duration int64
	Cap      int64
}

func e2eSampling(sampling jsonx.Value) (E2eSampling, error) {
	coverage := boardDisplay(sampling, "coverage", "")
	if boardDisplay(sampling, "method", "") != "uniform" || coverage != "complete" && coverage != "incomplete" {
		return E2eSampling{}, DbError{Message: "invalid sampling method"}
	}
	v, _ := sampling.Get("interval_ms")
	found := e2eInt(v, 1, 3600000)
	if found == nil {
		return E2eSampling{}, DbError{Message: "invalid sampling bounds"}
	}
	interval := *found
	v2, _ := sampling.Get("duration_ms")
	found2 := e2eInt(v2, 0, 3600000)
	if found2 == nil {
		return E2eSampling{}, DbError{Message: "invalid sampling bounds"}
	}
	duration := *found2
	v3, _ := sampling.Get("max_frames")
	found3 := e2eInt(v3, 1, 60)
	if found3 == nil {
		return E2eSampling{}, DbError{Message: "invalid sampling bounds"}
	}
	capValue := *found3
	return E2eSampling{Complete: coverage == "complete", Interval: interval, Duration: duration, Cap: capValue}, nil
}

func e2eSchedule(times []int64, params E2eSampling, video bool) (bool, error) {
	if int64(len(times)) > params.Cap {
		return false, DbError{Message: "duplicate or excessive frames"}
	}
	end := len(times)
	for i := 1; i < end; i++ {
		if times[i] <= times[i-1] {
			return false, DbError{Message: "duplicate or excessive frames"}
		}
	}
	if !params.Complete {
		return false, nil
	}
	count := (params.Duration + params.Interval - 1) / params.Interval
	if count > params.Cap {
		return false, DbError{Message: "sampling schedule exceeds frame cap"}
	}
	if !video || params.Duration <= 0 || int64(len(times)) != count {
		return false, DbError{Message: "incomplete timeline sampling"}
	}
	for i := range len(times) {
		if times[i] != int64(i)*params.Interval {
			return false, DbError{Message: "incomplete timeline sampling"}
		}
	}
	return true, nil
}

func e2eTimeline(h *Host, ctx *E2eBundle, manifest jsonx.Value, passed bool) (bool, error) {
	v, _ := manifest.Get("video")
	video, err := e2eArt(h, ctx, v, !passed, false)
	if err != nil {
		return false, err
	}
	if !(video == "") {
		meta, err := h.Fs.Stat(video)
		if err != nil {
			return false, DbError{Message: "empty video"}
		}
		if meta.Len == 0 {
			return false, DbError{Message: "empty video"}
		}
	}
	v2, _ := manifest.Get("frames")
	if !v2.IsList() {
		return false, DbError{Message: "invalid timeline"}
	}
	items := v2.Items()
	sampling, _ := manifest.Get("sampling")
	if len(items) > 60 || !sampling.IsObject() {
		return false, DbError{Message: "invalid timeline"}
	}
	var times []int64
	params, err := e2eSampling(sampling)
	if err != nil {
		return false, err
	}
	for i := range len(items) {
		var frame jsonx.Value = items[i]
		v3, _ := frame.Get("at_ms")
		found := e2eInt(v3, 0, params.Duration)
		if found == nil {
			return false, DbError{Message: "invalid frame timestamp"}
		}
		at := *found
		v4, _ := frame.Get("image")
		if _, err := e2eArt(h, ctx, v4, false, true); err != nil {
			return false, err
		}
		times = append(times, at)
	}
	v3, err := e2eSchedule(times, params, !(video == ""))
	if err != nil {
		return false, err
	}
	return v3, nil
}

func e2eLoad(h *Host, dir string, requireSuccess bool) (jsonx.Value, string, error) {
	root, err := boardReal(h, dir)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	v, err := e2ePath(h, root, "manifest.json")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	manifest, err := e2eRead(h, v)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	if !manifest.IsObject() {
		return jsonx.Value{}, "", DbError{Message: "manifest must be an object"}
	}
	digest := hex.EncodeToString(rt.SHA256([]byte(orderedJSON(manifest))))
	sealPath, err := e2ePath(h, root, "manifest.sha256")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	seal, err := h.Fs.ReadText(sealPath)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return jsonx.Value{}, "", DbError{Message: gateMapError(failure.Kind)}
		default:
			return jsonx.Value{}, "", DbError{Message: "stream did not contain valid UTF-8"}
		}
	}
	if rt.Trim(seal) != digest {
		return jsonx.Value{}, "", DbError{Message: "manifest seal mismatch"}
	}
	state, err := e2eManifestState(manifest)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	ctx := E2eBundle{Root: root, Seen: rt.Map[string, jsonx.Value]{}}
	v2, _ := manifest.Get("scenario")
	v3, err := e2eArt(h, &ctx, v2, false, false)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	scenario, err := e2eRead(h, v3)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	if err := e2eValidate(scenario); err != nil {
		return jsonx.Value{}, "", err
	}
	v4, _ := manifest.Get("intent")
	v5, _ := scenario.Get("intent")
	if !sameJSON(v4, v5) {
		return jsonx.Value{}, "", DbError{Message: "intent differs from pinned scenario"}
	}
	target, err := e2eProvenance(h, &ctx, manifest)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	complete, err := e2eRecordedSteps(h, &ctx, manifest, scenario, target)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	sampled, err := e2eTimeline(h, &ctx, manifest, state == "passed")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	if state == "passed" && (!complete || !sampled) {
		return jsonx.Value{}, "", DbError{Message: "passed bundle is incomplete"}
	}
	if requireSuccess && state != "passed" {
		return jsonx.Value{}, "", DbError{Message: "capture did not pass: " + state}
	}
	return manifest, digest, nil
}
