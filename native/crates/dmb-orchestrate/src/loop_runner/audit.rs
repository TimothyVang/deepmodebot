use super::*;

pub fn discover_manifests(root: &Path) -> Vec<String> {
    let mut valid = Vec::new();
    for rel_dir in ["docs/specs", ".scratch/goals"] {
        let folder = root.join(rel_dir);
        let Ok(rd) = fs::read_dir(&folder) else { continue };
        let mut entries: Vec<String> = rd
            .flatten()
            .map(|e| e.file_name().to_string_lossy().to_string())
            .filter(|n| n.ends_with("-manifest.json"))
            .collect();
        entries.sort();
        for entry in entries {
            let rel_path = format!("{rel_dir}/{entry}");
            if root.join(&rel_path).is_file() {
                if let Ok((norm_rel, _)) = load_manifest(&rel_path, root, "audit") {
                    valid.push(norm_rel);
                }
            }
        }
    }
    valid
}

pub fn audit_repo(root: &Path) -> Value {
    let mut static_checks: Vec<String> = Vec::new();
    let mut test_checks: Vec<String> = Vec::new();
    let mut commit_hooks: Vec<String> = Vec::new();
    let mut runtime_verify: Vec<String> = Vec::new();

    if root.join("scripts/check.py").is_file() {
        static_checks.push("python scripts/check.py".to_string());
    }
    let pyproject_tools = fs::read_to_string(root.join("pyproject.toml"))
        .map(|t| load_pyproject_tools(&t))
        .unwrap_or_default();

    if root.join("ruff.toml").is_file()
        || root.join(".ruff.toml").is_file()
        || pyproject_tools.contains_key("ruff")
    {
        static_checks.push("ruff check .".to_string());
    }
    if root.join("mypy.ini").is_file()
        || root.join(".mypy.ini").is_file()
        || pyproject_tools.contains_key("mypy")
    {
        static_checks.push("mypy .".to_string());
    }
    if root.join("pyrightconfig.json").is_file() || pyproject_tools.contains_key("pyright") {
        static_checks.push("pyright".to_string());
    }

    let pkg_scripts: Map<String, Value> = fs::read_to_string(root.join("package.json"))
        .ok()
        .and_then(|t| serde_json::from_str::<Value>(&t).ok())
        .and_then(|v| v.get("scripts").and_then(Value::as_object).cloned())
        .unwrap_or_default();

    for script_name in ["typecheck", "lint", "check"] {
        if pkg_scripts.contains_key(script_name) {
            static_checks.push(format!("npm run {script_name}"));
        }
    }
    if root.join("tsconfig.json").is_file()
        && !static_checks.iter().any(|s| s == "npm run typecheck")
    {
        static_checks.push("npx tsc --noEmit".to_string());
    }
    if (root.join("biome.json").is_file() || root.join("biome.jsonc").is_file())
        && !static_checks.iter().any(|s| s == "npm run lint")
    {
        static_checks.push("npx biome check .".to_string());
    }
    let eslint_files = [
        ".eslintrc",
        ".eslintrc.json",
        ".eslintrc.js",
        ".eslintrc.cjs",
        ".eslintrc.yml",
        ".eslintrc.yaml",
        "eslint.config.js",
        "eslint.config.mjs",
        "eslint.config.cjs",
        "eslint.config.ts",
    ];
    if eslint_files.iter().any(|f| root.join(f).is_file())
        && !static_checks.iter().any(|s| s == "npm run lint")
    {
        static_checks.push("npx eslint .".to_string());
    }
    if root.join("Cargo.toml").is_file() {
        static_checks.push("cargo clippy --all-targets -- -D warnings".to_string());
    }
    if root.join("go.mod").is_file() {
        static_checks.push("go vet ./...".to_string());
    }

    if let Some(ts) = pkg_scripts.get("test").and_then(Value::as_str) {
        if !ts.trim().is_empty() && !ts.to_ascii_lowercase().contains("no test specified") {
            test_checks.push("npm test".to_string());
        }
    }
    if pyproject_tools.contains_key("pytest")
        || root.join("pytest.ini").is_file()
        || root.join("conftest.py").is_file()
    {
        test_checks.push("pytest".to_string());
    } else {
        let mut has_py_tests = false;
        for rel_dir in ["tests", "test", "."] {
            let folder = root.join(rel_dir);
            if !folder.is_dir() {
                continue;
            }
            let entries = if rel_dir == "." {
                fs::read_dir(&folder)
                    .into_iter()
                    .flatten()
                    .flatten()
                    .map(|e| e.file_name().to_string_lossy().to_string())
                    .collect::<Vec<_>>()
            } else {
                walk_files(&folder, ".", &HashSet::new(), false, &HashSet::new())
                    .into_iter()
                    .filter_map(|p| Path::new(&p).file_name().map(|n| n.to_string_lossy().to_string()))
                    .collect::<Vec<_>>()
            };
            if entries
                .iter()
                .any(|n| n.ends_with(".py") && (n.starts_with("test_") || n.ends_with("_test.py")))
            {
                has_py_tests = true;
                break;
            }
        }
        if has_py_tests {
            test_checks.push("python -m unittest discover".to_string());
        }
    }
    if root.join("Cargo.toml").is_file() {
        test_checks.push("cargo test".to_string());
    }
    if root.join("go.mod").is_file() {
        test_checks.push("go test ./...".to_string());
    }

    for hp in [".pre-commit-config.yaml", "lefthook.yml", ".husky", ".githooks"] {
        let full = root.join(hp);
        if full.exists() || is_symlink_or_junction(&full) {
            commit_hooks.push(hp.to_string());
        }
    }
    let hooks_res = run_git(root, &["config", "--local", "--get", "core.hooksPath"]);
    if hooks_res.code == 0 {
        let hv = hooks_res.stdout.trim();
        if !hv.is_empty() && !commit_hooks.iter().any(|h| h == hv) {
            commit_hooks.push(hv.to_string());
        }
    }

    for skill_base in [".omp/skills", ".claude/skills", ".agents/skills"] {
        let full_base = root.join(skill_base);
        let Ok(rd) = fs::read_dir(&full_base) else { continue };
        let mut names: Vec<String> = rd
            .flatten()
            .map(|e| e.file_name().to_string_lossy().to_string())
            .collect();
        names.sort();
        for name in names {
            if name.starts_with("verify-") && full_base.join(&name).join("SKILL.md").is_file() {
                runtime_verify.push(format!("{skill_base}/{name}"));
            }
        }
    }

    let configs = discover_guardrail_configs(root);
    let mut pyproject_guarded: Vec<String> = PYPROJECT_GUARDRAIL_TOOLS
        .iter()
        .filter(|n| pyproject_tools.contains_key(**n))
        .map(|n| (*n).to_string())
        .collect();
    pyproject_guarded.sort();

    let manifests = discover_manifests(root);
    let detected_manifest = if manifests.len() == 1 {
        manifests[0].clone()
    } else {
        String::new()
    };

    let mut protect_candidates = configs.clone();
    for cand in ["tests", "test", "scripts/check.py"] {
        let full = root.join(cand);
        if (full.exists() || is_symlink_or_junction(&full))
            && !protect_candidates.iter().any(|p| p == cand)
        {
            protect_candidates.push(cand.to_string());
        }
    }
    if !detected_manifest.is_empty() && !protect_candidates.iter().any(|p| p == &detected_manifest) {
        protect_candidates.push(detected_manifest.clone());
    }

    let mut gaps: Vec<String> = Vec::new();
    if static_checks.is_empty() {
        gaps.push("missing fast static gate (typechecker, linter, or structural check)".to_string());
    }
    if test_checks.is_empty() {
        gaps.push("missing behavioral test command".to_string());
    }
    if commit_hooks.is_empty() {
        gaps.push("missing commit-time hook (.pre-commit-config.yaml, lefthook.yml, or .husky)".to_string());
    }
    if runtime_verify.is_empty() {
        gaps.push("missing verify-<app> skill for live runtime proof".to_string());
    }

    let mut fast_cmd = static_checks.join(" && ");
    let check_cmd = if !test_checks.is_empty() {
        test_checks.join(" && ")
    } else if !static_checks.is_empty() {
        let c = fast_cmd.clone();
        fast_cmd.clear();
        c
    } else {
        "false".to_string()
    };

    let mut recommended = json!({
        "fast_check": fast_cmd,
        "check": check_cmd,
        "protect": if protect_candidates.is_empty() { "none".to_string() } else { protect_candidates.join(" ") },
        "forbid_slop": true,
        "protect_configs": true,
    });
    if !detected_manifest.is_empty() {
        recommended
            .as_object_mut()
            .expect("checked invariant")
            .insert("manifest".to_string(), json!(detected_manifest));
    }

    json!({
        "root": root.to_string_lossy().to_string(),
        "ready": !static_checks.is_empty() && !test_checks.is_empty(),
        "layers": {
            "static_checks": static_checks,
            "test_checks": test_checks,
            "commit_hooks": commit_hooks,
            "runtime_verify": runtime_verify,
        },
        "guardrails": {
            "protect_configs": configs,
            "pyproject_guardrail_sections": pyproject_guarded,
            "protect_candidates": protect_candidates,
            "manifests": manifests,
        },
        "gaps": gaps,
        "recommended": recommended,
    })
}

