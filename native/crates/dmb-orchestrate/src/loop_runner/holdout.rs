use super::*;

fn holdout_home() -> PathBuf {
    if let Ok(v) = env::var(HOLDOUT_HOME_ENV) {
        if !v.trim().is_empty() {
            return PathBuf::from(v.trim());
        }
    }
    home_dir().join(".deepmodebot-holdout")
}

fn check_private_dir(path: &Path) -> Result<bool, String> {
    if is_symlink_or_junction(path) {
        return Err("private holdout storage must be a real directory".to_string());
    }
    if !path.exists() {
        return Ok(false);
    }
    if !path.is_dir() {
        return Err("private holdout storage must be a real directory".to_string());
    }
    Ok(true)
}

fn holdout_id(name: &str) -> String {
    format!("s-{}", sha256_hex(name.as_bytes()))
}

fn holdout_registry(root: &Path, for_registration: bool) -> Result<(PathBuf, Option<PathBuf>), String> {
    let base = holdout_home();
    let exists = check_private_dir(&base)?;
    if !exists && !for_registration {
        return Ok((base, None));
    }
    let root_real = real_path(root);
    let base_real = if exists { real_path(&base) } else { lex_clean(&base) };
    if at_or_inside(&base_real, &root_real) || at_or_inside(&root_real, &base_real) {
        return Err("holdout storage and the checkout must be disjoint".to_string());
    }
    let repo_key = workspace_map::resolve_repo(&root_real)
        .map(|r| r.repo_key)
        .unwrap_or_else(|| normcase_key(&root_real.to_string_lossy()));
    let repo_id = sha256_hex(repo_key.as_bytes());
    let registry = base_real.join(repo_id);
    let present = check_private_dir(&registry)?;
    if present || for_registration {
        Ok((base_real, Some(registry)))
    } else {
        Ok((base_real, None))
    }
}

fn reject_holdout_links(root: &Path, base: &Path) -> Result<(), String> {
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let Ok(rd) = fs::read_dir(&dir) else { continue };
        for entry in rd.flatten() {
            let p = entry.path();
            let name = entry.file_name().to_string_lossy().to_string();
            if name == ".git" {
                continue;
            }
            if is_symlink_or_junction(&p) {
                let target = real_path(&p);
                if at_or_inside(&target, base) || at_or_inside(base, &target) {
                    return Err("checkout links into private holdout storage".to_string());
                }
            } else if p.is_dir() {
                stack.push(p);
            }
        }
    }
    Ok(())
}

fn copy_holdout_files(source: &Path, dest: &Path) -> Result<(), String> {
    fs::create_dir(dest).map_err(|e| format!("mkdir failed: {e}"))?;
    let rd = fs::read_dir(source).map_err(|e| format!("read_dir failed: {e}"))?;
    for entry in rd {
        let entry = entry.map_err(|e| format!("dir entry failed: {e}"))?;
        let src = entry.path();
        let dst = dest.join(entry.file_name());
        if is_symlink_or_junction(&src) {
            return Err("suite files must not contain links".to_string());
        }
        let meta = fs::symlink_metadata(&src).map_err(|e| format!("stat failed: {e}"))?;
        if meta.is_dir() {
            copy_holdout_files(&src, &dst)?;
        } else if meta.is_file() {
            fs::copy(&src, &dst).map_err(|e| format!("copy failed: {e}"))?;
        } else {
            return Err("suite files must be regular files or directories".to_string());
        }
    }
    Ok(())
}

fn holdout_cwd(root: &Path, rel: &str) -> Result<PathBuf, String> {
    if rel.is_empty() || Path::new(rel).is_absolute() || rel.contains('\0') {
        return Err("suite cwd must be relative to the checkout".to_string());
    }
    let cwd = real_path(&root.join(rel));
    if !at_or_inside(&cwd, root) || !cwd.is_dir() {
        return Err("suite cwd must be a directory inside the checkout".to_string());
    }
    Ok(cwd)
}

