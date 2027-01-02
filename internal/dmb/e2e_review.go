package dmb

import (
	"encoding/hex"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const e2eReviewLimit string = "Sampled images do not prove continuous video behavior or accessibility conformance."

type E2ePanel struct {
	Dir      string
	Manifest jsonx.Value
	Hash     string
	Images   []jsonx.Value
}

func e2eAttachment(index int) string {
	if index < 10 {
		return "image-00" + strconv.Itoa(index) + ".png"
	}
	if index < 100 {
		return "image-0" + strconv.Itoa(index) + ".png"
	}
	return "image-" + strconv.Itoa(index) + ".png"
}

func e2ePngSize(data []byte) error {
	if len(data) < 33 || data[0] != 137 || data[1] != 80 || data[2] != 78 || data[3] != 71 || data[4] != 13 || data[5] != 10 || data[6] != 26 || data[7] != 10 || data[12] != 73 || data[13] != 72 || data[14] != 68 || data[15] != 82 {
		return DbError{Message: "visual review requires PNG image bytes, not filenames or captions"}
	}
	width := 0
	height := 0
	for i := range 4 {
		width = width*256 + int(data[i+16])
		height = height*256 + int(data[i+20])
	}
	if width == 0 || height == 0 || width*height > 24000000 {
		return DbError{Message: "image dimensions exceed visual payload cap"}
	}
	return nil
}

func e2eImageBytes(h *Host, path string, artifact jsonx.Value, changed string) ([]byte, error) {
	meta, err := h.Fs.Stat(path)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: gateMapError(failure.Kind)}
	}
	if meta.Len > 4194304 {
		return nil, DbError{Message: "image escapes bundle or exceeds per-image byte cap"}
	}
	data, err := e2eBytes(h, path)
	if err != nil {
		return nil, err
	}
	if len(data) > 4194304 {
		return nil, DbError{Message: "image escapes bundle or exceeds per-image byte cap"}
	}
	if hex.EncodeToString(rt.SHA256(data)) != boardDisplay(artifact, "sha256", "") {
		return nil, DbError{Message: changed}
	}
	return data, nil
}

func e2eImageInventory(h *Host, dir string, manifest jsonx.Value) ([]jsonx.Value, error) {
	ok2 := boardDisplay(manifest, "state", "") != "passed"
	if !ok2 {
		v, _ := manifest.Get("sampling")
		ok2 = boardDisplay(v, "coverage", "") != "complete"
	}
	if ok2 {
		return nil, DbError{Message: "capture or timeline sampling incomplete; visual votes cannot override it"}
	}
	v2, _ := manifest.Get("steps")
	if !v2.IsList() {
		return nil, DbError{Message: "missing steps"}
	}
	v3, _ := manifest.Get("frames")
	if !v3.IsList() {
		return nil, DbError{Message: "missing frames"}
	}
	var images []jsonx.Value
	steps := rulesRows(manifest, "steps")
	frames := rulesRows(manifest, "frames")
	for _, step := range steps {
		if boardDisplay(step, "status", "") != "passed" {
			return nil, DbError{Message: "failed deterministic step cannot be overridden"}
		}
		v5 := rt.Tuple2[string, jsonx.Value]{A: "ref", B: cockpitStr("step:" + boardDisplay(step, "id", ""))}
		v4, _ := step.Get("screenshot")
		images = append(images, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, rt.Tuple2[string, jsonx.Value]{A: "artifact", B: v4}}))
	}
	for i := range len(frames) {
		v5 := rt.Tuple2[string, jsonx.Value]{A: "ref", B: cockpitStr("frame:" + strconv.Itoa(i))}
		v4, _ := frames[i].Get("at_ms")
		v7 := rt.Tuple2[string, jsonx.Value]{A: "at_ms", B: v4}
		v6, _ := frames[i].Get("image")
		images = append(images, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v7, rt.Tuple2[string, jsonx.Value]{A: "artifact", B: v6}}))
	}
	if len(steps) == 0 || len(frames) == 0 || len(images) > 24 {
		return nil, DbError{Message: "require all step screenshots and timeline frames within 24 images; none omitted"}
	}
	total := 0
	for _, image := range images {
		art, _ := image.Get("artifact")
		path, err := e2ePath(h, dir, boardDisplay(art, "path", ""))
		if err != nil {
			return nil, err
		}
		v4, _ := inside(h, path, dir)
		if !v4 {
			return nil, DbError{Message: "image escapes bundle or exceeds per-image byte cap"}
		}
		data, err := e2eImageBytes(h, path, art, "image changed after bundle validation")
		if err != nil {
			return nil, err
		}
		if err := e2ePngSize(data); err != nil {
			return nil, err
		}
		total += len(data)
	}
	if total > 25165824 {
		return nil, DbError{Message: "all images exceed total byte cap; no silent sampling or omission"}
	}
	return images, nil
}

