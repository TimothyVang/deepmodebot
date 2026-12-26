//! A claimed worktree starts with the finished builds of the repository.

mod board_repo;

use std::fs;
use std::path::Path;
use std::process::Command;

use board_repo::{job, Repo};
use dmb_state::board::Board;

fn cargo_run(checkout: &Path) -> (String, String) {
    let cargo = std::env::var_os("CARGO").unwrap_or_else(|| "cargo".into());
    let run = Command::new(cargo).args(["run", "--offline", "-p", "app"]).current_dir(checkout)
        .env_remove("CARGO_TARGET_DIR").env_remove("CARGO_BUILD_TARGET_DIR").output().unwrap();
    let progress = String::from_utf8_lossy(&run.stderr).into_owned();
    assert!(run.status.success(), "{progress}");
    (String::from_utf8_lossy(&run.stdout).replace('\\', "/").trim().to_string(), progress)
}

fn write(root: &Path, files: &[(&str, &str)]) {
    for (path, text) in files {
        fs::create_dir_all(root.join(path).parent().unwrap()).unwrap();
        fs::write(root.join(path), text).unwrap();
    }
}

#[test]
fn a_claimed_worktree_reuses_unchanged_builds_and_never_runs_another_worktrees_code() {
    let repo = Repo::new("warm");
    write(&repo.0, &[
        ("Cargo.toml", "[workspace]\nmembers = [\"app\", \"same\", \"differs\"]\nresolver = \"2\"\n"),
        ("app/Cargo.toml", "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n[dependencies]\nsame = { path = \"../same\" }\ndiffers = { path = \"../differs\" }\n"),
        ("app/src/main.rs", "fn main() { println!(\"{} {} {}\", same::word(), differs::word(), env!(\"CARGO_MANIFEST_DIR\")); }\n"),
        ("same/Cargo.toml", "[package]\nname = \"same\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"),
        ("same/src/lib.rs", "pub fn word() -> &'static str { \"same\" }\n"),
        ("differs/Cargo.toml", "[package]\nname = \"differs\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"),
        ("differs/src/lib.rs", "pub fn word() -> &'static str { \"trunk\" }\n"),
        (".gitignore", ".scratch/\n.worktrees/\ntarget/\n"),
        (".gitattributes", "* -text\n"),
    ]);
    cargo_run(&repo.0);
    repo.commit(&repo.0);
    write(&repo.0, &[("differs/src/lib.rs", "pub fn word() -> &'static str { \"dirty\" }\n")]);
    assert!(cargo_run(&repo.0).0.starts_with("same dirty "));

    let mut board = Board::open(&repo.0).unwrap();
    board.add(job("a", &[])).unwrap();
    let worktree = board.claim("one", 1_000, 600).unwrap().unwrap().worktree;
    let (said, progress) = cargo_run(Path::new(&worktree));
    assert_eq!(said, format!("same trunk {worktree}/app"), "{progress}");
    assert!(!progress.contains("Compiling same"), "{progress}");

    write(Path::new(&worktree), &[("same/src/lib.rs", "pub fn word() -> &'static str { \"new\" }\n")]);
    assert!(cargo_run(Path::new(&worktree)).0.starts_with("new trunk "));
    let (said, progress) = cargo_run(&repo.0);
    assert!(said.starts_with("same dirty "), "{said}");
    assert!(!progress.contains("Compiling"), "the other worktree must stay finished: {progress}");
}
