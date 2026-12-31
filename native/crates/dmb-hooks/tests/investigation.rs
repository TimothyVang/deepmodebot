use dmb_hooks::{handle_agy_event, handle_claude_event, handle_codex_event, handle_omp_event};
use serde_json::{json, Value};
use std::{env, fs, path::PathBuf};

struct Sandbox(PathBuf);
impl Sandbox {
    fn new(name: &str) -> Self {
        let path = env::temp_dir().join(format!("dmb-investigation-{name}-{}", std::process::id()));
        fs::create_dir_all(&path).unwrap();
        Self(path)
    }
}
impl Drop for Sandbox {
    fn drop(&mut self) {
        fs::remove_dir_all(&self.0).unwrap();
    }
}

#[test]
fn investigation_tern_wrong_account_and_unverified_proton_draft() {
    let dir = Sandbox::new("omp");
    env::set_var("OMP_GUARD_DATA_DIR", &dir.0);
    let fire = |kind: &str, event: Value| {
        handle_omp_event(
            kind,
            &json!({
                "ctx":{"cwd":dir.0,"sessionId":"mail-test"},"event":event
            }),
        )
    };
    fire(
        "before-agent-start",
        json!({"prompt":"I see the inbox for office@example.test. Draft a quote from the chart."}),
    );
    let first = json!({"toolCallId":"one","toolName":"eval","input":{"code":"await browser.targets({app:'auto'})"},"content":[{"type":"text","text":"other@example.test"}]});
    fire("tool-result", first.clone());
    fire("tool-result", first);
    let call = json!({"toolName":"browser_list_tabs","input":{"app":"tern"}});
    assert_ne!(fire("tool-call", call.clone())["block"], true);
    fire(
        "tool-result",
        json!({"toolName":"browser_list_tabs","input":{"app":"tern"},"content":"[]"}),
    );
    fire(
        "before-agent-start",
        json!({"prompt":"It is open on the computer"}),
    );
    let blocked = fire("tool-call", call.clone());
    assert_eq!(blocked["block"], true);
    assert!(blocked["reason"].as_str().unwrap().contains("conflicts"));
    let ask = |text: &str| fire("tool-call", json!({"toolName":"ask","input":{"html":text}}));
    assert_eq!(ask("Are you logged in?")["block"], true);
    let stop = || {
        fire(
            "session-stop",
            json!({"last_assistant_message":"I delivered the workbook"}),
        )
    };
    assert_eq!(stop()["pause"], false);
    assert_eq!(stop()["pause"], true);
    assert_eq!(stop()["reason"], "");
    fire(
        "tool-result",
        json!({"toolName":"eval","input":{"code":"await browser.tabs()"},"content":"office@example.test"}),
    );
    assert_eq!(fire("tool-call", call.clone())["block"], true);
    assert_ne!(ask("Please log in")["block"], true);
    assert_eq!(ask("Can you sign in?")["block"], true);
    let review = |id: &str| {
        fire(
            "tool-result",
            json!({"toolName":"task","input":{"task":"challenge browser:tern"},"details":{"agentId":id},"content":"REFUTED: the other interface lists the right account"}),
        )
    };
    review("mail-test");
    assert_eq!(fire("tool-call", call.clone())["block"], true);
    review("independent");
    assert_ne!(fire("tool-call", call)["block"], true);
    fire(
        "tool-result",
        json!({"toolName":"write","input":{"path":"blank.xlsx"},"content":"Success"}),
    );
    let paused = stop();
    assert_eq!(paused["pause"], true);
    assert!(paused["reason"]
        .as_str()
        .unwrap()
        .contains("No verified outcome"));
    let original = |session: &str| {
        handle_omp_event(
            "before-agent-start",
            &json!({
                "ctx":{"cwd":dir.0,"sessionId":session}, "event":{"prompt":"I see mailbox office@example.test"}
            }),
        )
    };
    original("second-session");
    let mut accounts = Vec::new();
    for file in fs::read_dir(dir.0.join("sessions/investigations")).unwrap() {
        let path = file.unwrap().path();
        if path.extension().and_then(|s| s.to_str()) != Some("json") {
            continue;
        }
        let state = fs::read_to_string(&path).unwrap();
        let record: Value = serde_json::from_str(&state).unwrap();
        accounts.push(record["expected_account"].as_str().unwrap().to_owned());
        assert!(record.get("key").is_none());
        assert!(
            !state.contains("example.test")
                && !state.contains("blank.xlsx")
                && !state.contains("Draft a quote")
        );
    }
    assert_eq!(accounts.len(), 2);
    assert_ne!(accounts[0], accounts[1]);
}

