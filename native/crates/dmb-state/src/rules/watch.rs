use super::*;

fn watch_state_dir() -> PathBuf {
    user_home().join(".deepmodebot")
}

fn watch_log(event: &str, mut fields: serde_json::Map<String, Value>) {
    fields.insert("at".into(), json!(now_iso8601()));
    fields.insert("event".into(), json!(event));
    let dir = watch_state_dir();
    if fs::create_dir_all(&dir).is_ok() {
        if let Ok(mut f) = OpenOptions::new()
            .create(true)
            .append(true)
            .open(dir.join("rules-watch.log"))
        {
            let _ = writeln!(f, "{}", Value::Object(fields));
        }
    }
}

fn load_json_obj(path: &Path) -> serde_json::Map<String, Value> {
    fs::read_to_string(path)
        .ok()
        .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        .and_then(|v| v.as_object().cloned())
        .unwrap_or_default()
}

fn save_json_obj(path: &Path, data: &serde_json::Map<String, Value>) {
    let encoded = Value::Object(data.clone()).to_string();
    let _ = atomic_write_bytes(path, encoded.as_bytes());
}

fn watch_file_sha(path: &Path, cache: &mut serde_json::Map<String, Value>, rel: &str) -> Option<String> {
    let meta = fs::symlink_metadata(path).ok()?;
    let size = meta.len() as i64;
    let mtime_ns = meta
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_nanos() as i64)
        .unwrap_or(0);
    if let Some(arr) = cache.get(rel).and_then(Value::as_array) {
        if arr.len() == 3
            && arr[0].as_i64() == Some(size)
            && arr[1].as_i64() == Some(mtime_ns)
        {
            if let Some(s) = arr[2].as_str() {
                return Some(s.to_string());
            }
        }
    }
    let data = if meta.file_type().is_symlink() {
        fs::read_link(path).ok()?.to_string_lossy().as_bytes().to_vec()
    } else if meta.is_file() {
        eol_norm(fs::read(path).ok()?)
    } else {
        return None;
    };
    let sha = sha256_hex(&data);
    cache.insert(rel.to_string(), json!([size, mtime_ns, sha]));
    Some(sha)
}

fn watch_user_entry() -> Value {
    let home = user_home();
    let mut entry = json!({
        "scope": "user",
        "root": home.to_string_lossy(),
        "label": "~",
        "changes": [],
        "problem": "",
        "initialized": false,
        "files": 0,
    });
    let src = Source::new(&home, SourceMode::Work);
    let Some(raw) = src.read(LEDGER_REL) else {
        entry["files"] = json!(rule_files(&src).len());
        return entry;
    };
    entry["initialized"] = json!(true);
    let ledger = match parse_ledger(&raw) {
        Ok(l) => l,
        Err(exc) => {
            entry["problem"] = json!(exc);
            return entry;
        }
    };
    let cache_path = home.join(STORE_REL).join("hash-cache.json");
    let mut cache = load_json_obj(&cache_path);
    let approved = approved_map(&ledger);
    let mut present = HashSet::new();
    let mut changes: Vec<Value> = Vec::new();
    for rel in rule_files(&src) {
        let p = home.join(&rel);
        if let Some(appr_sha) = approved.get(&rel) {
            if let Some(sha) = watch_file_sha(&p, &mut cache, &rel) {
                present.insert(rel.clone());
                if &sha != appr_sha {
                    changes.push(json!({"kind": "changed", "item": rel, "sha": sha}));
                }
            }
            continue;
        }
        let Ok(meta) = fs::symlink_metadata(&p) else {
            continue;
        };
        let mtime_ns = meta
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        present.insert(rel.clone());
        changes.push(json!({
            "kind": "new",
            "item": rel,
            "sha": format!("{}:{mtime_ns}", meta.len()),
        }));
    }
    cache.retain(|k, _| approved.contains_key(k));
    save_json_obj(&cache_path, &cache);

    for rel in approved.keys() {
        if !present.contains(rel) {
            changes.push(json!({"kind": "removed", "item": rel, "sha": ""}));
        }
    }
    changes.sort_by(|a, b| {
        let ak = (a["item"].as_str().unwrap_or(""), a["kind"].as_str().unwrap_or(""));
        let bk = (b["item"].as_str().unwrap_or(""), b["kind"].as_str().unwrap_or(""));
        ak.cmp(&bk)
    });
    for prop in load_proposals(&home) {
        changes.push(json!({
            "kind": "proposal",
            "item": prop["item"],
            "sha": prop.get("id").and_then(Value::as_str).unwrap_or(""),
        }));
    }
    entry["changes"] = Value::Array(changes);
    entry
}

