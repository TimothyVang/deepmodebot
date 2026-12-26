use crate::translator::signature::{PinnedVisualRef, SpecSignature};
use chrono::Utc;
use dmb_state::scope_contract::ScopeContract;
use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};
use std::process::Command;

struct GitOut {
    ok: bool,
    stdout: String,
    stderr: String,
}

fn run_git_in(repo_root: &Path, args: &[&str]) -> GitOut {
    match Command::new("git").args(args).current_dir(repo_root).output() {
        Ok(o) => GitOut {
            ok: o.status.success(),
            stdout: String::from_utf8_lossy(&o.stdout).to_string(),
            stderr: String::from_utf8_lossy(&o.stderr).to_string(),
        },
        Err(e) => GitOut {
            ok: false,
            stdout: String::new(),
            stderr: e.to_string(),
        },
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum RotStatus {
    Fresh,
    Aging,
    Rotten,
    Critical,
}

impl RotStatus {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Fresh => "fresh",
            Self::Aging => "aging",
            Self::Rotten => "rotten",
            Self::Critical => "critical",
        }
    }
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ContextRotInput {
    pub turn_count: usize,
    pub total_tokens: usize,
    pub failed_runs: usize,
    pub consecutive_failures: usize,
    pub scope_violations: usize,
    pub loss_nodes: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ContextRotReport {
    pub rot_score: u8,
    pub status: RotStatus,
    pub should_nuke: bool,
    pub signals: Vec<String>,
    pub recommended_action: String,
}

pub fn assess_context_rot(input: &ContextRotInput) -> ContextRotReport {
    let mut score: u32 = 0;
    let mut signals: Vec<String> = Vec::new();

    if input.turn_count >= 6 {
        let pts = ((input.turn_count.saturating_sub(5) * 4).min(30)) as u32;
        score += pts;
        signals.push(format!("turn_saturation: {} turns (+{pts})", input.turn_count));
    }
    if input.total_tokens >= 32_000 {
        let pts = (((input.total_tokens - 32_000) / 4_000) * 5).min(30) as u32;
        let pts = pts.max(6);
        score += pts;
        signals.push(format!("token_bloat: {} tokens (+{pts})", input.total_tokens));
    }
    if input.consecutive_failures >= 2 {
        let pts = (input.consecutive_failures * 12).min(36) as u32;
        score += pts;
        signals.push(format!(
            "thrash_failures: {} consecutive failures (+{pts})",
            input.consecutive_failures
        ));
    } else if input.failed_runs >= 2 {
        let pts = (input.failed_runs * 6).min(18) as u32;
        score += pts;
        signals.push(format!("accumulated_failures: {} failed runs (+{pts})", input.failed_runs));
    }
    if input.scope_violations > 0 {
        let pts = (input.scope_violations * 15).min(30) as u32;
        score += pts;
        signals.push(format!(
            "scope_drift: {} scope violations (+{pts})",
            input.scope_violations
        ));
    }
    if input.loss_nodes >= 2 {
        let pts = (input.loss_nodes * 5).min(15) as u32;
        score += pts;
        signals.push(format!(
            "visual_regressions: {} loss nodes on canvas (+{pts})",
            input.loss_nodes
        ));
    }

    let rot_score = score.min(100) as u8;
    let status = match rot_score {
        0..=29 => RotStatus::Fresh,
        30..=59 => RotStatus::Aging,
        60..=79 => RotStatus::Rotten,
        _ => RotStatus::Critical,
    };
    let should_nuke = rot_score >= 60;
    let recommended_action = match status {
        RotStatus::Fresh => "Continue in current context window.".to_string(),
        RotStatus::Aging => "Keep delta tight; pin winning visual/code anchors before next run.".to_string(),
        RotStatus::Rotten => "Nuke rotten context window and respawn a fresh thread with the Zero-Rot Handoff Packet.".to_string(),
        RotStatus::Critical => "STOP immediately, create git checkpoint, nuke rotten context, and restart from pinned anchors + bounded delta.".to_string(),
    };

    ContextRotReport {
        rot_score,
        status,
        should_nuke,
        signals,
        recommended_action,
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct FreshHandoffPacket {
    pub handoff_id: String,
    pub previous_thread_id: String,
    pub rot_report: ContextRotReport,
    pub git_checkpoint_ref: String,
    pub git_checkpoint_sha: String,
    pub wins: Vec<String>,
    pub forbidden_regressions: Vec<String>,
    pub next_delta: String,
    pub handoff_prompt: String,
}

fn collect_unique_ref_outcomes(pinned_refs: &[PinnedVisualRef]) -> (Vec<String>, Vec<String>) {
    let mut wins = Vec::new();
    let mut losses = Vec::new();
    for r in pinned_refs {
        for w in &r.wins {
            if !wins.contains(w) {
                wins.push(w.clone());
            }
        }
        for l in &r.losses {
            if !losses.contains(l) {
                losses.push(l.clone());
            }
        }
    }
    (wins, losses)
}

fn append_scope_section(out: &mut String, sc: &ScopeContract) {
    out.push_str("## Anchor + Delta + Scope Constraints\n");
    if !sc.delta_objective.is_empty() {
        out.push_str(&format!("- Delta Objective: {}\n", sc.delta_objective));
    }
    if !sc.anchors.is_empty() {
        let anchors: Vec<String> = sc
            .anchors
            .iter()
            .map(|a| format!("`{}` ({})", a.path, if a.read_only { "READ-ONLY" } else { "ref" }))
            .collect();
        out.push_str(&format!("- Locked Anchors: {}\n", anchors.join(", ")));
    }
    if !sc.allow_paths.is_empty() {
        out.push_str(&format!("- Allow Paths: {}\n", sc.allow_paths.join(", ")));
    }
    if !sc.forbid_paths.is_empty() {
        out.push_str(&format!("- Forbid Paths: {}\n", sc.forbid_paths.join(", ")));
    }
    if sc.max_changed_lines > 0 {
        out.push_str(&format!("- Max Changed Lines: {}\n", sc.max_changed_lines));
    }
    out.push('\n');
}

fn append_bullet_section(out: &mut String, heading: &str, items: &[String]) {
    if items.is_empty() {
        return;
    }
    out.push_str(heading);
    for item in items {
        out.push_str(&format!("- {item}\n"));
    }
    out.push('\n');
}

pub fn build_fresh_handoff_packet(
    previous_thread_id: &str,
    rot_report: ContextRotReport,
    signature: Option<&SpecSignature>,
    scope: Option<&ScopeContract>,
    pinned_refs: &[PinnedVisualRef],
    git_checkpoint_ref: &str,
    git_checkpoint_sha: &str,
    next_delta: &str,
) -> FreshHandoffPacket {
    let (wins, forbidden_regressions) = collect_unique_ref_outcomes(pinned_refs);
    let mut prompt = format!(
        "# ZERO-ROT FRESH CONTEXT HANDOFF\nPrevious thread `{previous_thread_id}` was nuked at context rot {}/100 ({}).\n",
        rot_report.rot_score,
        rot_report.status.as_str()
    );
    if !git_checkpoint_sha.is_empty() {
        prompt.push_str(&format!(
            "Safety Git Checkpoint: `{git_checkpoint_ref}` @ `{git_checkpoint_sha}`\n"
        ));
    }
    prompt.push('\n');

    if let Some(sig) = signature {
        prompt.push_str(&format!(
            "## Locked Specification (`{}`)\n{}\n\n",
            sig.signature_string(),
            sig.instructions
        ));
    }
    if let Some(sc) = scope {
        append_scope_section(&mut prompt, sc);
    }
    let ref_lines: Vec<String> = pinned_refs
        .iter()
        .map(|r| {
            let ts = r.timestamp_sec.map(|t| format!(" @{t}s")).unwrap_or_default();
            format!(
                "[{}][{}] {} (`{}{}`) — {}",
                r.status.to_uppercase(),
                r.media_kind,
                r.label,
                r.path_or_url,
                ts,
                r.notes
            )
        })
        .collect();
    append_bullet_section(&mut prompt, "## Pinned Visual & Video Reference Tree Anchors\n", &ref_lines);
    append_bullet_section(&mut prompt, "## Verified Wins to Preserve\n", &wins);
    append_bullet_section(&mut prompt, "## Recorded Losses (Do NOT Repeat)\n", &forbidden_regressions);

    let objective = if !next_delta.trim().is_empty() {
        next_delta.trim()
    } else {
        scope
            .map(|s| s.delta_objective.as_str())
            .filter(|s| !s.trim().is_empty())
            .unwrap_or("Execute the next bounded delta and prove with real artifacts.")
    };
    prompt.push_str(&format!("## Immediate Next Bounded Delta\n{objective}\n"));

    FreshHandoffPacket {
        handoff_id: format!("handoff-{}", Utc::now().format("%Y%m%d%H%M%S")),
        previous_thread_id: previous_thread_id.to_string(),
        rot_report,
        git_checkpoint_ref: git_checkpoint_ref.to_string(),
        git_checkpoint_sha: git_checkpoint_sha.to_string(),
        wins,
        forbidden_regressions,
        next_delta: objective.to_string(),
        handoff_prompt: prompt,
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct GitCheckpointRecord {
    pub id: String,
    pub repo_root: String,
    pub ref_name: String,
    pub commit_sha: String,
    pub base_head: String,
    pub dirty_snapshot: bool,
    pub label: String,
    pub created_at: String,
}

fn sanitize_ref_label(raw: &str) -> String {
    let cleaned: String = raw
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || c == '-' || c == '_' {
                c.to_ascii_lowercase()
            } else {
                '-'
            }
        })
        .collect();
    let trimmed = cleaned.trim_matches('-');
    if trimmed.is_empty() {
        "parallel".to_string()
    } else {
        trimmed.chars().take(48).collect()
    }
}

fn run_git_with_index(repo_root: &Path, index_file: &Path, args: &[&str]) -> GitOut {
    match Command::new("git")
        .args(args)
        .current_dir(repo_root)
        .env("GIT_INDEX_FILE", index_file)
        .output()
    {
        Ok(o) => GitOut {
            ok: o.status.success(),
            stdout: String::from_utf8_lossy(&o.stdout).to_string(),
            stderr: String::from_utf8_lossy(&o.stderr).to_string(),
        },
        Err(e) => GitOut {
            ok: false,
            stdout: String::new(),
            stderr: e.to_string(),
        },
    }
}

fn capture_full_worktree_snapshot(
    top_dir: &Path,
    base_head: &str,
    index_tree: &str,
    label: &str,
) -> Result<String, String> {
    let scratch_tmp = top_dir.join(".scratch").join("tmp");
    std::fs::create_dir_all(&scratch_tmp)
        .map_err(|e| format!("create .scratch/tmp for checkpoint index failed: {e}"))?;
    let tmp_idx = scratch_tmp.join(format!(
        "dmb-cp-idx-{}-{}.idx",
        std::process::id(),
        Utc::now().timestamp_nanos_opt().unwrap_or(0)
    ));
    let _ = std::fs::remove_file(&tmp_idx);
    let read_res = run_git_with_index(top_dir, &tmp_idx, &["read-tree", base_head]);
    if !read_res.ok {
        let _ = std::fs::remove_file(&tmp_idx);
        return Err(format!("git read-tree HEAD failed: {}", read_res.stderr.trim()));
    }
    let add_res = run_git_with_index(top_dir, &tmp_idx, &["add", "-A", "--", ".", ":!.scratch"]);
    if !add_res.ok {
        let _ = std::fs::remove_file(&tmp_idx);
        return Err(format!("git add -A snapshot failed: {}", add_res.stderr.trim()));
    }
    let tree_res = run_git_with_index(top_dir, &tmp_idx, &["write-tree"]);
    let _ = std::fs::remove_file(&tmp_idx);
    if !tree_res.ok {
        return Err(format!("git write-tree snapshot failed: {}", tree_res.stderr.trim()));
    }
    let wt_tree = tree_res.stdout.trim();
    let idx_commit = run_git_in(
        top_dir,
        &[
            "commit-tree",
            index_tree,
            "-p",
            base_head,
            "-m",
            "deepmodebot checkpoint index snapshot",
        ],
    );
    if !idx_commit.ok {
        return Err(format!("git commit-tree index failed: {}", idx_commit.stderr.trim()));
    }
    let idx_commit_sha = idx_commit.stdout.trim();
    let msg = format!(
        "deepmodebot pre-parallel checkpoint: {label}\n\ndmb-index-commit: {idx_commit_sha}\ndmb-index-tree: {index_tree}\ndmb-base-head: {base_head}"
    );
    let commit = run_git_in(
        top_dir,
        &[
            "commit-tree",
            wt_tree,
            "-p",
            base_head,
            "-p",
            idx_commit_sha,
            "-m",
            &msg,
        ],
    );
    if !commit.ok {
        return Err(format!("git commit-tree snapshot failed: {}", commit.stderr.trim()));
    }
    Ok(commit.stdout.trim().to_string())
}

pub fn create_pre_parallel_git_checkpoint(
    repo_root: &Path,
    label: &str,
) -> Result<GitCheckpointRecord, String> {
    let top_res = run_git_in(repo_root, &["rev-parse", "--show-toplevel"]);
    if !top_res.ok {
        return Err(format!("not a git repository: {}", top_res.stderr.trim()));
    }
    let top_dir = PathBuf::from(top_res.stdout.trim());
    let head = run_git_in(&top_dir, &["rev-parse", "--verify", "HEAD"]);
    if !head.ok {
        return Err(format!("git rev-parse HEAD failed: {}", head.stderr.trim()));
    }
    let base_head = head.stdout.trim().to_string();
    let idx_tree_res = run_git_in(&top_dir, &["write-tree"]);
    if !idx_tree_res.ok {
        return Err(format!("git write-tree index failed: {}", idx_tree_res.stderr.trim()));
    }
    let index_tree = idx_tree_res.stdout.trim().to_string();
    let status = run_git_in(&top_dir, &["status", "--porcelain"]);
    if !status.ok {
        return Err(format!("git status failed: {}", status.stderr.trim()));
    }
    let dirty_snapshot = status.stdout.lines().any(|l| !l.trim().is_empty());
    let commit_sha = capture_full_worktree_snapshot(&top_dir, &base_head, &index_tree, label)?;

    let now = Utc::now();
    let ts = now.format("%Y%m%dT%H%M%S%3fZ").to_string();
    let safe_label = sanitize_ref_label(label);
    let id = format!("{safe_label}-{ts}");
    let ref_name = format!("refs/deepmodebot/checkpoints/{id}");

    let upd = run_git_in(&top_dir, &["update-ref", &ref_name, &commit_sha]);
    if !upd.ok {
        return Err(format!("git update-ref failed: {}", upd.stderr.trim()));
    }

    Ok(GitCheckpointRecord {
        id,
        repo_root: top_dir.to_string_lossy().to_string(),
        ref_name,
        commit_sha,
        base_head,
        dirty_snapshot,
        label: label.to_string(),
        created_at: now.to_rfc3339(),
    })
}

pub fn list_git_checkpoints(repo_root: &Path) -> Result<Vec<GitCheckpointRecord>, String> {
    let res = run_git_in(
        repo_root,
        &[
            "for-each-ref",
            "--sort=-creatordate",
            "--format=%(refname)\t%(objectname)\t%(creatordate:iso-strict)",
            "refs/deepmodebot/checkpoints",
        ],
    );
    if !res.ok {
        return Err(format!("git for-each-ref failed: {}", res.stderr.trim()));
    }
    let mut out = Vec::new();
    for line in res.stdout.lines() {
        let parts: Vec<&str> = line.split('\t').collect();
        if parts.len() < 2 {
            continue;
        }
        let ref_name = parts[0].trim().to_string();
        let commit_sha = parts[1].trim().to_string();
        let created_at = parts.get(2).copied().unwrap_or("").trim().to_string();
        let id = ref_name
            .strip_prefix("refs/deepmodebot/checkpoints/")
            .unwrap_or(&ref_name)
            .to_string();
        out.push(GitCheckpointRecord {
            id: id.clone(),
            repo_root: repo_root.to_string_lossy().to_string(),
            ref_name,
            commit_sha: commit_sha.clone(),
            base_head: commit_sha,
            dirty_snapshot: false,
            label: id,
            created_at,
        });
    }
    Ok(out)
}

pub fn rollback_git_checkpoint(repo_root: &Path, ref_name: &str) -> Result<String, String> {
    if !ref_name.starts_with("refs/deepmodebot/checkpoints/") || ref_name.contains("..") {
        return Err("invalid checkpoint ref name".to_string());
    }
    let top_res = run_git_in(repo_root, &["rev-parse", "--show-toplevel"]);
    if !top_res.ok {
        return Err(format!("git rev-parse --show-toplevel failed: {}", top_res.stderr.trim()));
    }
    let top_dir = PathBuf::from(top_res.stdout.trim());
    let verify = run_git_in(&top_dir, &["rev-parse", "--verify", ref_name]);
    if !verify.ok {
        return Err(format!("checkpoint ref not found: {ref_name}"));
    }
    let sha = verify.stdout.trim().to_string();
    let msg_res = run_git_in(&top_dir, &["log", "-1", "--format=%B", &sha]);
    let saved_index_tree = msg_res
        .stdout
        .lines()
        .find_map(|l| l.strip_prefix("dmb-index-tree:").map(str::trim))
        .filter(|s| !s.is_empty())
        .map(String::from);
    if let Some(tree_sha) = &saved_index_tree {
        let check_tree = run_git_in(&top_dir, &["cat-file", "-e", &format!("{tree_sha}^{{tree}}")]);
        if !check_tree.ok {
            return Err(format!("checkpoint index tree `{tree_sha}` is unavailable; rollback aborted before mutating workspace"));
        }
    }
    let restore = run_git_in(&top_dir, &["read-tree", "--reset", "-u", &sha]);
    if !restore.ok {
        return Err(format!("git read-tree restore failed: {}", restore.stderr.trim()));
    }
    let idx_restore = match saved_index_tree.as_deref() {
        Some(tree_sha) => run_git_in(&top_dir, &["read-tree", tree_sha]),
        None => run_git_in(&top_dir, &["reset", "--mixed", "HEAD"]),
    };
    if !idx_restore.ok {
        return Err(format!("git index restore failed: {}", idx_restore.stderr.trim()));
    }
    Ok(sha)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    #[test]
    fn scope_and_rot_scores_and_handoff_packet_distill_clean_state() {
        let fresh = assess_context_rot(&ContextRotInput {
            turn_count: 2,
            total_tokens: 4_000,
            ..Default::default()
        });
        assert_eq!(fresh.status, RotStatus::Fresh);
        assert!(!fresh.should_nuke);

        let rotten = assess_context_rot(&ContextRotInput {
            turn_count: 14,
            total_tokens: 72_000,
            failed_runs: 4,
            consecutive_failures: 3,
            scope_violations: 1,
            loss_nodes: 2,
        });
        assert!(rotten.should_nuke);
        assert!(rotten.rot_score >= 80);
        assert_eq!(rotten.status, RotStatus::Critical);

        let sig = SpecSignature::parse("vague_prompt -> patch: Code", Some("Refine combat sprites.")).unwrap();
        let scope = ScopeContract {
            active: true,
            delta_objective: "Fix king try B slam smear".into(),
            allow_paths: vec!["assets/sprites/**".into()],
            ..Default::default()
        };
        let refs = vec![PinnedVisualRef {
            id: "n1".into(),
            label: "king · try A".into(),
            media_kind: "image".into(),
            path_or_url: "refs/king-a.png".into(),
            status: "win".into(),
            timestamp_sec: None,
            notes: "Great silhouette".into(),
            parent_id: String::new(),
            wins: vec!["Clean 8-dir silhouette".into()],
            losses: vec!["Green chroma fringe".into()],
            improvements: vec![],
        }];
        let packet = build_fresh_handoff_packet(
            "thread-old",
            rotten,
            Some(&sig),
            Some(&scope),
            &refs,
            "refs/deepmodebot/checkpoints/parallel-1",
            "abc1234",
            "Remove green chroma halo on try B",
        );
        assert!(packet.handoff_prompt.contains("ZERO-ROT FRESH CONTEXT HANDOFF"));
        assert!(packet.handoff_prompt.contains("Clean 8-dir silhouette"));
        assert!(packet.handoff_prompt.contains("Green chroma fringe"));
        assert!(packet.handoff_prompt.contains("Remove green chroma halo on try B"));
    }

    #[test]
    fn scope_and_rot_pre_parallel_git_checkpoint_creates_and_rolls_back_dirty_work() {
        let dir = std::env::temp_dir().join(format!(
            "dmb-ckpt-test-{}-{}",
            std::process::id(),
            Utc::now().timestamp_nanos_opt().unwrap_or(0)
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        assert!(run_git_in(&dir, &["init"]).ok);
        assert!(run_git_in(&dir, &["config", "user.email", "test@local"]).ok);
        assert!(run_git_in(&dir, &["config", "user.name", "test"]).ok);
        fs::write(dir.join("hero.txt"), "v1-clean\n").unwrap();
        assert!(run_git_in(&dir, &["add", "hero.txt"]).ok);
        assert!(run_git_in(&dir, &["commit", "-m", "init"]).ok);

        fs::write(dir.join("hero.txt"), "v2-wip-before-parallel\n").unwrap();
        let cp = create_pre_parallel_git_checkpoint(&dir, "arena-match").unwrap();
        assert!(cp.dirty_snapshot);
        assert!(cp.ref_name.starts_with("refs/deepmodebot/checkpoints/arena-match-"));

        fs::write(dir.join("hero.txt"), "v3-broken-parallel\n").unwrap();
        let rolled = rollback_git_checkpoint(&dir, &cp.ref_name).unwrap();
        assert_eq!(rolled, cp.commit_sha);
        assert_eq!(fs::read_to_string(dir.join("hero.txt")).unwrap().trim(), "v2-wip-before-parallel");

        let listed = list_git_checkpoints(&dir).unwrap();
        assert!(listed.iter().any(|r| r.ref_name == cp.ref_name));
        let _ = fs::remove_dir_all(&dir);
    }
}
