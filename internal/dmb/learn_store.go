package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const learnChildEnvValue string = "DMB_LEARN_CHILD"

const learnSchema string = `
CREATE TABLE IF NOT EXISTS files(path TEXT PRIMARY KEY, offset INTEGER NOT NULL, session TEXT NOT NULL, cwd TEXT NOT NULL, skip INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS turns(id INTEGER PRIMARY KEY, key TEXT NOT NULL UNIQUE, harness TEXT NOT NULL, session TEXT NOT NULL, cwd TEXT NOT NULL,
  at TEXT NOT NULL, prompt TEXT NOT NULL, reply TEXT NOT NULL, body TEXT NOT NULL, deep INTEGER NOT NULL, state TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS turns_session ON turns(session, at);
CREATE INDEX IF NOT EXISTS turns_body ON turns(body, at);
CREATE INDEX IF NOT EXISTS turns_state ON turns(state, at);
CREATE TABLE IF NOT EXISTS cases(id INTEGER PRIMARY KEY, title TEXT NOT NULL, struggle TEXT NOT NULL, cause TEXT NOT NULL,
  state TEXT NOT NULL, solution TEXT NOT NULL, updated TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS evidence(case_id INTEGER NOT NULL REFERENCES cases(id), turn_id INTEGER NOT NULL REFERENCES turns(id),
  kind TEXT NOT NULL, quote TEXT NOT NULL, PRIMARY KEY(case_id, turn_id, kind));
CREATE TABLE IF NOT EXISTS lessons(id INTEGER PRIMARY KEY, case_id INTEGER NOT NULL REFERENCES cases(id), text TEXT NOT NULL,
  triggers TEXT NOT NULL, scope TEXT NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
  replay TEXT NOT NULL DEFAULT '', always INTEGER NOT NULL DEFAULT 0, risky INTEGER NOT NULL DEFAULT 0, created TEXT NOT NULL, live_at TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS shown(lesson_id INTEGER NOT NULL, session TEXT NOT NULL, at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS runs(id INTEGER PRIMARY KEY, kind TEXT NOT NULL, model TEXT NOT NULL, at TEXT NOT NULL, ok INTEGER NOT NULL,
  input INTEGER NOT NULL, output INTEGER NOT NULL, note TEXT NOT NULL);
`

type LearnConfig struct {
	On         bool   `json:"on"`
	Repo       string `json:"repo"`
	Rules      string `json:"rules"`
	DailyCalls int    `json:"daily_calls"`
	Finder     string `json:"finder"`
	Challenger string `json:"challenger"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LearnConfig) SetDefaults() {
	v.DailyCalls = 60
	v.Finder = "anthropic/claude-opus-5-6"
	v.Challenger = "openai-codex/gpt-6.2-sol"
}

func learnDir(h *Host) string {
	return nativeJoin(deepmodebotHome(h), "learn")
}

func learnFile(h *Host, name string) string {
	return nativeJoin(learnDir(h), name)
}

func learnConfig(h *Host) LearnConfig {
	raw, err := h.Fs.ReadText(learnFile(h, "config.json"))
	if err != nil {
		raw = "{}"
	}
	v, err := jsonx.Decode[LearnConfig](raw)
	if err != nil {
		v = LearnConfig{DailyCalls: 60, Finder: "anthropic/claude-opus-5-6", Challenger: "openai-codex/gpt-6.2-sol"}
	}
	return v
}

func learnWrite(h *Host, name, text string) error {
	path := learnFile(h, name)
	if err := h.Fs.MakeDirAll(learnDir(h)); err != nil {
		return DbError{Message: "cannot create " + learnDir(h)}
	}
	if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
		return DbError{Message: "cannot write " + path}
	}
	return nil
}

func learnOpen(h *Host) (_ int, err error) {
	if err := h.Fs.MakeDirAll(learnDir(h)); err != nil {
		return 0, DbError{Message: "cannot create " + learnDir(h)}
	}
	db, err := openDB(learnFile(h, "learn.db"), false)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			SqliteClose(db)
		}
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;"); err != nil {
		return 0, err
	}
	if err := execute(db, learnSchema); err != nil {
		return 0, err
	}
	return db, nil
}

func learnRows(db int, sql string, values []Param, cols int32) ([][]string, error) {
	stmt, err := prepareBound(db, sql, values)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows [][]string
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		var row []string
		for col := range cols {
			row = append(row, columnText(stmt, col))
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func learnText(db int, sql string, values []Param) (string, error) {
	rows, err := learnRows(db, sql, values, 1)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0][0], nil
}

func learnCount(db int, sql string, values []Param) (int64, error) {
	v, err := learnText(db, sql, values)
	if err != nil {
		return 0, err
	}
	v2, _ := rt.ParseInt(v, int64(math.MaxInt64))
	return v2, nil
}

func learnNow(h *Host) string {
	return traceIso(h.Clock.Wall())
}

// The time some hours before now, in the same text form as the stored times.
func learnAgo(h *Host, hours int) string {
	now := h.Clock.Wall()
	return traceIso(rt.Timestamp{Ns: now.Ns - int64(hours*3600000000000)})
}

func learnSquash(text string) string {
	return strings.Join(rt.Fields(rt.AsciiLower(text)), " ")
}

func learnClip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:rt.FloorCharBoundary(text, limit)] + " [...]"
}

// The end of a reply says what was finished, so a long one keeps its tail.
func learnTail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return "[...] " + text[rt.FloorCharBoundary(text, len(text)-limit):len(text)]
}
