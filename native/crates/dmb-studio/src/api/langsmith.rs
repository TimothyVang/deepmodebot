use crate::api::{json_resp, json_ser, Server};
use crate::store::{
    now_iso, DatasetRecord, ExampleRecord, FeedbackRecord, RunFilter, RunRecord,
};
use axum::body::{to_bytes, Body};
use axum::extract::{Path as AxumPath, Query, State};
use axum::http::{HeaderMap, Method, StatusCode};
use axum::response::Response;
use chrono::{DateTime, SecondsFormat};
use flate2::read::{GzDecoder, ZlibDecoder};
use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::HashMap;
use std::io::Read;
use std::sync::Arc;
use uuid::Uuid;

pub async fn handle_langsmith_info() -> Response<Body> {
    json_resp(
        StatusCode::OK,
        json!({
            "version": "0.16.3-deepmode-local",
            "batch_ingest_config": {
                "use_multipart_endpoint": true,
                "scale_up_qsize_trigger": 1000,
                "scale_up_nthreads_limit": 16,
                "size_limit": 100,
                "size_limit_bytes": 20971520
            },
            "instance_flags": {
                "deepmode_self_hosted": true,
                "keyless_localhost": true,
                "zstd_compression_enabled": true,
                "batch_ingest_zstd_enabled": true
            }
        }),
    )
}

#[derive(Debug, Default, Deserialize)]
struct LangSmithRunPayload {
    #[serde(default)]
    id: String,
    #[serde(default)]
    trace_id: String,
    #[serde(default)]
    parent_run_id: String,
    #[serde(default)]
    session_name: String,
    #[serde(default)]
    name: String,
    #[serde(default)]
    run_type: String,
    #[serde(default)]
    dotted_order: String,
    #[serde(default)]
    start_time: Value,
    #[serde(default)]
    end_time: Value,
    #[serde(default)]
    inputs: Value,
    #[serde(default)]
    outputs: Value,
    #[serde(default)]
    extra: Value,
    #[serde(default)]
    tags: Vec<String>,
    #[serde(default)]
    error: String,
}

impl LangSmithRunPayload {
    fn to_record(&self) -> RunRecord {
        let mut rec = RunRecord {
            id: self.id.clone(),
            trace_id: self.trace_id.clone(),
            parent_run_id: self.parent_run_id.clone(),
            session_name: self.session_name.clone(),
            name: self.name.clone(),
            run_type: self.run_type.clone(),
            dotted_order: self.dotted_order.clone(),
            start_time: coerce_time_string(&self.start_time),
            end_time: coerce_time_string(&self.end_time),
            inputs: self.inputs.clone(),
            outputs: self.outputs.clone(),
            extra: self.extra.clone(),
            tags: self.tags.clone(),
            error: self.error.clone(),
            ..Default::default()
        };
        if let Some(meta) = self.extra.get("metadata").and_then(|v| v.as_object()) {
            if let Some(tid) = meta.get("thread_id").and_then(|v| v.as_str()) {
                if !tid.is_empty() {
                    rec.thread_id = tid.to_string();
                }
            }
            if let Some(m) = meta.get("ls_model_name").and_then(|v| v.as_str()) {
                if !m.is_empty() {
                    rec.model = m.to_string();
                }
            }
            if let Some(prov) = meta.get("ls_provider").and_then(|v| v.as_str()) {
                if !prov.is_empty() {
                    rec.provider = prov.to_string();
                }
            }
        }
        if rec.harness.is_empty() {
            rec.harness = "langsmith-sdk".to_string();
        }
        rec
    }
}

fn coerce_time_string(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        Value::Number(n) => {
            if let Some(f) = n.as_f64() {
                if f > 1e12 {
                    return DateTime::from_timestamp_millis(f as i64)
                        .map(|dt| dt.to_rfc3339_opts(SecondsFormat::Nanos, true))
                        .unwrap_or_default();
                }
                if f > 0.0 {
                    return DateTime::from_timestamp(f as i64, 0)
                        .map(|dt| dt.to_rfc3339_opts(SecondsFormat::Nanos, true))
                        .unwrap_or_default();
                }
            }
            String::new()
        }
        _ => String::new(),
    }
}

