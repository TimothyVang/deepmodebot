package main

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

func openDB(path string) (int, error) {
	handle := rt.Filled[int](1, 0)
	name, err := sys.CString(path)
	if err != nil {
		return 0, DbError{Message: "Invalid database path"}
	}
	var flags int32 = 6
	rc := SqliteOpen(name, &handle, flags, 0)
	if rc != 0 {
		errValue := dbError(handle[0])
		SqliteClose(handle[0])
		return 0, errValue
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
