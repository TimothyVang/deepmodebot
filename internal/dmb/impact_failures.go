package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const impactFailuresUsage string = "Usage: dmb verify-control impact-failures --store FILE <summary|task --task ID>\n"

func impactFailureOption(args []string, start int, name string) (*string, int) {
	var value *string
	i := start
	for i < len(args) {
		if strings.HasPrefix(args[i], name+"=") {
			value = new(args[i][len(name)+1:])
			i++
		} else if args[i] == name && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			value = new(args[i+1])
			i += 2
		} else {
			break
		}
	}
	return value, i
}

func impactFailuresReadRoute(args []string) bool {
	_, i := impactFailureOption(args, 0, "--store")
	return i < len(args) && (args[i] == "summary" || args[i] == "task")
}

const impactFailuresSQL string = `WITH signatures AS (
    SELECT count(*) AS occurrences, count(DISTINCT project) AS projects
    FROM events GROUP BY fingerprint
) SELECT
    (SELECT count(DISTINCT task) FROM escapes),
    (SELECT count(*) FROM signatures WHERE occurrences > 1),
    (SELECT count(*) FROM signatures WHERE projects > 1),
    (SELECT count(*) FROM counterexamples),
    (SELECT count(*) FROM events),
    (SELECT count(*) FROM tasks WHERE red IS NOT NULL),
    (SELECT count(*) FROM tasks WHERE green IS NOT NULL)`

type ImpactFailureCounts struct {
	Confirmed       int64 `json:"confirmed"`
	Counterexamples int64 `json:"counterexamples"`
	CrossProject    int64 `json:"cross_project"`
	EscapedDefects  int64 `json:"escaped_defects"`
	Events          int64 `json:"events"`
	Recurring       int64 `json:"recurring"`
	Regressions     int64 `json:"regressions"`
}

func impactFailureSummary(db int) (string, error) {
	stmt, err := prepare(db, impactFailuresSQL)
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
	if !v {
		return "", DbError{Message: "DatabaseError"}
	}
	return jsonx.Encode(ImpactFailureCounts{
		EscapedDefects:  SqliteNumber(stmt, 0),
		Recurring:       SqliteNumber(stmt, 1),
		CrossProject:    SqliteNumber(stmt, 2),
		Counterexamples: SqliteNumber(stmt, 3),
		Events:          SqliteNumber(stmt, 4),
		Confirmed:       SqliteNumber(stmt, 5),
		Regressions:     SqliteNumber(stmt, 6),
	}), nil
}

type ImpactFailureTask struct {
	Counterexamples []string `json:"counterexamples,required"`
	Coverage        string   `json:"coverage,required"`
	CrossProject    bool     `json:"cross_project,required"`
	Fingerprint     string   `json:"fingerprint,required"`
	Occurrences     int64    `json:"occurrences,required"`
	Projects        int64    `json:"projects,required"`
	Recurring       bool     `json:"recurring,required"`
	Status          string   `json:"status,required"`
	Task            string   `json:"task,required"`
}

// Keep the strict text-column contract of the original SQLite reader.
func impactFailureText(stmt int) (string, error) {
	if columnText(stmt, 1) != "text" {
		return "", DbError{Message: "DatabaseError"}
	}
	ptr := sys.Ptr[byte]{Address: SqliteText(stmt, 0)}
	bytesValue := []byte(nil)
	for i := range int(SqliteSize(stmt, 0)) {
		bytesValue = append(bytesValue, ptr.At(i))
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return "", DbError{Message: "DatabaseError"}
	}
	return v, nil
}