pub async fn handle_runs_batch(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method != Method::POST {
        return json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "POST required"}),
        );
    }
    let raw = match to_bytes(body, 32 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    #[derive(Default, Deserialize)]
    struct BatchReq {
        #[serde(default)]
        post: Vec<LangSmithRunPayload>,
        #[serde(default)]
        patch: Vec<LangSmithRunPayload>,
    }
    let parsed: BatchReq = if raw.is_empty() {
        BatchReq::default()
    } else {
        match serde_json::from_slice(&raw) {
            Ok(p) => p,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        }
    };
    let mut count = 0usize;
    for item in parsed.post {
        let mut rec = item.to_record();
        if srv.store.upsert_run(&mut rec).is_ok() {
            count += 1;
        }
    }
    for item in parsed.patch {
        let mut rec = item.to_record();
        if srv.store.upsert_run(&mut rec).is_ok() {
            count += 1;
        }
    }
    json_resp(StatusCode::ACCEPTED, json!({"accepted": count}))
}

pub async fn handle_runs_multipart(
    State(srv): State<Arc<Server>>,
    method: Method,
    headers: HeaderMap,
    body: Body,
) -> Response<Body> {
    if method != Method::POST {
        return json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "POST required"}),
        );
    }
    let ct = headers
        .get("content-type")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("");
    let boundary = match extract_multipart_boundary(ct) {
        Some(b) => b,
        None => return handle_runs_batch(State(srv), method, body).await,
    };

    let raw_bytes = match to_bytes(body, 32 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };

    let ce = headers
        .get("content-encoding")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .trim()
        .to_lowercase();

    let payload: Vec<u8> = match ce.as_str() {
        "" | "identity" => raw_bytes.to_vec(),
        "gzip" | "x-gzip" => {
            let dec = GzDecoder::new(&raw_bytes[..]);
            let mut out = Vec::new();
            if dec.take(32 << 20).read_to_end(&mut out).is_err() {
                return json_resp(
                    StatusCode::BAD_REQUEST,
                    json!({"error": "invalid gzip stream"}),
                );
            }
            out
        }
        "deflate" => {
            let dec = ZlibDecoder::new(&raw_bytes[..]);
            let mut out = Vec::new();
            if dec.take(32 << 20).read_to_end(&mut out).is_err() {
                return json_resp(
                    StatusCode::BAD_REQUEST,
                    json!({"error": "invalid deflate stream"}),
                );
            }
            out
        }
        "zstd" => match decode_zstd_frames(&raw_bytes, 32 << 20) {
            Ok(out) => out,
            Err(e) => {
                return json_resp(
                    StatusCode::BAD_REQUEST,
                    json!({"error": format!("invalid zstd stream: {e}")}),
                );
            }
        },
        other => {
            return json_resp(
                StatusCode::BAD_REQUEST,
                json!({"error": format!("unsupported content-encoding: {other}")}),
            );
        }
    };

    let parts = match parse_multipart_parts(&payload, &boundary, 500) {
        Ok(p) => p,
        Err(e) => {
            let status = if e.contains("too many") {
                StatusCode::PAYLOAD_TOO_LARGE
            } else {
                StatusCode::BAD_REQUEST
            };
            return json_resp(status, json!({"error": e}));
        }
    };

    let mut runs_by_id: HashMap<String, LangSmithRunPayload> = HashMap::new();
    for (name, data) in parts {
        let segs: Vec<&str> = name.split('.').collect();
        if segs.len() < 2 {
            continue;
        }
        let id = segs[1].to_string();
        let entry = runs_by_id
            .entry(id.clone())
            .or_insert_with(|| LangSmithRunPayload {
                id: id.clone(),
                ..Default::default()
            });
        if segs.len() == 2 {
            if let Ok(mut parsed) = serde_json::from_slice::<LangSmithRunPayload>(&data) {
                if parsed.id.is_empty() {
                    parsed.id = id.clone();
                }
                if entry.inputs.is_null() && !parsed.inputs.is_null() {
                    entry.inputs = parsed.inputs;
                }
                if entry.outputs.is_null() && !parsed.outputs.is_null() {
                    entry.outputs = parsed.outputs;
                }
                if entry.extra.is_null() && !parsed.extra.is_null() {
                    entry.extra = parsed.extra;
                }
                if !parsed.trace_id.is_empty() {
                    entry.trace_id = parsed.trace_id;
                }
                if !parsed.parent_run_id.is_empty() {
                    entry.parent_run_id = parsed.parent_run_id;
                }
                if !parsed.session_name.is_empty() {
                    entry.session_name = parsed.session_name;
                }
                if !parsed.name.is_empty() {
                    entry.name = parsed.name;
                }
                if !parsed.run_type.is_empty() {
                    entry.run_type = parsed.run_type;
                }
                if !parsed.dotted_order.is_empty() {
                    entry.dotted_order = parsed.dotted_order;
                }
                if !parsed.start_time.is_null() {
                    entry.start_time = parsed.start_time;
                }
                if !parsed.end_time.is_null() {
                    entry.end_time = parsed.end_time;
                }
                if !parsed.tags.is_empty() {
                    entry.tags = parsed.tags;
                }
                if !parsed.error.is_empty() {
                    entry.error = parsed.error;
                }
            }
        } else if segs.len() >= 3 {
            let val: Value = serde_json::from_slice(&data).unwrap_or(Value::Null);
            match segs[2] {
                "inputs" => entry.inputs = val,
                "outputs" => entry.outputs = val,
                "extra" => entry.extra = val,
                _ => {}
            }
        }
    }

    let mut accepted = 0usize;
    for (_, p) in runs_by_id {
        let mut rec = p.to_record();
        if srv.store.upsert_run(&mut rec).is_ok() {
            accepted += 1;
        }
    }
    json_resp(StatusCode::ACCEPTED, json!({"accepted": accepted}))
}

