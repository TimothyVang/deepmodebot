package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func e2eRehRefs(h *Host, root string, locked jsonx.Value, compared []string) bool {
	if locked.IsObject() {
		keys := locked.Keys()
		values := locked.Items()
		for i := range len(keys) {
			if !slices.Contains(compared, keys[i]) {
				return false
			}
			_, sha, _, err := e2eRehHash(h, root, keys[i], false)
			if err != nil {
				return false
			}
			if rt.Or(values[i].AsString(), "") != sha {
				return false
			}
		}
	}
	return true
}

func e2eRehChecks(h *Host, root string, flow RehFlow, run RehRun, videoVerified bool) ([]string, []string) {
	var failed []string
	var missing []string
	for _, beat := range flow.Beats {
		if !slices.Contains(run.Covered, beat) {
			missing = append(missing, beat)
		}
	}
	if !flow.Approved {
		failed = append(failed, "intent-grilled-and-approved")
	}
	if !videoVerified || !(len(missing) == 0) {
		failed = append(failed, "full-e2e-video-recorded")
	}
	if !run.AutoOK {
		failed = append(failed, "automated-checks-passed")
	}
	if !run.Watched || len(rt.Trim(run.Notes)) < 24 {
		failed = append(failed, "full-video-collective-playback-reviewed")
	}
	if run.Critic != "approve" || run.Defects > 0 {
		failed = append(failed, "fresh-eye-critic-approved")
	}
	v, _ := flow.Standard.Get("locked_references")
	if !e2eRehRefs(h, root, v, run.Compared) {
		failed = append(failed, "reference-comparison-verified")
	}
	producer := boardDisplay(flow.Standard, "required_producer", "")
	if !(producer == "") && !e2eRehProvenance(run.Provenance, producer) {
		failed = append(failed, "provenance-verified")
	}
	return failed, missing
}

func e2eRehRuns(db int, slug string) ([]RehRun, error) {
	stmt, err := prepareBound(db, "SELECT version,video_path,video_sha256,video_duration_sec,beats_covered_json,automated_gate_ok,watched_full_video,video_notes,critic_verdict,open_p0_p1,critic_notes,passed,provenance_receipt,compared_refs_json FROM rehearsals WHERE slug=?1 ORDER BY version ASC", []Param{ParamText{slug}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var runs []RehRun
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		v3 := SqliteNumber(stmt, 0)
		v4 := columnText(stmt, 1)
		v5 := columnText(stmt, 2)
		v6 := SqliteReal(stmt, 3)
		v2, _ := jsonx.Decode[[]string](columnText(stmt, 4))
		v8 := SqliteNumber(stmt, 5) != 0
		v9 := SqliteNumber(stmt, 6) != 0
		v10 := columnText(stmt, 7)
		v11 := columnText(stmt, 8)
		v12 := SqliteNumber(stmt, 9)
		v13 := columnText(stmt, 10)
		v14 := SqliteNumber(stmt, 11) != 0
		v15 := columnText(stmt, 12)
		v7, _ := jsonx.Decode[[]string](columnText(stmt, 13))
		runs = append(runs, RehRun{
			Version:     v3,
			Video:       v4,
			Sha:         v5,
			Duration:    v6,
			Covered:     v2,
			AutoOK:      v8,
			Watched:     v9,
			Notes:       v10,
			Critic:      v11,
			Defects:     v12,
			CriticNotes: v13,
			Passed:      v14,
			Provenance:  v15,
			Compared:    v7,
		})
	}
	return runs, nil
}

func e2eRehMissing(slug string) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("verdict", cockpitStr("REHEARSAL_BLOCKED"))
	fields.Insert("slug", cockpitStr(slug))
	fields.Insert("failed_gates", modelList([]string{"workflow-not-initialized"}))
	fields.Insert("version", cockpitNum(0))
	return rulesObj(fields)
}