func impactFailureTask(db int, task string) (string, error) {
	stmt, err := prepareBound(db, "SELECT fingerprint, typeof(fingerprint),\n         CASE WHEN green <> '' THEN 'green' WHEN red <> '' THEN 'confirmed' ELSE 'triage' END,\n         CASE WHEN producer <> '' THEN 'live-artifact-contract' ELSE 'artifact-contract' END\n         FROM tasks JOIN events ON tasks.id=events.id WHERE tasks.id=?1", []Param{ParamText{task}})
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
	if !v {
		return "", DbError{Message: "ValueError"}
	}
	fingerprint, err := impactFailureText(stmt)
	if err != nil {
		return "", err
	}
	counts, err := prepareBound(db, "SELECT count(*), count(DISTINCT project) FROM events WHERE fingerprint=?1", []Param{ParamText{fingerprint}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(counts)
	}()
	v2, err := nextRow(db, counts)
	if err != nil {
		return "", err
	}
	if !v2 {
		return "", DbError{Message: "DatabaseError"}
	}
	occurrences := SqliteNumber(counts, 0)
	projects := SqliteNumber(counts, 1)
	examples, err := prepareBound(db, "SELECT task, typeof(task) FROM counterexamples WHERE fingerprint=?1 ORDER BY task", []Param{ParamText{fingerprint}})
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(examples)
	}()
	var related []string
	for {
		v3, err := nextRow(db, examples)
		if err != nil {
			return "", err
		}
		if !v3 {
			break
		}
		v4, err := impactFailureText(examples)
		if err != nil {
			return "", err
		}
		related = append(related, v4)
	}
	return jsonx.Encode(ImpactFailureTask{
		Task:            task,
		Fingerprint:     fingerprint,
		Occurrences:     occurrences,
		Projects:        projects,
		Recurring:       occurrences > 1,
		CrossProject:    projects > 1,
		Status:          columnText(stmt, 2),
		Coverage:        columnText(stmt, 3),
		Counterexamples: related,
	}), nil
}

func impactFailureQuery(db int, task *string) (string, error) {
	if err := execute(db, "PRAGMA busy_timeout=10000; PRAGMA trusted_schema=OFF; BEGIN"); err != nil {
		return "", err
	}
	defer func() {
		_ = execute(db, "ROLLBACK")
	}()
	v, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return "", err
	}
	if v != 1 {
		return "", DbError{Message: "ValueError"}
	}
	if task != nil {
		v2, err := impactFailureTask(db, *task)
		if err != nil {
			return "", err
		}
		return v2, nil
	}
	v3, err := impactFailureSummary(db)
	if err != nil {
		return "", err
	}
	return v3, nil
}

func impactFailureInspect(h *Host, path string, task *string) (string, error) {
	if _, err := h.Fs.Stat(path); err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			if task == nil {
				return jsonx.Encode(ImpactFailureCounts{}), nil
			}
			return "", DbError{Message: "FileNotFoundError"}
		}
		if _, ok := err.(sys.IoError); ok {
			return "", DbError{Message: "OSError"}
		}
	}
	db, err := openDB(path, true)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	v, err := impactFailureQuery(db, task)
	if err != nil {
		return "", err
	}
	return v, nil
}

func impactFailureError(message string) string {
	diagnostics := []string{"FileNotFoundError", "ValueError", "OSError", "DatabaseError"}
	if slices.Contains(diagnostics, message) {
		return message
	}
	if strings.Contains(message, "not a database") || strings.Contains(message, "database disk image is malformed") || strings.HasPrefix(message, "malformed database schema") {
		return "DatabaseError"
	}
	return "OperationalError"
}

func impactFailures(h *Host, root string, args []string) (int32, string, string) {
	store, i := impactFailureOption(args, 0, "--store")
	action, _ := rt.At(args, i)
	help := []string{"--help", "-h"}
	if (len(args) == i+1 || len(args) == i+2 && (action == "summary" || action == "task")) && slices.Contains(help, args[len(args)-1]) {
		return 0, impactFailuresUsage, ""
	}
	if store == nil {
		return 2, "", impactFailuresUsage
	}
	file := *store
	var task *string
	if action == "task" {
		id, end := impactFailureOption(args, i+1, "--task")
		if end != len(args) || id == nil {
			return 2, "", impactFailuresUsage
		}
		task = id
	} else if action != "summary" || i+1 != len(args) {
		return 2, "", impactFailuresUsage
	}
	report, err := impactFailureInspect(h, nativeJoin(root, file), task)
	if err != nil {
		failure := err.(DbError)
		errorValue := impactFailureError(failure.Message)
		return 2, "", `{"error":"` + errorValue + `","operation":"` + action + "\"}\n"
	}
	return 0, report + "\n", ""
}