fn extract_multipart_boundary(ct: &str) -> Option<String> {
    let lower = ct.to_lowercase();
    if !lower.starts_with("multipart/") {
        return None;
    }
    for part in ct.split(';').skip(1) {
        let part = part.trim();
        if let Some((k, v)) = part.split_once('=') {
            if k.trim().eq_ignore_ascii_case("boundary") {
                return Some(v.trim().trim_matches('"').to_string());
            }
        }
    }
    None
}

fn parse_multipart_parts(
    payload: &[u8],
    boundary: &str,
    max_parts: usize,
) -> Result<Vec<(String, Vec<u8>)>, String> {
    let delim = format!("--{boundary}");
    let delim_bytes = delim.as_bytes();
    let mut parts = Vec::new();

    let mut pos = find_subslice(payload, delim_bytes)
        .ok_or_else(|| "malformed multipart payload: boundary not found".to_string())?;
    pos += delim_bytes.len();

    loop {
        if pos + 2 <= payload.len() && &payload[pos..pos + 2] == b"--" {
            break;
        }
        if pos + 2 <= payload.len() && &payload[pos..pos + 2] == b"\r\n" {
            pos += 2;
        } else if pos < payload.len() && payload[pos] == b'\n' {
            pos += 1;
        } else {
            break;
        }

        let next_delim = find_subslice(&payload[pos..], delim_bytes)
            .ok_or_else(|| "malformed multipart payload: closing boundary not found".to_string())?;
        let mut part_slice = &payload[pos..pos + next_delim];
        if part_slice.ends_with(b"\r\n") {
            part_slice = &part_slice[..part_slice.len() - 2];
        } else if part_slice.ends_with(b"\n") {
            part_slice = &part_slice[..part_slice.len() - 1];
        }

        let (hdr_bytes, body_bytes) = if let Some(idx) = find_subslice(part_slice, b"\r\n\r\n") {
            (&part_slice[..idx], &part_slice[idx + 4..])
        } else if let Some(idx) = find_subslice(part_slice, b"\n\n") {
            (&part_slice[..idx], &part_slice[idx + 2..])
        } else {
            return Err("malformed multipart payload: missing header separator".to_string());
        };

        parts.push((extract_form_name(hdr_bytes), body_bytes.to_vec()));
        if parts.len() > max_parts {
            return Err("too many multipart parts".to_string());
        }

        pos = pos + next_delim + delim_bytes.len();
    }

    Ok(parts)
}

