package dmb

import (
	"encoding/hex"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type TransferConfig struct {
	Action        string
	Store         string
	Project       string
	Lane          string
	Lesson        string
	Task          string
	Failures      string
	Candidate     string
	Bundle        string
	Output        string
	SourceStore   string
	SourceProject string
}

func transferCreateKey(h *Host, store string) ([]byte, error) {
	path := wsReal(h, store) + ".key"
	fd, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
			v, err := transferKey(h, store)
			if err != nil {
				return nil, err
			}
			return v, nil
		}
		return nil, err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	secret, err := h.Random.Bytes(32)
	if err != nil {
		return nil, UsageError{Message: "OSError"}
	}
	if err := h.Fs.WriteAll(fd, secret); err != nil {
		return nil, err
	}
	if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
		return nil, err
	}
	return secret, nil
}

func transferSchema(db int) error {
	if err := execute(db, "PRAGMA busy_timeout=5000; BEGIN IMMEDIATE"); err != nil {
		return err
	}
	version, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return err
	}
	if version != 0 && version != 1 {
		return UsageError{Message: "ValueError"}
	}
	if err := execute(db, `CREATE TABLE IF NOT EXISTS issued (
        receipt TEXT PRIMARY KEY, project TEXT NOT NULL, task TEXT NOT NULL,
        evidence TEXT NOT NULL, payload TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS accepted (
        receipt TEXT PRIMARY KEY, project TEXT NOT NULL, payload TEXT NOT NULL,
        seal TEXT NOT NULL);
        PRAGMA user_version=1`); err != nil {
		return err
	}
	return nil
}

func transferSign(secret []byte, value jsonx.Value) string {
	return hex.EncodeToString(rt.HMAC(secret, []byte(impactCanonical(value, false, false))))
}

func transferIssue(h *Host, db int, cfg TransferConfig, project, proof string, count int) (jsonx.Value, error) {
	stmt, err := prepareBound(db, "SELECT 1 FROM issued WHERE project=? AND task=?", []Param{ParamText{project}, ParamText{cfg.Task}})
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	now := int(h.Clock.Wall().Ns / 1000000000)
	bytesValue, err := h.Random.Bytes(32)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "OSError"}
	}
	id := hex.EncodeToString(bytesValue)
	unsigned := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "version", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "receipt", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "issued", B: cockpitNum(now)}, rt.Tuple2[string, jsonx.Value]{A: "expires", B: cockpitNum(now + transferTtl)}, rt.Tuple2[string, jsonx.Value]{A: "lesson", B: cockpitStr(cfg.Lesson)}, rt.Tuple2[string, jsonx.Value]{A: "lane", B: cockpitStr(cfg.Lane)}, rt.Tuple2[string, jsonx.Value]{A: "confirmed", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "green", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "assertions", B: cockpitNum(count)}, rt.Tuple2[string, jsonx.Value]{A: "threshold", B: cockpitNum(1)}})
	v2, err := transferCreateKey(h, cfg.Store)
	if err != nil {
		return jsonx.Value{}, err
	}
	signature := transferSign(v2, unsigned)
	bundle := tourPut(unsigned, "signature", cockpitStr(signature))
	if err := transferValidate(bundle, now); err != nil {
		return jsonx.Value{}, err
	}
	if err := executeBound(db, "INSERT INTO issued VALUES (?,?,?,?,?)", []Param{ParamText{id}, ParamText{project}, ParamText{cfg.Task}, ParamText{proof}, ParamText{impactCanonical(bundle, false, false)}}); err != nil {
		return jsonx.Value{}, err
	}
	return bundle, nil
}

