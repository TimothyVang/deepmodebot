package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type FailureEvent struct {
	Project     string
	ID          string
	Source      string
	SourceID    string
	Fingerprint string
	PayloadSha  string
	Artifact    Param
}

func failureFold(text string, index LeaseUnicode) string {
	var folded strings.Builder
	for c := range rt.Chars(text) {
		if c < 128 {
			folded.WriteRune(rune(rt.LowerChar(c)))
			continue
		}
		v, ok := index.Fold.GetClone(c)
		if !ok {
			v = []uint32{c}
		}
		for _, v2 := range v {
			folded.WriteRune(rune(uint32(v2)))
		}
	}
	return folded.String()
}

func failureMessage(text string) string {
	var rules rt.Map[string, Pattern]
	rules.Insert("path", compileRule(`\b(?:[a-z]:[\\/]|/)[^\s"'<>]+`))
	rules.Insert("number", compileRule(`\b[0-9a-f]{8}-[0-9a-f-]{27,}\b|0x[0-9a-f]+|\b\d+(?:\.\d+)*\b`))
	paths := replaceMatches(rules, "path", text, "<path>")
	return workerNorm(replaceMatches(rules, "number", paths, "#"))
}

func failureFingerprint(event jsonx.Value, index LeaseUnicode) (string, error) {
	code, _ := event.Get("error_code")
	v, ok2 := event.Get("component")
	if !ok2 {
		v = cockpitStr("")
	}
	found := v.AsString()
	if found == nil {
		return "", UsageError{Message: "ValueError"}
	}
	component := *found
	v2, ok3 := event.Get("message")
	if !ok3 {
		v2 = cockpitStr("")
	}
	found2 := v2.AsString()
	if found2 == nil {
		return "", UsageError{Message: "ValueError"}
	}
	message := *found2
	if regressionLen(component) > 256 {
		return "", UsageError{Message: "ValueError"}
	}
	normalized := ""
	if code.IsNull() {
		normalized = failureMessage(failureFold(message, index))
		if normalized == "" {
			return "", UsageError{Message: "ValueError"}
		}
	} else {
		normalized = rt.Or(code.AsString(), "")
		if normalized == "" || regressionLen(normalized) > 128 {
			return "", UsageError{Message: "ValueError"}
		}
		for c := range rt.Chars(normalized) {
			if c != 46 && c != 58 && c != 45 && !leaseWord(c, index) {
				return "", UsageError{Message: "ValueError"}
			}
		}
	}
	return regressionHash(regressionJSON(outcomeModelList([]string{rt.Trim(failureFold(component, index)), normalized}))), nil
}

func failureEvent(h *Host, project string, event jsonx.Value) (FailureEvent, error) {
	text := regressionJSON(event)
	if !event.IsObject() || len(text) > 1048576 {
		return FailureEvent{}, UsageError{Message: "ValueError"}
	}
	for _, key := range ompKeys(event) {
		if !ciIn([]string{"source", "source_id", "message", "component", "error_code", "artifact"}, key) {
			return FailureEvent{}, UsageError{Message: "ValueError"}
		}
	}
	source := rt.Or(hookString(event, "source"), "")
	ref := rt.Or(hookString(event, "source_id"), "")
	if !ciIn([]string{"crash", "failed_build", "user_feedback", "verification"}, source) || ref == "" || regressionLen(ref) > 256 {
		return FailureEvent{}, UsageError{Message: "ValueError"}
	}
	id := regressionHash(regressionJSON(outcomeModelList([]string{project, source, ref})))
	var artifact Param
	v, v2 := event.Get("artifact")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		artifact = ParamText{regressionJSON(result.Value)}
	} else {
		artifact = ParamNull{}
	}
	v3, err := leaseUnicode(h)
	if err != nil {
		return FailureEvent{}, err
	}
	fingerprint, err := failureFingerprint(event, v3)
	if err != nil {
		return FailureEvent{}, err
	}
	return FailureEvent{
		Project:     project,
		ID:          id,
		Source:      source,
		SourceID:    regressionHash(ref),
		Fingerprint: fingerprint,
		PayloadSha:  regressionHash(text),
		Artifact:    artifact,
	}, nil
}