fn find_subslice(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    if needle.is_empty() || needle.len() > haystack.len() {
        return None;
    }
    haystack.windows(needle.len()).position(|w| w == needle)
}

fn extract_form_name(hdr_bytes: &[u8]) -> String {
    let text = String::from_utf8_lossy(hdr_bytes);
    for line in text.lines() {
        if line.to_lowercase().starts_with("content-disposition:") {
            for seg in line.split(';') {
                let seg = seg.trim();
                if let Some((k, v)) = seg.split_once('=') {
                    if k.trim().eq_ignore_ascii_case("name") {
                        return v.trim().trim_matches('"').to_string();
                    }
                }
            }
        }
    }
    String::new()
}

/// Pure-Rust RFC 8878 Zstandard frame decoder supporting Skippable frames, Raw blocks, and RLE blocks.
pub fn decode_zstd_frames(data: &[u8], max_bytes: usize) -> Result<Vec<u8>, String> {
    let mut pos = 0usize;
    let mut out = Vec::new();
    while pos < data.len() {
        if pos + 4 > data.len() {
            return Err("truncated frame magic".to_string());
        }
        let magic = u32::from_le_bytes([data[pos], data[pos + 1], data[pos + 2], data[pos + 3]]);
        pos += 4;
        // Skippable frame: 0x184D2A50..=0x184D2A5F
        if (0x184D_2A50..=0x184D_2A5F).contains(&magic) {
            if pos + 4 > data.len() {
                return Err("truncated skippable frame size".to_string());
            }
            let sz =
                u32::from_le_bytes([data[pos], data[pos + 1], data[pos + 2], data[pos + 3]])
                    as usize;
            pos += 4;
            if pos + sz > data.len() {
                return Err("truncated skippable frame body".to_string());
            }
            pos += sz;
            continue;
        }
        if magic != 0xFD2F_B528 {
            return Err(format!("invalid zstd magic 0x{magic:08x}"));
        }
        if pos >= data.len() {
            return Err("truncated frame header descriptor".to_string());
        }
        let fhd = data[pos];
        pos += 1;
        let fcs_flag = fhd >> 6;
        let single_segment = (fhd & 0x20) != 0;
        let content_checksum = (fhd & 0x04) != 0;
        let dict_id_flag = fhd & 0x03;

        if !single_segment {
            if pos >= data.len() {
                return Err("truncated window descriptor".to_string());
            }
            pos += 1;
        }
        let dict_id_len = match dict_id_flag {
            0 => 0,
            1 => 1,
            2 => 2,
            3 => 4,
            _ => 0,
        };
        if pos + dict_id_len > data.len() {
            return Err("truncated dictionary id".to_string());
        }
        pos += dict_id_len;
        let fcs_len = match fcs_flag {
            0 => {
                if single_segment {
                    1
                } else {
                    0
                }
            }
            1 => 2,
            2 => 4,
            3 => 8,
            _ => 0,
        };
        if pos + fcs_len > data.len() {
            return Err("truncated frame content size".to_string());
        }
        pos += fcs_len;

        loop {
            if pos + 3 > data.len() {
                return Err("truncated block header".to_string());
            }
            let bh = (data[pos] as u32)
                | ((data[pos + 1] as u32) << 8)
                | ((data[pos + 2] as u32) << 16);
            pos += 3;
            let last_block = (bh & 1) != 0;
            let block_type = (bh >> 1) & 3;
            let block_size = (bh >> 3) as usize;
            match block_type {
                0 => {
                    // Raw block
                    if pos + block_size > data.len() {
                        return Err("truncated raw block".to_string());
                    }
                    if out.len() + block_size > max_bytes {
                        return Err("zstd payload exceeds size limit".to_string());
                    }
                    out.extend_from_slice(&data[pos..pos + block_size]);
                    pos += block_size;
                }
                1 => {
                    // RLE block
                    if pos >= data.len() {
                        return Err("truncated rle block".to_string());
                    }
                    let b = data[pos];
                    pos += 1;
                    if out.len() + block_size > max_bytes {
                        return Err("zstd payload exceeds size limit".to_string());
                    }
                    out.resize(out.len() + block_size, b);
                }
                2 => {
                    return Err("compressed zstd blocks not supported without native zstd codec; send gzip or raw zstd".to_string());
                }
                _ => return Err("reserved zstd block type".to_string()),
            }
            if last_block {
                break;
            }
        }
        if content_checksum {
            if pos + 4 > data.len() {
                return Err("truncated content checksum".to_string());
            }
            pos += 4;
        }
    }
    Ok(out)
}