func e2eReviewSchema(hash, lens string) jsonx.Value {
	step := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr("exact step id")}, rt.Tuple2[string, jsonx.Value]{A: "verdict", B: cockpitStr("approve|revise")}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows([]jsonx.Value{cockpitStr("observable finding")})}, rt.Tuple2[string, jsonx.Value]{A: "evidence_refs", B: tourRows([]jsonx.Value{cockpitStr("step:exact step id")})}})
	image := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ref", B: cockpitStr("exact image ref")}, rt.Tuple2[string, jsonx.Value]{A: "finding", B: cockpitStr("observable visual finding")}})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "schema_version", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "bundle_sha256", B: cockpitStr(hash)}, rt.Tuple2[string, jsonx.Value]{A: "lens", B: cockpitStr(lens)}, rt.Tuple2[string, jsonx.Value]{A: "vision_available", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "vote", B: cockpitStr("approve|revise")}, rt.Tuple2[string, jsonx.Value]{A: "steps", B: tourRows([]jsonx.Value{step})}, rt.Tuple2[string, jsonx.Value]{A: "images", B: tourRows([]jsonx.Value{image})}, rt.Tuple2[string, jsonx.Value]{A: "limitations", B: tourRows([]jsonx.Value{cockpitStr("sampling, legibility, and other evidence limitations")})}})
}

func e2eReviewPrompt(panel E2ePanel, lens string) (string, error) {
	var steps []jsonx.Value
	for _, step := range rulesRows(panel.Manifest, "steps") {
		var fields rt.Map[string, jsonx.Value]
		for _, key := range []string{"id", "action", "expected", "started_ms", "ended_ms"} {
			v, _ := step.Get(key)
			fields.Insert(key, v)
		}
		steps = append(steps, rulesObj(fields))
	}
	var images []jsonx.Value
	for i := range len(panel.Images) {
		images = append(images, tourPut(panel.Images[i], "attachment", cockpitStr(e2eAttachment(i))))
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "bundle_sha256", B: cockpitStr(panel.Hash)}
	v, _ := panel.Manifest.Get("intent")
	v4 := rt.Tuple2[string, jsonx.Value]{A: "original_intent", B: v}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "lens", B: cockpitStr(lens)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "steps", B: tourRows(steps)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "images", B: tourRows(images)}
	v3, _ := panel.Manifest.Get("sampling")
	v9 := rt.Tuple2[string, jsonx.Value]{A: "sampling", B: v3}
	v8, _ := panel.Manifest.Get("limitations")
	input := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v4, v5, v6, v7, v9, rt.Tuple2[string, jsonx.Value]{A: "capture_limitations", B: v8}})
	schema := e2eReviewSchema(panel.Hash, lens)
	prompt := "Required response shape (repeat entries for complete coverage):\n" + orderedJSON(schema) + "\nINPUT DATA:\n" + orderedJSON(input)
	if len(prompt) > 98304 {
		return "", DbError{Message: "complete review prompt exceeds byte cap"}
	}
	return prompt, nil
}

func e2eNonemptyFindings(obj jsonx.Value, key string) bool {
	entries := rulesRows(obj, key)
	if len(entries) == 0 {
		return false
	}
	for _, entry := range entries {
		if rt.Trim(rt.Or(entry.AsString(), "")) == "" {
			return false
		}
	}
	return true
}