fn validate_holdout_settings(data: &Value) -> Result<Value, String> {
    let Some(obj) = data.as_object() else {
        return Err("invalid holdout suite settings".to_string());
    };
    let keys: BTreeSet<&str> = obj.keys().map(String::as_str).collect();
    let expected: BTreeSet<&str> = ["cmd", "cwd", "name", "timeout"].into_iter().collect();
    if keys != expected {
        return Err("invalid holdout suite settings".to_string());
    }
    let name = obj["name"].as_str().unwrap_or("");
    let cmd = obj["cmd"].as_str().unwrap_or("");
    let cwd = obj["cwd"].as_str().unwrap_or("");
    let timeout = obj["timeout"].as_f64().unwrap_or(f64::NAN);
    if !holdout_name_re().is_match(name)
        || cmd.trim().is_empty()
        || cmd.contains('\0')
        || cwd.contains('\0')
        || !(timeout > 0.0 && timeout <= 86400.0 && timeout.is_finite())
        || obj["timeout"].is_boolean()
    {
        return Err("invalid holdout suite settings".to_string());
    }
    Ok(data.clone())
}

fn parse_holdout_result(data: &Value) -> Result<(u64, u64, Vec<Value>), String> {
    let Some(obj) = data.as_object() else {
        return Err("suite did not produce a valid result".to_string());
    };
    let keys: BTreeSet<&str> = obj.keys().map(String::as_str).collect();
    let expected: BTreeSet<&str> = ["failed", "failures", "passed"].into_iter().collect();
    if keys != expected {
        return Err("suite did not produce a valid result".to_string());
    }
    let passed = obj["passed"]
        .as_u64()
        .filter(|_| !obj["passed"].is_boolean())
        .ok_or_else(|| "suite did not produce a valid result".to_string())?;
    let failed = obj["failed"]
        .as_u64()
        .filter(|_| !obj["failed"].is_boolean())
        .ok_or_else(|| "suite did not produce a valid result".to_string())?;
    let failures = obj["failures"]
        .as_array()
        .ok_or_else(|| "suite did not produce a valid result".to_string())?;
    if (failed == 0 && !failures.is_empty()) || (failed > 0 && failures.is_empty()) {
        return Err("suite did not produce a valid result".to_string());
    }
    let mut details = Vec::new();
    for item in failures.iter().take(HOLDOUT_FAILURE_LIMIT) {
        let Some(fobj) = item.as_object() else {
            return Err("suite did not produce a valid result".to_string());
        };
        let case_id = fobj.get("case").and_then(Value::as_str).unwrap_or("").trim();
        let symptom = fobj.get("symptom").and_then(Value::as_str).unwrap_or("").trim();
        if case_id.is_empty() || holdout_symptom_desc(symptom).is_none() {
            return Err("suite did not produce a valid result".to_string());
        }
        details.push(json!({
            "case": case_id,
            "symptom": symptom,
            "summary": holdout_symptom_desc(symptom).expect("checked invariant"),
        }));
    }
    Ok((passed, failed, details))
}