/// Helper that wraps bytes into a valid RFC 8878 Zstandard raw-block frame (useful for tests & streaming).
pub fn encode_zstd_raw_frame(input: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(input.len() + 16);
    out.extend_from_slice(&0xFD2F_B528u32.to_le_bytes());
    // FHD: single_segment=1 (0x20), fcs_flag=2 (4-byte size => 0x80) => 0xA0
    out.push(0xA0);
    out.extend_from_slice(&(input.len() as u32).to_le_bytes());
    let max_blk = 128 * 1024;
    if input.is_empty() {
        let bh: u32 = 1; // last_block=1, type=0 (raw), size=0
        out.push((bh & 0xFF) as u8);
        out.push(((bh >> 8) & 0xFF) as u8);
        out.push(((bh >> 16) & 0xFF) as u8);
        return out;
    }
    let chunks: Vec<&[u8]> = input.chunks(max_blk).collect();
    for (i, ch) in chunks.iter().enumerate() {
        let last = if i + 1 == chunks.len() { 1u32 } else { 0u32 };
        let bh = last | ((ch.len() as u32) << 3);
        out.push((bh & 0xFF) as u8);
        out.push(((bh >> 8) & 0xFF) as u8);
        out.push(((bh >> 16) & 0xFF) as u8);
        out.extend_from_slice(ch);
    }
    out
}

pub async fn handle_runs_root(
    State(srv): State<Arc<Server>>,
    method: Method,
    Query(q): Query<HashMap<String, String>>,
    body: Body,
) -> Response<Body> {
    match method {
        Method::POST => {
            let raw = match to_bytes(body, 16 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let item: LangSmithRunPayload = match serde_json::from_slice(&raw) {
                Ok(i) => i,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let mut rec = item.to_record();
            if let Err(e) = srv.store.upsert_run(&mut rec) {
                return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e}));
            }
            json_ser(StatusCode::ACCEPTED, &rec)
        }
        Method::GET => {
            let limit = q
                .get("limit")
                .and_then(|s| s.parse::<i32>().ok())
                .unwrap_or(0);
            let offset = q
                .get("offset")
                .and_then(|s| s.parse::<i32>().ok())
                .unwrap_or(0);
            let root_only = matches!(
                q.get("root_only").map(String::as_str),
                Some("true") | Some("1")
            );
            let filter = RunFilter {
                session_name: q.get("session_name").cloned().unwrap_or_default(),
                trace_id: q.get("trace_id").cloned().unwrap_or_default(),
                thread_id: q.get("thread_id").cloned().unwrap_or_default(),
                harness: q.get("harness").cloned().unwrap_or_default(),
                run_type: q.get("run_type").cloned().unwrap_or_default(),
                status: q.get("status").cloned().unwrap_or_default(),
                root_only,
                query: q.get("q").cloned().unwrap_or_default(),
                limit,
                offset,
            };
            match srv.store.list_runs(filter) {
                Ok(runs) => json_resp(StatusCode::OK, json!({"runs": runs})),
                Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
            }
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or POST required"}),
        ),
    }
}

