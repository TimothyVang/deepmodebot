use rusqlite::{Connection, OpenFlags};
use std::path::Path;

pub fn open_sqlite(path: &Path) -> rusqlite::Result<Connection> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            std::fs::create_dir_all(parent).map_err(|e| {
                rusqlite::Error::SqliteFailure(
                    rusqlite::ffi::Error::new(rusqlite::ffi::SQLITE_CANTOPEN),
                    Some(format!("create_dir_all {}: {e}", parent.display())),
                )
            })?;
        }
    }
    let conn = Connection::open(path)?;
    configure_conn(&conn)?;
    Ok(conn)
}

pub fn open_sqlite_readonly(path: &Path) -> rusqlite::Result<Connection> {
    let conn = Connection::open_with_flags(
        path,
        OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
    )?;
    conn.busy_timeout(std::time::Duration::from_millis(5000))?;
    conn.execute_batch(
        "PRAGMA query_only = ON;
         PRAGMA trusted_schema = OFF;",
    )?;
    Ok(conn)
}

pub fn open_sqlite_in_memory() -> rusqlite::Result<Connection> {
    let conn = Connection::open_in_memory()?;
    configure_conn(&conn)?;
    Ok(conn)
}

fn configure_conn(conn: &Connection) -> rusqlite::Result<()> {
    conn.busy_timeout(std::time::Duration::from_millis(5000))?;
    conn.execute_batch(
        "PRAGMA journal_mode = WAL;
         PRAGMA journal_size_limit = 67108864;
         PRAGMA synchronous = NORMAL;
         PRAGMA foreign_keys = ON;
         PRAGMA temp_store = MEMORY;
         PRAGMA trusted_schema = OFF;",
    )?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sqlite_fts5_and_json_available() {
        let conn = open_sqlite_in_memory().unwrap();
        conn.execute_batch(
            "CREATE VIRTUAL TABLE docs USING fts5(title, body);
             INSERT INTO docs VALUES ('rust', 'low ram engine');",
        )
        .unwrap();
        let hit: String = conn
            .query_row("SELECT title FROM docs WHERE docs MATCH 'ram'", [], |r| r.get(0))
            .unwrap();
        assert_eq!(hit, "rust");
    }

    #[test]
    fn sqlite_pragmas_and_error_propagation() {
        let dir = std::env::temp_dir().join(format!("dmb-db-{}", crate::crypto::random_hex(6)));
        std::fs::create_dir_all(&dir).unwrap();
        let db = dir.join("nested").join("test.db");
        let conn = open_sqlite(&db).unwrap();
        let ts: i64 = conn.query_row("PRAGMA trusted_schema", [], |r| r.get(0)).unwrap();
        let jsl: i64 = conn.query_row("PRAGMA journal_size_limit", [], |r| r.get(0)).unwrap();
        assert_eq!(ts, 0);
        assert_eq!(jsl, 67_108_864);
        conn.execute("CREATE TABLE t (x INTEGER)", []).unwrap();
        drop(conn);

        let ro = open_sqlite_readonly(&db).unwrap();
        let ro_ts: i64 = ro.query_row("PRAGMA trusted_schema", [], |r| r.get(0)).unwrap();
        let ro_qo: i64 = ro.query_row("PRAGMA query_only", [], |r| r.get(0)).unwrap();
        assert_eq!(ro_ts, 0);
        assert_eq!(ro_qo, 1);
        assert!(ro.execute("INSERT INTO t VALUES (1)", []).is_err());
        drop(ro);

        let blocker = dir.join("blocker");
        std::fs::write(&blocker, b"not-a-dir").unwrap();
        assert!(open_sqlite(&blocker.join("sub.db")).is_err());

        let _ = std::fs::remove_dir_all(&dir);
    }
}
