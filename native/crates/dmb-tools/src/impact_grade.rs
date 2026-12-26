use dmb_core::paths::real_path;
use serde::Deserialize;
use serde_json::{json, Value};
use std::{
    collections::BTreeMap,
    fs, io,
    path::{Component, Path, PathBuf},
    sync::LazyLock,
};

static TEST_NAME: LazyLock<regex::Regex> = LazyLock::new(|| {
    regex::Regex::new(r#"(?m)^[\s\x1c-\x1f]*test\([\s\x1c-\x1f]*['"]([^'"\n]+)['"][\s\x1c-\x1f]*,"#)
        .expect("valid impact test name pattern")
});

#[derive(Deserialize)]
struct Tap {
    code: i64,
    stdout: String,
}

#[derive(Deserialize)]
#[serde(tag = "action", rename_all = "snake_case")]
enum Request {
    Grade {
        oracle: String,
        tap: Tap,
    },
    ReadAttempts {
        folders: Vec<PathBuf>,
        oracles: BTreeMap<String, String>,
    },
    Control {
        oracle: String,
        original: Tap,
        reference: Tap,
    },
}

fn recheck(oracle: &str, tap: Tap, stored: &serde_json::Map<String, Value>) -> Result<(), String> {
    let verified = grade(oracle, tap)?;
    if verified.as_object().is_some_and(|fields| {
        fields
            .iter()
            .all(|(key, value)| stored.get(key) == Some(value))
    }) {
        Ok(())
    } else {
        Err("altered verifier output".into())
    }
}

fn redirects(meta: &fs::Metadata) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::fs::MetadataExt;
        const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x400;
        meta.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0
    }
    #[cfg(not(windows))]
    {
        meta.file_type().is_symlink()
    }
}

pub(crate) fn evidence_directory(root: &Path, relative: &Path) -> Result<PathBuf, String> {
    let mut parts = relative.components();
    if parts.next() != Some(Component::Normal(".scratch".as_ref()))
        || parts.as_path().as_os_str().is_empty()
    {
        return Err("expected a repository-relative scratch evidence directory".into());
    }
    let mut path = root.to_path_buf();
    for part in relative.components() {
        let Component::Normal(name) = part else {
            return Err("invalid evidence path component".into());
        };
        if cfg!(windows)
            && (name.as_encoded_bytes().contains(&b':')
                || matches!(name.as_encoded_bytes().last(), Some(b'.' | b' ')))
        {
            return Err("invalid evidence path component".into());
        }
        path.push(name);
        let meta =
            fs::symlink_metadata(&path).map_err(|e| format!("reading evidence directory: {e}"))?;
        if !meta.is_dir() || redirects(&meta) {
            return Err("evidence directory must not redirect".into());
        }
    }
    Ok(path)
}

pub(crate) fn read_artifact(folder: &Path, name: &str) -> Result<Option<Vec<u8>>, String> {
    let path = folder.join(name);
    match fs::symlink_metadata(&path) {
        Ok(meta) if meta.is_file() && !redirects(&meta) => (),
        Ok(_) => return Err(format!("{name} must be a regular evidence file")),
        Err(error) if error.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(format!("reading {name}: {error}")),
    }
    fs::read(path)
        .map(Some)
        .map_err(|error| format!("reading {name}: {error}"))
}

pub(crate) fn read_attempt(
    root: &Path,
    relative: &Path,
    oracles: &BTreeMap<String, String>,
) -> Result<(Value, Option<Value>), String> {
    let folder = evidence_directory(root, relative)?;
    let id = relative
        .file_name()
        .and_then(|name| name.to_str())
        .ok_or("invalid attempt directory")?;
    let started = read_artifact(&folder, "started.json")?.ok_or("missing started.json")?;
    let mut started: serde_json::Map<String, Value> =
        serde_json::from_slice(&started).map_err(|error| error.to_string())?;
    if started.get("attempt").and_then(Value::as_str) != Some(id) {
        return Err("attempt directory changed".into());
    }
    let Some(result) = read_artifact(&folder, "result.json")? else {
        let effort = read_effort(&folder, id, &started)?;
        started.insert("status".into(), json!("abandoned"));
        return Ok((Value::Object(started), effort));
    };
    let row: serde_json::Map<String, Value> =
        serde_json::from_slice(&result).map_err(|error| error.to_string())?;
    if started
        .iter()
        .any(|(key, value)| row.get(key) != Some(value))
    {
        return Err("attempt identity changed".into());
    }
    match row.get("status").and_then(Value::as_str) {
        Some("passed" | "failed") => {
            let oracle = row
                .get("task")
                .and_then(Value::as_str)
                .and_then(|id| oracles.get(id))
                .ok_or("missing attempt oracle")?;
            let code = row
                .get("verifier_exit")
                .and_then(Value::as_i64)
                .ok_or("invalid verifier exit")?;
            let tap =
                read_artifact(&folder, "verification.tap")?.ok_or("missing verification.tap")?;
            let stdout = String::from_utf8(tap).map_err(|error| error.to_string())?;
            recheck(oracle, Tap { code, stdout }, &row)?;
        }
        Some("blocked" | "error" | "contaminated" | "model_drift") => (),
        _ => return Err("invalid stored attempt status".into()),
    }
    let effort = read_effort(&folder, id, &row)?;
    Ok((Value::Object(row), effort))
}

