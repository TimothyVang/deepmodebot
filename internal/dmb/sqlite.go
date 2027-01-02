package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DbError struct {
	Message string
}

func (e DbError) Error() string { return rt.Failure("DbError", e) }

// Copy SQLite-owned text before stepping or closing its statement.
func sqliteText(address, limit int, terminated bool) string {
	if address == 0 {
		return ""
	}
	bytesValue := []byte(nil)
	ptr := sys.Ptr[byte]{Address: address}
	for i := range limit {
		b := ptr.At(i)
		if terminated && b == 0 {
			break
		}
		bytesValue = append(bytesValue, b)
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		v = "Invalid UTF-8"
	}
	return v
}

func dbError(db int) DbError {
	return DbError{Message: sqliteText(SqliteMessage(db), 4096, true)}
}

func openDB(path string, readonly bool) (int, error) {
	handle := rt.Filled[int](1, 0)
	name, err := sys.CString(path)
	if err != nil {
		return 0, DbError{Message: "Invalid database path"}
	}
	var flags int32
	if readonly {
		flags = 1
	} else {
		flags = 6
	}
	rc := SqliteOpen(name, &handle, flags, 0)
	if rc != 0 {
		errValue := dbError(handle[0])
		SqliteClose(handle[0])
		return 0, errValue
	}
	// SQLITE_CANTOPEN: some builds cannot read a closed WAL database through a read-only handle.
	probe, err := sys.CString("PRAGMA schema_version;")
	if err != nil {
		return 0, DbError{Message: "Invalid SQL"}
	}
	if readonly && SqliteExec(handle[0], probe, 0, 0, 0) == 14 {
		SqliteClose(handle[0])
		if SqliteOpen(name, &handle, 2, 0) != 0 {
			errValue2 := dbError(handle[0])
			SqliteClose(handle[0])
			return 0, errValue2
		}
		guard, err := sys.CString("PRAGMA query_only=ON;")
		if err != nil {
			return 0, DbError{Message: "Invalid SQL"}
		}
		if SqliteExec(handle[0], guard, 0, 0, 0) != 0 {
			errValue3 := dbError(handle[0])
			SqliteClose(handle[0])
			return 0, errValue3
		}
	}
	return handle[0], nil
}

func execute(db int, sql string) error {
	query, err := sys.CString(sql)
	if err != nil {
		return DbError{Message: "Invalid SQL"}
	}
	if SqliteExec(db, query, 0, 0, 0) != 0 {
		return dbError(db)
	}
	return nil
}

func prepare(db int, sql string) (int, error) {
	handle := rt.Filled[int](1, 0)
	query, err := sys.CString(sql)
	if err != nil {
		return 0, DbError{Message: "Invalid SQL"}
	}
	if SqlitePrepare(db, query, -1, &handle, 0) != 0 {
		return 0, dbError(db)
	}
	if handle[0] == 0 {
		return 0, DbError{Message: "Empty statement"}
	}
	return handle[0], nil
}

func nextRow(db, stmt int) (bool, error) {
	subject := SqliteStep(stmt)
	switch subject {
	case 100:
		return true, nil
	case 101:
		return false, nil
	default:
		return false, dbError(db)
	}
}

func columnText(stmt int, col int32) string {
	address := SqliteText(stmt, col)
	return sqliteText(address, int(SqliteSize(stmt, col)), false)
}

func scalar(db int, sql string) (int64, error) {
	stmt, err := prepare(db, sql)
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return 0, err
	}
	if !v {
		return 0, DbError{Message: "Expected a row"}
	}
	return SqliteNumber(stmt, 0), nil
}

type Param interface{ isParam() }

type ParamText struct{ Value string }
type ParamReal struct{ Value float64 }
type ParamInteger struct{ Value int64 }
type ParamNull struct{}

func (ParamText) isParam()    {}
func (ParamReal) isParam()    {}
func (ParamInteger) isParam() {}
func (ParamNull) isParam()    {}

func prepareBound(db int, sql string, values []Param) (_ int, err error) {
	stmt, err := prepare(db, sql)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			SqliteFinalize(stmt)
		}
	}()
	for i := range len(values) {
		slot := int32(i + 1)
		var rc int32
		subject := values[i]
		switch kind := subject.(type) {
		case ParamText:
			if len(kind.Value) > 2147483647 {
				return 0, DbError{Message: "SQLite text too long"}
			}
			// An empty slice can have a null address. Supply a trailing byte
			// and an explicit length, with SQLITE_TRANSIENT to copy the text.
			data := []byte(kind.Value)
			data = append(data, 0)
			rc = SqliteBindText(stmt, slot, data, int32(len(kind.Value)), -1)
		case ParamReal:
			rc = SqliteBindReal(stmt, slot, kind.Value)
		case ParamInteger:
			rc = SqliteBindInteger(stmt, slot, kind.Value)
		case ParamNull:
			rc = SqliteBindNull(stmt, slot)
		}
		if rc != 0 {
			return 0, dbError(db)
		}
	}
	return stmt, nil
}

func executeBound(db int, sql string, values []Param) error {
	stmt, err := prepareBound(db, sql, values)
	if err != nil {
		return err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return err
	}
	if v {
		return DbError{Message: "Unexpected result row"}
	}
	return nil
}
