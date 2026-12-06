use serde_json::Value;
use std::env;
use std::fs;
use std::io::{self, Read};
use std::path::{Component, Path, PathBuf};
use std::process::ExitCode;

fn extract_path_from_value(v: &Value) -> Option<String> {
    const KEYS: &[&str] = &["file_path", "path", "Path", "TargetFile"];
    let obj = v.as_object()?;
    for key in KEYS {
        if let Some(s) = obj.get(*key).and_then(Value::as_str) {
            if !s.is_empty() {
                return Some(s.to_string());
            }
        }
    }
    for container in ["tool_input", "arguments", "input"] {
        if let Some(nested) = obj.get(container) {
            if let Some(p) = extract_path_from_value(nested) {
                return Some(p);
            }
        }
    }
    None
}

fn strip_win_namespace(p: &Path) -> PathBuf {
    if cfg!(windows) {
        let s = p.to_string_lossy();
        if let Some(rest) = s.strip_prefix(r"\\?\UNC\") {
            return PathBuf::from(format!(r"\\{rest}"));
        }
        if let Some(rest) = s.strip_prefix(r"\\?\") {
            return PathBuf::from(rest);
        }
    }
    p.to_path_buf()
}

fn lexically_normalize(path: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for comp in path.components() {
        match comp {
            Component::Prefix(p) => out.push(p.as_os_str()),
            Component::RootDir => out.push(comp.as_os_str()),
            Component::CurDir => {}
            Component::ParentDir => {
                if fs::symlink_metadata(&out).is_ok() {
                    if let Ok(canon) = fs::canonicalize(&out) {
                        out = strip_win_namespace(&canon);
                    }
                }
                match out.components().next_back() {
                    Some(Component::Normal(_)) => {
                        out.pop();
                    }
                    Some(Component::RootDir) | Some(Component::Prefix(_)) => {}
                    _ => out.push(comp.as_os_str()),
                }
            }
            Component::Normal(seg) => out.push(seg),
        }
    }
    out
}

fn resolve_normalized_with_ancestor(path: &Path) -> (PathBuf, Option<PathBuf>) {
    let abs = if path.is_absolute() {
        path.to_path_buf()
    } else {
        env::current_dir()
            .unwrap_or_else(|_| PathBuf::from("."))
            .join(path)
    };
    let norm = lexically_normalize(&abs);
    let mut tail = Vec::new();
    let mut cur = norm.clone();
    loop {
        if let Ok(canon) = fs::canonicalize(&cur) {
            let anc = strip_win_namespace(&canon);
            let mut full = anc.clone();
            for seg in tail.into_iter().rev() {
                full.push(seg);
            }
            return (lexically_normalize(&full), Some(anc));
        }
        let Some(name) = cur.file_name().map(|s| s.to_os_string()) else {
            return (norm, None);
        };
        tail.push(name);
        if !cur.pop() {
            return (norm, None);
        }
    }
}

fn load_extra_roots(root: &Path) -> Vec<PathBuf> {
    let mut out = Vec::new();
    let cfg = root.join(".deepmodebot.json");
    let Ok(txt) = fs::read_to_string(cfg) else {
        return out;
    };
    let Ok(val) = serde_json::from_str::<Value>(&txt) else {
        return out;
    };
    let Some(arr) = val.get("extraWriteRoots").and_then(Value::as_array) else {
        return out;
    };
    for item in arr {
        if let Some(s) = item.as_str() {
            let trimmed = s.trim();
            if !trimmed.is_empty() {
                let p = PathBuf::from(trimmed);
                let resolved = if p.is_absolute() { p } else { root.join(p) };
                out.push(resolve_normalized_with_ancestor(&resolved).0);
            }
        }
    }
    out
}

fn normalize_path_for_prefix(p: &Path) -> String {
    let s = strip_win_namespace(p).to_string_lossy().replace('\\', "/");
    let trimmed = if s.len() > 1 {
        s.trim_end_matches('/')
    } else {
        s.as_str()
    };
    if cfg!(windows) {
        trimmed.to_ascii_lowercase()
    } else {
        trimmed.to_string()
    }
}

