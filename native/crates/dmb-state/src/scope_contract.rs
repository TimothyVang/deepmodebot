use dmb_core::paths::{inside, real_path};
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};

pub const SCOPE_CONTRACT_REL: &str = ".deepmodebot/scope-contract.json";

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct AnchorPin {
    pub path: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub reason: String,
    #[serde(default = "default_true")]
    pub read_only: bool,
}

fn default_true() -> bool {
    true
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct ScopeContract {
    #[serde(default = "default_true")]
    pub active: bool,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub delta_objective: String,
    #[serde(default)]
    pub anchors: Vec<AnchorPin>,
    #[serde(default)]
    pub allow_paths: Vec<String>,
    #[serde(default)]
    pub forbid_paths: Vec<String>,
    #[serde(default)]
    pub max_files: usize,
    #[serde(default)]
    pub max_changed_lines: usize,
    #[serde(default)]
    pub locked_invariants: Vec<String>,
    #[serde(default)]
    pub updated_at: String,
}

impl Default for ScopeContract {
    fn default() -> Self {
        Self {
            active: false,
            name: String::new(),
            delta_objective: String::new(),
            anchors: Vec::new(),
            allow_paths: Vec::new(),
            forbid_paths: Vec::new(),
            max_files: 0,
            max_changed_lines: 0,
            locked_invariants: Vec::new(),
            updated_at: String::new(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct ScopeViolation {
    pub target: String,
    pub rule: String,
    pub reason: String,
}

pub fn scope_contract_path(root: &Path) -> PathBuf {
    real_path(root).join(SCOPE_CONTRACT_REL)
}

pub fn load_scope_contract(root: &Path) -> Option<ScopeContract> {
    let path = scope_contract_path(root);
    let raw = fs::read_to_string(&path).ok()?;
    serde_json::from_str::<ScopeContract>(&raw).ok()
}

pub fn save_scope_contract(root: &Path, contract: &ScopeContract) -> Result<PathBuf, String> {
    let path = scope_contract_path(root);
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create scope dir: {e}"))?;
    }
    let body = serde_json::to_string_pretty(contract)
        .map_err(|e| format!("serialize scope contract: {e}"))?;
    fs::write(&path, body).map_err(|e| format!("write scope contract: {e}"))?;
    Ok(path)
}

pub fn clear_scope_contract(root: &Path) -> Result<bool, String> {
    let path = scope_contract_path(root);
    if !path.exists() {
        return Ok(false);
    }
    fs::remove_file(&path).map_err(|e| format!("remove scope contract: {e}"))?;
    Ok(true)
}

fn norm_rel(p: &str) -> String {
    let s = p.trim().replace('\\', "/");
    s.trim_start_matches("./").trim_start_matches('/').to_string()
}

pub fn glob_matches(pattern: &str, candidate: &str) -> bool {
    let pat = norm_rel(pattern);
    let text = norm_rel(candidate);
    if pat.is_empty() {
        return false;
    }
    if pat.ends_with('/') {
        let prefix = pat.trim_end_matches('/');
        return text == prefix || text.starts_with(&format!("{prefix}/"));
    }
    glob_match_bytes(pat.as_bytes(), text.as_bytes())
}

fn consume_double_star(p: &[u8], mut pi: usize) -> usize {
    while pi + 1 < p.len() && p[pi] == b'*' && p[pi + 1] == b'*' {
        pi += 2;
    }
    if pi < p.len() && p[pi] == b'/' {
        pi += 1;
    }
    pi
}

fn trailing_wildcards_only(p: &[u8], mut pi: usize) -> bool {
    while pi < p.len() {
        let is_star_slash = p[pi] == b'/' && pi > 0 && p[pi - 1] == b'*';
        if p[pi] != b'*' && !is_star_slash {
            return false;
        }
        pi += 1;
    }
    true
}

fn glob_match_bytes(p: &[u8], s: &[u8]) -> bool {
    let (mut pi, mut si) = (0usize, 0usize);
    let (mut star_p, mut star_s, mut double_star) = (None, 0usize, false);

    while si < s.len() {
        let next = p.get(pi).copied();
        let after = p.get(pi + 1).copied();
        if next == Some(b'*') && after == Some(b'*') {
            pi = consume_double_star(p, pi);
            (star_p, star_s, double_star) = (Some(pi), si, true);
        } else if next == Some(b'*') {
            pi += 1;
            (star_p, star_s, double_star) = (Some(pi), si, false);
        } else if next == Some(s[si]) || (next == Some(b'?') && s[si] != b'/') {
            pi += 1;
            si += 1;
        } else if let Some(sp) = star_p.filter(|_| double_star || s[star_s] != b'/') {
            star_s += 1;
            (si, pi) = (star_s, sp);
        } else {
            return false;
        }
    }
    trailing_wildcards_only(p, pi)
}

fn rel_inside_root(root: &Path, resolved_target: &Path) -> Option<String> {
    let root_real = real_path(root);
    let target_real = real_path(resolved_target);
    if !inside(&target_real, &root_real) {
        return None;
    }
    target_real
        .strip_prefix(&root_real)
        .ok()
        .map(|p| norm_rel(&p.to_string_lossy()))
}

fn is_always_allowed_scratch(rel: &str) -> bool {
    rel == ".scratch"
        || rel.starts_with(".scratch/")
        || rel == SCOPE_CONTRACT_REL
}

pub fn check_write_against_contract(
    contract: &ScopeContract,
    rel_path: &str,
    changed_lines: usize,
) -> Option<ScopeViolation> {
    if !contract.active {
        return None;
    }
    let rel = norm_rel(rel_path);
    if rel.is_empty() || is_always_allowed_scratch(&rel) {
        return None;
    }

    for anchor in &contract.anchors {
        if anchor.read_only && glob_matches(&anchor.path, &rel) {
            let note = if anchor.reason.trim().is_empty() {
                "pinned read-only anchor".to_string()
            } else {
                anchor.reason.clone()
            };
            return Some(ScopeViolation {
                target: rel.clone(),
                rule: format!("anchor:{}", anchor.path),
                reason: format!(
                    "deepmodebot scope-contract blocked write to read-only anchor `{rel}` ({note}). Express changes as a bounded delta outside locked anchors."
                ),
            });
        }
    }

    for forbid in &contract.forbid_paths {
        if glob_matches(forbid, &rel) {
            return Some(ScopeViolation {
                target: rel.clone(),
                rule: format!("forbid:{forbid}"),
                reason: format!(
                    "deepmodebot scope-contract blocked write to `{rel}`: matches forbidden path pattern `{forbid}`."
                ),
            });
        }
    }

    if !contract.allow_paths.is_empty()
        && !contract.allow_paths.iter().any(|pat| glob_matches(pat, &rel))
    {
        return Some(ScopeViolation {
            target: rel.clone(),
            rule: format!("allow:{}", contract.allow_paths.join(",")),
            reason: format!(
                "deepmodebot scope-contract blocked write to `{rel}`: outside active delta allow_paths [{}].",
                contract.allow_paths.join(", ")
            ),
        });
    }

    if contract.max_changed_lines > 0 && changed_lines > contract.max_changed_lines {
        return Some(ScopeViolation {
            target: rel,
            rule: format!("max_changed_lines:{}", contract.max_changed_lines),
            reason: format!(
                "deepmodebot scope-contract blocked write of {changed_lines} lines: exceeds delta limit of {} lines.",
                contract.max_changed_lines
            ),
        });
    }

    None
}

pub fn check_write_against_repo_scope(
    root: &Path,
    resolved_target: &Path,
    changed_lines: usize,
) -> Option<ScopeViolation> {
    let contract = load_scope_contract(root)?;
    if !contract.active {
        return None;
    }
    let rel = rel_inside_root(root, resolved_target)?;
    check_write_against_contract(&contract, &rel, changed_lines)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn scope_contract_blocks_anchors_forbids_and_outside_allow() {
        let contract = ScopeContract {
            active: true,
            name: "combat-delta".into(),
            delta_objective: "Tune sword combo hitbox window".into(),
            anchors: vec![AnchorPin {
                path: "src/core/engine.rs".into(),
                kind: "code".into(),
                reason: "Immutable game loop".into(),
                read_only: true,
            }],
            allow_paths: vec!["src/combat/**".into(), "tests/combat_*.rs".into()],
            forbid_paths: vec!["src/combat/netcode.rs".into()],
            max_files: 4,
            max_changed_lines: 120,
            locked_invariants: vec!["60Hz deterministic fixed timestep".into()],
            updated_at: "2026-12-21T00:00:00Z".into(),
        };

        assert!(check_write_against_contract(&contract, "src/combat/sword.rs", 40).is_none());
        assert!(check_write_against_contract(&contract, "tests/combat_combo.rs", 20).is_none());
        assert!(check_write_against_contract(&contract, ".scratch/notes.md", 500).is_none());

        let v_anchor = check_write_against_contract(&contract, "src/core/engine.rs", 5).unwrap();
        assert!(v_anchor.rule.starts_with("anchor:"));

        let v_forbid = check_write_against_contract(&contract, "src/combat/netcode.rs", 5).unwrap();
        assert!(v_forbid.rule.starts_with("forbid:"));

        let v_outside = check_write_against_contract(&contract, "src/ui/hud.rs", 5).unwrap();
        assert!(v_outside.rule.starts_with("allow:"));

        let v_lines = check_write_against_contract(&contract, "src/combat/sword.rs", 200).unwrap();
        assert!(v_lines.rule.starts_with("max_changed_lines:"));
    }

    #[test]
    fn scope_contract_roundtrip_on_disk() {
        let dir = std::env::temp_dir().join(format!(
            "dmb-scope-test-{}",
            std::process::id()
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        let contract = ScopeContract {
            active: true,
            name: "ui-canvas".into(),
            delta_objective: "Add zoom controls".into(),
            allow_paths: vec!["ui/**".into()],
            ..Default::default()
        };
        save_scope_contract(&dir, &contract).unwrap();
        let loaded = load_scope_contract(&dir).unwrap();
        assert_eq!(loaded, contract);
        assert!(check_write_against_repo_scope(&dir, &dir.join("ui/canvas.html"), 10).is_none());
        assert!(check_write_against_repo_scope(&dir, &dir.join("server/auth.rs"), 10).is_some());
        assert!(clear_scope_contract(&dir).unwrap());
        let _ = fs::remove_dir_all(&dir);
    }
}