func failureAdapt(value jsonx.Value) (jsonx.Value, error) {
	keys := ompKeys(value)
	proof := slices.Contains(keys, "able_to_fail_proven") && slices.Contains(keys, "mutate_exit") && slices.Contains(keys, "slug") && slices.Contains(keys, "clean_exit")
	var v string
	if proof {
		v = "clean_exit"
	} else {
		v = "verifier_exit"
	}
	code, _ := value.Get(v)
	if !evalInteger(code) {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if proof {
		if rt.Equal(code.AsInt64(), new(int64(0))) {
			return jsonx.Value{}, UsageError{Message: "ValueError"}
		}
	} else if !slices.Contains(keys, "attempt") || !ciIn([]string{"failed", "error"}, boardDisplay(value, "status", "")) {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	var component string
	if proof {
		component = "dmb.verify-proof"
	} else {
		component = "dmb.impact"
	}
	var identity jsonx.Value
	if proof {
		v2, _ := value.Get("slug")
		identity = v2
	} else {
		v2, ok2 := value.Get("task")
		if !ok2 {
			v3, _ := value.Get("attempt")
			v2 = v3
		}
		identity = v2
	}
	var v4 string
	if proof {
		v4 = "clean_output_excerpt"
	} else {
		v4 = "error"
	}
	message, _ := value.Get(v4)
	if message.IsNull() || rt.Equal(message.AsString(), new("")) {
		message = cockpitStr(regressionJSON(tourRows([]jsonx.Value{identity, code})))
	}
	var observation rt.Map[string, jsonx.Value]
	for _, key := range []string{"clean_exit", "mutate_exit", "able_to_fail_proven", "status", "verifier_exit", "oracle_passed", "contaminated"} {
		v5, v6 := value.Get(key)
		if result := rt.TryOK(v5, v6, rt.NotFound{}); result.Err == nil {
			observation.Insert(key, result.Value)
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "source", B: cockpitStr("verification")}, rt.Tuple2[string, jsonx.Value]{A: "source_id", B: cockpitStr(regressionHash(regressionJSON(value)))}, rt.Tuple2[string, jsonx.Value]{A: "component", B: cockpitStr(component)}, rt.Tuple2[string, jsonx.Value]{A: "message", B: message}, rt.Tuple2[string, jsonx.Value]{A: "artifact", B: rulesObj(observation)}}), nil
}

func failureSchema(db int) error {
	version, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return err
	}
	if version != 0 && version != 1 {
		return UsageError{Message: "ValueError"}
	}
	if err := execute(db, `PRAGMA journal_mode=WAL; BEGIN IMMEDIATE;
        CREATE TABLE IF NOT EXISTS events (
            id TEXT PRIMARY KEY, project TEXT NOT NULL, fingerprint TEXT NOT NULL,
            source TEXT NOT NULL, source_id TEXT NOT NULL, payload_sha TEXT NOT NULL,
            artifact TEXT, created INTEGER NOT NULL, UNIQUE(project,source,source_id));
        CREATE INDEX IF NOT EXISTS recurring ON events(fingerprint,project);
        CREATE TABLE IF NOT EXISTS tasks (
            id TEXT PRIMARY KEY REFERENCES events(id), oracle TEXT, verifier_sha TEXT,
            baseline TEXT, producer TEXT, red TEXT, green TEXT);
        CREATE TABLE IF NOT EXISTS counterexamples (
            task TEXT PRIMARY KEY REFERENCES tasks(id), fingerprint TEXT NOT NULL,
            artifact_sha TEXT NOT NULL, oracle_sha TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS escapes (
            task TEXT NOT NULL REFERENCES tasks(id), commit_sha TEXT NOT NULL,
            merged_head TEXT NOT NULL, merged_ref TEXT NOT NULL,
            PRIMARY KEY(task,commit_sha));
        PRAGMA user_version=1`); err != nil {
		return err
	}
	return nil
}

func failureInsert(h *Host, db int, event FailureEvent) (_ string, err error) {
	if err := failureSchema(db); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	now := h.Clock.Wall().Ns / 1000000000
	if err := executeBound(db, "INSERT OR IGNORE INTO events VALUES (?,?,?,?,?,?,?,?)", []Param{ParamText{event.ID}, ParamText{event.Project}, ParamText{event.Fingerprint}, ParamText{event.Source}, ParamText{event.SourceID}, ParamText{event.PayloadSha}, event.Artifact, ParamInteger{now}}); err != nil {
		return "", err
	}
	stmt, err := prepareBound(db, "SELECT payload_sha FROM events WHERE id=?", []Param{ParamText{event.ID}})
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
	if !v || columnText(stmt, 0) != event.PayloadSha {
		return "", UsageError{Message: "ValueError"}
	}
	if err := executeBound(db, "INSERT OR IGNORE INTO tasks(id) VALUES (?)", []Param{ParamText{event.ID}}); err != nil {
		return "", err
	}
	report, err := impactFailureTask(db, event.ID)
	if err != nil {
		return "", err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return "", err
	}
	return report, nil
}