pub async fn handle_run_by_id(
    State(srv): State<Arc<Server>>,
    method: Method,
    AxumPath(id): AxumPath<String>,
    body: Body,
) -> Response<Body> {
    if id.is_empty() {
        return json_resp(StatusCode::BAD_REQUEST, json!({"error": "missing run id"}));
    }
    match method {
        Method::GET => {
            let rec = match srv.store.get_run(&id) {
                Ok(Some(r)) => r,
                _ => return json_resp(StatusCode::NOT_FOUND, json!({"error": "run not found"})),
            };
            let children = srv
                .store
                .list_runs(RunFilter {
                    trace_id: rec.trace_id.clone(),
                    limit: 500,
                    ..Default::default()
                })
                .unwrap_or_default();
            let fb = srv.store.list_feedback(&id).unwrap_or_default();
            json_resp(
                StatusCode::OK,
                json!({"run": rec, "trace_runs": children, "feedback": fb}),
            )
        }
        Method::PATCH => {
            let raw = match to_bytes(body, 16 << 20).await {
                Ok(b) => b,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            let mut item: LangSmithRunPayload = match serde_json::from_slice(&raw) {
                Ok(i) => i,
                Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
            };
            item.id = id;
            let mut rec = item.to_record();
            if let Err(e) = srv.store.upsert_run(&mut rec) {
                return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e}));
            }
            json_ser(StatusCode::ACCEPTED, &rec)
        }
        _ => json_resp(
            StatusCode::METHOD_NOT_ALLOWED,
            json!({"error": "GET or PATCH required"}),
        ),
    }
}