fn watch_repo_entry(root: &Path) -> Option<Value> {
    let st = status(root).ok()?;
    if !st.get("enabled").and_then(Value::as_bool).unwrap_or(false) {
        return None;
    }
    let mut changes = Vec::new();
    if let Some(items) = st.get("items").and_then(Value::as_array) {
        for row in items {
            let state = row.get("state").and_then(Value::as_str).unwrap_or("");
            if state != "approved" {
                let ids = row
                    .get("ids")
                    .and_then(Value::as_array)
                    .map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(","))
                    .unwrap_or_default();
                changes.push(json!({
                    "kind": state,
                    "item": row["item"],
                    "sha": ids,
                }));
            }
        }
    }
    if let Some(props) = st.get("proposals").and_then(Value::as_array) {
        for p in props {
            changes.push(json!({
                "kind": "proposal",
                "item": p["item"],
                "sha": p.get("id").and_then(Value::as_str).unwrap_or(""),
            }));
        }
    }
    let root_s = root.to_string_lossy().into_owned();
    Some(json!({
        "scope": "repo",
        "root": root_s,
        "label": root_s,
        "changes": changes,
        "problem": st.get("problem").and_then(Value::as_str).unwrap_or(""),
        "initialized": true,
        "files": st.get("items").and_then(Value::as_array).map(|a| a.len()).unwrap_or(0),
    }))
}

pub fn watch_collect(cwd: Option<&Path>) -> Vec<Value> {
    let mut entries = vec![watch_user_entry()];
    let mut roots: BTreeMap<String, PathBuf> = BTreeMap::new();
    for p in registered_repos() {
        roots.insert(norm_compare_key(&p), p);
    }
    if let Some(c) = cwd {
        let here = project_root(c);
        if !is_user_root(&here) && ledger_enabled(&here) {
            roots.entry(norm_compare_key(&here)).or_insert(here);
        }
    }
    for root in roots.into_values() {
        if root.is_dir() {
            if let Some(e) = watch_repo_entry(&root) {
                entries.push(e);
            }
        }
    }
    entries
}

