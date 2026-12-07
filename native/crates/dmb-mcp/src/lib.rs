//! Native low-RAM stdio JSON-RPC 2.0 MCP server for `deepmodebot-omp`.
//!
//! Pure synchronous single-threaded stdio I/O loop (no async runtime overhead)
//! with scoped OS-thread parallelism for concurrent `omp_run`/`omp_task` tool calls.
//! Supports both newline-delimited JSON-RPC 2.0 and `Content-Length: N\r\n\r\n` framing.

pub mod exec;
pub mod handlers;
pub mod protocol;
pub mod resolve;

use crate::handlers::{dispatch_request, is_concurrent_tool_call, DispatchOutcome};
use crate::protocol::{
    err_response, ok_response, read_next_frame_event, rpc_error, write_frame, FrameEvent,
};
use serde_json::{Map, Value};
use std::io::{self, BufRead, Write};
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::process::ExitCode;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Mutex;

pub const DEFAULT_MAX_CONCURRENCY: usize = 8;

pub fn max_concurrency(env: &ServerEnv) -> usize {
    env.get("DMB_MCP_MAX_CONCURRENCY")
        .and_then(|v| v.trim().parse::<usize>().ok())
        .filter(|&n| n > 0)
        .unwrap_or(DEFAULT_MAX_CONCURRENCY)
}

struct ConcurrencyPermit<'a> {
    in_flight: &'a AtomicUsize,
}

impl<'a> ConcurrencyPermit<'a> {
    fn try_acquire(in_flight: &'a AtomicUsize, limit: usize) -> Option<Self> {
        let mut cur = in_flight.load(Ordering::Acquire);
        loop {
            if cur >= limit {
                return None;
            }
            match in_flight.compare_exchange_weak(
                cur,
                cur + 1,
                Ordering::AcqRel,
                Ordering::Acquire,
            ) {
                Ok(_) => return Some(Self { in_flight }),
                Err(actual) => cur = actual,
            }
        }
    }
}

impl Drop for ConcurrencyPermit<'_> {
    fn drop(&mut self) {
        self.in_flight.fetch_sub(1, Ordering::AcqRel);
    }
}
pub use exec::{
    build_child_env, execute_omp, inspect_omp_cli, parse_ndjson_output, parse_timeout_seconds,
    quote_win_cmd_arg, resolve_omp_executable, NdjsonParser, OmpCliStatus, OmpExecResult,
    ParsedNdjson, ServerEnv, MAX_NON_JSON_CHARS, MAX_STDERR_CHARS,
};
pub use protocol::{
    server_info_value, tools_schema, AgentPreset, FrameEvent as ProtocolFrameEvent, Framing,
    AGENT_PRESETS, DEFAULT_TIMEOUT_SECONDS, LEGACY_PROTOCOLS, MAX_CONTENT_LENGTH, MAX_HEADERS,
    MAX_HEADER_BYTES, MAX_STDIN_BUFFER_BYTES, MAX_TIMEOUT_SECONDS, MIN_TIMEOUT_SECONDS,
    MODERN_PROTOCOLS, SERVER_INSTRUCTIONS, SERVER_NAME, SERVER_VERSION, SUPPORTED_PROTOCOLS,
    VALID_ROLES, VALID_THINKING,
};
pub use resolve::{
    ancestor_dirs, collect_skill_roots, discover_skills, inspect_mcp_servers,
    parse_frontmatter_summary, resolve_skill_uri, DiscoveredSkill, McpServerSummary,
    SkillUriResult,
};

/// Handles a single parsed JSON-RPC 2.0 request object against the live process environment.
/// Returns `None` for notifications (messages without an `id` field) or non-object payloads.
pub fn handle_request(msg: &Value) -> Option<Value> {
    handle_request_with_env(msg, &ServerEnv::Process)
}

/// Handles a single parsed JSON-RPC 2.0 request object using an explicit `ServerEnv`.
/// Returns `None` for notifications (messages without an `id` field) or non-object payloads.
pub fn handle_request_with_env(msg: &Value, env: &ServerEnv) -> Option<Value> {
    let obj = msg.as_object()?;
    let id = obj.get("id")?.clone();
    Some(execute_request_object(obj, id, env))
}

fn execute_request_object(obj: &Map<String, Value>, id: Value, env: &ServerEnv) -> Value {
    let result = catch_unwind(AssertUnwindSafe(|| dispatch_request(obj, env)));
    match result {
        Ok(DispatchOutcome::Result(res)) => ok_response(id, res),
        Ok(DispatchOutcome::Error(err)) => err_response(id, err),
        Err(panic_payload) => {
            let detail = if let Some(s) = panic_payload.downcast_ref::<&str>() {
                (*s).to_string()
            } else if let Some(s) = panic_payload.downcast_ref::<String>() {
                s.clone()
            } else {
                "Internal server panic".to_string()
            };
            err_response(id, rpc_error(-32603, detail, None))
        }
    }
}