pub async fn handle_runs_query(
    State(srv): State<Arc<Server>>,
    body: Body,
) -> Response<Body> {
    let raw = to_bytes(body, 4 << 20).await.unwrap_or_default();
    #[derive(Default, Deserialize)]
    struct QueryBody {
        #[serde(default)]
        trace: String,
        #[serde(default)]
        thread_id: String,
        #[serde(default)]
        query: String,
        #[serde(default)]
        is_root: bool,
        #[serde(default)]
        limit: i32,
    }
    let parsed: QueryBody = serde_json::from_slice(&raw).unwrap_or_default();
    match srv.store.list_runs(RunFilter {
        trace_id: parsed.trace,
        thread_id: parsed.thread_id,
        query: parsed.query,
        root_only: parsed.is_root,
        limit: parsed.limit,
        ..Default::default()
    }) {
        Ok(runs) => json_resp(StatusCode::OK, json!({"runs": runs})),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_sessions(State(srv): State<Arc<Server>>) -> Response<Body> {
    match srv.store.list_sessions() {
        Ok(list) => json_ser(StatusCode::OK, &list),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_datasets(
    State(srv): State<Arc<Server>>,
    method: Method,
    body: Body,
) -> Response<Body> {
    if method == Method::POST {
        let raw = match to_bytes(body, 4 << 20).await {
            Ok(b) => b,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        let mut d: DatasetRecord = match serde_json::from_slice(&raw) {
            Ok(d) => d,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        if d.name.is_empty() {
            return json_resp(StatusCode::BAD_REQUEST, json!({"error": "name required"}));
        }
        if let Err(e) = srv.store.create_dataset(&mut d) {
            return json_resp(StatusCode::CONFLICT, json!({"error": e}));
        }
        return json_ser(StatusCode::OK, &d);
    }
    match srv.store.list_datasets() {
        Ok(list) => json_ser(StatusCode::OK, &list),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_examples(
    State(srv): State<Arc<Server>>,
    method: Method,
    Query(q): Query<HashMap<String, String>>,
    body: Body,
) -> Response<Body> {
    if method == Method::POST {
        let raw = match to_bytes(body, 4 << 20).await {
            Ok(b) => b,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        let mut e: ExampleRecord = match serde_json::from_slice(&raw) {
            Ok(e) => e,
            Err(err) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": err.to_string()})),
        };
        if let Err(err) = srv.store.create_example(&mut e) {
            return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": err}));
        }
        return json_ser(StatusCode::OK, &e);
    }
    let ds_id = q
        .get("dataset")
        .or_else(|| q.get("dataset_id"))
        .cloned()
        .unwrap_or_default();
    match srv.store.list_examples(&ds_id) {
        Ok(list) => json_ser(StatusCode::OK, &list),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_feedback(
    State(srv): State<Arc<Server>>,
    method: Method,
    Query(q): Query<HashMap<String, String>>,
    body: Body,
) -> Response<Body> {
    if method == Method::POST {
        let raw = match to_bytes(body, 4 << 20).await {
            Ok(b) => b,
            Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
        };
        let mut fb: FeedbackRecord = match serde_json::from_slice(&raw) {
            Ok(fb) => fb,
            Err(err) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": err.to_string()})),
        };
        if let Err(err) = srv.store.create_feedback(&mut fb) {
            return json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": err}));
        }
        return json_ser(StatusCode::OK, &fb);
    }
    let run_id = q.get("run_id").cloned().unwrap_or_default();
    match srv.store.list_feedback(&run_id) {
        Ok(list) => json_ser(StatusCode::OK, &list),
        Err(e) => json_resp(StatusCode::INTERNAL_SERVER_ERROR, json!({"error": e})),
    }
}

pub async fn handle_otlp_traces(
    State(srv): State<Arc<Server>>,
    body: Body,
) -> Response<Body> {
    let raw = match to_bytes(body, 16 << 20).await {
        Ok(b) => b,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let parsed: Value = match serde_json::from_slice(&raw) {
        Ok(v) => v,
        Err(e) => return json_resp(StatusCode::BAD_REQUEST, json!({"error": e.to_string()})),
    };
    let mut ingested = 0usize;
    if let Some(rs_arr) = parsed.get("resourceSpans").and_then(|v| v.as_array()) {
        for rs in rs_arr {
            if let Some(ss_arr) = rs.get("scopeSpans").and_then(|v| v.as_array()) {
                for ss in ss_arr {
                    if let Some(spans) = ss.get("spans").and_then(|v| v.as_array()) {
                        for sp in spans {
                            let mut attrs = serde_json::Map::new();
                            if let Some(a_arr) = sp.get("attributes").and_then(|v| v.as_array()) {
                                for a in a_arr {
                                    if let Some(k) = a.get("key").and_then(|v| v.as_str()) {
                                        attrs.insert(
                                            k.to_string(),
                                            a.get("value").cloned().unwrap_or(Value::Null),
                                        );
                                    }
                                }
                            }
                            let id = sp
                                .get("spanId")
                                .and_then(|v| v.as_str())
                                .filter(|s| !s.is_empty())
                                .map(str::to_string)
                                .unwrap_or_else(|| Uuid::new_v4().to_string());
                            let tid = sp
                                .get("traceId")
                                .and_then(|v| v.as_str())
                                .filter(|s| !s.is_empty())
                                .map(str::to_string)
                                .unwrap_or_else(|| id.clone());
                            let parent = sp
                                .get("parentSpanId")
                                .and_then(|v| v.as_str())
                                .unwrap_or("")
                                .to_string();
                            let name = sp
                                .get("name")
                                .and_then(|v| v.as_str())
                                .unwrap_or("otel.span")
                                .to_string();
                            let now = now_iso();
                            let mut rec = RunRecord {
                                id,
                                trace_id: tid,
                                parent_run_id: parent,
                                session_name: "otel".to_string(),
                                name,
                                run_type: "chain".to_string(),
                                status: "success".to_string(),
                                harness: "otel".to_string(),
                                start_time: now.clone(),
                                end_time: now,
                                extra: Value::Object(attrs),
                                tags: vec!["otel".to_string()],
                                ..Default::default()
                            };
                            let _ = srv.store.upsert_run(&mut rec);
                            ingested += 1;
                        }
                    }
                }
            }
        }
    }
    json_resp(
        StatusCode::OK,
        json!({"partialSuccess": {}, "ingested": ingested}),
    )
}