pub fn add_holdout_suite(
    root: &Path,
    name: &str,
    cmd: &str,
    cwd: &str,
    timeout: f64,
    suite_dir: Option<&Path>,
) -> Result<Value, String> {
    let settings = validate_holdout_settings(&json!({
        "name": name,
        "cmd": cmd,
        "cwd": cwd,
        "timeout": timeout,
    }))?;
    let root_real = real_path(root);
    holdout_cwd(&root_real, cwd)?;
    let (base, reg_opt) = holdout_registry(&root_real, true)?;
    let registry = reg_opt.ok_or_else(|| "could not resolve holdout registry".to_string())?;
    reject_holdout_links(&root_real, &base)?;
    if let Some(sdir) = suite_dir {
        let orig = lex_clean(sdir);
        let src = real_path(&orig);
        if at_or_inside(&orig, &root_real)
            || at_or_inside(&src, &root_real)
            || at_or_inside(&root_real, &src)
            || at_or_inside(&registry, &src)
            || !check_private_dir(&orig)?
        {
            return Err(
                "suite directory must be outside the checkout and separate from holdout storage"
                    .to_string(),
            );
        }
    }
    fs::create_dir_all(&registry).map_err(|e| format!("create registry failed: {e}"))?;
    let sid = holdout_id(name);
    let target = registry.join(&sid);
    if target.exists() || is_symlink_or_junction(&target) {
        return Err("suite name is already registered".to_string());
    }
    let stage = registry.join(format!(".register-{}", uuid::Uuid::new_v4()));
    let suite = stage.join("suite");
    let files = suite.join("files");
    fs::create_dir_all(&suite).map_err(|e| format!("create stage failed: {e}"))?;
    let res = (|| -> Result<(), String> {
        if let Some(sdir) = suite_dir {
            copy_holdout_files(&real_path(sdir), &files)?;
        } else {
            fs::create_dir(&files).map_err(|e| format!("create files dir failed: {e}"))?;
        }
        let encoded = serde_json::to_string(&settings).unwrap_or_default();
        if encoded.len() > 65536 {
            return Err("holdout suite settings exceed the size limit".to_string());
        }
        fs::write(suite.join("manifest.json"), encoded)
            .map_err(|e| format!("write manifest failed: {e}"))?;
        fs::rename(&suite, &target).map_err(|e| format!("commit suite failed: {e}"))?;
        Ok(())
    })();
    let _ = fs::remove_dir_all(&stage);
    res?;
    Ok(json!({
        "ok": true,
        "id": &sid[2..18],
        "name": name,
        "registry": registry.to_string_lossy().to_string(),
    }))
}