func e2eRehVerdict(h *Host, p RehPaths, flow RehFlow, runs []RehRun) jsonx.Value {
	var last RehRun
	if len(runs) == 0 {
		last = RehRun{Critic: "revise"}
	} else {
		last = rt.Clone(runs[len(runs)-1])
	}
	verified := false
	if last.Duration > 0.0 {
		if result := rt.Try3(e2eRehHash(h, p.Root, last.Video, true)); result.Err == nil {
			_, sha, _ := result.Value.A, result.Value.B, result.Value.C
			verified = sha == last.Sha
		}
	}
	failed, missing := e2eRehChecks(h, p.Root, flow, last, verified)
	var fields rt.Map[string, jsonx.Value]
	var v string
	if len(failed) == 0 {
		v = "REHEARSAL_PASSED"
	} else {
		v = "REHEARSAL_BLOCKED"
	}
	fields.Insert("verdict", cockpitStr(v))
	fields.Insert("slug", cockpitStr(p.Slug))
	fields.Insert("app_name", cockpitStr(flow.App))
	fields.Insert("target_kind", cockpitStr(flow.Kind))
	fields.Insert("approved_by_user", jsonx.Bool(flow.Approved))
	v2, err := jsonx.Parse(strconv.FormatInt(last.Version, 10))
	if err != nil {
		v2 = jsonx.Value{}
	}
	fields.Insert("version", v2)
	fields.Insert("total_runs", cockpitNum(len(runs)))
	v3, err := jsonx.Parse(strconv.FormatInt(flow.Cap, 10))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("max_rounds", v3)
	fields.Insert("missing_beats", modelList(missing))
	fields.Insert("video_verified", jsonx.Bool(verified))
	fields.Insert("failed_gates", modelList(failed))
	fields.Insert("rehearsal_md", cockpitStr(p.Md))
	return rulesObj(fields)
}

func e2eRehMd(flow RehFlow, runs []RehRun, verdict jsonx.Value) string {
	slug := boardDisplay(verdict, "slug", "")
	status := boardDisplay(verdict, "verdict", "")
	version := boardRenderScore(verdict, "version")
	var approved string
	if flow.Approved {
		approved = "yes"
	} else {
		approved = "NO"
	}
	var note string
	if flow.Note == "" {
		note = ""
	} else {
		note = " — " + flow.Note
	}
	lines := []string{"# E2E Rehearsal: " + flow.App + " (`" + slug + "`)", "", "- **Status:** `" + status + "` (round `v" + strconv.FormatInt(version, 10) + "/" + strconv.FormatInt(flow.Cap, 10) + "`)", "- **Target kind:** `" + flow.Kind + "`", "- **User intent approved:** `" + approved + "`" + note, "- **Intent:** " + flow.Intent, "- **Required beats (" + strconv.Itoa(len(flow.Beats)) + "):** " + strings.Join(flow.Beats, ", ")}
	failed := visualStrings(verdict, "failed_gates")
	if !(len(failed) == 0) {
		lines = append(lines, "- **Blocking gates:** "+strings.Join(failed, ", "))
	}
	lines = append(lines, "")
	lines = append(lines, "## Rehearsal history")
	lines = append(lines, "")
	lines = append(lines, "| Version | Video | Duration | Auto Gate | Full Video Watched | Critic | Open P0/P1 | Result |")
	lines = append(lines, "| --- | --- | ---: | --- | --- | --- | ---: | --- |")
	for _, r := range runs {
		short := firstChars(r.Sha, 10)
		var autoGate string
		if r.AutoOK {
			autoGate = "pass"
		} else {
			autoGate = "fail"
		}
		var watched string
		if r.Watched {
			watched = "yes"
		} else {
			watched = "NO"
		}
		var result string
		if r.Passed {
			result = "PASS"
		} else {
			result = "REHEARSE"
		}
		lines = append(lines, "| v"+strconv.FormatInt(r.Version, 10)+" | `"+r.Video+"` (`"+short+"`) | "+wsOne(r.Duration)+"s | "+autoGate+" | "+watched+" | "+r.Critic+" | "+strconv.FormatInt(r.Defects, 10)+" | "+result+" |")
	}
	if !(len(runs) == 0) {
		last := runs[len(runs)-1]
		lines = append(lines, "")
		lines = append(lines, "## Latest collective video review (v"+strconv.FormatInt(last.Version, 10)+")")
		lines = append(lines, "")
		var v string
		if last.Notes == "" {
			v = "(missing)"
		} else {
			v = last.Notes
		}
		lines = append(lines, "- **Whole-video continuity notes:** "+v)
		var v2 string
		if last.CriticNotes == "" {
			v2 = "(none)"
		} else {
			v2 = last.CriticNotes
		}
		lines = append(lines, "- **Fresh-eye critic notes:** "+v2)
	}
	return strings.Join(lines, "\n") + "\n"
}