fn read_effort(
    folder: &Path,
    id: &str,
    row: &serde_json::Map<String, Value>,
) -> Result<Option<Value>, String> {
    let Some(data) = read_artifact(folder, "effort.json")? else {
        return Ok(None);
    };
    let mut effort: serde_json::Map<String, Value> =
        serde_json::from_slice(&data).map_err(|error| error.to_string())?;
    let manifest = effort.remove("manifest");
    if manifest.as_ref().and_then(Value::as_str).is_none()
        || manifest.as_ref() != row.get("manifest")
        || effort.remove("attempt").as_ref().and_then(Value::as_str) != Some(id)
    {
        return Err("effort identity changed".into());
    }
    Ok(Some(Value::Object(effort)))
}

fn expected(oracle: &str) -> Vec<&str> {
    let mut names: Vec<_> = TEST_NAME
        .captures_iter(oracle)
        .filter_map(|capture| capture.get(1).map(|name| name.as_str()))
        .collect();
    names.sort_unstable();
    names
}

fn names(rows: &[Value]) -> Vec<&str> {
    let mut names: Vec<_> = rows.iter().filter_map(|row| row["name"].as_str()).collect();
    names.sort_unstable();
    names
}

fn grade(oracle: &str, tap: Tap) -> Result<Value, String> {
    let report = crate::outcome_tap::parse(&tap.stdout, tap.code);
    let names = names(report["results"].as_array().ok_or("missing TAP results")?);
    let expected = expected(oracle);
    let accepted = report["valid"] == true
        && expected.len() >= 2
        && names == expected
        && report["pass"] == expected.len();
    let bytes = serde_json::to_vec(&tap.stdout).map_err(|error| error.to_string())?;
    Ok(
        json!({"status": if accepted { "passed" } else { "failed" }, "oracle_passed": accepted,
        "observed": names, "verifier_exit": tap.code, "tap_sha256": dmb_core::crypto::sha256_hex(&bytes)}),
    )
}

fn checked_control<'a>(tap: Tap, expected: &[&'a str]) -> Result<BTreeMap<&'a str, bool>, String> {
    let report = crate::outcome_tap::parse(&tap.stdout, 0);
    let rows = report["results"].as_array().ok_or("missing TAP results")?;
    if report["valid"] != true
        || !matches!(tap.code, 0 | 1)
        || names(rows) != expected
        || rows.iter().any(|row| row["executed"] != true)
        || (tap.code == 0) != rows.iter().all(|row| row["ok"] == true)
    {
        return Err("incomplete, malformed or inconsistent control".into());
    }
    let by_name: BTreeMap<_, _> = rows
        .iter()
        .filter_map(|row| Some((row["name"].as_str()?, row["ok"] == true)))
        .collect();
    Ok(expected.iter().map(|&name| (name, by_name[name])).collect())
}

fn control(oracle: &str, original: Tap, reference: Tap) -> Result<Value, String> {
    let expected = expected(oracle);
    let maintenance: Vec<_> = expected
        .iter()
        .copied()
        .filter(|name| name.ends_with(" preserves existing behavior"))
        .collect();
    let repair: Vec<_> = expected
        .iter()
        .copied()
        .filter(|name| name.ends_with(" meets requested behavior"))
        .collect();
    if maintenance.is_empty()
        || repair.is_empty()
        || expected.windows(2).any(|pair| pair[0] == pair[1])
    {
        return Err("oracle requires unique named maintenance and repair tests".into());
    }
    let original = checked_control(original, &expected)?;
    let reference = checked_control(reference, &expected)?;
    if !maintenance.iter().all(|name| original[name]) || repair.iter().all(|name| original[name]) {
        return Err("original must pass maintenance and fail repair".into());
    }
    if !reference.values().all(|passed| *passed) {
        return Err("reference must pass all checks".into());
    }
    Ok(
        json!({"maintenance": maintenance, "repair": repair, "original": original, "reference": reference}),
    )
}

pub(crate) fn from_stdin(root: &Path) -> Result<Value, String> {
    let request =
        serde_json::from_reader(std::io::stdin().lock()).map_err(|error| error.to_string())?;
    match request {
        Request::Grade { oracle, tap } => grade(&oracle, tap),
        Request::ReadAttempts { folders, oracles } => {
            let root = real_path(root);
            folders
                .iter()
                .map(|folder| read_attempt(&root, folder, &oracles))
                .collect::<Result<Vec<_>, _>>()
                .and_then(|rows| serde_json::to_value(rows).map_err(|error| error.to_string()))
        }
        Request::Control {
            oracle,
            original,
            reference,
        } => control(&oracle, original, reference),
    }
}
