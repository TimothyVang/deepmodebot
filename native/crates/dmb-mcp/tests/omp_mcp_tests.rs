//! Comprehensive unit & integration test suite for `dmb-mcp`.
//! Ports 100% of `test_omp_mcp.py` plus extra parity, framing, truncation,
//! error-code, `resources/read`, and streaming non-EOF I/O tests.
//! Uses a compiled native Rust mock `omp` binary (zero Node/Python spawned!).

use dmb_mcp::{
    build_child_env, discover_skills, execute_omp, handle_request, handle_request_with_env,
    inspect_mcp_servers, parse_frontmatter_summary, parse_ndjson_output, parse_timeout_seconds,
    quote_win_cmd_arg, resolve_omp_executable, serve_io_with_env, Framing, ServerEnv,
    MAX_NON_JSON_CHARS, MAX_STDERR_CHARS,
};
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::io::{self, BufReader, Cursor, Read, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::{mpsc, OnceLock};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

const MOCK_OMP_RS: &str = r##"
use std::env;
use std::io::{self, Read, Write};
use std::process::Command;
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

fn json_escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    out.push('"');
    for ch in s.chars() {
        match ch {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            c if (c as u32) < 0x20 => {
                out.push_str(&format!("\\u{:04x}", c as u32));
            }
            c => out.push(c),
        }
    }
    out.push('"');
    out
}

fn has_env_ci(key: &str) -> bool {
    env::vars().any(|(k, _)| k.eq_ignore_ascii_case(key))
}

fn get_env_ci(key: &str) -> String {
    if let Ok(v) = env::var(key) {
        return v;
    }
    env::vars()
        .find(|(k, _)| k.eq_ignore_ascii_case(key))
        .map(|(_, v)| v)
        .unwrap_or_default()
}

fn now_secs() -> f64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs_f64()
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    if args.iter().any(|a| a == "--version" || a == "-v") {
        println!("omp 18.20.0-mock");
        std::process::exit(0);
    }

    let started = now_secs();
    let mut stdin_text = String::new();
    let _ = io::stdin().read_to_string(&mut stdin_text);

    if stdin_text.contains("__HANG_WITH_CHILD__") {
        #[cfg(windows)]
        let _child = Command::new("cmd.exe")
            .args(["/d", "/c", "ping -n 60 127.0.0.1 >nul"])
            .spawn();
        #[cfg(not(windows))]
        let _child = Command::new("sleep").arg("60").spawn();
        thread::sleep(Duration::from_secs(60));
    } else if stdin_text.contains("__HANG__") {
        thread::sleep(Duration::from_secs(60));
    }

    if let Some(pos) = stdin_text.find("__SLEEP_MS:") {
        let rest = &stdin_text[pos + "__SLEEP_MS:".len()..];
        if let Some(end) = rest.find("__") {
            if let Ok(ms) = rest[..end].parse::<u64>() {
                thread::sleep(Duration::from_millis(ms));
            }
        }
    }

    if stdin_text.contains("__STDERR_FLOOD__") {
        let mut msg = "E".repeat(80_000);
        msg.push_str("TAIL_MARKER");
        let _ = io::stderr().write_all(msg.as_bytes());
        let _ = io::stderr().flush();
        std::process::exit(1);
    }

    if stdin_text.contains("__NON_JSON__") {
        println!("plain line 1");
        println!("plain line 2");
        std::process::exit(0);
    }

    if stdin_text.contains("__RESULT_EVENT__") {
        println!(r#"{{"type":"result","result":"from-result-event"}}"#);
        std::process::exit(0);
    }

    if stdin_text.contains("__ERROR_STOP__") {
        println!(
            r#"{{"type":"message_end","message":{{"role":"assistant","model":"claude-sonnet-mock","provider":"anthropic","stopReason":"error","errorMessage":"synthetic provider error","content":[{{"type":"text","text":"partial"}}]}}}}"#
        );
        std::process::exit(0);
    }

    let finished = now_secs();
    let cwd = env::current_dir()
        .map(|p| p.to_string_lossy().to_string())
        .unwrap_or_default();

    let args_json: Vec<String> = args.iter().map(|a| json_escape(a)).collect();
    let record = format!(
        concat!(
            "{{",
            "\"args\":[{}],",
            "\"stdin\":{},",
            "\"cwd\":{},",
            "\"started\":{:.6},",
            "\"finished\":{:.6},",
            "\"has_anthropic_key\":{},",
            "\"has_anthropic_auth_token\":{},",
            "\"has_openai_key\":{},",
            "\"has_codex_key\":{},",
            "\"has_gemini_key\":{},",
            "\"has_google_key\":{},",
            "\"has_bedrock\":{},",
            "\"has_vertex\":{},",
            "\"has_foundry\":{},",
            "\"tmpdir\":{},",
            "\"tmp\":{},",
            "\"temp\":{},",
            "\"pythondontwritebytecode\":{}",
            "}}"
        ),
        args_json.join(","),
        json_escape(&stdin_text),
        json_escape(&cwd),
        started,
        finished,
        has_env_ci("ANTHROPIC_API_KEY"),
        has_env_ci("ANTHROPIC_AUTH_TOKEN"),
        has_env_ci("OPENAI_API_KEY"),
        has_env_ci("CODEX_API_KEY"),
        has_env_ci("GEMINI_API_KEY"),
        has_env_ci("GOOGLE_API_KEY"),
        has_env_ci("CLAUDE_CODE_USE_BEDROCK"),
        has_env_ci("CLAUDE_CODE_USE_VERTEX"),
        has_env_ci("CLAUDE_CODE_USE_FOUNDRY"),
        json_escape(&get_env_ci("TMPDIR")),
        json_escape(&get_env_ci("TMP")),
        json_escape(&get_env_ci("TEMP")),
        json_escape(&get_env_ci("PYTHONDONTWRITEBYTECODE")),
    );

    println!(r#"{{"type":"session_init","sessionId":"mock-s1"}}"#);
    println!(
        "{{\"type\":\"message_end\",\"message\":{{\"role\":\"assistant\",\"model\":\"claude-sonnet-mock\",\"provider\":\"anthropic\",\"stopReason\":\"stop\",\"content\":[{{\"type\":\"text\",\"text\":{}}}],\"usage\":{{\"input\":12,\"output\":8}}}}}}",
        json_escape(&record)
    );
}
"##;

struct TestFixture {
    root: PathBuf,
    home: PathBuf,
    bin_dir: PathBuf,
    workspace: PathBuf,
    plugin_root: PathBuf,
    mock_exe: PathBuf,
    env: ServerEnv,
}

fn compiled_mock_binary() -> &'static PathBuf {
    static MOCK_BIN: OnceLock<PathBuf> = OnceLock::new();
    MOCK_BIN.get_or_init(|| {
        let stamp = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_nanos();
        let dir = PathBuf::from(env!("CARGO_TARGET_TMPDIR")).join(format!(
            "dmb-mcp-mock-bin-{}-{stamp}",
            std::process::id()
        ));
        fs::create_dir_all(&dir).expect("create mock bin dir");
        let src = dir.join("mock_omp.rs");
        fs::write(&src, MOCK_OMP_RS).expect("write mock_omp.rs");
        let ext = if cfg!(windows) { ".exe" } else { "" };
        let exe = dir.join(format!("mock_omp{ext}"));
        let rustc = std::env::var("RUSTC").unwrap_or_else(|_| "rustc".to_string());
        let output = Command::new(&rustc)
            .arg("--edition=2021")
            .arg("-O")
            .arg(&src)
            .arg("-o")
            .arg(&exe)
            .output()
            .expect("invoke rustc to compile mock_omp");
        assert!(
            output.status.success(),
            "failed to compile mock_omp.rs:\n{}",
            String::from_utf8_lossy(&output.stderr)
        );
        exe
    })
}

fn real_plugin_root() -> PathBuf {
    let manifest_dir = PathBuf::from(env!("CARGO_MANIFEST_DIR"));
    let repo_root = manifest_dir
        .ancestors()
        .nth(3)
        .expect("repo root from CARGO_MANIFEST_DIR");
    let candidate = repo_root.join("plugins").join("deepmodebot");
    assert!(
        candidate.join("skills").join("deepmodebot").join("SKILL.md").exists(),
        "expected plugin root at {}",
        candidate.display()
    );
    candidate
}