pub fn write_goal_scaffold(report: &Value, dest: &Path) -> Result<String, String> {
    let root = PathBuf::from(report["root"].as_str().unwrap_or("."));
    let abs_dest = if dest.is_absolute() {
        lex_clean(dest)
    } else {
        lex_clean(&root.join(dest))
    };
    let Some(rel) = rel_inside_root(&abs_dest, &root) else {
        return Err(format!(
            "--write-goal path {} must live inside the project root ({})",
            dest.display(),
            root.display()
        ));
    };
    if abs_dest.exists() || is_symlink_or_junction(&abs_dest) {
        return Err(format!(
            "--write-goal refuses to overwrite existing file {}",
            dest.display()
        ));
    }
    if let Some(parent) = abs_dest.parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create dir failed: {e}"))?;
    }
    let rec = &report["recommended"];
    let mut lines = vec![
        "---".to_string(),
        "goal: Replace with one-sentence verifiable objective".to_string(),
    ];
    if let Some(m) = rec.get("manifest").and_then(Value::as_str).filter(|s| !s.is_empty()) {
        lines.push(format!("manifest: {m}"));
    }
    if let Some(fc) = rec.get("fast_check").and_then(Value::as_str).filter(|s| !s.is_empty()) {
        lines.push(format!("fast_check: {fc}"));
    }
    lines.push(format!("check: {}", rec["check"].as_str().unwrap_or("false")));
    lines.push(format!("protect: {}", rec["protect"].as_str().unwrap_or("none")));
    lines.push("protect_configs: true".to_string());
    lines.push("forbid_slop: true".to_string());
    lines.push("max_iterations: 8".to_string());
    lines.push("max_cost_usd: 2".to_string());
    lines.push("stall_after: 3".to_string());
    lines.push("---".to_string());
    lines.push("Inspect the failing check output, fix the root cause in small verifiable steps, and prove behavior.".to_string());
    lines.push(String::new());
    fs::write(&abs_dest, lines.join("\n")).map_err(|e| format!("write goal scaffold failed: {e}"))?;
    Ok(rel)
}
