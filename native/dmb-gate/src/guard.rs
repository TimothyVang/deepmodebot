use dmb_core::paths::{inside, real_path};
use serde_json::Value;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};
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
                out.push(real_path(&resolved));
            }
        }
    }
    out
}

pub fn is_allowed_write(root: &Path, target: &Path, extras: &[PathBuf]) -> bool {
    let resolved_root = real_path(root);
    let abs_target = if target.is_absolute() {
        target.to_path_buf()
    } else {
        resolved_root.join(target)
    };
    let resolved_target = real_path(&abs_target);

    let mut allowed = Vec::with_capacity(1 + extras.len());
    allowed.push(resolved_root);
    for ex in extras {
        allowed.push(real_path(ex));
    }

    allowed.iter().any(|base| inside(&resolved_target, base))
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("guard", args, "dmb gate guard [--root DIR] [--path TARGET]", &[], &["--root", "--path"], 0, false, false) { return code; }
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
    let root = real_path(&root);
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
    use std::env;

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

    #[test]
    fn blocks_dangling_symlink_escaping_project_root() {
        let base = env::temp_dir().join(format!("dmb-guard-dangling-{}", std::process::id()));
        let repo = base.join("repo");
        let outside = base.join("outside");
        let _ = fs::remove_dir_all(&base);
        fs::create_dir_all(&repo).expect("mkdir repo");
        fs::create_dir_all(&outside).expect("mkdir outside");

        let link = repo.join("pwn.txt");
        let target = outside.join("pwn.txt");
        #[cfg(unix)]
        let created = std::os::unix::fs::symlink(&target, &link).is_ok();
        #[cfg(windows)]
        let created = std::os::windows::fs::symlink_file(&target, &link).is_ok();
        if created {
            assert!(
                !is_allowed_write(&repo, Path::new("pwn.txt"), &[]),
                "dangling symlink escaping root must be blocked"
            );
            assert!(
                !is_allowed_write(&repo, &link, &[]),
                "absolute path to dangling symlink escaping root must be blocked"
            );
        }
        let _ = fs::remove_dir_all(&base);
    }
}