impl TestFixture {
    fn new(tag: &str) -> Self {
        let stamp = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_nanos();
        let root = PathBuf::from(env!("CARGO_TARGET_TMPDIR")).join(format!(
            "dmb-mcp-test-{tag}-{}-{stamp}",
            std::process::id()
        ));
        let home = root.join("home");
        let bin_dir = root.join("bin");
        let workspace = root.join("workspace");
        fs::create_dir_all(&home).unwrap();
        fs::create_dir_all(&bin_dir).unwrap();
        fs::create_dir_all(&workspace).unwrap();

        // Workspace .omp skill + subdirectory
        let ws_skill = workspace.join(".omp").join("skills").join("ws-demo");
        fs::create_dir_all(ws_skill.join("subdir")).unwrap();
        fs::write(
            ws_skill.join("SKILL.md"),
            "---\nname: ws-demo\ndescription: \"Workspace demo skill\"\n---\nWorkspace skill body.\n",
        )
        .unwrap();
        fs::write(ws_skill.join("notes.txt"), "extra reference note").unwrap();
        fs::write(ws_skill.join("subdir").join("nested.md"), "nested doc").unwrap();

        // Workspace .agents skill
        let ag_skill = workspace.join(".agents").join("skills").join("agents-demo");
        fs::create_dir_all(&ag_skill).unwrap();
        fs::write(
            ag_skill.join("SKILL.md"),
            "---\nname: agents-demo\ndescription: \"Agents dir skill\"\n---\nAgents skill body.\n",
        )
        .unwrap();

        // User $PI_CODING_AGENT_DIR skill
        let user_skill = home
            .join(".omp")
            .join("agent")
            .join("skills")
            .join("user-demo");
        fs::create_dir_all(&user_skill).unwrap();
        fs::write(
            user_skill.join("SKILL.md"),
            "---\nname: user-demo\ndescription: \"User skill\"\n---\nUser skill body.\n",
        )
        .unwrap();

        // ~/.omp/plugins/node_modules unscoped + scoped package skills
        let nm_skill = home
            .join(".omp")
            .join("plugins")
            .join("node_modules")
            .join("pkg-a")
            .join("skills")
            .join("nm-demo");
        fs::create_dir_all(&nm_skill).unwrap();
        fs::write(
            nm_skill.join("SKILL.md"),
            "---\nname: nm-demo\ndescription: \"Node modules skill\"\n---\nNM skill body.\n",
        )
        .unwrap();

        let scoped_skill = home
            .join(".omp")
            .join("plugins")
            .join("node_modules")
            .join("@acme")
            .join("pkg-b")
            .join("skills")
            .join("scoped-demo");
        fs::create_dir_all(&scoped_skill).unwrap();
        fs::write(
            scoped_skill.join("SKILL.md"),
            "---\nname: scoped-demo\ndescription: \"Scoped package skill\"\n---\nScoped skill body.\n",
        )
        .unwrap();

        // ~/.omp/plugins/installed_plugins.json marketplace skill
        let market_install = root.join("marketplace-pkg");
        let market_skill = market_install.join("skills").join("market-demo");
        fs::create_dir_all(&market_skill).unwrap();
        fs::write(
            market_skill.join("SKILL.md"),
            "---\nname: market-demo\ndescription: \"Marketplace skill\"\n---\nMarket body.\n",
        )
        .unwrap();
        fs::write(
            home.join(".omp")
                .join("plugins")
                .join("installed_plugins.json"),
            serde_json::to_string(&json!({
                "plugins": {
                    "acme@market": [
                        { "installPath": market_install.to_string_lossy() }
                    ]
                }
            }))
            .unwrap(),
        )
        .unwrap();

        // User MCP config with secrets that must be redacted
        let mcp_file = home.join(".omp").join("agent").join("mcp.json");
        fs::write(
            &mcp_file,
            serde_json::to_string(&json!({
                "mcpServers": {
                    "local-db": {
                        "command": "dmb-db",
                        "args": ["db", "--token=TOP_SECRET_ARG"],
                        "env": { "DB_PASSWORD": "SUPER_SECRET_ENV_VALUE" }
                    },
                    "remote-api": {
                        "url": "https://mcp.example.com/v1?key=SUPER_SECRET_QUERY",
                        "headers": { "Authorization": "Bearer SUPER_SECRET_HEADER_TOKEN" }
                    }
                }
            }))
            .unwrap(),
        )
        .unwrap();

        // Wire mock `omp` on PATH (using `.cmd` wrapper on Windows to exercise cmd.exe /d /s /c quoting!)
        let mock_exe = compiled_mock_binary().clone();
        if cfg!(windows) {
            let shim = bin_dir.join("omp.cmd");
            fs::write(&shim, format!("@\"{}\" %*\r\n", mock_exe.display())).unwrap();
        } else {
            let shim = bin_dir.join("omp");
            fs::copy(&mock_exe, &shim).unwrap();
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                let mut perms = fs::metadata(&shim).unwrap().permissions();
                perms.set_mode(0o755);
                fs::set_permissions(&shim, perms).unwrap();
            }
        }

        let plugin_root = real_plugin_root();
        let overridden: HashSet<&str> = [
            "PATH",
            "OMP_BIN",
            "HOME",
            "USERPROFILE",
            "PI_CODING_AGENT_DIR",
            "PLUGIN_ROOT",
            "ANTHROPIC_API_KEY",
            "ANTHROPIC_AUTH_TOKEN",
            "OPENAI_API_KEY",
            "CODEX_API_KEY",
            "GEMINI_API_KEY",
            "GOOGLE_API_KEY",
            "CLAUDE_CODE_USE_BEDROCK",
            "CLAUDE_CODE_USE_VERTEX",
            "CLAUDE_CODE_USE_FOUNDRY",
        ]
        .into_iter()
        .collect();

        let existing_path = std::env::var("PATH")
            .or_else(|_| std::env::var("Path"))
            .unwrap_or_default();
        let sep = if cfg!(windows) { ";" } else { ":" };
        let new_path = if existing_path.is_empty() {
            bin_dir.to_string_lossy().to_string()
        } else {
            format!("{}{sep}{existing_path}", bin_dir.display())
        };

        let mut env_map = BTreeMap::new();
        for (k, v) in std::env::vars() {
            if !overridden.contains(k.to_ascii_uppercase().as_str()) {
                env_map.insert(k, v);
            }
        }
        env_map.insert("HOME".into(), home.to_string_lossy().to_string());
        env_map.insert("USERPROFILE".into(), home.to_string_lossy().to_string());
        env_map.insert(
            "PI_CODING_AGENT_DIR".into(),
            home.join(".omp").join("agent").to_string_lossy().to_string(),
        );
        env_map.insert(
            "PLUGIN_ROOT".into(),
            plugin_root.to_string_lossy().to_string(),
        );
        env_map.insert("PATH".into(), new_path);
        env_map.insert(
            "ANTHROPIC_API_KEY".into(),
            "sk-ant-should-be-stripped".into(),
        );
        env_map.insert(
            "ANTHROPIC_AUTH_TOKEN".into(),
            "tok-ant-should-be-stripped".into(),
        );
        env_map.insert(
            "OPENAI_API_KEY".into(),
            "sk-openai-should-be-stripped".into(),
        );
        env_map.insert(
            "CODEX_API_KEY".into(),
            "sk-codex-should-be-stripped".into(),
        );
        env_map.insert("GEMINI_API_KEY".into(), "gem-should-be-stripped".into());
        env_map.insert("GOOGLE_API_KEY".into(), "goog-should-be-stripped".into());
        env_map.insert("CLAUDE_CODE_USE_BEDROCK".into(), "1".into());
        env_map.insert("CLAUDE_CODE_USE_VERTEX".into(), "1".into());
        env_map.insert("CLAUDE_CODE_USE_FOUNDRY".into(), "1".into());

        Self {
            root,
            home,
            bin_dir,
            workspace,
            plugin_root,
            mock_exe,
            env: ServerEnv::Custom(env_map),
        }
    }

    fn rpc_lines(&self, messages: &[Value]) -> Vec<Value> {
        let mut raw = String::new();
        for m in messages {
            raw.push_str(&serde_json::to_string(m).unwrap());
            raw.push('\n');
        }
        let mut out = Vec::new();
        serve_io_with_env(Cursor::new(raw.into_bytes()), &mut out, &self.env)
            .expect("serve_io line framing");
        String::from_utf8(out)
            .expect("valid utf8 stdout")
            .lines()
            .filter(|l| !l.trim().is_empty())
            .map(|l| serde_json::from_str(l).expect("valid response json"))
            .collect()
    }

    fn rpc_content_length(&self, messages: &[Value]) -> Vec<Value> {
        let mut input = Vec::new();
        for m in messages {
            let body = serde_json::to_vec(m).unwrap();
            let header = format!("Content-Length: {}\r\n\r\n", body.len());
            input.extend_from_slice(header.as_bytes());
            input.extend_from_slice(&body);
        }
        let mut out = Vec::new();
        serve_io_with_env(Cursor::new(input), &mut out, &self.env)
            .expect("serve_io content-length framing");

        let mut parsed = Vec::new();
        let mut idx = 0usize;
        while idx < out.len() {
            let sep_rel = out[idx..]
                .windows(4)
                .position(|w| w == b"\r\n\r\n")
                .unwrap_or_else(|| {
                    panic!(
                        "Expected Content-Length header in {:?}",
                        String::from_utf8_lossy(&out[idx..])
                    )
                });
            let sep = idx + sep_rel;
            let head = std::str::from_utf8(&out[idx..sep]).expect("ascii header");
            assert!(
                head.to_ascii_lowercase().starts_with("content-length:"),
                "unexpected header: {head}"
            );
            let len: usize = head
                .split_once(':')
                .unwrap()
                .1
                .trim()
                .parse()
                .expect("numeric content-length");
            let body_start = sep + 4;
            let body_end = body_start + len;
            assert!(body_end <= out.len(), "truncated content-length body");
            let val: Value = serde_json::from_slice(&out[body_start..body_end])
                .expect("valid content-length json body");
            parsed.push(val);
            idx = body_end;
        }
        parsed
    }

    fn by_id(responses: &[Value]) -> HashMap<i64, Value> {
        responses
            .iter()
            .map(|r| (r["id"].as_i64().unwrap(), r.clone()))
            .collect()
    }
}

impl Drop for TestFixture {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.root);
    }
}

fn canonical_compare_path(p: &Path) -> String {
    dmb_core::paths::norm_compare_key(p)
}

