package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Version pin for existing v1 receipts. Standalone exports carry their own hash.
// Replay the assertions locally before accepting either stored receipt.
const regressionV1 string = "45213bd4db11780a6453138b9a112155bc128e0bebce38f31df77745575b3dc2"

type RegressionRecord struct {
	ID       string
	Project  string
	Producer string
	Original string
	Oracle   string
	Baseline string
	Red      string
	Green    string
}

func regressionJSON(value jsonx.Value) string {
	return impactCanonical(value, false, true)
}

func regressionParse(raw string) (jsonx.Value, error) {
	if len(raw) > 1048576 {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	return v, nil
}

func regressionLen(text string) int {
	n := 0
	for range rt.Chars(text) {
		n++
	}
	return n
}

func regressionAssertions(raw string) ([]jsonx.Value, error) {
	value, err := regressionParse(raw)
	if err != nil {
		return nil, err
	}
	checks, err := impactSummaryArray(value, "ValueError")
	if err != nil {
		return nil, err
	}
	if len(checks) == 0 || len(checks) > 64 || regressionJSON(value) != raw {
		return nil, UsageError{Message: "ValueError"}
	}
	var seen rt.Set[string]
	for _, item := range checks {
		found := hookString(item, "pointer")
		if found == nil {
			return nil, UsageError{Message: "ValueError"}
		}
		pointer := *found
		op := rt.Or(hookString(item, "op"), "")
		if !rvCanonicalPointer(pointer) || regressionLen(pointer) > 1024 || !seen.Insert(pointer) {
			return nil, UsageError{Message: "ValueError"}
		}
		keys := ompKeys(item)
		var valid bool
		if op == "equals" {
			valid = len(keys) == 3 && slices.Contains(keys, "expected")
		} else {
			valid = op == "absent" && len(keys) == 2
		}
		if !valid {
			return nil, UsageError{Message: "ValueError"}
		}
	}
	return checks, nil
}

func regressionName(index int) string {
	if index < 10 {
		return "test_00" + strconv.Itoa(index)
	}
	return "test_0" + strconv.Itoa(index)
}

func regressionFailed(artifact jsonx.Value, checks []jsonx.Value) []string {
	var failed []string
	for i := range len(checks) {
		var check jsonx.Value = checks[i]
		equals := boardDisplay(check, "op", "") == "equals"
		var ok bool
		subject := rvPointer(artifact, boardDisplay(check, "pointer", ""))
		if subject == nil {
			ok = !equals
		} else {
			ok3 := equals
			if ok3 {
				v2 := regressionJSON(*subject)
				v, _ := check.Get("expected")
				ok3 = v2 == regressionJSON(v)
			}
			ok = ok3
		}
		if !ok {
			failed = append(failed, regressionName(i))
		}
	}
	return failed
}

func regressionHash(s string) string {
	return hex.EncodeToString(rt.SHA256([]byte(s)))
}

func regressionReceipt(row RegressionRecord, checks []jsonx.Value, raw string) (jsonx.Value, error) {
	value, err := regressionParse(raw)
	if err != nil {
		return jsonx.Value{}, err
	}
	failed := regressionFailed(value, checks)
	var producer jsonx.Value
	if row.Producer == "" {
		producer = jsonx.Value{}
	} else {
		producer = cockpitStr(regressionHash(row.Producer))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tests", B: cockpitNum(len(checks))}, rt.Tuple2[string, jsonx.Value]{A: "failed", B: outcomeModelList(failed)}, rt.Tuple2[string, jsonx.Value]{A: "artifact_sha", B: cockpitStr(regressionHash(raw))}, rt.Tuple2[string, jsonx.Value]{A: "oracle_sha", B: cockpitStr(regressionHash(row.Oracle))}, rt.Tuple2[string, jsonx.Value]{A: "verifier_sha", B: cockpitStr(regressionV1)}, rt.Tuple2[string, jsonx.Value]{A: "producer_sha", B: producer}, rt.Tuple2[string, jsonx.Value]{A: "project", B: cockpitStr(row.Project)}, rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(row.ID)}}), nil
}

func regressionRecord(h *Host, store string, project, id string) (RegressionRecord, error) {
	if !fileExists(h, store) {
		return RegressionRecord{}, UsageError{Message: "FileNotFoundError"}
	}
	db, err := openDB(store, true)
	if err != nil {
		return RegressionRecord{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	v, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return RegressionRecord{}, err
	}
	if v != 1 {
		return RegressionRecord{}, UsageError{Message: "ValueError"}
	}
	stmt, err := prepareBound(db, "SELECT e.artifact,t.oracle,t.baseline,t.producer,t.red,t.green,c.artifact_sha,c.oracle_sha\n        FROM tasks t JOIN events e ON e.id=t.id JOIN counterexamples c ON c.task=t.id AND c.fingerprint=e.fingerprint\n        WHERE t.id=? AND e.project=? AND t.verifier_sha=?", []Param{ParamText{id}, ParamText{project}, ParamText{regressionV1}})
	if err != nil {
		return RegressionRecord{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v2, err := nextRow(db, stmt)
	if err != nil {
		return RegressionRecord{}, err
	}
	if !v2 {
		return RegressionRecord{}, UsageError{Message: "ValueError"}
	}
	row := RegressionRecord{
		ID:       id,
		Project:  project,
		Original: columnText(stmt, 0),
		Oracle:   columnText(stmt, 1),
		Baseline: columnText(stmt, 2),
		Producer: columnText(stmt, 3),
		Red:      columnText(stmt, 4),
		Green:    columnText(stmt, 5),
	}
	if regressionHash(row.Baseline) != columnText(stmt, 6) || regressionHash(row.Oracle) != columnText(stmt, 7) {
		return RegressionRecord{}, UsageError{Message: "ValueError"}
	}
	return row, nil
}

func regressionMetric(raw string, lane, metric string) (int, error) {
	v, err := regressionParse(raw)
	if err != nil {
		return 0, err
	}
	observation, _ := v.Get("engineering")
	v2, _ := observation.Get(metric)
	count := rt.Or(v2.AsInt(), math.MaxInt)
	if !rt.Equal(hookString(observation, "lane"), new(lane)) || count > 1000000 {
		return 0, UsageError{Message: "ValueError"}
	}
	return count, nil
}

func regressionPredicate(checks []jsonx.Value, lane, metric string, expected int) (string, error) {
	found := false
	name := ""
	for i := range len(checks) {
		var check jsonx.Value = checks[i]
		if boardDisplay(check, "op", "") != "equals" {
			continue
		}
		pointer := boardDisplay(check, "pointer", "")
		if pointer == "/engineering/lane" && rt.Equal(hookString(check, "expected"), new(lane)) {
			found = true
		}
		if pointer == "/engineering/"+metric {
			v, _ := check.Get("expected")
			if rt.Equal(v.AsInt(), new(expected)) {
				name = regressionName(i)
			}
		}
	}
	if !found || name == "" {
		return "", UsageError{Message: "ValueError"}
	}
	return name, nil
}

func transferEvidence(h *Host, row RegressionRecord, candidate string, lesson, lane string) (string, int, error) {
	metric, expected, _, err := transferTaxonomy(lesson)
	if err != nil {
		return "", 0, err
	}
	checks, err := regressionAssertions(row.Oracle)
	if err != nil {
		return "", 0, err
	}
	name, err := regressionPredicate(checks, lane, metric, expected)
	if err != nil {
		return "", 0, err
	}
	v, err := transferFile(h, candidate, 1048576)
	if err != nil {
		return "", 0, err
	}
	artifact := regressionJSON(v)
	red, err := regressionReceipt(row, checks, row.Baseline)
	if err != nil {
		return "", 0, err
	}
	green, err := regressionReceipt(row, checks, artifact)
	if err != nil {
		return "", 0, err
	}
	v2, err := outcomeJudgeStrings(red, "failed")
	if err != nil {
		return "", 0, err
	}
	ok := !slices.Contains(v2, name)
	if !ok {
		v3, err := outcomeJudgeStrings(green, "failed")
		if err != nil {
			return "", 0, err
		}
		ok = !(len(v3) == 0)
	}
	if ok || regressionJSON(red) != row.Red || regressionJSON(green) != row.Green {
		return "", 0, UsageError{Message: "ValueError"}
	}
	v4, err := regressionMetric(row.Original, lane, metric)
	if err != nil {
		return "", 0, err
	}
	v5, err := regressionMetric(row.Baseline, lane, metric)
	if err != nil {
		return "", 0, err
	}
	ok2 := v4 != v5
	if !ok2 {
		v6, err := regressionMetric(artifact, lane, metric)
		if err != nil {
			return "", 0, err
		}
		ok2 = v6 != expected
	}
	if ok2 {
		return "", 0, UsageError{Message: "ValueError"}
	}
	return reviewScoreDigest(tourRows([]jsonx.Value{red, green})), len(checks), nil
}