pub fn watch_summary(entries: &[Value]) -> Value {
    let mut changes: Vec<(&Value, &Value)> = Vec::new();
    let mut problems: Vec<&Value> = Vec::new();
    let mut uninit: Option<&Value> = None;
    for e in entries {
        if let Some(arr) = e.get("changes").and_then(Value::as_array) {
            for c in arr {
                changes.push((e, c));
            }
        }
        if !e.get("problem").and_then(Value::as_str).unwrap_or("").is_empty() {
            problems.push(e);
        }
        if uninit.is_none()
            && e.get("scope").and_then(Value::as_str) == Some("user")
            && !e.get("initialized").and_then(Value::as_bool).unwrap_or(false)
        {
            uninit = Some(e);
        }
    }

    let mut lines = Vec::new();
    let mut review = Vec::new();
    if !changes.is_empty() {
        lines.push(format!(
            "{} agent rule change(s) you have not approved:",
            changes.len()
        ));
        for (e, c) in changes.iter().take(SHOWN_ITEMS) {
            let kind = c.get("kind").and_then(Value::as_str).unwrap_or("");
            let item = c.get("item").and_then(Value::as_str).unwrap_or("");
            let shown = if e.get("scope").and_then(Value::as_str) == Some("user") {
                format!("~/{item}")
            } else {
                format!("{}: {item}", e.get("label").and_then(Value::as_str).unwrap_or(""))
            };
            lines.push(format!("  {kind:<8} {shown}"));
        }
        if changes.len() > SHOWN_ITEMS {
            lines.push(format!("  ... and {} more", changes.len() - SHOWN_ITEMS));
        }
        if changes
            .iter()
            .any(|(e, _)| e.get("scope").and_then(Value::as_str) == Some("user"))
        {
            review.push("deepmodebot rules review --user".to_string());
        }
        for e in entries {
            if e.get("scope").and_then(Value::as_str) == Some("repo")
                && e.get("changes")
                    .and_then(Value::as_array)
                    .is_some_and(|a| !a.is_empty())
            {
                review.push(format!(
                    "deepmodebot rules review --root \"{}\"",
                    e.get("root").and_then(Value::as_str).unwrap_or("")
                ));
            }
        }
    }
    for e in &problems {
        lines.push(format!(
            "Rule ledger problem in {}: {}",
            e.get("label").and_then(Value::as_str).unwrap_or(""),
            e.get("problem").and_then(Value::as_str).unwrap_or("")
        ));
    }
    if let Some(u) = uninit {
        let files = u.get("files").and_then(Value::as_u64).unwrap_or(0);
        lines.push(format!(
            "Your {files} user-level agent rules (~/.omp, ~/.claude, ~/.codex, ~/.gemini, ~/.agents) are not under review yet, so changes to them go unnoticed."
        ));
        review.push("deepmodebot rules init --user".to_string());
    }
    if lines.is_empty() {
        return json!({
            "pending": 0,
            "message": "",
            "agent_note": "",
            "status": "",
            "fingerprint": "",
        });
    }
    let mut message = format!("deepmodebot: {}", lines.join("\n"));
    if !review.is_empty() {
        let mut dedup = Vec::new();
        let mut seen = HashSet::new();
        for r in review {
            if seen.insert(r.clone()) {
                dedup.push(r);
            }
        }
        message.push_str(&format!("\nIn your own terminal: {}", dedup.join(" ; ")));
    }
    let count = changes.len();
    let status = if count > 0 {
        format!("⚠ {count} unapproved agent rule change(s)")
    } else if !problems.is_empty() {
        "⚠ agent rule ledger problem".to_string()
    } else {
        "⚠ user agent rules not reviewed".to_string()
    };
    let agent_note = format!(
        "{message}\nAgents never change agent rule files themselves. Tell the user about this notice, and propose rule changes with `dmb rules propose` instead of writing them."
    );
    let mut blob_lines: Vec<String> = changes
        .iter()
        .map(|(e, c)| {
            format!(
                "{}|{}|{}|{}",
                e["root"].as_str().unwrap_or(""),
                c["kind"].as_str().unwrap_or(""),
                c["item"].as_str().unwrap_or(""),
                c["sha"].as_str().unwrap_or("")
            )
        })
        .collect();
    blob_lines.sort();
    for e in &problems {
        blob_lines.push(format!(
            "problem|{}|{}",
            e["root"].as_str().unwrap_or(""),
            e["problem"].as_str().unwrap_or("")
        ));
    }
    if uninit.is_some() {
        blob_lines.push("uninitialized".to_string());
    }
    let fp = sha256_hex(blob_lines.join("\n").as_bytes());
    json!({
        "pending": count,
        "message": message,
        "agent_note": agent_note,
        "status": status,
        "fingerprint": fp,
    })
}

fn notify_sink_path() -> Option<String> {
    #[cfg(test)]
    if let Some(p) = TEST_SINK_OVERRIDE.with(|c| c.borrow().clone()) {
        return Some(p.to_string_lossy().into_owned());
    }
    env::var("DEEPMODEBOT_NOTIFY_SINK")
        .ok()
        .filter(|s| !s.trim().is_empty())
}

