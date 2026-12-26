use std::path::PathBuf;
use std::process::{Command, ExitCode};

use dmb_core::process::which;
use dmb_core::windows_job::JobGuard;

use crate::Pool;

const USAGE: &str = "Usage: dmb world <command> [--root DIR]

Lends running copies of the app to tests. A copy stays up between tests, is reset before each one and
belongs to one test at a time, so many tests can run at once without disturbing each other.

  run [--world NAME] -- COMMAND  Wait for a free copy, put it into this world and run the test
  show [--json]                  The copies, which run and which are lent
  stop                           End the copies that no test uses

The test gets DMB_WORLD_PORT, DMB_WORLD_URL, DMB_WORLD_SLOT and DMB_WORLD_NAME.

Settings are in .deepmodebot/world.json, for example:
  { \"slots\": 4, \"port\": 4100,
    \"start\": \"node server.js --port {port}\",
    \"ready\": \"http://127.0.0.1:{port}/health\",
    \"reset\": \"node e2e/reset.js {port} {world}\" }

Without \"reset\" a copy is started anew for each test. A copy is also started anew when the sources
changed, unless \"live\" is true because the app picks up changes by itself.";

fn world_name(name: &str) -> Result<String, String> {
    // The name goes into a shell command.
    let fine = !name.is_empty() && name.len() <= 64 && name.chars().all(|c| c.is_ascii_alphanumeric() || "-_.".contains(c)) && !name.starts_with(['-', '.']);
    if fine { Ok(name.into()) } else { Err(format!("a world name has letters, digits, dots, dashes and underscores, unlike {name:?}")) }
}

fn run(pool: &Pool, args: &[String]) -> Result<ExitCode, String> {
    let split = args.iter().position(|arg| arg == "--").ok_or("put -- before the test to run")?;
    let world = match &args[..split] {
        [] => "default".to_string(),
        [flag, name] if flag == "--world" => world_name(name)?,
        [other, ..] => return Err(format!("unexpected argument {other}")),
    };
    let (program, rest) = args[split + 1..].split_first().ok_or("name a test to run after --")?;
    let lease = pool.lend(&world, || eprintln!("world: all copies are lent, waiting for one"))?;
    let port = lease.copy.port;
    let mut test = Command::new(which(program).unwrap_or_else(|| PathBuf::from(program)));
    test.args(rest).env("DMB_WORLD_PORT", port.to_string()).env("DMB_WORLD_URL", format!("http://127.0.0.1:{port}"))
        .env("DMB_WORLD_SLOT", lease.copy.slot.to_string()).env("DMB_WORLD_NAME", &world);
    let tree = JobGuard::new_kill_on_close().map_err(|error| error.to_string())?;
    let mut test = test.spawn().map_err(|error| format!("cannot start {program}: {error}"))?;
    tree.assign_pid(test.id()).map_err(|error| error.to_string())?;
    let status = test.wait().map_err(|error| error.to_string())?;
    if !status.success() { eprintln!("world: the log of the app is in {}", lease.copy.log().display()); }
    Ok(ExitCode::from(status.code().and_then(|code| u8::try_from(code).ok()).unwrap_or(1)))
}

fn show(pool: &Pool, as_json: bool) -> Result<ExitCode, String> {
    for (slot, port, runs, lent) in pool.slots()? {
        if as_json {
            println!("{}", serde_json::json!({ "slot": slot, "port": port, "runs": runs, "lent": lent }));
        } else {
            println!("{slot}  port {port}  {}", match (runs, lent) { (_, true) => "lent to a test", (true, _) => "free and running", _ => "free, not started" });
        }
    }
    Ok(ExitCode::SUCCESS)
}

fn execute(args: &[String]) -> Result<ExitCode, String> {
    let mut args = args.to_vec();
    let own = args.iter().position(|arg| arg == "--").unwrap_or(args.len());
    let root = match args[..own].iter().position(|arg| arg == "--root") {
        Some(at) if at + 1 < own => { args.remove(at); PathBuf::from(args.remove(at)) }
        Some(_) => return Err("--root needs a folder".into()),
        None => PathBuf::from("."),
    };
    let (command, rest) = args.split_first().ok_or("name a command")?;
    match (command.as_str(), rest) {
        ("run", rest) => run(&Pool::open(&root)?, rest),
        ("show", []) => show(&Pool::open(&root)?, false),
        ("show", [json]) if json == "--json" => show(&Pool::open(&root)?, true),
        ("stop", []) => {
            let (ended, lent) = Pool::open(&root)?.stop()?;
            println!("{ended} ended, {lent} still lent to a test");
            Ok(ExitCode::SUCCESS)
        }
        _ => Err(format!("unexpected {}", args.join(" "))),
    }
}

pub fn run_cli(args: &[String]) -> ExitCode {
    let own = args.iter().take_while(|arg| *arg != "--");
    if args.is_empty() || own.clone().any(|arg| matches!(arg.as_str(), "--help" | "-h" | "help")) {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    execute(args).unwrap_or_else(|error| { eprintln!("world: {error}"); ExitCode::from(2) })
}
