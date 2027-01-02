// Written by hand, not translated.
package dmb

import (
	"unsafe"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteThreads keeps idle C thread states, which two calls must never share at the same time.
var sqliteThreads = make(chan *libc.TLS, 16)

func withSqlite[T any](call func(tls *libc.TLS) T) T {
	var tls *libc.TLS
	select {
	case tls = <-sqliteThreads:
	default:
		tls = libc.NewTLS()
	}
	defer func() {
		select {
		case sqliteThreads <- tls:
		default:
			tls.Close()
		}
	}()
	return call(tls)
}

// foreign turns an address in C memory into a pointer.
func foreign[T any](address uintptr) *T { return *(**T)(unsafe.Pointer(&address)) }

// cBytes copies data to C memory and adds a NUL. The caller frees it.
func cBytes(tls *libc.TLS, data []byte) uintptr {
	p := libc.Xmalloc(tls, libc.Tsize_t(len(data)+1))
	if p == 0 {
		panic("out of memory")
	}
	out := unsafe.Slice(foreign[byte](p), len(data)+1)
	copy(out, data)
	out[len(data)] = 0
	return p
}

// withSlot runs call with the address of one C pointer and returns what it left there.
func withSlot(tls *libc.TLS, call func(slot uintptr) int32) (int32, int) {
	slot := cBytes(tls, make([]byte, unsafe.Sizeof(uintptr(0))))
	defer libc.Xfree(tls, slot)
	rc := call(slot)
	return rc, int(*foreign[uintptr](slot))
}

func SqliteOpen(path string, db *[]int, flags int32, vfs int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 {
		name := cBytes(tls, []byte(path))
		defer libc.Xfree(tls, name)
		rc, handle := withSlot(tls, func(slot uintptr) int32 {
			return sqlite3.Xsqlite3_open_v2(tls, name, slot, flags, uintptr(vfs))
		})
		(*db)[0] = handle
		return rc
	})
}

func SqliteClose(db int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_close_v2(tls, uintptr(db)) })
}

func SqliteExec(db int, sql string, callback, arg, failure int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 {
		text := cBytes(tls, []byte(sql))
		defer libc.Xfree(tls, text)
		return sqlite3.Xsqlite3_exec(tls, uintptr(db), text, uintptr(callback), uintptr(arg), uintptr(failure))
	})
}

func SqliteMessage(db int) int {
	return withSqlite(func(tls *libc.TLS) int { return int(sqlite3.Xsqlite3_errmsg(tls, uintptr(db))) })
}

func SqlitePrepare(db int, sql string, n int32, stmt *[]int, tail int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 {
		text := cBytes(tls, []byte(sql))
		defer libc.Xfree(tls, text)
		rc, handle := withSlot(tls, func(slot uintptr) int32 {
			return sqlite3.Xsqlite3_prepare_v2(tls, uintptr(db), text, n, slot, uintptr(tail))
		})
		(*stmt)[0] = handle
		return rc
	})
}

func SqliteStep(stmt int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_step(tls, uintptr(stmt)) })
}

func SqliteFinalize(stmt int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_finalize(tls, uintptr(stmt)) })
}

func SqliteText(stmt int, col int32) int {
	return withSqlite(func(tls *libc.TLS) int { return int(sqlite3.Xsqlite3_column_text(tls, uintptr(stmt), col)) })
}

func SqliteSize(stmt int, col int32) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_column_bytes(tls, uintptr(stmt), col) })
}

func SqliteNumber(stmt int, col int32) int64 {
	return withSqlite(func(tls *libc.TLS) int64 { return sqlite3.Xsqlite3_column_int64(tls, uintptr(stmt), col) })
}

func SqliteReal(stmt int, col int32) float64 {
	return withSqlite(func(tls *libc.TLS) float64 { return sqlite3.Xsqlite3_column_double(tls, uintptr(stmt), col) })
}

// SqliteBindText copies data, so lifetime must be -1 (SQLITE_TRANSIENT).
func SqliteBindText(stmt int, slot int32, data []byte, n int32, lifetime int64) int32 {
	return withSqlite(func(tls *libc.TLS) int32 {
		text := cBytes(tls, data)
		defer libc.Xfree(tls, text)
		return sqlite3.Xsqlite3_bind_text(tls, uintptr(stmt), slot, text, n, uintptr(lifetime))
	})
}

func SqliteBindReal(stmt int, slot int32, value float64) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_bind_double(tls, uintptr(stmt), slot, value) })
}

func SqliteBindInteger(stmt int, slot int32, value int64) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_bind_int64(tls, uintptr(stmt), slot, value) })
}

func SqliteBindNull(stmt int, slot int32) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_bind_null(tls, uintptr(stmt), slot) })
}

func SqliteChanges(db int) int32 {
	return withSqlite(func(tls *libc.TLS) int32 { return sqlite3.Xsqlite3_changes(tls, uintptr(db)) })
}