#[test]
fn investigation_codex_and_claude_keep_evidence_scoped_to_session_and_project() {
    let dir = Sandbox::new("native");
    for harness in ["codex", "claude"] {
        let invoke = |name: &str, mode: &str, sid: &str, tool: &str, args: Value| {
            let data = json!({"hook_event_name":name,"session_id":sid,"cwd":dir.0,
                "prompt":"Check whether the report exists", "tool_name":tool,"tool_input":args,
                "tool_response":{"stdout":"data found"}});
            if harness == "codex" {
                handle_codex_event("auto", dir.0.to_str(), &data).denied
            } else {
                handle_claude_event(mode, dir.0.to_str(), &data).denied
            }
        };
        invoke("UserPromptSubmit", "activate", harness, "", json!({}));
        invoke(
            "PostToolUseFailure",
            "post",
            harness,
            "Read",
            json!({"file_path":"report.csv"}),
        );
        invoke(
            "PostToolUseFailure",
            "post",
            harness,
            "Bash",
            json!({"command":"cat ./report.csv"}),
        );
        let denied = |sid: &str| {
            invoke(
                "PreToolUse",
                "if-active",
                sid,
                "Read",
                json!({"file_path":"report.csv"}),
            )
        };
        assert!(denied(harness));
        assert!(!denied("unrelated"));
        let failed = json!({"hook_event_name":"PostToolUse","session_id":harness,"cwd":dir.0,
            "tool_name":"Read","tool_input":{"file_path":"report.csv"},
            "tool_response":{"error":"no such file"}});
        if harness == "codex" {
            handle_codex_event("auto", dir.0.to_str(), &failed);
        } else {
            handle_claude_event("post", dir.0.to_str(), &failed);
        }
        assert!(denied(harness));
        invoke(
            "PostToolUse",
            "post",
            harness,
            "Read",
            json!({"file_path":"report.csv"}),
        );
        assert!(!denied(harness));
    }
}

#[test]
fn investigation_requires_fresh_content_test_bound_to_this_outcome() {
    use std::process::ExitCode;
    let dir = Sandbox::new("proof");
    let root = &dir.0;
    let sid = "outcome";
    assert_eq!(dmb_core::git::git(root, &["init", "-q"]).code, 0);
    fs::write(root.join(".gitignore"), "/.scratch/\n").unwrap();
    fs::write(root.join("draft.txt"), "").unwrap();
    fs::write(root.join("check.cjs"), r#"require('node:test')('rates from chart', () => {
        require('node:assert/strict').equal(require('node:fs').readFileSync('draft.txt','utf8'), 'Two booths: 480');
    });"#).unwrap();
    let data = root.join(".scratch/guard");
    let hook = |mode, prompt| {
        handle_claude_event(
            mode,
            data.to_str(),
            &json!({"cwd":root,"session_id":sid,"prompt":prompt}),
        )
    };
    hook(
        "activate",
        "Draft a quote from the inbox chart using account office@example.test",
    );
    let stop = || hook("stop", "");
    let blocked = stop();
    assert!(blocked.denied);
    let reason = blocked.stdout.unwrap();
    let id = reason
        .split("test: spec ")
        .nth(1)
        .unwrap()
        .split_whitespace()
        .next()
        .unwrap();
    let cli = |command: &str, extra: &[&str]| {
        let mut args = vec![
            command.to_owned(),
            "--root".into(),
            root.to_string_lossy().into_owned(),
            "--slug".into(),
            "quote".into(),
        ];
        args.extend(extra.iter().map(|s| s.to_string()));
        dmb_state::spec_rubric::run_cli(&args)
    };
    assert_eq!(
        cli(
            "init",
            &[
                "--session",
                sid,
                "--title",
                "Quote",
                "--spec",
                &format!("{id}|Check rates|test:node --test --test-reporter=tap check.cjs")
            ]
        ),
        ExitCode::SUCCESS
    );
    assert_ne!(cli("verify", &["--id", id]), ExitCode::SUCCESS);
    assert!(stop().denied);
    fs::write(root.join("draft.txt"), "Two booths: 480").unwrap();
    assert_eq!(cli("verify", &["--id", id]), ExitCode::SUCCESS);
    let readback = |text| {
        handle_claude_event(
            "post",
            data.to_str(),
            &json!({
                "cwd":root, "session_id":sid, "tool_name":"browser_list_tabs",
                "tool_input":{"app":"tern"}, "tool_response":text
            }),
        )
    };
    readback("From: office@example.test");
    assert!(stop().denied);
    hook("activate", "I see mailbox second@example.test");
    readback("Signed in as second@example.test");
    assert!(stop().denied);
    hook("activate", "Use account office@example.test");
    assert!(stop().denied);
    readback("Signed in as office@example.test");
    assert!(!stop().denied);
}

#[test]
fn investigation_antigravity_error_only_result_cannot_establish_success() {
    let dir = Sandbox::new("agy");
    env::set_var("PLUGIN_DATA", &dir.0);
    let fire = |kind: &str, error: &str| {
        handle_agy_event(
            &json!({"conversationId":"case","cwd":dir.0,
                "lastUserInput":"I can see the mailbox", "hookEventName":kind,"error":error,
                "toolCall":{"name":"call_mcp_tool","args":{"ToolName":"browser_list_tabs","Arguments":{"app":"tern"}}}
            }),
            false,
        )
    };
    fire("PreInvocation", "");
    fire("PostToolUse", "unavailable");
    fire("PostToolUse", "unavailable");
    fire("PostToolUse", "");
    assert_eq!(fire("PreToolUse", "")["decision"], "deny");
    assert_eq!(fire("Stop", "")["decision"], "continue");
    assert_eq!(fire("Stop", "")["pause"], true);
}