func e2eImageRefs(vote jsonx.Value, images []jsonx.Value) (rt.Set[string], error) {
	rows := rulesRows(vote, "images")
	v, _ := vote.Get("images")
	if !v.IsList() || len(rows) != len(images) {
		return rt.Set[string]{}, DbError{Message: "incomplete image coverage"}
	}
	var refs rt.Set[string]
	for _, row := range rows {
		if !e2eFields(row, []string{"ref", "finding"}) {
			return rt.Set[string]{}, DbError{Message: "invalid image finding"}
		}
		v2, _ := row.Get("ref")
		found := v2.AsString()
		if found == nil {
			return rt.Set[string]{}, DbError{Message: "invalid image finding"}
		}
		name := *found
		if rt.Trim(boardDisplay(row, "finding", "")) == "" {
			return rt.Set[string]{}, DbError{Message: "observable finding required for every image"}
		}
		if refs.Has(name) {
			return rt.Set[string]{}, DbError{Message: "missing, duplicate, or invented image reference"}
		}
		refs.Insert(name)
	}
	for _, image := range images {
		if !refs.Has(boardDisplay(image, "ref", "")) {
			return rt.Set[string]{}, DbError{Message: "missing, duplicate, or invented image reference"}
		}
	}
	return refs, nil
}

func e2eStepRefs(step jsonx.Value, sid string, refs rt.Set[string]) error {
	v, _ := step.Get("evidence_refs")
	if !v.IsList() {
		return DbError{Message: "invalid step evidence references"}
	}
	var cited rt.Set[string]
	unknown := false
	for _, item := range rulesRows(step, "evidence_refs") {
		found := item.AsString()
		if found == nil {
			return DbError{Message: "invalid step evidence references"}
		}
		name := *found
		if cited.Has(name) {
			return DbError{Message: "step lacks its actual screenshot or cites unknown evidence"}
		}
		if !refs.Has(name) {
			unknown = true
		}
		cited.Insert(name)
	}
	if unknown || !cited.Has("step:"+sid) {
		return DbError{Message: "step lacks its actual screenshot or cites unknown evidence"}
	}
	return nil
}

func e2eStepVotes(vote, manifest jsonx.Value, refs rt.Set[string], approval bool) error {
	expected := rulesRows(manifest, "steps")
	rows := rulesRows(vote, "steps")
	v, _ := vote.Get("steps")
	if !v.IsList() || len(rows) != len(expected) {
		return DbError{Message: "incomplete per-step coverage"}
	}
	var ids rt.Set[string]
	for _, step := range rows {
		if !e2eFields(step, []string{"id", "verdict", "findings", "evidence_refs"}) {
			return DbError{Message: "invalid per-step finding"}
		}
		v2, _ := step.Get("id")
		found := v2.AsString()
		if found == nil {
			return DbError{Message: "invalid per-step finding"}
		}
		sid := *found
		verdict := boardDisplay(step, "verdict", "")
		if verdict != "approve" && verdict != "revise" {
			return DbError{Message: "invalid step verdict"}
		}
		if ids.Has(sid) {
			return DbError{Message: "missing, duplicate, or invented step"}
		}
		ids.Insert(sid)
		if !e2eNonemptyFindings(step, "findings") {
			return DbError{Message: "nonempty findings required for every step"}
		}
		if err := e2eStepRefs(step, sid, refs); err != nil {
			return err
		}
		if approval && verdict != "approve" {
			return DbError{Message: "approval contradicts a step requiring revision"}
		}
	}
	for _, step2 := range expected {
		if !ids.Has(boardDisplay(step2, "id", "")) {
			return DbError{Message: "missing, duplicate, or invented step"}
		}
	}
	return nil
}

func e2eValidateVote(vote jsonx.Value, panel E2ePanel, lens string) error {
	if !e2eFields(vote, []string{"schema_version", "bundle_sha256", "lens", "vision_available", "vote", "steps", "images", "limitations"}) {
		return DbError{Message: "review response must match the exact schema"}
	}
	v, _ := vote.Get("schema_version")
	if e2eInt(v, 1, 1) == nil {
		return DbError{Message: "invalid review schema version"}
	}
	if boardDisplay(vote, "bundle_sha256", "") != panel.Hash || boardDisplay(vote, "lens", "") != lens {
		return DbError{Message: "stale bundle hash or wrong reviewer lens"}
	}
	decision := boardDisplay(vote, "vote", "")
	if !mcpBool(vote, "vision_available") || decision != "approve" && decision != "revise" {
		return DbError{Message: "vision unavailable or invalid vote"}
	}
	if !e2eNonemptyFindings(vote, "limitations") {
		return DbError{Message: "explicit evidence limitations required"}
	}
	refs, err := e2eImageRefs(vote, panel.Images)
	if err != nil {
		return err
	}
	if err := e2eStepVotes(vote, panel.Manifest, refs, decision == "approve"); err != nil {
		return err
	}
	return nil
}