fn sink_notify(channel: &str, mut fields: serde_json::Map<String, Value>) -> bool {
    let Some(path) = notify_sink_path() else {
        return false;
    };
    fields.insert("channel".into(), json!(channel));
    if let Some(parent) = Path::new(&path).parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&path) {
        let _ = writeln!(f, "{}", Value::Object(fields));
    }
    true
}

fn send_toast(title: &str, body: &str) -> bool {
    let mut m = serde_json::Map::new();
    m.insert("title".into(), json!(title));
    m.insert("body".into(), json!(body));
    if sink_notify("toast", m) {
        return true;
    }
    let body_cap: String = body.chars().take(400).collect();
    #[cfg(windows)]
    {
        let exe = which("powershell.exe").or_else(|| which("powershell"));
        let Some(ps) = exe else {
            return false;
        };
        let script = r#"
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$t = [Security.SecurityElement]::Escape($env:DMB_TOAST_TITLE)
$b = [Security.SecurityElement]::Escape($env:DMB_TOAST_BODY)
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$b</text></binding></visual></toast>")
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:DMB_TOAST_APP).Show([Windows.UI.Notifications.ToastNotification]::new($x))
"#;
        let mut cmd = new_command(&ps.to_string_lossy());
        cmd.args([
            "-NoProfile",
            "-NonInteractive",
            "-WindowStyle",
            "Hidden",
            "-Command",
            script,
        ])
        .env("DMB_TOAST_TITLE", title)
        .env("DMB_TOAST_BODY", &body_cap)
        .env(
            "DMB_TOAST_APP",
            r"{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe",
        )
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
        cmd.spawn().is_ok()
    }
    #[cfg(target_os = "macos")]
    {
        let res = run_cmd_full(
            "osascript",
            &[
                "-e",
                "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run",
                title,
                &body_cap,
            ],
            None,
            None,
            None,
        );
        res.code == 0
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        if which("notify-send").is_none() {
            return false;
        }
        run_cmd_full("notify-send", &[title, &body_cap], None, None, None).code == 0
    }
}