/// Serves MCP JSON-RPC 2.0 messages from `reader` and writes framed responses to `writer`
/// using the live process environment.
pub fn serve_io<R: BufRead, W: Write + Send>(reader: R, writer: W) -> io::Result<()> {
    serve_io_with_env(reader, writer, &ServerEnv::Process)
}

/// Serves MCP JSON-RPC 2.0 messages from `reader` and writes framed responses to `writer`
/// using an explicit `ServerEnv`.
///
/// Fast synchronous RPCs run inline on the reader thread (zero thread overhead when idle).
/// Child-spawning `omp_run` and `omp_task` calls execute concurrently on scoped OS threads
/// with mutex-serialized frame writes so parallel tool calls overlap without interleaving
/// and all in-flight calls drain cleanly before returning at EOF.
enum DecodedFrame {
    Request {
        id: Value,
        obj: Map<String, Value>,
    },
    Notification,
    Error(Value),
}

fn decode_json_frame(raw_text: &str) -> DecodedFrame {
    let parsed: Value = match serde_json::from_str(raw_text) {
        Ok(v) => v,
        Err(_) => {
            return DecodedFrame::Error(err_response(
                Value::Null,
                rpc_error(-32700, "Parse error", None),
            ));
        }
    };
    let Some(obj) = parsed.as_object() else {
        return DecodedFrame::Error(err_response(
            Value::Null,
            rpc_error(-32600, "Invalid Request: expected JSON object", None),
        ));
    };
    match obj.get("id").cloned() {
        Some(id) => DecodedFrame::Request {
            id,
            obj: obj.clone(),
        },
        None => DecodedFrame::Notification,
    }
}
fn next_valid_frame<R: BufRead, W: Write>(
    reader: &mut R,
    writer: &Mutex<W>,
) -> io::Result<Option<(String, Framing)>> {
    loop {
        match read_next_frame_event(reader)? {
            FrameEvent::Eof => return Ok(None),
            FrameEvent::RecoverableError { framing, message } => {
                let resp = err_response(Value::Null, rpc_error(-32600, message, None));
                write_locked(writer, framing, &resp)?;
            }
            FrameEvent::FatalError { framing, message } => {
                let resp = err_response(Value::Null, rpc_error(-32600, message, None));
                write_locked(writer, framing, &resp)?;
                return Ok(None);
            }
            FrameEvent::Message(text, framing) => return Ok(Some((text, framing))),
        }
    }
}


pub fn serve_io_with_env<R: BufRead, W: Write + Send>(
    mut reader: R,
    writer: W,
    env: &ServerEnv,
) -> io::Result<()> {
    let writer = Mutex::new(writer);
    let max_conc = max_concurrency(env);
    let in_flight = AtomicUsize::new(0);

    std::thread::scope(|scope| -> io::Result<()> {
        while let Some((raw_text, framing)) = next_valid_frame(&mut reader, &writer)? {
            match decode_json_frame(&raw_text) {
                DecodedFrame::Notification => continue,
                DecodedFrame::Error(resp) => write_locked(&writer, framing, &resp)?,
                DecodedFrame::Request { id, obj } if is_concurrent_tool_call(&obj) => {
                    let Some(permit) = ConcurrencyPermit::try_acquire(&in_flight, max_conc) else {
                        let resp = err_response(
                            id,
                            rpc_error(
                                -32000,
                                format!(
                                    "Server busy: concurrent request limit ({max_conc}) reached"
                                ),
                                None,
                            ),
                        );
                        write_locked(&writer, framing, &resp)?;
                        continue;
                    };
                    let writer_ref = &writer;
                    scope.spawn(move || {
                        let _permit = permit;
                        let resp = execute_request_object(&obj, id, env);
                        let _ = write_locked(writer_ref, framing, &resp);
                    });
                }
                DecodedFrame::Request { id, obj } => {
                    let resp = execute_request_object(&obj, id, env);
                    write_locked(&writer, framing, &resp)?;
                }
            }
        }
        Ok(())
    })
}

fn write_locked<W: Write>(writer: &Mutex<W>, framing: Framing, payload: &Value) -> io::Result<()> {
    let mut guard = writer
        .lock()
        .unwrap_or_else(|poisoned| poisoned.into_inner());
    write_frame(&mut *guard, framing, payload)
}

/// Runs the native `deepmodebot-omp` MCP server on process stdin/stdout.
pub fn run_omp_mcp_stdio() -> ExitCode {
    let stdin = io::stdin();
    let stdout = io::stdout();
    match serve_io(stdin.lock(), stdout) {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) if err.kind() == io::ErrorKind::BrokenPipe => ExitCode::SUCCESS,
        Err(err) => {
            let _ = writeln!(io::stderr(), "dmb-mcp stdio error: {err}");
            ExitCode::FAILURE
        }
    }
}
