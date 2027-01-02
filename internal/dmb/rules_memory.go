package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rulesMemory(h *Host, root string) (rt.Map[string, []byte], error) {
	base, err := projectRoot(h, root)
	if err != nil {
		base = root
	}
	path := nativeJoin(nativeJoin(base, ".scratch"), "deepmode-memory.db")
	var data rt.Map[string, []byte]
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return data, nil
	}
	if info.Kind != sys.KindFile {
		return rt.Map[string, []byte]{}, UsageError{Message: "failed to open memory DB " + path + ": not a regular file"}
	}
	db, err := openDB(path, true)
	if err != nil {
		failure := err.(DbError)
		return rt.Map[string, []byte]{}, UsageError{Message: "failed to open memory DB " + path + ": " + failure.Message}
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000"); err != nil {
		return rt.Map[string, []byte]{}, UsageError{Message: "failed to set busy_timeout on " + path}
	}
	stmt, err := prepare(db, "SELECT key, content FROM memories WHERE kind='convention' AND (expires_at IS NULL OR expires_at > (julianday('now')-2440587.5)*86400.0)")
	if err != nil {
		failure := err.(DbError)
		return rt.Map[string, []byte]{}, UsageError{Message: "failed to query memory rules from " + path + ": " + failure.Message}
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		more, err := nextRow(db, stmt)
		if err != nil {
			failure := err.(DbError)
			return rt.Map[string, []byte]{}, UsageError{Message: "failed to read memory rules from " + path + ": " + failure.Message}
		}
		if !more {
			break
		}
		data.Insert("memory:"+columnText(stmt, 0), rulesBytes(columnText(stmt, 1)))
	}
	return data, nil
}

func rulesMemoryTx(db int, key string, data *[]byte, now float64) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if data != nil {
		text, err := rt.Text(*data)
		if err != nil {
			return DbError{Message: "memory convention must be valid UTF-8"}
		}
		digest := contentDigest("convention", text)
		tokens := estimateTokens(key, text, "")
		if err := executeBound(db, "INSERT INTO memories(key,kind,priority,content,tags,source,content_hash,tokens_est,hits,created_at,updated_at,last_accessed,expires_at) VALUES (?1,'convention',0,?2,'','rule-ledger',?3,?4,0,?5,?5,?5,NULL) ON CONFLICT(key) DO UPDATE SET kind='convention',content=?2,content_hash=?3,tokens_est=?4,updated_at=?5,expires_at=NULL", []Param{ParamText{key}, ParamText{text}, ParamText{digest}, ParamInteger{tokens}, ParamReal{now}}); err != nil {
			return err
		}
	} else if err := executeBound(db, "DELETE FROM memories WHERE key=?1 AND kind='convention'", []Param{ParamText{key}}); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func rulesMemoryWrite(h *Host, root, item string, data *[]byte) error {
	var key string
	if strings.HasPrefix(item, "memory:") {
		key = item[7:len(item)]
	} else {
		key = item
	}
	path, err := memoryPath(h, root)
	if err != nil {
		return UsageError{Message: "cannot resolve memory DB under " + root}
	}
	db, err := openDB(path, false)
	if err != nil {
		failure := err.(DbError)
		return UsageError{Message: failure.Message}
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := initSchema(db); err != nil {
		failure := err.(DbError)
		return UsageError{Message: failure.Message}
	}
	if err := rulesMemoryTx(db, key, data, boardNow(h)); err != nil {
		failure := err.(DbError)
		return UsageError{Message: failure.Message}
	}
	return nil
}
