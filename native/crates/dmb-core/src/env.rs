use std::collections::BTreeMap;
use std::env;
use std::path::{Path, PathBuf};

pub const STRIPPED_API_KEYS: &[&str] = &[
    "ANTHROPIC_API_KEY",
    "ANTHROPIC_AUTH_TOKEN",
    "OPENAI_API_KEY",
    "CODEX_API_KEY",
    "GEMINI_API_KEY",
    "GOOGLE_API_KEY",
    "CLAUDE_CODE_USE_BEDROCK",
    "CLAUDE_CODE_USE_VERTEX",
    "CLAUDE_CODE_USE_FOUNDRY",
];

pub fn build_subscription_env(use_subscription: bool, cwd: Option<&Path>) -> BTreeMap<String, String> {
    let mut out = BTreeMap::new();
    for (k, v) in env::vars() {
        if use_subscription
            && STRIPPED_API_KEYS
                .iter()
                .any(|s| s.eq_ignore_ascii_case(&k))
        {
            continue;
        }
        out.insert(k, v);
    }
    out.insert("PYTHONDONTWRITEBYTECODE".to_string(), "1".to_string());
    if let Some(dir) = cwd {
        if dir.exists() {
            let scratch = dir.join(".scratch");
            let tmp = scratch.join("tmp");
            if std::fs::create_dir_all(&tmp).is_ok() {
                let gi = scratch.join(".gitignore");
                if !gi.exists() {
                    let _ = std::fs::write(&gi, "*\n");
                }
                let tmp_s = tmp.to_string_lossy().to_string();
                out.insert("TMPDIR".to_string(), tmp_s.clone());
                out.insert("TMP".to_string(), tmp_s.clone());
                out.insert("TEMP".to_string(), tmp_s);
            }
        }
    }
    out
}

pub fn plugin_root() -> Option<PathBuf> {
    for key in ["PLUGIN_ROOT", "CLAUDE_PLUGIN_ROOT", "DMB_PLUGIN_ROOT"] {
        if let Ok(v) = env::var(key) {
            let trimmed = v.trim();
            if !trimmed.is_empty() {
                let p = PathBuf::from(trimmed);
                if p.exists() {
                    return Some(p);
                }
            }
        }
    }
    if let Ok(exe) = env::current_exe() {
        for anc in exe.ancestors() {
            if anc.join("skills").join("deepmodebot").is_dir() {
                return Some(anc.to_path_buf());
            }
            let plug = anc.join("plugins").join("deepmodebot");
            if plug.join("skills").join("deepmodebot").is_dir() {
                return Some(plug);
            }
        }
    }
    let agy_live = crate::paths::home_dir()
        .join(".gemini")
        .join("config")
        .join("plugins")
        .join("deepmodebot");
    if agy_live.exists() {
        return Some(agy_live);
    }
    None
}

pub fn deepmode_repo_root() -> Option<PathBuf> {
    if let Ok(v) = env::var("DMB_DEEPMODE_ROOT") {
        let p = PathBuf::from(v.trim());
        if p.exists() {
            return Some(p);
        }
    }
    if let Ok(exe) = env::current_exe() {
        for anc in exe.ancestors() {
            if anc.join("plugins").join("deepmodebot").is_dir() {
                return Some(anc.to_path_buf());
            }
        }
    }
    None
}

pub fn resolve_dmb_binary() -> PathBuf {
    if let Ok(exe) = env::current_exe() {
        return exe;
    }
    let ext = if cfg!(windows) { ".exe" } else { "" };
    let bin = crate::paths::deepmodebot_home()
        .join("bin")
        .join(format!("dmb{ext}"));
    if bin.exists() {
        return bin;
    }
    PathBuf::from(format!("dmb{ext}"))
}