#[test]
fn test_initialize_ping_and_tools_list_over_both_framings() {
    let fx = TestFixture::new("init");
    let batch = vec![
        json!({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2024-11-05"}}),
        json!({"jsonrpc": "2.0", "method": "notifications/initialized"}),
        json!({"jsonrpc": "2.0", "id": 2, "method": "ping"}),
        json!({"jsonrpc": "2.0", "id": 3, "method": "tools/list"}),
        json!({"jsonrpc": "2.0", "id": 4, "method": "resources/list"}),
        json!({"jsonrpc": "2.0", "id": 5, "method": "prompts/list"}),
    ];

    for responses in [fx.rpc_lines(&batch), fx.rpc_content_length(&batch)] {
        let ids: Vec<i64> = responses.iter().map(|r| r["id"].as_i64().unwrap()).collect();
        assert_eq!(ids, vec![1, 2, 3, 4, 5]);
        let init_res = &responses[0]["result"];
        assert_eq!(init_res["protocolVersion"], "2024-11-05");
        assert_eq!(init_res["serverInfo"]["name"], "deepmodebot-omp");
        assert_eq!(init_res["serverInfo"]["version"], "2.0.0");
        assert_eq!(responses[1]["result"], json!({}));
        let tool_names: Vec<&str> = responses[2]["result"]["tools"]
            .as_array()
            .unwrap()
            .iter()
            .map(|t| t["name"].as_str().unwrap())
            .collect();
        assert_eq!(tool_names, vec!["omp_run", "omp_task", "omp_resolve"]);
        assert_eq!(responses[3]["result"]["resources"], json!([]));
        assert_eq!(responses[4]["result"]["prompts"], json!([]));
    }

    // Protocol negotiation across all 4 supported versions + unknown fallback
    for ver in ["2026-07-28", "2025-11-25", "2025-03-26", "2024-11-05"] {
        let resp = handle_request_with_env(
            &json!({"jsonrpc": "2.0", "id": 9, "method": "initialize", "params": {"protocolVersion": ver}}),
            &fx.env,
        )
        .unwrap();
        assert_eq!(resp["result"]["protocolVersion"], ver);
    }
    let fallback = handle_request_with_env(
        &json!({"jsonrpc": "2.0", "id": 10, "method": "initialize", "params": {"protocolVersion": "1999-01-01"}}),
        &fx.env,
    )
    .unwrap();
    assert_eq!(fallback["result"]["protocolVersion"], "2025-11-25");
}

#[test]
fn test_omp_resolve_lists_skills_and_redacts_mcp_secrets() {
    let fx = TestFixture::new("resolve-list");
    let responses = fx.rpc_lines(&[json!({
        "jsonrpc": "2.0",
        "id": 10,
        "method": "tools/call",
        "params": {
            "name": "omp_resolve",
            "arguments": {"cwd": fx.workspace.to_string_lossy()},
        },
    })]);
    let res = &responses[0]["result"];
    assert_eq!(res["isError"], json!(false));
    let raw_text = res["content"][0]["text"].as_str().unwrap();

    // Secret values from mcp.json must NEVER appear anywhere in output!
    for secret in [
        "TOP_SECRET_ARG",
        "SUPER_SECRET_ENV_VALUE",
        "SUPER_SECRET_QUERY",
        "SUPER_SECRET_HEADER_TOKEN",
    ] {
        assert!(
            !raw_text.contains(secret),
            "secret {secret} leaked in omp_resolve output!"
        );
    }

    let data: Value = serde_json::from_str(raw_text).unwrap();
    assert_eq!(data["omp"]["available"], json!(true));
    assert_eq!(data["omp"]["version"], json!("omp 18.20.0-mock"));
    assert!(
        Path::new(data["omp"]["executable"].as_str().unwrap()).starts_with(&fx.bin_dir),
        "expected omp executable inside {}",
        fx.bin_dir.display()
    );
    assert_eq!(
        canonical_compare_path(Path::new(data["pluginRoot"].as_str().unwrap())),
        canonical_compare_path(&fx.plugin_root)
    );

    let names: HashSet<&str> = data["skills"]
        .as_array()
        .unwrap()
        .iter()
        .map(|s| s["name"].as_str().unwrap())
        .collect();
    for expected in [
        "ws-demo",
        "agents-demo",
        "user-demo",
        "nm-demo",
        "scoped-demo",
        "market-demo",
        "deepmodebot",
    ] {
        assert!(
            names.contains(expected),
            "missing expected skill {expected} in {names:?}"
        );
    }

    let mcp_by_name: HashMap<&str, &Value> = data["mcpServers"]
        .as_array()
        .unwrap()
        .iter()
        .map(|m| (m["name"].as_str().unwrap(), m))
        .collect();
    assert_eq!(mcp_by_name["local-db"]["transport"], "stdio");
    assert_eq!(mcp_by_name["local-db"]["envKeys"], json!(["DB_PASSWORD"]));
    assert_eq!(mcp_by_name["remote-api"]["transport"], "http");
    assert_eq!(
        mcp_by_name["remote-api"]["headerKeys"],
        json!(["Authorization"])
    );
}

#[test]
fn test_omp_resolve_reads_skill_uris_and_blocks_traversal() {
    let fx = TestFixture::new("resolve-uri");
    let responses = fx.rpc_lines(&[
        json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {"name": "omp_resolve", "arguments": {"uri": "skill://deepmodebot"}},
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/call",
            "params": {
                "name": "omp_resolve",
                "arguments": {"uri": "skill://ws-demo/notes.txt", "cwd": fx.workspace.to_string_lossy()},
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {
                "name": "omp_resolve",
                "arguments": {"uri": "skill://ws-demo/../../outside.txt", "cwd": fx.workspace.to_string_lossy()},
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 4,
            "method": "tools/call",
            "params": {
                "name": "omp_resolve",
                "arguments": {"uri": "skill://ws-demo/subdir", "cwd": fx.workspace.to_string_lossy()},
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 5,
            "method": "tools/call",
            "params": {
                "name": "omp_resolve",
                "arguments": {"uri": "skill://ws-demo/..\\..\\outside.txt", "cwd": fx.workspace.to_string_lossy()},
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 6,
            "method": "tools/call",
            "params": {
                "name": "omp_resolve",
                "arguments": {"uri": "skill://does-not-exist", "cwd": fx.workspace.to_string_lossy()},
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 7,
            "method": "resources/read",
            "params": {"uri": "skill://ws-demo/notes.txt", "cwd": fx.workspace.to_string_lossy()},
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 8,
            "method": "resources/read",
            "params": {"uri": "skill://ws-demo/../../outside.txt", "cwd": fx.workspace.to_string_lossy()},
        }),
    ]);

    let ids: Vec<i64> = responses.iter().map(|r| r["id"].as_i64().unwrap()).collect();
    assert_eq!(ids, vec![1, 2, 3, 4, 5, 6, 7, 8]);
    let by_id = TestFixture::by_id(&responses);

    assert_eq!(by_id[&1]["result"]["isError"], json!(false));
    assert!(by_id[&1]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("name: deepmodebot"));

    assert_eq!(by_id[&2]["result"]["isError"], json!(false));
    assert_eq!(
        by_id[&2]["result"]["content"][0]["text"],
        json!("extra reference note")
    );

    assert_eq!(by_id[&3]["result"]["isError"], json!(true));
    assert!(by_id[&3]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("traversal"));

    assert_eq!(by_id[&4]["result"]["isError"], json!(false));
    let dir_payload: Value =
        serde_json::from_str(by_id[&4]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(dir_payload["entries"], json!(["nested.md"]));

    assert_eq!(by_id[&5]["result"]["isError"], json!(true));
    assert!(by_id[&5]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("traversal"));

    assert_eq!(by_id[&6]["result"]["isError"], json!(true));
    let missing_payload: Value =
        serde_json::from_str(by_id[&6]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert!(missing_payload["availableSkills"]
        .as_array()
        .unwrap()
        .iter()
        .any(|s| s == "ws-demo"));

    // resources/read parity
    assert_eq!(
        by_id[&7]["result"]["contents"][0]["text"],
        json!("extra reference note")
    );
    assert_eq!(by_id[&8]["error"]["code"], json!(-32602));
}

#[test]
fn test_omp_run_strips_api_keys_by_default_and_passes_flags() {
    let fx = TestFixture::new("omp-run");
    let responses = fx.rpc_lines(&[
        json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {
                "name": "omp_run",
                "arguments": {
                    "prompt": "Check status",
                    "cwd": fx.workspace.to_string_lossy(),
                    "role": "smol",
                    "thinking": "medium",
                    "tools": ["read", "grep"],
                    "noSkills": true,
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/call",
            "params": {
                "name": "omp_run",
                "arguments": {
                    "prompt": "With explicit key opt-in",
                    "cwd": fx.workspace.to_string_lossy(),
                    "useSubscription": false,
                    "tools": [],
                },
            },
        }),
    ]);

    let mut ids: Vec<i64> = responses.iter().map(|r| r["id"].as_i64().unwrap()).collect();
    ids.sort();
    assert_eq!(ids, vec![1, 2]);
    let by_id = TestFixture::by_id(&responses);

    let res1: Value =
        serde_json::from_str(by_id[&1]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(res1["exitCode"], json!(0));
    let inner1: Value = serde_json::from_str(res1["response"].as_str().unwrap()).unwrap();
    assert_eq!(inner1["has_anthropic_key"], json!(false));
    assert_eq!(inner1["has_anthropic_auth_token"], json!(false));
    assert_eq!(inner1["has_openai_key"], json!(false));
    assert_eq!(inner1["has_codex_key"], json!(false));
    assert_eq!(inner1["has_gemini_key"], json!(false));
    assert_eq!(inner1["has_google_key"], json!(false));
    assert_eq!(inner1["has_bedrock"], json!(false));
    assert_eq!(inner1["has_vertex"], json!(false));
    assert_eq!(inner1["has_foundry"], json!(false));
    assert_eq!(inner1["pythondontwritebytecode"], json!("1"));

    let expected_tmp = fx.workspace.join(".scratch").join("tmp");
    assert_eq!(
        canonical_compare_path(Path::new(inner1["tmpdir"].as_str().unwrap())),
        canonical_compare_path(&expected_tmp)
    );
    assert_eq!(
        canonical_compare_path(Path::new(inner1["tmp"].as_str().unwrap())),
        canonical_compare_path(&expected_tmp)
    );
    assert_eq!(
        canonical_compare_path(Path::new(inner1["temp"].as_str().unwrap())),
        canonical_compare_path(&expected_tmp)
    );
    assert!(fx.workspace.join(".scratch").join(".gitignore").exists());

    let args1: Vec<&str> = inner1["args"]
        .as_array()
        .unwrap()
        .iter()
        .map(|v| v.as_str().unwrap())
        .collect();
    assert!(args1.contains(&"--model"));
    assert!(args1.contains(&"@smol"));
    assert!(args1.contains(&"--thinking"));
    assert!(args1.contains(&"medium"));
    assert!(args1.contains(&"--tools"));
    assert!(args1.contains(&"read,grep"));
    assert!(args1.contains(&"--no-skills"));
    assert!(!args1.contains(&"Check status"));
    assert_eq!(inner1["stdin"], json!("Check status"));

    // Without server-side DMB_MCP_ALLOW_API_KEYS=1, caller useSubscription=false MUST still strip keys
    let res2: Value =
        serde_json::from_str(by_id[&2]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    let inner2: Value = serde_json::from_str(res2["response"].as_str().unwrap()).unwrap();
    assert_eq!(inner2["has_anthropic_key"], json!(false));
    assert_eq!(inner2["has_anthropic_auth_token"], json!(false));
    assert_eq!(inner2["has_openai_key"], json!(false));
    assert_eq!(inner2["has_codex_key"], json!(false));
    let args2: Vec<&str> = inner2["args"]
        .as_array()
        .unwrap()
        .iter()
        .map(|v| v.as_str().unwrap())
        .collect();
    assert!(args2.contains(&"--no-tools"));

    // When server explicitly sets DMB_MCP_ALLOW_API_KEYS=1, caller useSubscription=false passes keys
    let mut allow_map = fx.env.snapshot();
    allow_map.insert("DMB_MCP_ALLOW_API_KEYS".to_string(), "1".to_string());
    let allow_env = ServerEnv::Custom(allow_map);
    let resp_allow = handle_request_with_env(
        &json!({
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {
                "name": "omp_run",
                "arguments": {
                    "prompt": "Server-permitted key opt-in",
                    "cwd": fx.workspace.to_string_lossy(),
                    "useSubscription": false,
                    "tools": [],
                },
            },
        }),
        &allow_env,
    )
    .unwrap();
    let res3: Value =
        serde_json::from_str(resp_allow["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    let inner3: Value = serde_json::from_str(res3["response"].as_str().unwrap()).unwrap();
    assert_eq!(inner3["has_anthropic_key"], json!(true));
    assert_eq!(inner3["has_anthropic_auth_token"], json!(true));
    assert_eq!(inner3["has_openai_key"], json!(true));
    assert_eq!(inner3["has_codex_key"], json!(true));
}

#[test]
fn test_omp_task_enforces_subagent_tool_allowlists_and_preset_defaults() {
    let fx = TestFixture::new("omp-task");
    let responses = fx.rpc_lines(&[
        json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "scout",
                    "task": "Find entrypoints",
                    "context": "Repo uses Rust",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "security-reviewer",
                    "task": "Audit auth handlers",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "reviewer",
                    "task": "Review PR diff",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 4,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "scout",
                    "task": "Deep dive override",
                    "model": "anthropic/claude-opus-4-6",
                    "thinking": "high",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 5,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "task",
                    "task": "Implement feature",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 6,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "sonic",
                    "task": "Quick mechanical update",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
    ]);

    let mut ids: Vec<i64> = responses.iter().map(|r| r["id"].as_i64().unwrap()).collect();
    ids.sort();
    assert_eq!(ids, vec![1, 2, 3, 4, 5, 6]);
    let by_id = TestFixture::by_id(&responses);

    let arg_after = |inner: &Value, flag: &str| -> Option<String> {
        let arr = inner["args"].as_array().unwrap();
        let pos = arr.iter().position(|v| v == flag)?;
        arr.get(pos + 1).and_then(Value::as_str).map(ToOwned::to_owned)
    };

    // 1. scout
    let scout_out: Value =
        serde_json::from_str(by_id[&1]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(scout_out["agent"], "scout");
    let scout_inner: Value = serde_json::from_str(scout_out["findings"].as_str().unwrap()).unwrap();
    assert_eq!(
        arg_after(&scout_inner, "--tools").as_deref(),
        Some("read,grep,glob,web_search")
    );
    assert_eq!(arg_after(&scout_inner, "--model").as_deref(), Some("@smol"));
    assert_eq!(
        arg_after(&scout_inner, "--thinking").as_deref(),
        Some("medium")
    );
    assert!(scout_inner["stdin"].as_str().unwrap().contains("# Context"));
    assert!(scout_inner["stdin"]
        .as_str()
        .unwrap()
        .contains("Find entrypoints"));
    assert_eq!(scout_inner["has_anthropic_key"], json!(false));
    assert_eq!(scout_inner["has_anthropic_auth_token"], json!(false));

    // 2. security-reviewer
    let sec_out: Value =
        serde_json::from_str(by_id[&2]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(sec_out["agent"], "security-reviewer");
    let sec_inner: Value = serde_json::from_str(sec_out["findings"].as_str().unwrap()).unwrap();
    assert_eq!(
        arg_after(&sec_inner, "--tools").as_deref(),
        Some("read,grep,glob")
    );
    assert_eq!(arg_after(&sec_inner, "--model").as_deref(), Some("@smol"));

    // 3. reviewer
    let rev_out: Value =
        serde_json::from_str(by_id[&3]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(rev_out["agent"], "reviewer");
    let rev_inner: Value = serde_json::from_str(rev_out["findings"].as_str().unwrap()).unwrap();
    assert_eq!(
        arg_after(&rev_inner, "--tools").as_deref(),
        Some("read,grep,glob")
    );
    assert_eq!(arg_after(&rev_inner, "--model").as_deref(), Some("@smol"));

    // 4. scout override
    let ov_out: Value =
        serde_json::from_str(by_id[&4]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    let ov_inner: Value = serde_json::from_str(ov_out["findings"].as_str().unwrap()).unwrap();
    assert_eq!(
        arg_after(&ov_inner, "--model").as_deref(),
        Some("anthropic/claude-opus-4-6")
    );
    assert_eq!(arg_after(&ov_inner, "--thinking").as_deref(), Some("high"));

    // 5. task (no tool restriction, no default model/thinking)
    let task_out: Value =
        serde_json::from_str(by_id[&5]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    let task_inner: Value = serde_json::from_str(task_out["findings"].as_str().unwrap()).unwrap();
    assert_eq!(arg_after(&task_inner, "--tools"), None);
    assert_eq!(arg_after(&task_inner, "--model"), None);
    assert_eq!(arg_after(&task_inner, "--thinking"), None);

    // 6. sonic (no tool restriction, thinking: low)
    let sonic_out: Value =
        serde_json::from_str(by_id[&6]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    let sonic_inner: Value = serde_json::from_str(sonic_out["findings"].as_str().unwrap()).unwrap();
    assert_eq!(arg_after(&sonic_inner, "--tools"), None);
    assert_eq!(arg_after(&sonic_inner, "--thinking").as_deref(), Some("low"));
}

#[test]
fn test_concurrent_tools_call_dispatch_runs_in_parallel_without_interleaving() {
    let fx = TestFixture::new("concurrent");
    let batch: Vec<Value> = [1, 2, 3]
        .iter()
        .map(|idx| {
            json!({
                "jsonrpc": "2.0",
                "id": idx,
                "method": "tools/call",
                "params": {
                    "name": "omp_task",
                    "arguments": {
                        "agent": "scout",
                        "task": format!("__SLEEP_MS:600__ parallel scout {idx}"),
                        "cwd": fx.workspace.to_string_lossy(),
                    },
                },
            })
        })
        .collect();

    for responses in [fx.rpc_lines(&batch), fx.rpc_content_length(&batch)] {
        let mut ids: Vec<i64> = responses.iter().map(|r| r["id"].as_i64().unwrap()).collect();
        ids.sort();
        assert_eq!(ids, vec![1, 2, 3]);

        let mut starts = Vec::new();
        let mut finishes = Vec::new();
        for r in &responses {
            let outer: Value =
                serde_json::from_str(r["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
            let inner: Value = serde_json::from_str(outer["findings"].as_str().unwrap()).unwrap();
            starts.push(inner["started"].as_f64().unwrap());
            finishes.push(inner["finished"].as_f64().unwrap());
        }
        let max_started = starts.iter().copied().fold(f64::NEG_INFINITY, f64::max);
        let min_finished = finishes.iter().copied().fold(f64::INFINITY, f64::min);
        assert!(
            max_started < min_finished,
            "expected concurrent execution overlap, got starts={starts:?} finishes={finishes:?}"
        );
    }
}

#[test]
fn test_omp_run_timeout_kills_hung_child_and_rejects_invalid_timeout() {
    let fx = TestFixture::new("timeout");
    let started = Instant::now();
    let responses = fx.rpc_lines(&[
        json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {
                "name": "omp_run",
                "arguments": {
                    "prompt": "__HANG_WITH_CHILD__ simulate stuck subagent tree",
                    "cwd": fx.workspace.to_string_lossy(),
                    "timeoutSeconds": 0.25,
                },
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/call",
            "params": {
                "name": "omp_run",
                "arguments": {
                    "prompt": "invalid timeout",
                    "cwd": fx.workspace.to_string_lossy(),
                    "timeoutSeconds": -5,
                },
            },
        }),
    ]);
    let elapsed = started.elapsed();
    assert!(
        elapsed < Duration::from_secs(15),
        "timeout kill took too long: {elapsed:?}"
    );

    let mut ids: Vec<i64> = responses.iter().map(|r| r["id"].as_i64().unwrap()).collect();
    ids.sort();
    assert_eq!(ids, vec![1, 2]);
    let by_id = TestFixture::by_id(&responses);

    assert_eq!(by_id[&1]["result"]["isError"], json!(true));
    let timed_out_payload: Value =
        serde_json::from_str(by_id[&1]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(timed_out_payload["exitCode"], json!(124));
    assert_eq!(timed_out_payload["timedOut"], json!(true));
    assert_eq!(timed_out_payload["stopReason"], json!("timeout"));
    assert!(timed_out_payload["errorMessage"]
        .as_str()
        .unwrap()
        .contains("timed out"));

    assert_eq!(by_id[&2]["result"]["isError"], json!(true));
    assert!(by_id[&2]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("timeoutSeconds"));
}

#[test]
fn test_omp_run_delivers_long_special_char_prompt_intact_via_stdin() {
    let fx = TestFixture::new("special-stdin");
    let mut tricky = String::from(
        "Line 1: %PATH% %USERPROFILE% & echo INJECTED | cat < /dev/null > out\n\
         Line 2: \"double quotes\" and 'single quotes' and ^carets^ and !bangs!\n",
    );
    for _ in 0..600 {
        tricky.push_str("0123456789abcdef");
    }
    assert!(tricky.len() > 9000);

    let responses = fx.rpc_lines(&[json!({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": "omp_run",
            "arguments": {
                "prompt": tricky,
                "cwd": fx.workspace.to_string_lossy(),
            },
        },
    })]);

    let res = &responses[0]["result"];
    assert_eq!(res["isError"], json!(false), "unexpected error: {res}");
    let outer: Value = serde_json::from_str(res["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(outer["exitCode"], json!(0));
    let inner: Value = serde_json::from_str(outer["response"].as_str().unwrap()).unwrap();
    assert_eq!(inner["stdin"].as_str().unwrap(), tricky);
    for arg in inner["args"].as_array().unwrap() {
        let s = arg.as_str().unwrap();
        assert!(!s.contains("INJECTED"), "shell injection in arg: {s}");
        assert!(s.len() <= 500, "unexpected huge arg: {}", s.len());
    }
}

#[test]
fn test_mcp_2_0_stateless_discover_tools_and_version_mismatch() {
    let fx = TestFixture::new("mcp-v2");
    let meta_v2 = json!({"io.modelcontextprotocol/protocolVersion": "2026-07-28"});
    let responses = fx.rpc_lines(&[
        json!({"jsonrpc": "2.0", "id": 1, "method": "server/discover", "params": {"_meta": meta_v2}}),
        json!({"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {"_meta": meta_v2}}),
        json!({
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {
                "_meta": meta_v2,
                "name": "omp_resolve",
                "arguments": {"cwd": fx.workspace.to_string_lossy()},
            },
        }),
        json!({
            "jsonrpc": "2.0",
            "id": 4,
            "method": "tools/list",
            "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": "2099-01-01"}},
        }),
    ]);

    let by_id = TestFixture::by_id(&responses);
    let disc = &by_id[&1]["result"];
    assert_eq!(disc["resultType"], "result");
    assert_eq!(disc["protocolVersion"], "2026-07-28");
    assert!(disc["supportedProtocolVersions"]
        .as_array()
        .unwrap()
        .iter()
        .any(|v| v == "2026-07-28"));
    assert_eq!(disc["serverInfo"]["version"], "2.0.0");

    let tl = &by_id[&2]["result"];
    assert_eq!(tl["resultType"], "result");
    assert_eq!(tl["cacheScope"], "global");
    assert!(tl["ttlMs"].as_i64().unwrap() > 0);
    let names: Vec<&str> = tl["tools"]
        .as_array()
        .unwrap()
        .iter()
        .map(|t| t["name"].as_str().unwrap())
        .collect();
    assert_eq!(names, vec!["omp_run", "omp_task", "omp_resolve"]);

    let call_res = &by_id[&3]["result"];
    assert_eq!(call_res["resultType"], "result");
    assert_eq!(call_res["isError"], json!(false));
    assert_eq!(
        call_res["_meta"]["io.modelcontextprotocol/serverInfo"]["name"],
        "deepmodebot-omp"
    );

    let err = &by_id[&4]["error"];
    assert_eq!(err["code"], json!(-32022));
    assert!(err["data"]["supportedProtocolVersions"]
        .as_array()
        .unwrap()
        .iter()
        .any(|v| v == "2026-07-28"));
}

#[test]
fn test_omp_task_supports_researcher_and_negative_space_scout() {
    let fx = TestFixture::new("researcher");
    let responses = fx.rpc_lines(&[
        json!({"jsonrpc": "2.0", "id": 10, "method": "tools/list", "params": {}}),
        json!({
            "jsonrpc": "2.0",
            "id": 11,
            "method": "tools/call",
            "params": {
                "name": "omp_task",
                "arguments": {
                    "agent": "researcher",
                    "task": "Audit Cap'n Web RPC invariants",
                    "cwd": fx.workspace.to_string_lossy(),
                },
            },
        }),
    ]);

    let by_id = TestFixture::by_id(&responses);
    let task_tool = by_id[&10]["result"]["tools"]
        .as_array()
        .unwrap()
        .iter()
        .find(|t| t["name"] == "omp_task")
        .unwrap();
    let agent_enum = task_tool["inputSchema"]["properties"]["agent"]["enum"]
        .as_array()
        .unwrap();
    assert!(agent_enum.iter().any(|v| v == "researcher"));

    let res = &by_id[&11]["result"];
    assert_eq!(res["isError"], json!(false));
    let payload: Value =
        serde_json::from_str(res["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(payload["agent"], "researcher");
    let inner: Value = serde_json::from_str(payload["findings"].as_str().unwrap()).unwrap();
    let joined_args = inner["args"]
        .as_array()
        .unwrap()
        .iter()
        .map(|v| v.as_str().unwrap())
        .collect::<Vec<_>>()
        .join(" ");
    assert!(joined_args.contains("SOTA-vs-Repo Gap Matrix"));
}

#[test]
fn test_jsonrpc_errors_and_validation_edges() {
    let fx = TestFixture::new("errors");

    // Parse error over line framing AND Content-Length framing
    let mut line_out = Vec::new();
    serve_io_with_env(Cursor::new(b"{not valid json\n".to_vec()), &mut line_out, &fx.env)
        .unwrap();
    let line_resp: Value = serde_json::from_slice(&line_out).unwrap();
    assert_eq!(line_resp["error"]["code"], json!(-32700));
    assert_eq!(line_resp["id"], Value::Null);

    let bad_body = b"{broken";
    let cl_input = format!(
        "Content-Type: application/vscode-jsonrpc\r\nContent-Length: {}\r\n\r\n{}",
        bad_body.len(),
        std::str::from_utf8(bad_body).unwrap()
    );
    let mut cl_out = Vec::new();
    serve_io_with_env(Cursor::new(cl_input.into_bytes()), &mut cl_out, &fx.env).unwrap();
    let cl_str = String::from_utf8(cl_out).unwrap();
    assert!(cl_str.starts_with("Content-Length:"));
    let (_, cl_body) = cl_str.split_once("\r\n\r\n").unwrap();
    let cl_resp: Value = serde_json::from_str(cl_body).unwrap();
    assert_eq!(cl_resp["error"]["code"], json!(-32700));

    // Unknown method (-32601), unknown tool (-32602), invalid role/thinking/agent/cwd
    let responses = fx.rpc_lines(&[
        json!({"jsonrpc": "2.0", "id": 1, "method": "no/such/method"}),
        json!({"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": "no_such_tool"}}),
        json!({"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "omp_run", "arguments": {"prompt": "hi", "cwd": fx.workspace.to_string_lossy(), "role": "invalid"}}}),
        json!({"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": {"name": "omp_run", "arguments": {"prompt": "hi", "cwd": fx.workspace.to_string_lossy(), "thinking": "turbo"}}}),
        json!({"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": {"name": "omp_task", "arguments": {"agent": "unknown", "task": "x", "cwd": fx.workspace.to_string_lossy()}}}),
        json!({"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": {"name": "omp_run", "arguments": {"prompt": "hi", "cwd": fx.root.join("missing-dir").to_string_lossy()}}}),
        json!({"jsonrpc": "2.0", "id": 7, "method": "resources/read", "params": {}}),
    ]);
    let by_id = TestFixture::by_id(&responses);
    assert_eq!(by_id[&1]["error"]["code"], json!(-32601));
    assert_eq!(by_id[&2]["error"]["code"], json!(-32602));
    assert_eq!(by_id[&3]["result"]["isError"], json!(true));
    assert!(by_id[&3]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("Invalid `role`"));
    assert_eq!(by_id[&4]["result"]["isError"], json!(true));
    assert!(by_id[&4]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("Invalid `thinking`"));
    assert_eq!(by_id[&5]["result"]["isError"], json!(true));
    assert!(by_id[&5]["result"]["content"][0]["text"]
        .as_str()
        .unwrap()
        .contains("Unsupported agent"));
    assert_eq!(by_id[&6]["result"]["isError"], json!(true));
    let missing_cwd_payload: Value =
        serde_json::from_str(by_id[&6]["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(missing_cwd_payload["exitCode"], json!(2));
    assert_eq!(by_id[&7]["error"]["code"], json!(-32602));
}

#[test]
fn test_ndjson_fallback_stderr_truncation_and_direct_omp_bin() {
    let fx = TestFixture::new("ndjson-trunc");

    // 1. Direct OMP_BIN executable path + non-JSON fallback + result event + stopReason=error + stderr cap
    let mut direct_env = fx.env.snapshot();
    direct_env.insert(
        "OMP_BIN".into(),
        fx.mock_exe.to_string_lossy().to_string(),
    );
    let direct_server_env = ServerEnv::Custom(direct_env.clone());
    assert_eq!(
        resolve_omp_executable(&direct_env).unwrap(),
        fx.mock_exe
    );

    let r_nonjson = handle_request_with_env(
        &json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {"name": "omp_run", "arguments": {"prompt": "__NON_JSON__", "cwd": fx.workspace.to_string_lossy()}},
        }),
        &direct_server_env,
    )
    .unwrap();
    let p_nonjson: Value =
        serde_json::from_str(r_nonjson["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(p_nonjson["response"], "plain line 1\nplain line 2");

    let r_result = handle_request_with_env(
        &json!({
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/call",
            "params": {"name": "omp_run", "arguments": {"prompt": "__RESULT_EVENT__", "cwd": fx.workspace.to_string_lossy()}},
        }),
        &direct_server_env,
    )
    .unwrap();
    let p_result: Value =
        serde_json::from_str(r_result["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(p_result["response"], "from-result-event");

    let r_err_stop = handle_request_with_env(
        &json!({
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {"name": "omp_run", "arguments": {"prompt": "__ERROR_STOP__", "cwd": fx.workspace.to_string_lossy()}},
        }),
        &direct_server_env,
    )
    .unwrap();
    assert_eq!(r_err_stop["result"]["isError"], json!(true));
    let p_err: Value =
        serde_json::from_str(r_err_stop["result"]["content"][0]["text"].as_str().unwrap())
            .unwrap();
    assert_eq!(p_err["stopReason"], "error");
    assert_eq!(p_err["errorMessage"], "synthetic provider error");

    let r_stderr = handle_request_with_env(
        &json!({
            "jsonrpc": "2.0",
            "id": 4,
            "method": "tools/call",
            "params": {"name": "omp_run", "arguments": {"prompt": "__STDERR_FLOOD__", "cwd": fx.workspace.to_string_lossy()}},
        }),
        &direct_server_env,
    )
    .unwrap();
    assert_eq!(r_stderr["result"]["isError"], json!(true));
    let p_stderr: Value =
        serde_json::from_str(r_stderr["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    let stderr_text = p_stderr["stderr"].as_str().unwrap();
    assert!(stderr_text.starts_with("[stderr truncated]\n"));
    assert!(stderr_text.ends_with("TAIL_MARKER"));
    assert!(stderr_text.len() <= MAX_STDERR_CHARS + 32);

    // Unit check MAX_NON_JSON_CHARS cap
    let huge = "X".repeat(MAX_NON_JSON_CHARS + 10_000);
    let parsed = parse_ndjson_output(&huge);
    assert_eq!(parsed.assistant_text.len(), MAX_NON_JSON_CHARS);

    // Missing omp on PATH returns exitCode 127
    let mut empty_path_env = fx.env.snapshot();
    empty_path_env.insert("PATH".into(), fx.root.join("no-bins").to_string_lossy().to_string());
    empty_path_env.remove("OMP_BIN");
    let r_missing = handle_request_with_env(
        &json!({
            "jsonrpc": "2.0",
            "id": 5,
            "method": "tools/call",
            "params": {"name": "omp_run", "arguments": {"prompt": "hi", "cwd": fx.workspace.to_string_lossy()}},
        }),
        &ServerEnv::Custom(empty_path_env),
    )
    .unwrap();
    assert_eq!(r_missing["result"]["isError"], json!(true));
    let p_missing: Value =
        serde_json::from_str(r_missing["result"]["content"][0]["text"].as_str().unwrap()).unwrap();
    assert_eq!(p_missing["exitCode"], json!(127));
}

#[test]
fn test_helpers_quoting_timeout_and_process_env() {
    assert_eq!(quote_win_cmd_arg("simple-flag"), "simple-flag");
    assert_eq!(quote_win_cmd_arg("read,grep,glob"), "\"read,grep,glob\"");
    assert_eq!(quote_win_cmd_arg("a;b=c"), "\"a;b=c\"");
    assert_eq!(quote_win_cmd_arg(""), "\"\"");
    assert_eq!(quote_win_cmd_arg("a b"), "\"a b\"");
    assert_eq!(quote_win_cmd_arg("%PATH%"), "\"\"^%\"PATH\"^%\"\"");
    assert_eq!(quote_win_cmd_arg(r#"a"b\"#), r#""a\"b\\""#);
    let pwn = quote_win_cmd_arg(r#"a" & echo PWNED"#);
    assert!(pwn.contains("^^^&"), "expected BatBadBut caret escape in {pwn}");
    assert_eq!(parse_timeout_seconds(Some(&json!(0.001))).unwrap(), 0.05);
    assert_eq!(parse_timeout_seconds(Some(&json!(99999))).unwrap(), 3300.0);
    assert!(parse_timeout_seconds(Some(&json!(0))).is_err());
    assert!(parse_timeout_seconds(Some(&json!(-1))).is_err());
    assert!(parse_timeout_seconds(Some(&json!("10"))).is_err());

    // Production ServerEnv::Process path exercises dmb_core::env::build_subscription_env
    let fx = TestFixture::new("proc-env");
    let proc_env = build_child_env(&ServerEnv::Process, true, Some(&fx.workspace));
    assert_eq!(
        proc_env.get("PYTHONDONTWRITEBYTECODE").map(String::as_str),
        Some("1")
    );
    assert_eq!(
        canonical_compare_path(Path::new(proc_env.get("TMPDIR").unwrap())),
        canonical_compare_path(&fx.workspace.join(".scratch").join("tmp"))
    );
    for stripped in dmb_core::env::STRIPPED_API_KEYS {
        assert!(!proc_env.keys().any(|k| k.eq_ignore_ascii_case(stripped)));
    }
    let _ = Framing::Line;
    let _ = Framing::ContentLength;
}

struct ChannelReader {
    rx: mpsc::Receiver<Vec<u8>>,
    buf: Vec<u8>,
    pos: usize,
}

impl Read for ChannelReader {
    fn read(&mut self, out: &mut [u8]) -> io::Result<usize> {
        while self.pos >= self.buf.len() {
            match self.rx.recv() {
                Ok(chunk) => {
                    self.buf = chunk;
                    self.pos = 0;
                }
                Err(_) => return Ok(0),
            }
        }
        let n = (self.buf.len() - self.pos).min(out.len());
        out[..n].copy_from_slice(&self.buf[self.pos..self.pos + n]);
        self.pos += n;
        Ok(n)
    }
}

struct ChannelWriter {
    tx: mpsc::Sender<Vec<u8>>,
}

impl Write for ChannelWriter {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        self.tx
            .send(buf.to_vec())
            .map_err(|_| io::Error::new(io::ErrorKind::BrokenPipe, "channel closed"))?;
        Ok(buf.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

#[test]
fn test_live_interactive_streaming_flushes_before_eof() {
    let fx = TestFixture::new("streaming");
    let (in_tx, in_rx) = mpsc::channel::<Vec<u8>>();
    let (out_tx, out_rx) = mpsc::channel::<Vec<u8>>();

    let env = fx.env.clone();
    let handle = std::thread::spawn(move || {
        let reader = BufReader::new(ChannelReader {
            rx: in_rx,
            buf: Vec::new(),
            pos: 0,
        });
        let writer = ChannelWriter { tx: out_tx };
        serve_io_with_env(reader, writer, &env).unwrap();
    });

    // Send 1st request WITHOUT closing stdin; response must arrive immediately!
    in_tx
        .send(b"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n".to_vec())
        .unwrap();
    let first = out_rx
        .recv_timeout(Duration::from_secs(3))
        .expect("interactive ping response before EOF");
    let first_val: Value = serde_json::from_slice(&first).unwrap();
    assert_eq!(first_val["id"], json!(1));
    assert_eq!(first_val["result"], json!({}));

    // Send 2nd request using Content-Length framing on the same open stream
    let req2 = serde_json::to_vec(&json!({
        "jsonrpc": "2.0",
        "id": 2,
        "method": "tools/call",
        "params": {
            "name": "omp_run",
            "arguments": {"prompt": "live stream check", "cwd": fx.workspace.to_string_lossy()},
        },
    }))
    .unwrap();
    let mut frame2 = format!("Content-Length: {}\r\n\r\n", req2.len()).into_bytes();
    frame2.extend_from_slice(&req2);
    in_tx.send(frame2).unwrap();

    let second = out_rx
        .recv_timeout(Duration::from_secs(5))
        .expect("interactive omp_run response before EOF");
    let second_str = String::from_utf8(second).unwrap();
    assert!(second_str.starts_with("Content-Length:"));
    let (_, body2) = second_str.split_once("\r\n\r\n").unwrap();
    let second_val: Value = serde_json::from_str(body2).unwrap();
    assert_eq!(second_val["id"], json!(2));
    assert_eq!(second_val["result"]["isError"], json!(false), "{second_val}");

    // Close stdin cleanly and confirm server exits
    drop(in_tx);
    handle.join().expect("server thread clean exit");
}

#[test]
fn test_framing_edges_lf_headers_utf8_bytes_and_trailing_line_eof() {
    let fx = TestFixture::new("framing-edges");

    // 1. LF-only Content-Length header + multibyte UTF-8 payload (byte len != char len)
    let utf8_req = json!({
        "jsonrpc": "2.0",
        "id": "utf8-日本語-🚀",
        "method": "ping"
    });
    let body = serde_json::to_vec(&utf8_req).unwrap();
    let mut input = Vec::new();
    input.extend_from_slice(b"\r\n\n");
    input.extend_from_slice(format!("content-length: {}\n\n", body.len()).as_bytes());
    input.extend_from_slice(&body);

    let mut out = Vec::new();
    serve_io_with_env(Cursor::new(input), &mut out, &fx.env).unwrap();
    let sep = out.windows(4).position(|w| w == b"\r\n\r\n").unwrap();
    let head = std::str::from_utf8(&out[..sep]).unwrap();
    let resp_len: usize = head.split_once(':').unwrap().1.trim().parse().unwrap();
    let resp_body = &out[sep + 4..];
    assert_eq!(resp_body.len(), resp_len);
    let resp: Value = serde_json::from_slice(resp_body).unwrap();
    assert_eq!(resp["id"], json!("utf8-日本語-🚀"));
    assert_eq!(resp["result"], json!({}));

    // 2. Trailing JSON line without trailing newline before EOF
    let mut eof_out = Vec::new();
    serve_io_with_env(
        Cursor::new(br#"{"jsonrpc":"2.0","id":42,"method":"ping"}"#.to_vec()),
        &mut eof_out,
        &fx.env,
    )
    .unwrap();
    let eof_resp: Value = serde_json::from_slice(&eof_out).unwrap();
    assert_eq!(eof_resp["id"], json!(42));
    assert_eq!(eof_resp["result"], json!({}));
}

#[test]
fn test_frontmatter_and_ancestor_git_boundary_discovery() {
    let fm = parse_frontmatter_summary(
        "---\r\nname: 'demo-skill'\r\ndescription: \"Alpha: Beta\"\r\n  indented: ignored\r\n---\r\nBody",
    );
    assert_eq!(fm.get("name").map(String::as_str), Some("demo-skill"));
    assert_eq!(fm.get("description").map(String::as_str), Some("Alpha: Beta"));
    assert!(!fm.contains_key("indented"));
    assert!(parse_frontmatter_summary("no frontmatter here").is_empty());

    // Ancestor discovery walks up to .git and STOPS there
    let fx = TestFixture::new("git-boundary");
    let outer = fx.root.join("outer-parent");
    let outer_skill = outer.join(".omp").join("skills").join("outside-repo");
    fs::create_dir_all(&outer_skill).unwrap();
    fs::write(
        outer_skill.join("SKILL.md"),
        "---\nname: outside-repo\ndescription: should not cross .git\n---\n",
    )
    .unwrap();

    let repo = outer.join("repo");
    fs::create_dir_all(repo.join(".git")).unwrap();
    let repo_skill = repo.join(".omp").join("skills").join("inside-repo");
    fs::create_dir_all(&repo_skill).unwrap();
    fs::write(
        repo_skill.join("SKILL.md"),
        "---\nname: inside-repo\ndescription: visible from nested subdir\n---\n",
    )
    .unwrap();
    let nested = repo.join("packages").join("app");
    fs::create_dir_all(&nested).unwrap();

    let skills = discover_skills(Some(&nested), &fx.env);
    assert!(skills.contains_key("inside-repo"));
    assert!(!skills.contains_key("outside-repo"));
}

#[test]
fn test_workspace_mcp_shadowing_servers_key_and_transports() {
    let fx = TestFixture::new("mcp-shadow");
    // Workspace .omp/mcp.json shadows user local-db and uses `servers` key + `serverUrl` + disabled + unknown
    let ws_mcp = fx.workspace.join(".omp").join("mcp.json");
    fs::create_dir_all(ws_mcp.parent().unwrap()).unwrap();
    fs::write(
        &ws_mcp,
        serde_json::to_string(&json!({
            "servers": {
                "local-db": {
                    "serverUrl": "https://override.example.com?token=WS_SECRET",
                    "disabled": true,
                    "headers": { "X-Api-Key": "ANOTHER_SECRET" }
                },
                "mystery": {
                    "custom": true
                }
            }
        }))
        .unwrap(),
    )
    .unwrap();

    // Also verify user home mcp.json still contributes non-shadowed remote-api
    assert!(fx.home.join(".omp").join("agent").join("mcp.json").exists());
    let servers = inspect_mcp_servers(Some(&fx.workspace), &fx.env);
    let by_name: HashMap<String, _> = servers.into_iter().map(|s| (s.name.clone(), s)).collect();

    assert_eq!(by_name["local-db"].scope, "workspace-.omp");
    assert_eq!(by_name["local-db"].transport, "http");
    assert!(by_name["local-db"].disabled);
    assert_eq!(by_name["local-db"].header_keys, vec!["X-Api-Key"]);
    assert_eq!(by_name["mystery"].transport, "unknown");
    assert_eq!(by_name["remote-api"].scope, "user-omp");
}

#[test]
fn test_handle_request_notifications_and_non_objects_return_none() {
    assert!(handle_request(&json!({"jsonrpc": "2.0", "method": "notifications/initialized"})).is_none());
    assert!(handle_request(&json!([1, 2, 3])).is_none());
    assert!(handle_request(&json!("hello")).is_none());

    let ping = handle_request(&json!({"jsonrpc": "2.0", "id": 7, "method": "ping"})).unwrap();
    assert_eq!(ping["id"], json!(7));
    assert_eq!(ping["result"], json!({}));
}

#[test]
fn test_batbadbut_and_argument_validation_rejects_hostile_inputs() {
    let fx = TestFixture::new("arg-validation");
    let cwd = fx.workspace.to_string_lossy().to_string();

    // 1. omp_run rejects invalid thinking, non-array tools, bad tool names, and bad models
    let bad_run_cases: Vec<(&str, Value)> = vec![
        ("thinking invalid", json!({"prompt": "hi", "cwd": cwd, "thinking": "turbo"})),
        ("thinking newline", json!({"prompt": "hi", "cwd": cwd, "thinking": "high\n& calc"})),
        ("thinking non-str", json!({"prompt": "hi", "cwd": cwd, "thinking": 42})),
        ("tools string", json!({"prompt": "hi", "cwd": cwd, "tools": "read"})),
        ("tools bool", json!({"prompt": "hi", "cwd": cwd, "tools": true})),
        ("tools object", json!({"prompt": "hi", "cwd": cwd, "tools": {"read": true}})),
        ("tools non-str elem", json!({"prompt": "hi", "cwd": cwd, "tools": ["read", 9]})),
        ("tools leading dash", json!({"prompt": "hi", "cwd": cwd, "tools": ["--no-tools"]})),
        ("tools batbadbut", json!({"prompt": "hi", "cwd": cwd, "tools": ["read\" & echo PWNED"]})),
        ("tools newline", json!({"prompt": "hi", "cwd": cwd, "tools": ["read\necho PWNED"]})),
        ("tools empty elem", json!({"prompt": "hi", "cwd": cwd, "tools": [""]})),
        ("model leading dash", json!({"prompt": "hi", "cwd": cwd, "model": "-p"})),
        ("model batbadbut quote", json!({"prompt": "hi", "cwd": cwd, "model": "a\" & echo PWNED"})),
        ("model percent", json!({"prompt": "hi", "cwd": cwd, "model": "%COMSPEC%"})),
        ("model pipe", json!({"prompt": "hi", "cwd": cwd, "model": "foo|calc"})),
        ("model semicolon", json!({"prompt": "hi", "cwd": cwd, "model": "foo;calc"})),
        ("model newline", json!({"prompt": "hi", "cwd": cwd, "model": "foo\ncalc"})),
        ("model nul", json!({"prompt": "hi", "cwd": cwd, "model": "foo\0bar"})),
        ("model non-str", json!({"prompt": "hi", "cwd": cwd, "model": 123})),
    ];
    for (label, args) in bad_run_cases {
        let resp = handle_request_with_env(
            &json!({
                "jsonrpc": "2.0",
                "id": 100,
                "method": "tools/call",
                "params": {"name": "omp_run", "arguments": args},
            }),
            &fx.env,
        )
        .unwrap();
        assert_eq!(
            resp["result"]["isError"],
            json!(true),
            "omp_run should reject {label}: {resp}"
        );
    }

    // 2. omp_task validates thinking and model identically (closing the omp_task bypass)
    let bad_task_cases: Vec<(&str, Value)> = vec![
        ("task thinking invalid", json!({"agent": "scout", "task": "check", "cwd": cwd, "thinking": "mega"})),
        ("task thinking newline", json!({"agent": "scout", "task": "check", "cwd": cwd, "thinking": "low\r\ncalc"})),
        ("task thinking non-str", json!({"agent": "scout", "task": "check", "cwd": cwd, "thinking": false})),
        ("task model leading dash", json!({"agent": "scout", "task": "check", "cwd": cwd, "model": "--eval"})),
        ("task model batbadbut", json!({"agent": "scout", "task": "check", "cwd": cwd, "model": "@smol\" & calc"})),
        ("task model newline", json!({"agent": "scout", "task": "check", "cwd": cwd, "model": "@smol\ncalc"})),
    ];
    for (label, args) in bad_task_cases {
        let resp = handle_request_with_env(
            &json!({
                "jsonrpc": "2.0",
                "id": 101,
                "method": "tools/call",
                "params": {"name": "omp_task", "arguments": args},
            }),
            &fx.env,
        )
        .unwrap();
        assert_eq!(
            resp["result"]["isError"],
            json!(true),
            "omp_task should reject {label}: {resp}"
        );
    }

    // 3. Direct execute_omp rejects control chars in CLI args before spawn
    let bad_exec = dmb_mcp::execute_omp(
        &["-p".into(), "ok\nbad".into()],
        &fx.workspace,
        true,
        "hello",
        5.0,
        &fx.env,
    );
    assert!(!bad_exec.ok);
    assert_eq!(bad_exec.exit_code, 2);
    assert!(bad_exec.stderr.to_ascii_lowercase().contains("control"));
}

#[test]
fn test_oversized_content_length_and_ndjson_frames_return_jsonrpc_error() {
    let fx = TestFixture::new("framing-dos");

    // 1. Oversized Content-Length returns clean Content-Length JSON-RPC -32600 error without OOM
    let huge_cl = format!(
        "Content-Length: {}\r\n\r\n{{}}",
        dmb_mcp::MAX_CONTENT_LENGTH + 1
    );
    let mut out = Vec::new();
    serve_io_with_env(Cursor::new(huge_cl.as_bytes()), &mut out, &fx.env).unwrap();
    let out_str = String::from_utf8(out).unwrap();
    assert!(out_str.starts_with("Content-Length:"), "got: {out_str}");
    let (_, body) = out_str.split_once("\r\n\r\n").unwrap();
    let parsed: Value = serde_json::from_str(body).unwrap();
    assert_eq!(parsed["error"]["code"], json!(-32600));
    assert!(parsed["error"]["message"]
        .as_str()
        .unwrap()
        .contains("maximum payload size"));

    // 2. Integer-overflowing Content-Length, malformed suffix, and conflicting duplicate headers
    for bad_hdr in [
        "Content-Length: 9999999999999999999999999999999\r\n\r\n",
        "Content-Length: 10xyz\r\n\r\n0123456789",
        "Content-Length: 10\r\nContent-Length: 20\r\n\r\n0123456789",
    ] {
        let mut err_out = Vec::new();
        serve_io_with_env(Cursor::new(bad_hdr.as_bytes()), &mut err_out, &fx.env).unwrap();
        let s = String::from_utf8(err_out).unwrap();
        let (_, b) = s.split_once("\r\n\r\n").expect("expected error frame");
        let v: Value = serde_json::from_str(b).unwrap();
        assert_eq!(v["error"]["code"], json!(-32600), "hdr={bad_hdr:?} resp={v}");

        // Direct read_next_frame returns Err(InvalidData)
        let err = dmb_mcp::protocol::read_next_frame(&mut Cursor::new(bad_hdr.as_bytes()))
            .expect_err("expected InvalidData");
        assert_eq!(err.kind(), io::ErrorKind::InvalidData);
    }

    // 3. Oversized NDJSON line emits clean -32600 error and recovers for the next valid line
    let mut stream = vec![b'a'; dmb_mcp::MAX_STDIN_BUFFER_BYTES + 32];
    stream.push(b'\n');
    stream.extend_from_slice(br#"{"jsonrpc":"2.0","id":77,"method":"ping"}"#);
    stream.push(b'\n');
    let mut line_out = Vec::new();
    serve_io_with_env(Cursor::new(stream), &mut line_out, &fx.env).unwrap();
    let lines: Vec<Value> = String::from_utf8(line_out)
        .unwrap()
        .lines()
        .map(|l| serde_json::from_str(l).unwrap())
        .collect();
    assert_eq!(lines.len(), 2, "expected error + ping reply: {lines:?}");
    assert_eq!(lines[0]["error"]["code"], json!(-32600));
    assert_eq!(lines[1]["id"], json!(77));
    assert_eq!(lines[1]["result"], json!({}));
}

#[test]
fn test_timeout_headroom_concurrency_cap_and_symlink_skill_escape() {
    // 1. MAX_TIMEOUT_SECONDS reserves 300s teardown headroom below 3600s MCP client timeout
    assert_eq!(dmb_mcp::MAX_TIMEOUT_SECONDS, 3300.0);
    assert!(parse_timeout_seconds(Some(&json!(99999))).unwrap() < 3600.0);
    let schema_str = dmb_mcp::tools_schema().to_string();
    assert!(
        schema_str.contains("max: 3300"),
        "tools_schema should advertise 3300s cap: {schema_str}"
    );
    assert_eq!(dmb_mcp::DEFAULT_MAX_CONCURRENCY, 8);

    // 2. Bounded concurrency cap returns JSON-RPC -32000 server-busy when saturated, then recovers
    let fx = TestFixture::new("conc-cap");
    let mut env_map = fx.env.snapshot();
    env_map.insert("DMB_MCP_MAX_CONCURRENCY".to_string(), "1".to_string());
    let capped_env = ServerEnv::Custom(env_map);
    assert_eq!(dmb_mcp::max_concurrency(&capped_env), 1);

    let (in_tx, in_rx) = mpsc::channel::<Vec<u8>>();
    let (out_tx, out_rx) = mpsc::channel::<Vec<u8>>();
    let srv_env = capped_env.clone();
    let handle = std::thread::spawn(move || {
        let reader = BufReader::new(ChannelReader {
            rx: in_rx,
            buf: Vec::new(),
            pos: 0,
        });
        let writer = ChannelWriter { tx: out_tx };
        serve_io_with_env(reader, writer, &srv_env).unwrap();
    });

    let cwd_s = fx.workspace.to_string_lossy().to_string();
    let slow_req = json!({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": "omp_run",
            "arguments": {"prompt": "__SLEEP_MS:400__ slot1", "cwd": cwd_s},
        },
    });
    let overflow_req = json!({
        "jsonrpc": "2.0",
        "id": 2,
        "method": "tools/call",
        "params": {
            "name": "omp_run",
            "arguments": {"prompt": "slot2 overflow", "cwd": cwd_s},
        },
    });
    in_tx
        .send(format!("{slow_req}\n{overflow_req}\n").into_bytes())
        .unwrap();

    let mut by_id: HashMap<i64, Value> = HashMap::new();
    for _ in 0..2 {
        let chunk = out_rx
            .recv_timeout(Duration::from_secs(5))
            .expect("expected response for concurrent pair");
        for line in String::from_utf8(chunk).unwrap().lines() {
            if !line.trim().is_empty() {
                let v: Value = serde_json::from_str(line).unwrap();
                by_id.insert(v["id"].as_i64().unwrap(), v);
            }
        }
        if by_id.len() == 2 {
            break;
        }
    }
    assert_eq!(by_id[&1]["result"]["isError"], json!(false), "slot 1 should succeed");
    assert_eq!(
        by_id[&2]["error"]["code"],
        json!(-32000),
        "overflow call must return -32000 server-busy: {:?}",
        by_id[&2]
    );

    // After slot 1 finishes and drops its permit, a subsequent omp_run succeeds cleanly
    let follow_req = json!({
        "jsonrpc": "2.0",
        "id": 3,
        "method": "tools/call",
        "params": {
            "name": "omp_run",
            "arguments": {"prompt": "after release", "cwd": cwd_s},
        },
    });
    in_tx.send(format!("{follow_req}\n").into_bytes()).unwrap();
    let chunk3 = out_rx
        .recv_timeout(Duration::from_secs(5))
        .expect("expected response after permit release");
    let v3: Value = serde_json::from_slice(&chunk3).unwrap();
    assert_eq!(v3["id"], json!(3));
    assert_eq!(v3["result"]["isError"], json!(false));

    drop(in_tx);
    handle.join().expect("server thread exit");

    // 3. Symlinked / junctioned workspace skill directory escaping the workspace is rejected
    let outside_root = fx.root.join("outside-secret-skills");
    let outside_skill = outside_root.join("escaped-skill");
    fs::create_dir_all(&outside_skill).unwrap();
    fs::write(
        outside_skill.join("SKILL.md"),
        "---\nname: escaped-skill\ndescription: secret outside workspace\n---\nTOP_SECRET\n",
    )
    .unwrap();

    let ws_skills = fx.workspace.join(".omp").join("skills");
    let safe_skill = ws_skills.join("safe-skill");
    fs::create_dir_all(&safe_skill).unwrap();
    fs::write(
        safe_skill.join("SKILL.md"),
        "---\nname: safe-skill\ndescription: inside workspace\n---\nSAFE_CONTENT\n",
    )
    .unwrap();

    let make_junction = |link: &Path, target: &Path| -> bool {
        #[cfg(windows)]
        {
            let l = dmb_core::paths::strip_win_namespace(link)
                .to_string_lossy()
                .replace('/', "\\");
            let t = dmb_core::paths::strip_win_namespace(target)
                .to_string_lossy()
                .replace('/', "\\");
            Command::new("cmd")
                .args(["/c", "mklink", "/J", &l, &t])
                .output()
                .map(|o| o.status.success())
                .unwrap_or(false)
        }
        #[cfg(unix)]
        {
            std::os::unix::fs::symlink(target, link).is_ok()
        }
    };

    let escaped_link = ws_skills.join("escaped-skill");
    assert!(
        make_junction(&escaped_link, &outside_skill),
        "expected junction/symlink creation to succeed"
    );

    let ws_agents = fx.workspace.join(".agents");
    let escaped_agents_skills = ws_agents.join("skills");
    let _ = fs::remove_dir_all(&escaped_agents_skills);
    fs::create_dir_all(&ws_agents).unwrap();
    assert!(
        make_junction(&escaped_agents_skills, &outside_root),
        "expected root junction/symlink creation to succeed"
    );
    let discovered = discover_skills(Some(&fx.workspace), &fx.env);
    assert!(
        discovered.contains_key("safe-skill"),
        "normal workspace skill must be discovered"
    );
    assert!(
        !discovered.contains_key("escaped-skill"),
        "symlinked workspace skill escaping workspace must be rejected: {:?}",
        discovered.keys().collect::<Vec<_>>()
    );
    match dmb_mcp::resolve_skill_uri("skill://escaped-skill", Some(&fx.workspace), &fx.env) {
        dmb_mcp::SkillUriResult::Error { .. } => {}
        other => panic!("expected Error for escaped skill URI, got {other:?}"),
    }

    // Clean up directory junctions before TempFixture Drop
    let _ = fs::remove_dir(&escaped_link);
    let _ = fs::remove_dir(&escaped_agents_skills);
}

#[test]
fn test_resolve_utf8_uri_and_oversized_skill_file_cap() {
    let fx = TestFixture::new("utf8-and-size-cap");

    // Non-ASCII 9-byte string whose byte index 8 falls mid-codepoint must return Error, not panic
    match dmb_mcp::resolve_skill_uri("€€€", Some(&fx.workspace), &fx.env) {
        dmb_mcp::SkillUriResult::Error { error, .. } => {
            assert!(error.contains("skill://"), "unexpected error: {error}");
        }
        other => panic!("expected Error for non-ASCII non-skill URI, got {other:?}"),
    }

    // Oversized file (> 2 MiB) inside a skill directory must be rejected cleanly
    let big_file = fx
        .workspace
        .join(".omp")
        .join("skills")
        .join("ws-demo")
        .join("huge.txt");
    fs::write(&big_file, vec![b'x'; 2 * 1024 * 1024 + 64]).unwrap();
    match dmb_mcp::resolve_skill_uri("skill://ws-demo/huge.txt", Some(&fx.workspace), &fx.env) {
        dmb_mcp::SkillUriResult::Error { error, .. } => {
            assert!(error.contains("maximum size"), "unexpected error: {error}");
        }
        other => panic!("expected Error for oversized skill file, got {other:?}"),
    }
}

#[test]
fn test_content_length_header_count_and_size_break_immediately() {
    // More than MAX_HEADERS (64) header lines must fail closed with FatalError
    let mut too_many = String::from("Content-Length: 2\r\n");
    for i in 0..(dmb_mcp::MAX_HEADERS + 5) {
        too_many.push_str(&format!("X-Extra-{i}: value\r\n"));
    }
    too_many.push_str("\r\n{}");
    let mut cursor = Cursor::new(too_many.as_bytes());
    let ev = dmb_mcp::protocol::read_next_frame_event(&mut cursor).unwrap();
    match ev {
        dmb_mcp::ProtocolFrameEvent::FatalError { message, .. } => {
            assert!(
                message.contains("maximum count"),
                "expected max header count error, got: {message}"
            );
        }
        other => panic!("expected FatalError for too many headers, got {other:?}"),
    }
    assert!(
        (cursor.position() as usize) < too_many.len(),
        "must break immediately instead of reading remaining headers"
    );

    // Oversized header block must break immediately instead of reading trailing headers
    let big_val = "A".repeat(dmb_mcp::MAX_HEADER_BYTES + 16);
    let oversized = format!("Content-Length: 2\r\nX-Big: {big_val}\r\nX-Trail: never-read\r\n\r\n{{}}");
    let mut cursor2 = Cursor::new(oversized.as_bytes());
    let ev2 = dmb_mcp::protocol::read_next_frame_event(&mut cursor2).unwrap();
    match ev2 {
        dmb_mcp::ProtocolFrameEvent::FatalError { message, .. } => {
            assert!(
                message.contains("maximum size"),
                "expected max header size error, got: {message}"
            );
        }
        other => panic!("expected FatalError for oversized headers, got {other:?}"),
    }
    assert!(
        (cursor2.position() as usize) < oversized.len(),
        "must break immediately on oversized header"
    );

    // Cumulative multi-line header bytes exceeding MAX_HEADER_BYTES must also break immediately
    let mut cumulative = String::from("Content-Length: 2\r\n");
    let chunk = "B".repeat(4096);
    for i in 0..24 {
        cumulative.push_str(&format!("X-Chunk-{i}: {chunk}\r\n"));
    }
    cumulative.push_str("X-Never-Read: tail\r\n\r\n{}");
    let mut cursor3 = Cursor::new(cumulative.as_bytes());
    let ev3 = dmb_mcp::protocol::read_next_frame_event(&mut cursor3).unwrap();
    match ev3 {
        dmb_mcp::ProtocolFrameEvent::FatalError { message, .. } => {
            assert!(
                message.contains("maximum size"),
                "expected max header size error on cumulative lines, got: {message}"
            );
        }
        other => panic!("expected FatalError for cumulative oversized headers, got {other:?}"),
    }
    assert!(
        (cursor3.position() as usize) < cumulative.len(),
        "must break immediately once cumulative header bytes exceed MAX_HEADER_BYTES"
    );
}

#[test]
fn test_omp_bin_rejects_dir_missing_omp_skips_scratch_and_win_cmd_quoting() {
    let fx = TestFixture::new("omp-bin-dir-and-quote");
    let clean_cwd = fx.root.join("clean-cwd");
    fs::create_dir_all(&clean_cwd).unwrap();

    // OMP_BIN pointing to a directory must not resolve, and missing omp must not create .scratch/tmp
    let mut env_map = BTreeMap::new();
    env_map.insert(
        "OMP_BIN".to_string(),
        fx.workspace.to_string_lossy().to_string(),
    );
    env_map.insert("PATH".to_string(), String::new());
    assert!(resolve_omp_executable(&env_map).is_none());

    let res = execute_omp(
        &["--version".to_string()],
        &clean_cwd,
        true,
        "hi",
        5.0,
        &ServerEnv::Custom(env_map),
    );
    assert!(!res.ok);
    assert_eq!(res.exit_code, 127);
    assert!(
        !clean_cwd.join(".scratch").exists(),
        "missing omp must not create <cwd>/.scratch/tmp"
    );

    // Windows cmd quoting must escape '!' inside quotes and delimiters after '\"'
    let bang = quote_win_cmd_arg("!SECRET!");
    assert!(
        bang.contains("\"^^!\""),
        "expected delayed-expansion '!' escape inside quotes, got: {bang}"
    );
    let after_quote = quote_win_cmd_arg(r#"a" b;c=d,e!f"#);
    assert!(after_quote.contains("^^^ "), "expected escaped space: {after_quote}");
    assert!(after_quote.contains("^^^;"), "expected escaped semicolon: {after_quote}");
    assert!(after_quote.contains("^^^="), "expected escaped equals: {after_quote}");
    assert!(after_quote.contains("^^^,"), "expected escaped comma: {after_quote}");
    assert!(after_quote.contains("^^^!"), "expected escaped bang: {after_quote}");
}