fn orca_notify(entries: &[Value], notice: &Value, cwd: Option<&Path>, fresh: bool) -> Vec<String> {
    let status = notice.get("status").and_then(Value::as_str).unwrap_or("");
    let short = status.trim_start_matches('⚠').trim();
    let msg = notice.get("message").and_then(Value::as_str).unwrap_or("");
    let comment = if msg.is_empty() {
        String::new()
    } else {
        format!("{ORCA_PREFIX} {short}. Run `deepmodebot rules review --user` (or in the repo) to decide.")
    };
    if notify_sink_path().is_some() {
        let mut m = serde_json::Map::new();
        m.insert("comment".into(), json!(comment));
        m.insert(
            "cwd".into(),
            json!(cwd.map(|p| p.to_string_lossy().into_owned()).unwrap_or_default()),
        );
        m.insert("unread".into(), json!(fresh && !comment.is_empty()));
        sink_notify("orca", m);
        return Vec::new();
    }
    if which("orca").is_none() {
        return Vec::new();
    }
    let res = run_cmd_full("orca", &["worktree", "list", "--json"], None, None, None);
    let Ok(data) = serde_json::from_str::<Value>(&res.stdout) else {
        return Vec::new();
    };
    let result = data.get("result").unwrap_or(&data);
    let rows: Vec<&Value> = result
        .get("worktrees")
        .and_then(Value::as_array)
        .or_else(|| result.as_array())
        .map(|a| {
            a.iter()
                .filter(|w| {
                    w.get("path").and_then(Value::as_str).is_some_and(|p| !p.is_empty())
                        && !w.get("isArchived").and_then(Value::as_bool).unwrap_or(false)
                })
                .collect()
        })
        .unwrap_or_default();
    let mut targets: HashSet<String> = HashSet::new();
    if !msg.is_empty() {
        for e in entries {
            let has_any = e.get("changes").and_then(Value::as_array).is_some_and(|a| !a.is_empty())
                || !e.get("problem").and_then(Value::as_str).unwrap_or("").is_empty()
                || !e.get("initialized").and_then(Value::as_bool).unwrap_or(true);
            if !has_any {
                continue;
            }
            if e.get("scope").and_then(Value::as_str) == Some("repo") {
                let eroot = Path::new(e.get("root").and_then(Value::as_str).unwrap_or(""));
                for w in &rows {
                    let wp = Path::new(w.get("path").and_then(Value::as_str).unwrap_or(""));
                    if norm_compare_key(wp) == norm_compare_key(eroot) {
                        if let Some(id) = w.get("id").and_then(Value::as_str) {
                            targets.insert(id.to_string());
                        }
                    }
                }
            } else {
                let here: Vec<&Value> = rows
                    .iter()
                    .copied()
                    .filter(|w| {
                        cwd.is_some_and(|c| {
                            dmb_core::paths::inside(
                                c,
                                Path::new(w.get("path").and_then(Value::as_str).unwrap_or("")),
                            )
                        })
                    })
                    .collect();
                let chosen = if !here.is_empty() {
                    here
                } else {
                    rows.iter()
                        .copied()
                        .max_by_key(|w| w.get("lastActivityAt").and_then(Value::as_i64).unwrap_or(0))
                        .into_iter()
                        .collect()
                };
                for w in chosen {
                    if let Some(id) = w.get("id").and_then(Value::as_str) {
                        targets.insert(id.to_string());
                    }
                }
            }
        }
    }
    let mut marked = Vec::new();
    for w in rows {
        let Some(id) = w.get("id").and_then(Value::as_str) else {
            continue;
        };
        let current = w.get("comment").and_then(Value::as_str).unwrap_or("");
        let ours = current.starts_with(ORCA_PREFIX);
        let selector = format!("id:{id}");
        if targets.contains(id) {
            let mut args = vec!["worktree", "set", "--worktree", &selector];
            if fresh {
                args.push("--unread");
            }
            if (current.is_empty() || ours) && current != comment {
                args.push("--comment");
                args.push(&comment);
            }
            if args.len() > 4 {
                args.push("--json");
                let _ = run_cmd_full("orca", &args, None, None, None);
            }
            if let Some(p) = w.get("path").and_then(Value::as_str) {
                marked.push(p.to_string());
            }
        } else if ours {
            let _ = run_cmd_full(
                "orca",
                &["worktree", "set", "--worktree", &selector, "--comment", "", "--json"],
                None,
                None,
                None,
            );
        }
    }
    marked
}