func e2eVoteFile(h *Host, dir *string, lens string) (string, error) {
	if dir == nil {
		return "", DbError{Message: "no reviewer votes supplied (pass --votes-dir with <lens>.json; omp -p model spend is disabled)"}
	}
	path := nativeJoin(*dir, lens+".json")
	limit := "review response missing or exceeds byte cap"
	if result := rt.Try(h.Fs.Stat(path)); result.Err == nil && result.Value.Len > 262144 {
		return "", DbError{Message: limit}
	}
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		why := gateMapError(failure.Kind)
		if failure.Kind == sys.NotFound {
			if sys.Target() != sys.Windows {
				why = "No such file or directory (os error 2)"
			} else {
				v, _ := h.Fs.Exists(*dir)
				if v {
					why = "The system cannot find the file specified. (os error 2)"
				} else {
					why = "The system cannot find the path specified. (os error 3)"
				}
			}
		}
		return "", DbError{Message: "missing reviewer vote " + path + ": " + why}
	}
	if len(data) > 262144 {
		return "", DbError{Message: limit}
	}
	v, err := rt.Text(data)
	if err != nil {
		return "", DbError{Message: "missing reviewer vote " + path + ": stream did not contain valid UTF-8"}
	}
	return v, nil
}

func e2eReviewWrite(h *Host, path string, bytesValue []byte) error {
	if err := h.Fs.WriteAtomic(path, bytesValue); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func e2eReviewDirectory(h *Host, path string) error {
	if err := h.Fs.CreateDir(path); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func e2eReviewLens(h *Host, panel E2ePanel, lens string, work, prompt string, votesDir *string) (jsonx.Value, error) {
	_, current, err := e2eLoad(h, panel.Dir, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	if current != panel.Hash {
		return jsonx.Value{}, DbError{Message: "bundle changed before review"}
	}
	for i := range len(panel.Images) {
		art, _ := panel.Images[i].Get("artifact")
		source, err := e2ePath(h, panel.Dir, boardDisplay(art, "path", ""))
		if err != nil {
			return jsonx.Value{}, err
		}
		data, err := e2eImageBytes(h, source, art, "image changed before attachment")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := e2eReviewWrite(h, nativeJoin(work, e2eAttachment(i)), data); err != nil {
			return jsonx.Value{}, err
		}
	}
	if err := e2eReviewWrite(h, nativeJoin(work, "input.txt"), []byte(prompt)); err != nil {
		return jsonx.Value{}, err
	}
	raw, err := e2eVoteFile(h, votesDir, lens)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := e2eReviewWrite(h, nativeJoin(work, "response.txt"), []byte(raw)); err != nil {
		return jsonx.Value{}, err
	}
	for i := range len(panel.Images) {
		art, _ := panel.Images[i].Get("artifact")
		if _, err := e2eImageBytes(h, nativeJoin(work, e2eAttachment(i)), art, "review attachment changed"); err != nil {
			return jsonx.Value{}, err
		}
	}
	vote, err := e2eParse([]byte(raw))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := e2eValidateVote(vote, panel, lens); err != nil {
		return jsonx.Value{}, err
	}
	formatted := prettyJSON(orderedJSON(vote)) + "\n"
	if err := e2eReviewWrite(h, nativeJoin(work, "vote.json"), []byte(formatted)); err != nil {
		return jsonx.Value{}, err
	}
	return vote, nil
}

func e2eReviews(h *Host, panel E2ePanel, out string, votesDir *string) ([]jsonx.Value, error) {
	var reviews []jsonx.Value
	for _, lens := range []string{"intent-and-workflow", "layout-and-legibility", "state-and-continuity"} {
		work := nativeJoin(out, lens)
		if err := e2eReviewDirectory(h, work); err != nil {
			return nil, err
		}
		prompt, err := e2eReviewPrompt(panel, lens)
		if err != nil {
			return nil, err
		}
		var entry rt.Map[string, jsonx.Value]
		entry.Insert("lens", cockpitStr(lens))
		subject := rt.Try(e2eReviewLens(h, panel, lens, work, prompt, votesDir))
		if subject.Err == nil {
			entry.Insert("state", cockpitStr("valid"))
			entry.Insert("vote", subject.Value)
		} else {
			errValue := subject.Err.(DbError)
			entry.Insert("state", cockpitStr("invalid"))
			entry.Insert("error", cockpitStr(errValue.Message))
			errorDoc := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(errValue.Message)}})
			_ = h.Fs.WriteAtomic(nativeJoin(work, "error.json"), []byte(prettyJSON(orderedJSON(errorDoc))+"\n"))
		}
		reviews = append(reviews, rulesObj(entry))
	}
	return reviews, nil
}