func e2eRehAction(h *Host, db int, p RehPaths, o RehOptions) (jsonx.Value, error) {
	if o.Cmd == "init" {
		if err := e2eRehInit(h, db, p, o); err != nil {
			return jsonx.Value{}, err
		}
	}
	if o.Cmd == "approve" {
		v, _ := o.Fields.Get("--note")
		note := rt.Trim(v)
		if err := executeBound(db, "UPDATE workflows SET approved_by_user=1,approved_at=?1,approval_note=?2 WHERE slug=?3", []Param{ParamReal{boardNow(h)}, ParamText{note}, ParamText{p.Slug}}); err != nil {
			return jsonx.Value{}, err
		}
		if SqliteChanges(db) == 0 {
			return jsonx.Value{}, DbError{Message: "workflow " + simDebug(p.Slug) + " not found; run init first"}
		}
	}
	if o.Cmd == "record-run" {
		if err := e2eRehRecord(h, db, p, o); err != nil {
			return jsonx.Value{}, err
		}
	}
	v2, err := e2eRehFlow(db, p.Slug)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 == nil {
		return e2eRehMissing(p.Slug), nil
	}
	flow := *v2
	runs, err := e2eRehRuns(db, p.Slug)
	if err != nil {
		return jsonx.Value{}, err
	}
	verdict := e2eRehVerdict(h, p, flow, runs)
	if o.Cmd == "verdict" {
		return verdict, nil
	}
	if err := proofWrite(h, p.Md, p.Root, e2eRehMd(flow, runs, verdict)); err != nil {
		return jsonx.Value{}, err
	}
	if o.Cmd == "record-run" {
		return verdict, nil
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("slug", cockpitStr(p.Slug))
	fields.Insert("approved_by_user", jsonx.Bool(flow.Approved))
	fields.Insert("rehearsal_md", cockpitStr(p.Md))
	if o.Cmd == "init" {
		fields.Insert("db", cockpitStr(p.DB))
		fields.Insert("beats", modelList(flow.Beats))
	} else {
		fields.Insert("approval_note", cockpitStr(flow.Note))
	}
	return rulesObj(fields), nil
}

func e2eRehExecute(h *Host, o RehOptions) (jsonx.Value, error) {
	if err := e2eRehValidate(o); err != nil {
		return jsonx.Value{}, err
	}
	v, ok := o.Fields.Get("--root")
	if !ok {
		v = "."
	}
	v2, _ := o.Fields.Get("--slug")
	p, err := e2eRehPaths(h, v, v2)
	if err != nil {
		return jsonx.Value{}, err
	}
	if o.Cmd == "verdict" && !fileExists(h, p.DB) {
		return e2eRehMissing(p.Slug), nil
	}
	db, err := openDB(p.DB, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := e2eRehSchema(db); err != nil {
		return jsonx.Value{}, err
	}
	v3, err := e2eRehAction(h, db, p, o)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}