pub fn watch_check(cwd: Option<&Path>, channels: &HashSet<String>) -> Value {
    let entries = watch_collect(cwd);
    let mut notice = watch_summary(&entries);
    notice
        .as_object_mut()
        .expect("checked invariant")
        .insert("entries".into(), Value::Array(entries.clone()));
    let state_path = watch_state_dir().join("rules-watch-state.json");
    let mut state = load_json_obj(&state_path);
    let fp = notice
        .get("fingerprint")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    let msg = notice
        .get("message")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    if channels.contains("toast") {
        let last_fp = state.get("fingerprint").and_then(Value::as_str).unwrap_or("");
        let last_ts = state.get("toasted_at").and_then(Value::as_f64).unwrap_or(0.0);
        let due = !fp.is_empty()
            && (last_fp != fp || (now_f64() - last_ts) > TOAST_REPEAT_SECONDS);
        if due {
            let body = msg.strip_prefix("deepmodebot: ").unwrap_or(&msg);
            if send_toast("deepmodebot: agent rules need your review", body) {
                state.insert("fingerprint".into(), json!(fp));
                state.insert("toasted_at".into(), json!(now_f64()));
                notice
                    .as_object_mut()
                    .expect("checked invariant")
                    .insert("toasted".into(), json!(true));
            }
        } else if fp.is_empty() {
            state.remove("fingerprint");
            state.remove("toasted_at");
        }
    }
    if channels.contains("orca") {
        let last_orca_fp = state
            .get("orca_fingerprint")
            .and_then(Value::as_str)
            .unwrap_or("");
        let marked = orca_notify(&entries, &notice, cwd, last_orca_fp != fp);
        notice
            .as_object_mut()
            .expect("checked invariant")
            .insert("orca".into(), json!(marked));
        state.insert("orca_fingerprint".into(), json!(fp));
    }
    if !channels.is_empty() {
        save_json_obj(&state_path, &state);
    }
    if !msg.is_empty() && !channels.is_empty() {
        let mut fields = serde_json::Map::new();
        fields.insert("pending".into(), notice["pending"].clone());
        fields.insert("fingerprint".into(), json!(fp));
        let mut ch: Vec<String> = channels.iter().cloned().collect();
        ch.sort();
        fields.insert("channels".into(), json!(ch));
        watch_log("notice", fields);
    }
    notice
}

pub fn notify_blocked(reason: &str, cwd: &str) {
    let mut fields = serde_json::Map::new();
    fields.insert("reason".into(), json!(reason));
    fields.insert("cwd".into(), json!(cwd));
    watch_log("blocked", fields);

    let state_path = watch_state_dir().join("rules-watch-state.json");
    let mut state = load_json_obj(&state_path);
    let key = sha256_hex(reason.as_bytes())[..16].to_string();
    let now = now_f64();
    let mut last: serde_json::Map<String, Value> = state
        .get("blocked")
        .and_then(Value::as_object)
        .cloned()
        .unwrap_or_default();
    if let Some(prev) = last.get(&key).and_then(Value::as_f64) {
        if now - prev < BLOCK_REPEAT_SECONDS {
            return;
        }
    }
    let head = reason
        .split(". ")
        .next()
        .unwrap_or(reason)
        .strip_prefix("deepmodebot rule approval: ")
        .unwrap_or(reason);
    send_toast("deepmodebot blocked an agent rule change", head);
    last.retain(|_, v| v.as_f64().is_some_and(|t| now - t < BLOCK_REPEAT_SECONDS));
    last.insert(key, json!(now));
    state.insert("blocked".into(), Value::Object(last));
    save_json_obj(&state_path, &state);
}

pub fn watch_render(notice: &Value, fmt: &str) -> String {
    if fmt == "json" {
        return serde_json::to_string_pretty(notice).expect("valid json");
    }
    let msg = notice.get("message").and_then(Value::as_str).unwrap_or("");
    if msg.is_empty() {
        return match fmt {
            "claude" | "agy" => String::new(),
            "omp" => "{}".to_string(),
            _ => "deepmodebot rules: nothing pending.".to_string(),
        };
    }
    match fmt {
        "claude" => json!({
            "systemMessage": msg,
            "hookSpecificOutput": {
                "hookEventName": "SessionStart",
                "additionalContext": notice["agent_note"],
            }
        })
        .to_string(),
        "omp" => json!({
            "message": msg,
            "status": notice["status"],
        })
        .to_string(),
        "agy" => json!({
            "systemMessage": notice["agent_note"],
        })
        .to_string(),
        _ => msg.to_string(),
    }
}

/// Public direct API for `dmb-hooks`: returns `Some(rendered)` when a rule notice is pending, `None` otherwise.
pub fn watch_notice(cwd: &Path, format: &str) -> Option<String> {
    let notice = watch_check(Some(cwd), &HashSet::new());
    let msg = notice.get("message").and_then(Value::as_str).unwrap_or("");
    if msg.is_empty() {
        return None;
    }
    Some(watch_render(&notice, format))
}