func transferAccept(h *Host, db int, store, project string, bundle jsonx.Value) (jsonx.Value, error) {
	id := boardDisplay(bundle, "receipt", "")
	stmt, err := prepareBound(db, "SELECT 1 FROM accepted WHERE receipt=?", []Param{ParamText{id}})
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	v2, err := transferCreateKey(h, store)
	if err != nil {
		return jsonx.Value{}, err
	}
	seal := transferSign(v2, tourRows([]jsonx.Value{cockpitStr(project), bundle}))
	if err := executeBound(db, "INSERT INTO accepted VALUES (?,?,?,?)", []Param{ParamText{id}, ParamText{project}, ParamText{impactCanonical(bundle, false, false)}, ParamText{seal}}); err != nil {
		return jsonx.Value{}, err
	}
	v3, _ := bundle.Get("lesson")
	v5 := rt.Tuple2[string, jsonx.Value]{A: "lesson", B: v3}
	v4, _ := bundle.Get("lane")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, rt.Tuple2[string, jsonx.Value]{A: "lane", B: v4}, rt.Tuple2[string, jsonx.Value]{A: "confirmed", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "green", B: cockpitNum(1)}}), nil
}

func transferVerified(h *Host, cfg TransferConfig, source, project string) (jsonx.Value, error) {
	bundle, err := transferFile(h, cfg.Bundle, 4096)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := transferValidate(bundle, int(h.Clock.Wall().Ns/1000000000)); err != nil {
		return jsonx.Value{}, err
	}
	unsigned := decisionFields(bundle)
	unsigned.Remove("signature")
	v, err := transferKey(h, source)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !transferAuthenticated(v, rulesObj(unsigned), boardDisplay(bundle, "signature", "")) {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	db, err := openDB(source, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	v2, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 != 1 {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	stmt, err := prepareBound(db, "SELECT task,evidence FROM issued WHERE receipt=? AND project=? AND payload=?", []Param{ParamText{boardDisplay(bundle, "receipt", "")}, ParamText{project}, ParamText{impactCanonical(bundle, false, false)}})
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v3, err := nextRow(db, stmt)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !v3 {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	row, err := regressionRecord(h, cfg.Failures, project, columnText(stmt, 0))
	if err != nil {
		return jsonx.Value{}, err
	}
	proof, count, err := transferEvidence(h, row, cfg.Candidate, boardDisplay(bundle, "lesson", ""), boardDisplay(bundle, "lane", ""))
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := proof != columnText(stmt, 1)
	if !ok {
		v4, err := isumCount(bundle, "assertions")
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = count != v4
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	return bundle, nil
}

func transferRecord(h *Host, cfg TransferConfig) (_ jsonx.Value, err error) {
	project, err := transferProject(h, cfg.Project)
	if err != nil {
		return jsonx.Value{}, err
	}
	if cfg.Action == "export" {
		bundle, err := transferVerified(h, cfg, cfg.Store, project)
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := leaseWrite(h, cfg.Output, impactCanonical(bundle, false, false), true); err != nil {
			return jsonx.Value{}, err
		}
		return bundle, nil
	}
	var bundle2 jsonx.Value = jsonx.Value{}
	proof := ""
	count := 0
	if cfg.Action == "import" {
		source, err := transferProject(h, cfg.SourceProject)
		if err != nil {
			return jsonx.Value{}, err
		}
		if source == project {
			return jsonx.Value{}, UsageError{Message: "ValueError"}
		}
		v, err := transferVerified(h, cfg, cfg.SourceStore, source)
		if err != nil {
			return jsonx.Value{}, err
		}
		bundle2 = v
	} else {
		row, err := regressionRecord(h, cfg.Failures, project, cfg.Task)
		if err != nil {
			return jsonx.Value{}, err
		}
		digest, n, err := transferEvidence(h, row, cfg.Candidate, cfg.Lesson, cfg.Lane)
		if err != nil {
			return jsonx.Value{}, err
		}
		proof = digest
		count = n
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), cfg.Store)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if err := f2pMkdir(h, parent); err != nil {
		return jsonx.Value{}, err
	}
	db, err := openDB(cfg.Store, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if err := transferSchema(db); err != nil {
		return jsonx.Value{}, err
	}
	var result jsonx.Value
	if cfg.Action == "import" {
		v, err := transferAccept(h, db, cfg.Store, project, bundle2)
		if err != nil {
			return jsonx.Value{}, err
		}
		result = v
	} else {
		v, err := transferIssue(h, db, cfg, project, proof, count)
		if err != nil {
			return jsonx.Value{}, err
		}
		result = v
	}
	if err := execute(db, "COMMIT"); err != nil {
		return jsonx.Value{}, err
	}
	return result, nil
}