fn path_within(target: &Path, base: &Path) -> bool {
    let target_s = normalize_path_for_prefix(target);
    let base_s = normalize_path_for_prefix(base);
    if target_s == base_s {
        return true;
    }
    let prefix = if base_s.ends_with('/') {
        base_s
    } else {
        format!("{base_s}/")
    };
    target_s.starts_with(&prefix)
}

pub fn is_allowed_write(root: &Path, target: &Path, extras: &[PathBuf]) -> bool {
    let (resolved_root, _) = resolve_normalized_with_ancestor(root);
    let abs_target = if target.is_absolute() {
        target.to_path_buf()
    } else {
        resolved_root.join(target)
    };
    let (resolved_target, nearest_ancestor) = resolve_normalized_with_ancestor(&abs_target);

    let mut allowed = Vec::with_capacity(1 + extras.len());
    allowed.push(resolved_root);
    for ex in extras {
        allowed.push(resolve_normalized_with_ancestor(ex).0);
    }

    for base in allowed {
        if !path_within(&resolved_target, &base) {
            continue;
        }
        if fs::canonicalize(&base).is_ok() {
            if let Some(ref anc) = nearest_ancestor {
                if !path_within(anc, &base) {
                    continue;
                }
            } else {
                continue;
            }
        }
        return true;
    }
    false
}

pub fn run(args: &[String]) -> ExitCode {
    let mut root = PathBuf::from(".");
    let mut explicit_path: Option<String> = None;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--path" if i + 1 < args.len() => {
                explicit_path = Some(args[i + 1].clone());
                i += 2;
            }
            _ => i += 1,
        }
    }
    let (root, _) = resolve_normalized_with_ancestor(&root);
    let target_str = if let Some(p) = explicit_path {
        p
    } else {
        let mut buf = String::new();
        let _ = io::stdin().read_to_string(&mut buf);
        if buf.trim().is_empty() {
            return ExitCode::SUCCESS;
        }
        let val: Value = match serde_json::from_str(&buf) {
            Ok(v) => v,
            Err(e) => {
                eprintln!("dmb-gate guard [BLOCKED]: malformed stdin JSON: {e}");
                return ExitCode::from(2);
            }
        };
        match extract_path_from_value(&val) {
            Some(p) => p,
            None => return ExitCode::SUCCESS,
        }
    };

    let extras = load_extra_roots(&root);
    if is_allowed_write(&root, Path::new(&target_str), &extras) {
        ExitCode::SUCCESS
    } else {
        eprintln!(
            "dmb-gate guard [BLOCKED]: write to `{}` is outside project root `{}` (add to extraWriteRoots in .deepmodebot.json if intentional)",
            target_str,
            root.display()
        );
        ExitCode::from(2)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn blocks_nonexistent_parent_dir_traversal_and_sibling_prefix() {
        let base = env::temp_dir().join(format!("dmb-guard-trav-{}", std::process::id()));
        let root = base.join("repo");
        let _ = fs::remove_dir_all(&base);
        fs::create_dir_all(&root).expect("mkdir repo");

        assert!(!is_allowed_write(&root, Path::new("../outside/secret.txt"), &[]));
        assert!(!is_allowed_write(&root, Path::new("sub/../../outside/secret.txt"), &[]));
        assert!(!is_allowed_write(&root, Path::new("../repo-evil/secret.txt"), &[]));
        assert!(!is_allowed_write(
            &root,
            &root.join("../outside/secret.txt"),
            &[]
        ));
        assert!(is_allowed_write(&root, Path::new("nested/new_file.txt"), &[]));
        assert!(is_allowed_write(&root, Path::new("sub/../ok.txt"), &[]));
        assert!(is_allowed_write(
            &root,
            Path::new("../outside/secret.txt"),
            &[base.join("outside")]
        ));

        let _ = fs::remove_dir_all(&base);
    }

    #[test]
    fn extracts_antigravity_and_nested_tool_input_paths() {
        let agy: Value = serde_json::from_str(r#"{"TargetFile":"/tmp/a.rs"}"#).expect("json");
        assert_eq!(extract_path_from_value(&agy).as_deref(), Some("/tmp/a.rs"));
        let nested: Value =
            serde_json::from_str(r#"{"tool_input":{"Path":"../evil.rs"}}"#).expect("json");
        assert_eq!(
            extract_path_from_value(&nested).as_deref(),
            Some("../evil.rs")
        );
    }
}