pub fn run_holdouts(root: &Path) -> Result<Value, String> {
    let root_real = real_path(root);
    let (base, reg_opt) = holdout_registry(&root_real, false)?;
    let Some(registry) = reg_opt else {
        return Ok(json!({
            "ok": true,
            "suites": [],
            "passed": 0,
            "failed": 0,
        }));
    };
    reject_holdout_links(&root_real, &base)?;
    let mut suite_entries: Vec<String> = fs::read_dir(&registry)
        .map_err(|e| format!("read registry failed: {e}"))?
        .flatten()
        .map(|e| e.file_name().to_string_lossy().to_string())
        .collect();
    suite_entries.sort();

    let mut suites_out: Vec<Value> = Vec::new();
    let mut total_passed = 0u64;
    let mut total_failed = 0u64;
    let mut all_ok = true;

    for suite_id in suite_entries {
        if suite_id.starts_with(".register-") || suite_id.starts_with(".result-") {
            continue;
        }
        if !holdout_id_re().is_match(&suite_id) {
            return Err("invalid holdout registry entry".to_string());
        }
        let suite_path = registry.join(&suite_id);
        if !check_private_dir(&suite_path)? {
            return Err("missing holdout suite".to_string());
        }
        let mpath = suite_path.join("manifest.json");
        if is_symlink_or_junction(&mpath) || !mpath.is_file() {
            return Err("holdout data must be a regular file".to_string());
        }
        let raw = fs::read(&mpath).map_err(|e| format!("read manifest failed: {e}"))?;
        if raw.len() > 65536 {
            return Err("holdout data exceeds the size limit".to_string());
        }
        let parsed: Value = serde_json::from_slice(&raw)
            .map_err(|e| format!("invalid holdout manifest JSON: {e}"))?;
        let settings = validate_holdout_settings(&parsed)?;
        let name = settings["name"].as_str().unwrap_or("");
        if suite_id != holdout_id(name) {
            return Err("holdout suite identity does not match its registration".to_string());
        }
        let cmd = settings["cmd"].as_str().unwrap_or("");
        let cwd_rel = settings["cwd"].as_str().unwrap_or(".");
        let timeout_secs = settings["timeout"].as_f64().unwrap_or(60.0);
        let cwd = holdout_cwd(&root_real, cwd_rel)?;

        let result_dir = registry.join(format!(".result-{}", uuid::Uuid::new_v4()));
        fs::create_dir_all(&result_dir).map_err(|e| format!("create result dir failed: {e}"))?;
        let result_file = result_dir.join("result.json");
        let files_dir = suite_path.join("files");

        let env_map = merged_env(
            &[
                (HOLDOUT_DIR_ENV, &files_dir.to_string_lossy()),
                (HOLDOUT_RESULT_ENV, &result_file.to_string_lossy()),
            ],
            &[],
        );
        let run_res = run_shell_limited(cmd, timeout_secs, Some(&cwd), Some(&env_map));

        let short_id = &suite_id[2..18];
        let suite_report = match run_res {
            Ok(res) if res.timed_out || res.exit_code.is_none() => {
                all_ok = false;
                total_failed += 1;
                json!({
                    "id": short_id,
                    "ok": false,
                    "passed": 0,
                    "failed": 1,
                    "error": "holdout suite timed out",
                    "failures": [{"case": "suite", "symptom": "timeout", "summary": holdout_symptom_desc("timeout").expect("checked invariant")}],
                })
            }
            Ok(res) => {
                let code = res.exit_code.unwrap_or(1);
                if result_file.is_file() && !is_symlink_or_junction(&result_file) {
                    let rraw = fs::read(&result_file).unwrap_or_default();
                    if rraw.len() <= 65536 {
                        if let Ok(rval) = serde_json::from_slice::<Value>(&rraw) {
                            match parse_holdout_result(&rval) {
                                Ok((p, f, details)) => {
                                    let ok = code == 0 && f == 0;
                                    if !ok {
                                        all_ok = false;
                                    }
                                    total_passed += p;
                                    total_failed += if ok { 0 } else { f.max(1) };
                                    json!({
                                        "id": short_id,
                                        "ok": ok,
                                        "exit": code,
                                        "passed": p,
                                        "failed": f,
                                        "failures": details,
                                    })
                                }
                                Err(e) => {
                                    all_ok = false;
                                    total_failed += 1;
                                    json!({
                                        "id": short_id,
                                        "ok": false,
                                        "exit": code,
                                        "passed": 0,
                                        "failed": 1,
                                        "error": e,
                                        "failures": [{"case": "suite", "symptom": "invalid_output", "summary": holdout_symptom_desc("invalid_output").expect("checked invariant")}],
                                    })
                                }
                            }
                        } else {
                            all_ok = false;
                            total_failed += 1;
                            json!({
                                "id": short_id,
                                "ok": false,
                                "exit": code,
                                "passed": 0,
                                "failed": 1,
                                "error": "suite wrote invalid JSON",
                                "failures": [{"case": "suite", "symptom": "invalid_output", "summary": holdout_symptom_desc("invalid_output").expect("checked invariant")}],
                            })
                        }
                    } else {
                        all_ok = false;
                        total_failed += 1;
                        json!({
                            "id": short_id,
                            "ok": false,
                            "exit": code,
                            "passed": 0,
                            "failed": 1,
                            "error": "suite result exceeded 64KiB",
                            "failures": [],
                        })
                    }
                } else {
                    all_ok = false;
                    total_failed += 1;
                    json!({
                        "id": short_id,
                        "ok": false,
                        "exit": code,
                        "passed": 0,
                        "failed": 1,
                        "error": "suite did not produce a valid result",
                        "failures": [{"case": "suite", "symptom": "invalid_output", "summary": holdout_symptom_desc("invalid_output").expect("checked invariant")}],
                    })
                }
            }
            Err(e) => {
                all_ok = false;
                total_failed += 1;
                json!({
                    "id": short_id,
                    "ok": false,
                    "passed": 0,
                    "failed": 1,
                    "error": e,
                    "failures": [],
                })
            }
        };
        let _ = fs::remove_dir_all(&result_dir);
        suites_out.push(suite_report);
    }

    Ok(json!({
        "ok": all_ok,
        "suites": suites_out,
        "passed": total_passed,
        "failed": total_failed,
    }))
}