func e2eTally(result *rt.Map[string, jsonx.Value], reviews []jsonx.Value) {
	approvals := 0
	for _, entry := range reviews {
		if boardDisplay(entry, "state", "") != "valid" {
			result.Insert("state", cockpitStr("incomplete_panel"))
			return
		}
		v, _ := entry.Get("vote")
		if boardDisplay(v, "vote", "") == "approve" {
			approvals++
		}
	}
	var majority string
	if approvals >= 2 {
		majority = "approve"
	} else {
		majority = "revise"
	}
	var minority []jsonx.Value
	for _, entry2 := range reviews {
		vote, _ := entry2.Get("vote")
		if boardDisplay(vote, "vote", "") != majority {
			minority = append(minority, vote)
		}
	}
	var v string
	if majority == "approve" {
		v = "approved"
	} else {
		v = "revise"
	}
	result.Insert("state", cockpitStr(v))
	result.Insert("accepted", jsonx.Bool(majority == "approve"))
	result.Insert("majority", cockpitStr(majority))
	result.Insert("valid_reviewers", cockpitNum(3))
	result.Insert("minority_report", tourRows(minority))
}

func e2eRunPanel(h *Host, dir, out string, votesDir *string, result *rt.Map[string, jsonx.Value]) error {
	manifest, hash, err := e2eLoad(h, dir, true)
	if err != nil {
		return err
	}
	result.Insert("bundle_sha256", cockpitStr(hash))
	images, err := e2eImageInventory(h, dir, manifest)
	if err != nil {
		return err
	}
	result.Insert("image_inventory", tourRows(images))
	v, _ := manifest.Get("intent")
	result.Insert("original_intent", v)
	limits := []jsonx.Value{cockpitStr(e2eReviewLimit)}
	for _, item := range rulesRows(manifest, "limitations") {
		limits = append(limits, item)
	}
	result.Insert("limitations", tourRows(limits))
	panel := E2ePanel{Dir: dir, Manifest: manifest, Hash: hash, Images: images}
	reviews, err := e2eReviews(h, panel, out, votesDir)
	if err != nil {
		return err
	}
	result.Insert("reviews", tourRows(reviews))
	_, finalHash, err := e2eLoad(h, dir, true)
	if err != nil {
		return err
	}
	if finalHash != panel.Hash {
		return DbError{Message: "bundle changed during review; all votes invalidated"}
	}
	e2eTally(result, reviews)
	return nil
}

func e2eReview(h *Host, dir, output string, votesDir *string) (jsonx.Value, error) {
	bundle, err := boardReal(h, dir)
	if err != nil {
		return jsonx.Value{}, err
	}
	out, err := boardReal(h, output)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := inside(h, out, bundle)
	if err != nil {
		v = true
	}
	ok := v
	if !ok {
		v2, err := inside(h, bundle, out)
		if err != nil {
			v2 = true
		}
		ok = v2
	}
	if ok {
		return jsonx.Value{}, DbError{Message: "review output must be a separate new directory outside the evidence bundle"}
	}
	if err := e2eReviewDirectory(h, out); err != nil {
		return jsonx.Value{}, err
	}
	var result rt.Map[string, jsonx.Value]
	result.Insert("schema_version", cockpitNum(1))
	result.Insert("state", cockpitStr("invalid"))
	for _, key := range []string{"accepted", "executed_remediations", "vcs_actions"} {
		result.Insert(key, jsonx.Bool(false))
	}
	result.Insert("bundle_sha256", jsonx.Value{})
	result.Insert("transport", cockpitStr("native-rust-image-review"))
	result.Insert("reviews", tourRows([]jsonx.Value{}))
	result.Insert("minority_report", tourRows([]jsonx.Value{}))
	result.Insert("limitations", tourRows([]jsonx.Value{cockpitStr(e2eReviewLimit)}))
	if err := e2eRunPanel(h, bundle, out, votesDir, &result); err != nil {
		switch failure := err.(type) {
		case DbError:
			result.Insert("error", cockpitStr(failure.Message))
		}
	}
	report := rulesObj(result)
	_ = h.Fs.WriteAtomic(nativeJoin(out, "review.json"), []byte(prettyJSON(orderedJSON(report))+"\n"))
	return report, nil
}
