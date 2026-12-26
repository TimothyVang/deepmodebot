use rusqlite::{Connection, OpenFlags, OptionalExtension, Transaction};
use serde_json::{json, Value};
use std::io;
use std::path::Path;
use std::time::Duration;

const USAGE: &str =
    "Usage: dmb verify-control impact-failures --store FILE <summary|task --task ID>\n";

enum DiagnosticError {
    Missing,
    Invalid,
    Io,
    Database,
    Operational,
}

impl From<rusqlite::Error> for DiagnosticError {
    fn from(error: rusqlite::Error) -> Self {
        match error {
            rusqlite::Error::SqliteFailure(code, _)
                if matches!(
                    code.code,
                    rusqlite::ErrorCode::DatabaseCorrupt | rusqlite::ErrorCode::NotADatabase
                ) =>
            {
                Self::Database
            }
            rusqlite::Error::SqliteFailure(..) => Self::Operational,
            _ => Self::Database,
        }
    }
}

impl DiagnosticError {
    fn name(&self) -> &'static str {
        match self {
            Self::Missing => "FileNotFoundError",
            Self::Invalid => "ValueError",
            Self::Io => "OSError",
            Self::Operational => "OperationalError",
            Self::Database => "DatabaseError",
        }
    }
}

struct Arguments<'a> {
    store: Option<&'a str>,
    rest: &'a [String],
}

fn store_argument(args: &[String]) -> Arguments<'_> {
    let mut parsed = Arguments {
        store: None,
        rest: args,
    };
    while let [flag, tail @ ..] = parsed.rest {
        if let Some(path) = flag.strip_prefix("--store=") {
            parsed.store = Some(path);
            parsed.rest = tail;
        } else if let ("--store", [path, rest @ ..]) = (flag.as_str(), tail) {
            if path.starts_with('-') {
                break;
            }
            parsed.store = Some(path);
            parsed.rest = rest;
        } else {
            break;
        }
    }
    parsed
}

pub(crate) fn read_route(args: &[String]) -> bool {
    matches!(
        store_argument(args).rest.first().map(String::as_str),
        Some("summary" | "task")
    )
}

const SUMMARY_SQL: &str = "WITH signatures AS (
    SELECT count(*) AS occurrences, count(DISTINCT project) AS projects
    FROM events GROUP BY fingerprint
) SELECT
    (SELECT count(DISTINCT task) FROM escapes),
    (SELECT count(*) FROM signatures WHERE occurrences > 1),
    (SELECT count(*) FROM signatures WHERE projects > 1),
    (SELECT count(*) FROM counterexamples),
    (SELECT count(*) FROM events),
    (SELECT count(*) FROM tasks WHERE red IS NOT NULL),
    (SELECT count(*) FROM tasks WHERE green IS NOT NULL)";

fn counts(
    [escaped, recurring, cross_project, counterexamples, events, confirmed, regressions]: [u64; 7],
) -> Value {
    json!({"escaped_defects": escaped, "recurring": recurring,
        "cross_project": cross_project, "counterexamples": counterexamples,
        "events": events, "confirmed": confirmed, "regressions": regressions})
}

fn summary(db: &Transaction<'_>) -> Result<Value, DiagnosticError> {
    let values = db.query_row(SUMMARY_SQL, [], |row| {
        let mut values = [0; 7];
        for (index, value) in values.iter_mut().enumerate() {
            *value = row.get(index)?;
        }
        Ok(values)
    })?;
    Ok(counts(values))
}

fn task_summary(db: &Transaction<'_>, task: &str) -> Result<Value, DiagnosticError> {
    let Some((fingerprint, status, coverage)) = db
        .query_row(
            "SELECT fingerprint,
         CASE WHEN green <> '' THEN 'green' WHEN red <> '' THEN 'confirmed' ELSE 'triage' END,
         CASE WHEN producer <> '' THEN 'live-artifact-contract' ELSE 'artifact-contract' END
         FROM tasks JOIN events ON tasks.id=events.id WHERE tasks.id=?1",
            [task],
            |row| {
                Ok((
                    row.get::<_, String>(0)?,
                    row.get::<_, String>(1)?,
                    row.get::<_, String>(2)?,
                ))
            },
        )
        .optional()?
    else {
        return Err(DiagnosticError::Invalid);
    };
    let (occurrences, projects): (u64, u64) = db.query_row(
        "SELECT count(*), count(DISTINCT project) FROM events WHERE fingerprint=?1",
        [&fingerprint],
        |row| Ok((row.get(0)?, row.get(1)?)),
    )?;
    let mut stmt =
        db.prepare("SELECT task FROM counterexamples WHERE fingerprint=?1 ORDER BY task")?;
    let related = stmt
        .query_map([&fingerprint], |row| row.get::<_, String>(0))?
        .collect::<Result<Vec<_>, _>>()?;
    Ok(
        json!({"task": task, "fingerprint": fingerprint, "occurrences": occurrences,
        "projects": projects, "recurring": occurrences > 1, "cross_project": projects > 1,
        "status": status, "counterexamples": related, "coverage": coverage}),
    )
}

fn inspect(store: &Path, task: Option<&str>) -> Result<Value, DiagnosticError> {
    match std::fs::metadata(store) {
        Ok(_) => (),
        Err(error) if error.kind() == io::ErrorKind::NotFound => {
            return match task {
                None => Ok(counts([0; 7])),
                Some(_) => Err(DiagnosticError::Missing),
            };
        }
        Err(_) => return Err(DiagnosticError::Io),
    }
    let mut conn = Connection::open_with_flags(store, OpenFlags::SQLITE_OPEN_READ_ONLY)?;
    conn.busy_timeout(Duration::from_secs(10))?;
    conn.pragma_update(None, "trusted_schema", false)?;
    let db = conn.transaction()?;
    let version: i64 = db.pragma_query_value(None, "user_version", |row| row.get(0))?;
    if version != 1 {
        return Err(DiagnosticError::Invalid);
    }
    match task {
        None => summary(&db),
        Some(task) => task_summary(&db, task),
    }
}

fn parse_task(mut args: &[String]) -> Result<&str, ()> {
    let mut found = None;
    while let [flag, tail @ ..] = args {
        if let Some(id) = flag.strip_prefix("--task=") {
            found = Some(id);
            args = tail;
        } else if let ("--task", [id, rest @ ..]) = (flag.as_str(), tail) {
            if id.starts_with('-') {
                return Err(());
            }
            found = Some(id.as_str());
            args = rest;
        } else {
            return Err(());
        }
    }
    found.ok_or(())
}

pub(crate) fn command(root: &Path, args: &[String]) -> (u8, String, String) {
    let invalid = || (2, String::new(), USAGE.into());
    let Arguments { store, rest } = store_argument(args);
    if matches!(rest, [flag] if flag == "--help" || flag == "-h")
        || matches!(rest, [action, flag] if matches!(action.as_str(), "summary" | "task") && matches!(flag.as_str(), "--help" | "-h"))
    {
        return (0, USAGE.into(), String::new());
    }
    let (Some(store), [action, options @ ..]) = (store, rest) else {
        return invalid();
    };
    let task = match action.as_str() {
        "summary" if options.is_empty() => None,
        "task" => match parse_task(options) {
            Ok(task) => Some(task),
            Err(()) => return invalid(),
        },
        _ => return invalid(),
    };
    match inspect(&root.join(store), task) {
        Ok(report) => (0, format!("{report}\n"), String::new()),
        Err(error) => (
            2,
            String::new(),
            format!("{}\n", json!({"error": error.name(), "operation": action})),
        ),
    }
}
