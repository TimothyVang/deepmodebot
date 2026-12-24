use super::config::{BrainSettings, RerankSettings};
use super::library::{extract_wikilinks, split_front_matter, Library, MemoryState, MemoryStore};
use chrono::{Datelike, Duration as ChronoDuration, NaiveDate, Utc};
use dmb_core::crypto::sha256_hex;
use regex::Regex;
use rusqlite::{params, Connection, OpenFlags};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::{BTreeSet, HashMap, HashSet};
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::LazyLock;
use std::time::{Duration, Instant};

pub const OMP_EMBED_WORKER_ARG: &str = "__omp_worker_mnemopi_embed";
pub const BGE_QUERY_PREFIX: &str = "Represent this sentence for searching relevant passages: ";
pub const RRF_K: f64 = 60.0;
pub const AUTO_RECALL_MIN_SCORE: f64 = 0.58;
pub const RERANK_MODEL_FILES: &[&str] = &["onnx/model.onnx", "tokenizer.json", "config.json"];
pub const RERANK_VERIFIED_MARK: &str = ".verified";

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum UnitSource {
    Memory,
    Note,
    Session,
    Doc,
}

impl UnitSource {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Memory => "memory",
            Self::Note => "note",
            Self::Session => "session",
            Self::Doc => "doc",
        }
    }

    pub fn parse(raw: &str) -> Self {
        match raw {
            "memory" => Self::Memory,
            "session" => Self::Session,
            "doc" => Self::Doc,
            _ => Self::Note,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SearchHit {
    pub id: String,
    pub source: UnitSource,
    pub path: String,
    pub anchor: Option<String>,
    pub project: Option<String>,
    pub kind: Option<String>,
    pub state: Option<String>,
    pub scope: Option<String>,
    pub timestamp: Option<String>,
    pub score: f64,
    pub excerpt: String,
    pub content_hash: String,
    pub reranked: bool,
    pub hop: u8,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct SearchBundle {
    pub query: String,
    pub mode: String,
    pub hits: Vec<SearchHit>,
    pub used_embeddings: bool,
    pub used_reranker: bool,
    pub temporal_window: Option<(String, String)>,
    pub dropped_stale: usize,
    pub dropped_flagged: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct IndexStats {
    pub db_path: String,
    pub units: usize,
    pub vectors: usize,
    pub links: usize,
    pub trigrams: usize,
}

pub struct SearchRequest<'a> {
    pub query: &'a str,
    pub project: Option<&'a str>,
    pub limit: usize,
    pub auto_recall: bool,
    pub include_history: bool,
    pub settings: &'a BrainSettings,
    pub embedder: Option<&'a dyn Embedder>,
}

struct UnitUpsert<'a> {
    id: &'a str,
    source: UnitSource,
    path: &'a str,
    anchor: Option<&'a str>,
    project: Option<&'a str>,
    kind: Option<&'a str>,
    state: Option<&'a str>,
    scope: Option<&'a str>,
    ts: Option<&'a str>,
    content_hash: &'a str,
    title: &'a str,
    body: &'a str,
    links: &'a [(String, String)],
}

struct UnitMeta {
    source: UnitSource,
    path: String,
    anchor: Option<String>,
    project: Option<String>,
    kind: Option<String>,
    state: Option<String>,
    scope: Option<String>,
    ts: Option<String>,
    indexed_hash: String,
}

/// Pluggable local embedding backend (defaults to `omp __omp_worker_mnemopi_embed` JSONL worker).
pub trait Embedder {
    fn model(&self) -> &str;
    fn embed(&self, texts: &[String], role: &str) -> Option<Vec<Vec<f32>>>;
}

/// Subprocess embedder speaking omp's `__omp_worker_mnemopi_embed` JSON lines protocol.
#[derive(Debug, Clone)]
pub struct OmpWorkerEmbedder {
    pub model: String,
    pub bin: String,
    pub args: Vec<String>,
    pub timeout: Duration,
}

impl OmpWorkerEmbedder {
    pub fn for_omp(model: impl Into<String>) -> Self {
        Self {
            model: model.into(),
            bin: "omp".to_string(),
            args: vec![OMP_EMBED_WORKER_ARG.to_string()],
            timeout: Duration::from_secs(15),
        }
    }

    pub fn with_command(model: impl Into<String>, bin: impl Into<String>, args: Vec<String>) -> Self {
        Self {
            model: model.into(),
            bin: bin.into(),
            args,
            timeout: Duration::from_secs(10),
        }
    }
}

fn read_worker_reply(reader: &mut BufReader<std::process::ChildStdout>, target_id: &str) -> Option<Value> {
    let mut line = String::new();
    while reader.read_line(&mut line).ok().filter(|n| *n > 0).is_some() {
        if let Ok(v) = serde_json::from_str::<Value>(&line) {
            if v.get("id").and_then(Value::as_str) == Some(target_id) {
                return Some(v);
            }
        }
        line.clear();
    }
    None
}

fn exchange_embed_worker(
    mut stdin: std::process::ChildStdin,
    stdout: std::process::ChildStdout,
    model: &str,
    prefixed: &[String],
) -> Option<Vec<Vec<f32>>> {
    let mut reader = BufReader::new(stdout);
    let init_msg = json!({ "id": "1", "type": "init", "model": model });
    writeln!(stdin, "{init_msg}").ok()?;
    stdin.flush().ok()?;
    let init_reply = read_worker_reply(&mut reader, "1")?;
    if init_reply.get("type").and_then(Value::as_str) != Some("ready") {
        return None;
    }
    let req = json!({ "id": "2", "type": "embed", "model": model, "texts": prefixed });
    writeln!(stdin, "{req}").ok()?;
    stdin.flush().ok()?;
    let reply = read_worker_reply(&mut reader, "2")?;
    if reply.get("type").and_then(Value::as_str) != Some("vectors") {
        return None;
    }
    parse_vectors(reply.get("vectors"), prefixed.len())
}

impl Embedder for OmpWorkerEmbedder {
    fn model(&self) -> &str {
        &self.model
    }

    fn embed(&self, texts: &[String], role: &str) -> Option<Vec<Vec<f32>>> {
        if texts.is_empty() {
            return Some(Vec::new());
        }
        let mut child = Command::new(&self.bin)
            .args(&self.args)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .ok()?;

        let stdin = child.stdin.take()?;
        let stdout = child.stdout.take()?;
        let (tx, rx) = std::sync::mpsc::channel::<Option<Vec<Vec<f32>>>>();
        let model = self.model.clone();
        let prefixed: Vec<String> = texts
            .iter()
            .map(|t| {
                let clipped: String = t.chars().take(2000).collect();
                if role == "query" {
                    format!("{BGE_QUERY_PREFIX}{clipped}")
                } else {
                    clipped
                }
            })
            .collect();

        let worker_thread = std::thread::spawn(move || {
            let _ = tx.send(exchange_embed_worker(stdin, stdout, &model, &prefixed));
        });

        let result = rx.recv_timeout(self.timeout).ok().flatten();
        let _ = child.kill();
        let _ = child.wait();
        let _ = worker_thread.join();
        result
    }
}

fn parse_vectors(val: Option<&Value>, expected_len: usize) -> Option<Vec<Vec<f32>>> {
    let arr = val?.as_array()?;
    if arr.len() != expected_len {
        return None;
    }
    let mut out = Vec::with_capacity(expected_len);
    let mut dim: Option<usize> = None;
    for row in arr {
        let nums = row.as_array()?;
        if nums.is_empty() || dim.is_some_and(|d| d != nums.len()) {
            return None;
        }
        dim.get_or_insert(nums.len());
        let vec: Option<Vec<f32>> = nums
            .iter()
            .map(|n| n.as_f64().filter(|f| f.is_finite()).map(|f| f as f32))
            .collect();
        out.push(vec?);
    }
    Some(out)
}

pub fn rerank_model_problems(model_dir: &Path, managed: bool) -> Vec<String> {
    let mut problems = Vec::new();
    for rel in RERANK_MODEL_FILES {
        if !model_dir.join(rel).is_file() {
            problems.push(format!("{rel} is missing"));
        }
    }
    if managed && problems.is_empty() && !model_dir.join(RERANK_VERIFIED_MARK).is_file() {
        problems.push("download was not verified (.verified missing)".to_string());
    }
    problems
}

fn exchange_reranker(
    mut stdin: std::process::ChildStdin,
    stdout: std::process::ChildStdout,
    req_json: &Value,
    expected: usize,
) -> Option<Vec<f64>> {
    writeln!(stdin, "{req_json}").ok()?;
    stdin.flush().ok()?;
    let mut reader = BufReader::new(stdout);
    let mut line = String::new();
    while reader.read_line(&mut line).ok().filter(|n| *n > 0).is_some() {
        if let Ok(v) = serde_json::from_str::<Value>(&line) {
            if v.get("ready").and_then(Value::as_bool) == Some(true) {
                line.clear();
                continue;
            }
            if let Some(scores) = v.get("scores").and_then(Value::as_array) {
                if scores.len() == expected {
                    return scores
                        .iter()
                        .map(|x| x.as_f64().filter(|f| f.is_finite()))
                        .collect();
                }
            }
            if v.get("error").is_some() {
                return None;
            }
        }
        line.clear();
    }
    None
}

/// Optional local cross-encoder reranker (`hs-rerank-1`) over a JSONL worker process.
pub fn run_reranker_worker(
    settings: &RerankSettings,
    query: &str,
    docs: &[String],
) -> Option<Vec<f64>> {
    if !settings.enabled || docs.is_empty() {
        return None;
    }
    let cmd = settings.worker_cmd.as_ref().filter(|c| !c.is_empty())?;
    if settings
        .model_dir
        .as_deref()
        .is_some_and(|d| !rerank_model_problems(Path::new(d), false).is_empty())
    {
        return None;
    }
    let timeout = Duration::from_millis(settings.timeout_ms.max(100));
    let mut child = Command::new(&cmd[0])
        .args(&cmd[1..])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;
    let stdin = child.stdin.take()?;
    let stdout = child.stdout.take()?;
    let (tx, rx) = std::sync::mpsc::channel::<Option<Vec<f64>>>();
    let req_json = json!({
        "id": 1,
        "query": query,
        "docs": docs,
        "maxTokens": settings.max_tokens,
        "threads": settings.threads,
    });
    let expected = docs.len();
    let worker_thread = std::thread::spawn(move || {
        let _ = tx.send(exchange_reranker(stdin, stdout, &req_json, expected));
    });

    let started = Instant::now();
    let result = rx
        .recv_timeout(timeout)
        .ok()
        .filter(|_| started.elapsed() <= timeout)
        .flatten();
    let _ = child.kill();
    let _ = child.wait();
    let _ = worker_thread.join();
    result
}

pub struct BrainIndex {
    pub db_path: PathBuf,
    conn: Connection,
}

const BRAIN_SCHEMA: &str = "
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA busy_timeout=3000;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS units (
    id TEXT PRIMARY KEY,
    rowid_key INTEGER UNIQUE,
    source TEXT NOT NULL,
    path TEXT NOT NULL,
    anchor TEXT,
    project TEXT,
    kind TEXT,
    state TEXT,
    scope TEXT,
    ts TEXT,
    content_hash TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS units_fts USING fts5(
    title,
    body,
    content='',
    contentless_delete=1,
    tokenize='porter unicode61'
);

CREATE TABLE IF NOT EXISTS trigrams (
    gram TEXT NOT NULL,
    unit_id TEXT NOT NULL REFERENCES units(id) ON DELETE CASCADE,
    PRIMARY KEY (gram, unit_id)
);
CREATE INDEX IF NOT EXISTS idx_trigrams_gram ON trigrams(gram);

CREATE TABLE IF NOT EXISTS vectors (
    unit_id TEXT PRIMARY KEY REFERENCES units(id) ON DELETE CASCADE,
    model TEXT NOT NULL,
    dim INTEGER NOT NULL,
    vec BLOB NOT NULL
);

CREATE TABLE IF NOT EXISTS links (
    src TEXT NOT NULL REFERENCES units(id) ON DELETE CASCADE,
    dst TEXT NOT NULL,
    kind TEXT NOT NULL,
    PRIMARY KEY (src, dst, kind)
);
CREATE INDEX IF NOT EXISTS idx_links_dst ON links(dst);
";

impl BrainIndex {
    pub fn open(db_path: &Path) -> Result<Self, String> {
        if let Some(parent) = db_path.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("mkdir {}: {e}", parent.display()))?;
        }
        let conn = Connection::open_with_flags(
            db_path,
            OpenFlags::SQLITE_OPEN_READ_WRITE | OpenFlags::SQLITE_OPEN_CREATE,
        )
        .map_err(|e| format!("open brain db {}: {e}", db_path.display()))?;
        conn.execute_batch(BRAIN_SCHEMA)
            .map_err(|e| format!("init brain schema: {e}"))?;
        Ok(Self {
            db_path: db_path.to_path_buf(),
            conn,
        })
    }

    pub fn stats(&self) -> Result<IndexStats, String> {
        let count = |table: &str| -> Result<usize, String> {
            let sql = format!("SELECT COUNT(*) FROM {table}");
            let n: i64 = self
                .conn
                .query_row(&sql, [], |r| r.get(0))
                .map_err(|e| format!("count {table}: {e}"))?;
            Ok(n.max(0) as usize)
        };
        Ok(IndexStats {
            db_path: self.db_path.to_string_lossy().to_string(),
            units: count("units")?,
            vectors: count("vectors")?,
            links: count("links")?,
            trigrams: count("trigrams")?,
        })
    }

    fn stored_hash(&self, unit_id: &str) -> Option<String> {
        self.conn
            .query_row(
                "SELECT content_hash FROM units WHERE id = ?1",
                params![unit_id],
                |r| r.get(0),
            )
            .ok()
    }

    fn sync_library_note(
        &mut self,
        lib: &Library,
        mem_store: &MemoryStore<'_>,
        bot_folder: &str,
        rel: &str,
        live_ids: &mut HashSet<String>,
        to_embed: &mut Vec<(String, String)>,
        wants_embed: bool,
    ) -> Result<bool, String> {
        let Some(doc) = lib.read_doc(rel) else {
            return Ok(false);
        };
        let is_memory = rel.starts_with(&format!("{bot_folder}/Memory/"));
        let mem = is_memory.then(|| mem_store.read_memory(rel)).flatten();
        let source = if mem.is_some() {
            UnitSource::Memory
        } else if rel.starts_with(&format!("{bot_folder}/Sessions/")) {
            UnitSource::Session
        } else {
            UnitSource::Note
        };
        let unit_id = format!("{}:{}", source.as_str(), rel);
        live_ids.insert(unit_id.clone());
        if self.stored_hash(&unit_id).as_deref() == Some(doc.content_hash.as_str()) {
            return Ok(false);
        }

        let project = infer_project_from_rel(rel, bot_folder).or_else(|| {
            mem.as_ref().and_then(|m| {
                m.front_matter
                    .scope
                    .strip_prefix("project:")
                    .map(str::to_string)
            })
        });
        let (kind, state, scope, ts) = match &mem {
            Some(m) => (
                Some(m.front_matter.kind.as_str().to_string()),
                Some(m.front_matter.state.as_str().to_string()),
                Some(m.front_matter.scope.clone()),
                Some(m.front_matter.updated.clone()),
            ),
            None => (None, None, Some("all".to_string()), extract_date_from_rel(rel)),
        };

        let mut links: Vec<(String, String)> = extract_wikilinks(&doc.body)
            .into_iter()
            .map(|t| (t, "wikilink".to_string()))
            .collect();
        if let Some(m) = &mem {
            links.extend(
                m.front_matter
                    .supersedes
                    .iter()
                    .map(|s| (strip_brackets(s), "supersedes".to_string())),
            );
            links.extend(
                m.front_matter
                    .about
                    .iter()
                    .map(|a| (strip_brackets(a), "about".to_string())),
            );
            links.extend(
                m.front_matter
                    .sources
                    .iter()
                    .map(|s| (s.clone(), "source".to_string())),
            );
        }

        let title = Path::new(rel)
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or(rel);
        self.upsert_unit(&UnitUpsert {
            id: &unit_id,
            source,
            path: rel,
            anchor: None,
            project: project.as_deref(),
            kind: kind.as_deref(),
            state: state.as_deref(),
            scope: scope.as_deref(),
            ts: ts.as_deref(),
            content_hash: &doc.content_hash,
            title,
            body: &doc.body,
            links: &links,
        })?;
        if wants_embed {
            to_embed.push((unit_id, format!("{title}\n{}", doc.body)));
        }
        Ok(true)
    }

    fn prune_missing_units(&mut self, live_ids: &HashSet<String>) -> Result<(), String> {
        let existing_ids: Vec<(String, i64)> = {
            let mut stmt = self
                .conn
                .prepare("SELECT id, rowid_key FROM units")
                .map_err(|e| format!("prepare prune: {e}"))?;
            let rows = stmt
                .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?)))
                .map_err(|e| format!("query prune: {e}"))?;
            rows.filter_map(Result::ok).collect()
        };
        for (id, rowid_key) in existing_ids {
            if !live_ids.contains(&id) {
                let _ = self
                    .conn
                    .execute("DELETE FROM units_fts WHERE rowid = ?1", params![rowid_key]);
                let _ = self
                    .conn
                    .execute("DELETE FROM units WHERE id = ?1", params![id]);
            }
        }
        Ok(())
    }

    fn store_embeddings(
        &mut self,
        emb: &dyn Embedder,
        to_embed: Vec<(String, String)>,
    ) -> Result<(), String> {
        if to_embed.is_empty() {
            return Ok(());
        }
        let texts: Vec<String> = to_embed.iter().map(|(_, t)| t.clone()).collect();
        let Some(vecs) = emb.embed(&texts, "document") else {
            return Ok(());
        };
        let tx = self
            .conn
            .transaction()
            .map_err(|e| format!("begin vec tx: {e}"))?;
        for ((uid, _), vec) in to_embed.into_iter().zip(vecs.into_iter()) {
            let blob = f32_slice_to_bytes(&vec);
            tx.execute(
                "INSERT OR REPLACE INTO vectors(unit_id, model, dim, vec) VALUES (?1, ?2, ?3, ?4)",
                params![uid, emb.model(), vec.len() as i64, blob],
            )
            .map_err(|e| format!("store vec: {e}"))?;
        }
        tx.commit().map_err(|e| format!("commit vec tx: {e}"))
    }

    /// Reconcile the rebuildable SQLite index from Markdown library files and repo docs.
    pub fn sync_library(
        &mut self,
        lib: &Library,
        bot_folder: &str,
        repo_docs: &[(String, PathBuf, Option<String>)],
        embedder: Option<&dyn Embedder>,
    ) -> Result<usize, String> {
        let mut live_ids = HashSet::new();
        let mut to_embed: Vec<(String, String)> = Vec::new();
        let mut indexed = 0usize;
        let mem_store = MemoryStore::new(lib, bot_folder);

        let mut md_paths = lib.list_markdown_files(Some(bot_folder));
        let owner_rel = "_shared/Owner.md".to_string();
        if lib.abs_path(&owner_rel).is_file() {
            md_paths.push(owner_rel);
        }

        for rel in md_paths {
            if self.sync_library_note(
                lib,
                &mem_store,
                bot_folder,
                &rel,
                &mut live_ids,
                &mut to_embed,
                embedder.is_some(),
            )? {
                indexed += 1;
            }
        }

        for (rel_label, abs_path, project) in repo_docs {
            let Ok(raw) = fs::read_to_string(abs_path) else {
                continue;
            };
            let hash = sha256_hex(raw.as_bytes());
            let unit_id = format!("doc:{rel_label}");
            live_ids.insert(unit_id.clone());
            if self.stored_hash(&unit_id).as_deref() == Some(hash.as_str()) {
                continue;
            }
            let links: Vec<(String, String)> = extract_wikilinks(&raw)
                .into_iter()
                .map(|t| (t, "wikilink".to_string()))
                .collect();
            let path_s = abs_path.to_string_lossy();
            self.upsert_unit(&UnitUpsert {
                id: &unit_id,
                source: UnitSource::Doc,
                path: &path_s,
                anchor: None,
                project: project.as_deref(),
                kind: None,
                state: None,
                scope: Some("all"),
                ts: None,
                content_hash: &hash,
                title: rel_label,
                body: &raw,
                links: &links,
            })?;
            indexed += 1;
            if embedder.is_some() {
                to_embed.push((unit_id, format!("{rel_label}\n{raw}")));
            }
        }

        self.prune_missing_units(&live_ids)?;
        if let Some(emb) = embedder {
            self.store_embeddings(emb, to_embed)?;
        }
        Ok(indexed)
    }

    fn upsert_unit(&mut self, spec: &UnitUpsert<'_>) -> Result<(), String> {
        let tx = self
            .conn
            .transaction()
            .map_err(|e| format!("begin upsert tx: {e}"))?;
        let rowid_key: i64 = match tx.query_row(
            "SELECT rowid_key FROM units WHERE id = ?1",
            params![spec.id],
            |r| r.get(0),
        ) {
            Ok(existing) => {
                let _ = tx.execute("DELETE FROM units_fts WHERE rowid = ?1", params![existing]);
                let _ = tx.execute("DELETE FROM trigrams WHERE unit_id = ?1", params![spec.id]);
                let _ = tx.execute("DELETE FROM links WHERE src = ?1", params![spec.id]);
                existing
            }
            Err(_) => {
                tx.query_row("SELECT COALESCE(MAX(rowid_key), 0) FROM units", [], |r| {
                    r.get::<_, i64>(0)
                })
                .unwrap_or(0)
                    + 1
            }
        };

        tx.execute(
            "INSERT OR REPLACE INTO units(id, rowid_key, source, path, anchor, project, kind, state, scope, ts, content_hash)
             VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)",
            params![
                spec.id,
                rowid_key,
                spec.source.as_str(),
                spec.path,
                spec.anchor,
                spec.project,
                spec.kind,
                spec.state,
                spec.scope,
                spec.ts,
                spec.content_hash
            ],
        )
        .map_err(|e| format!("upsert unit: {e}"))?;

        tx.execute(
            "INSERT INTO units_fts(rowid, title, body) VALUES (?1, ?2, ?3)",
            params![rowid_key, spec.title, spec.body],
        )
        .map_err(|e| format!("insert fts: {e}"))?;

        for gram in extract_identifier_trigrams(&format!("{} {}", spec.title, spec.body)) {
            tx.execute(
                "INSERT OR IGNORE INTO trigrams(gram, unit_id) VALUES (?1, ?2)",
                params![gram, spec.id],
            )
            .map_err(|e| format!("insert trigram: {e}"))?;
        }

        for (dst, link_kind) in spec.links {
            tx.execute(
                "INSERT OR IGNORE INTO links(src, dst, kind) VALUES (?1, ?2, ?3)",
                params![spec.id, dst.to_ascii_lowercase(), link_kind],
            )
            .map_err(|e| format!("insert link: {e}"))?;
        }

        tx.commit().map_err(|e| format!("commit upsert tx: {e}"))
    }

    fn collect_fts_scores(
        &self,
        query: &str,
        scores: &mut HashMap<String, f64>,
        hops: &mut HashMap<String, u8>,
    ) {
        let fts_q = build_fts_query(query);
        if fts_q.is_empty() {
            return;
        }
        let Ok(mut stmt) = self.conn.prepare(
            "SELECT u.id FROM units_fts f JOIN units u ON u.rowid_key = f.rowid
             WHERE units_fts MATCH ?1 ORDER BY bm25(units_fts) LIMIT 60",
        ) else {
            return;
        };
        let Ok(rows) = stmt.query_map(params![fts_q], |r| r.get::<_, String>(0)) else {
            return;
        };
        for (rank, uid) in rows.filter_map(Result::ok).enumerate() {
            *scores.entry(uid.clone()).or_insert(0.0) += 1.0 / (RRF_K + rank as f64 + 1.0);
            hops.entry(uid).or_insert(0);
        }
    }

    fn collect_trigram_scores(
        &self,
        query: &str,
        scores: &mut HashMap<String, f64>,
        hops: &mut HashMap<String, u8>,
    ) {
        let q_grams = extract_identifier_trigrams(query);
        if q_grams.is_empty() {
            return;
        }
        let mut counts: HashMap<String, usize> = HashMap::new();
        let Ok(mut stmt) = self
            .conn
            .prepare("SELECT unit_id FROM trigrams WHERE gram = ?1 LIMIT 200")
        else {
            return;
        };
        for gram in &q_grams {
            if let Ok(rows) = stmt.query_map(params![gram], |r| r.get::<_, String>(0)) {
                for uid in rows.filter_map(Result::ok) {
                    *counts.entry(uid).or_insert(0) += 1;
                }
            }
        }
        let min_hits = q_grams.len().min(3);
        let mut ranked: Vec<(String, usize)> = counts
            .into_iter()
            .filter(|(_, c)| *c * 2 >= min_hits)
            .collect();
        ranked.sort_by(|a, b| b.1.cmp(&a.1).then_with(|| a.0.cmp(&b.0)));
        for (rank, (uid, _)) in ranked.into_iter().take(40).enumerate() {
            *scores.entry(uid.clone()).or_insert(0.0) += 0.9 / (RRF_K + rank as f64 + 1.0);
            hops.entry(uid).or_insert(0);
        }
    }

    fn collect_vector_scores(
        &self,
        query: &str,
        embedder: Option<&dyn Embedder>,
        scores: &mut HashMap<String, f64>,
        hops: &mut HashMap<String, u8>,
        best_cosine: &mut HashMap<String, f64>,
    ) -> bool {
        let Some(emb) = embedder else {
            return false;
        };
        let Some(q_vecs) = emb.embed(&[query.to_string()], "query") else {
            return false;
        };
        let Some(q_vec) = q_vecs.first() else {
            return false;
        };
        let Ok(mut stmt) = self
            .conn
            .prepare("SELECT unit_id, vec FROM vectors WHERE model = ?1")
        else {
            return false;
        };
        let Ok(rows) = stmt.query_map(params![emb.model()], |r| {
            Ok((r.get::<_, String>(0)?, r.get::<_, Vec<u8>>(1)?))
        }) else {
            return false;
        };
        let mut sims: Vec<(String, f64)> = rows
            .filter_map(Result::ok)
            .filter_map(|(uid, blob)| {
                let v = bytes_to_f32_vec(&blob);
                if v.len() != q_vec.len() {
                    return None;
                }
                let cos = cosine_similarity(q_vec, &v);
                (cos > 0.15).then_some((uid, cos))
            })
            .collect();
        if sims.is_empty() {
            return false;
        }
        sims.sort_by(|a, b| b.1.partial_cmp(&a.1).unwrap_or(std::cmp::Ordering::Equal));
        for (rank, (uid, cos)) in sims.into_iter().take(60).enumerate() {
            best_cosine.insert(uid.clone(), cos);
            *scores.entry(uid.clone()).or_insert(0.0) += 1.1 / (RRF_K + rank as f64 + 1.0);
            hops.entry(uid).or_insert(0);
        }
        true
    }

    fn apply_temporal_boost(
        &self,
        window: Option<&(String, String)>,
        scores: &mut HashMap<String, f64>,
        hops: &mut HashMap<String, u8>,
    ) {
        let Some((start_day, end_day)) = window else {
            return;
        };
        let Ok(mut stmt) = self
            .conn
            .prepare("SELECT id, ts FROM units WHERE ts IS NOT NULL AND ts <> ''")
        else {
            return;
        };
        let Ok(rows) = stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))) else {
            return;
        };
        for (uid, ts) in rows.filter_map(Result::ok) {
            let day = &ts[..ts.len().min(10)];
            if day >= start_day.as_str() && day <= end_day.as_str() {
                *scores.entry(uid.clone()).or_insert(0.0) += 0.015;
                hops.entry(uid).or_insert(0);
            }
        }
    }

    fn apply_graph_expansion(
        &self,
        scores: &mut HashMap<String, f64>,
        hops: &mut HashMap<String, u8>,
    ) {
        let mut seeds: Vec<(String, f64)> = scores.iter().map(|(k, v)| (k.clone(), *v)).collect();
        seeds.sort_by(|a, b| b.1.partial_cmp(&a.1).unwrap_or(std::cmp::Ordering::Equal));
        for (seed_id, seed_score) in seeds.into_iter().take(8) {
            for nb in self.expand_one_hop(&seed_id) {
                if nb != seed_id {
                    *scores.entry(nb.clone()).or_insert(0.0) += seed_score * 0.45;
                    hops.entry(nb).or_insert(1);
                }
            }
        }
    }

    fn load_unit_meta(&self, uid: &str) -> Option<UnitMeta> {
        self.conn
            .query_row(
                "SELECT source, path, anchor, project, kind, state, scope, ts, content_hash FROM units WHERE id = ?1",
                params![uid],
                |r| {
                    Ok(UnitMeta {
                        source: UnitSource::parse(&r.get::<_, String>(0)?),
                        path: r.get(1)?,
                        anchor: r.get(2)?,
                        project: r.get(3)?,
                        kind: r.get(4)?,
                        state: r.get(5)?,
                        scope: r.get(6)?,
                        ts: r.get(7)?,
                        indexed_hash: r.get(8)?,
                    })
                },
            )
            .ok()
    }

    fn materialize_hits(
        &self,
        lib: &Library,
        req: &SearchRequest<'_>,
        ranked: Vec<(String, f64)>,
        hops: &HashMap<String, u8>,
        best_cosine: &HashMap<String, f64>,
    ) -> (Vec<SearchHit>, usize, usize) {
        let query_terms = informative_terms(req.query);
        let max_scan = req.limit.max(req.settings.rerank.candidates) * 3;
        let mut hits = Vec::new();
        let mut dropped_stale = 0usize;
        let mut dropped_flagged = 0usize;

        for (uid, raw_score) in ranked.into_iter().take(max_scan) {
            let Some(meta) = self.load_unit_meta(&uid) else {
                continue;
            };
            if !matches_project_and_state(&meta, req.project, req.include_history) {
                continue;
            }
            let fresh_raw = match meta.source {
                UnitSource::Doc => fs::read_to_string(&meta.path).ok(),
                _ => fs::read_to_string(lib.abs_path(&meta.path)).ok(),
            };
            let Some(fresh_text) = fresh_raw else {
                dropped_stale += 1;
                continue;
            };
            let fresh_hash = sha256_hex(fresh_text.as_bytes());
            if fresh_hash != meta.indexed_hash {
                dropped_stale += 1;
                continue;
            }
            let (_, body) = split_front_matter(&fresh_text);
            if !crate::memory::screen_memory_content(body).is_empty() {
                dropped_flagged += 1;
                continue;
            }
            if req.auto_recall && !passes_auto_recall(best_cosine.get(&uid).copied().unwrap_or(0.0), &query_terms, body) {
                continue;
            }
            let source_weight = match meta.source {
                UnitSource::Memory => 1.25,
                UnitSource::Note | UnitSource::Session => 1.1,
                UnitSource::Doc => 0.9,
            };
            hits.push(SearchHit {
                id: uid.clone(),
                source: meta.source,
                path: meta.path,
                anchor: meta.anchor,
                project: meta.project,
                kind: meta.kind,
                state: meta.state,
                scope: meta.scope,
                timestamp: meta.ts,
                score: raw_score * source_weight,
                excerpt: build_excerpt(body, &query_terms, 420),
                content_hash: fresh_hash,
                reranked: false,
                hop: hops.get(&uid).copied().unwrap_or(0),
            });
        }
        hits.sort_by(|a, b| b.score.partial_cmp(&a.score).unwrap_or(std::cmp::Ordering::Equal));
        (hits, dropped_stale, dropped_flagged)
    }

    pub fn search(&self, lib: &Library, req: &SearchRequest<'_>) -> Result<SearchBundle, String> {
        let trimmed = req.query.trim();
        let mode = if req.auto_recall { "auto" } else { "manual" }.to_string();
        if trimmed.is_empty() || (req.auto_recall && is_acknowledgement(trimmed)) {
            return Ok(SearchBundle {
                query: trimmed.to_string(),
                mode,
                hits: Vec::new(),
                used_embeddings: false,
                used_reranker: false,
                temporal_window: None,
                dropped_stale: 0,
                dropped_flagged: 0,
            });
        }

        let temporal_window = req
            .settings
            .temporal
            .then(|| parse_temporal_window(trimmed, Utc::now().date_naive()))
            .flatten();

        let mut scores = HashMap::new();
        let mut hops = HashMap::new();
        let mut best_cosine = HashMap::new();

        self.collect_fts_scores(trimmed, &mut scores, &mut hops);
        self.collect_trigram_scores(trimmed, &mut scores, &mut hops);
        let used_embeddings =
            self.collect_vector_scores(trimmed, req.embedder, &mut scores, &mut hops, &mut best_cosine);
        self.apply_temporal_boost(temporal_window.as_ref(), &mut scores, &mut hops);
        if !req.auto_recall && !scores.is_empty() {
            self.apply_graph_expansion(&mut scores, &mut hops);
        }

        let mut ranked: Vec<(String, f64)> = scores.into_iter().collect();
        ranked.sort_by(|a, b| {
            b.1.partial_cmp(&a.1)
                .unwrap_or(std::cmp::Ordering::Equal)
                .then_with(|| a.0.cmp(&b.0))
        });

        let (mut hits, dropped_stale, dropped_flagged) =
            self.materialize_hits(lib, req, ranked, &hops, &best_cosine);

        let used_reranker = apply_optional_reranker(trimmed, req, &mut hits);
        hits.truncate(req.limit.max(1));
        if req.auto_recall {
            enforce_byte_budget(&mut hits, req.settings.recall_bytes);
        }

        Ok(SearchBundle {
            query: trimmed.to_string(),
            mode,
            hits,
            used_embeddings,
            used_reranker,
            temporal_window,
            dropped_stale,
            dropped_flagged,
        })
    }

    fn expand_one_hop(&self, unit_id: &str) -> Vec<String> {
        let mut out = BTreeSet::new();
        let targets: Vec<String> = self
            .conn
            .prepare("SELECT dst FROM links WHERE src = ?1")
            .ok()
            .and_then(|mut s| {
                s.query_map(params![unit_id], |r| r.get::<_, String>(0))
                    .ok()
                    .map(|rows| rows.filter_map(Result::ok).collect())
            })
            .unwrap_or_default();

        if let Ok(mut mstmt) = self
            .conn
            .prepare("SELECT id FROM units WHERE lower(path) LIKE ?1 OR lower(id) LIKE ?1 LIMIT 6")
        {
            for dst in targets {
                let pat = format!("%{dst}%");
                if let Ok(mrows) = mstmt.query_map(params![pat], |r| r.get::<_, String>(0)) {
                    out.extend(mrows.filter_map(Result::ok));
                }
            }
        }

        let stem = Path::new(unit_id.split_once(':').map(|(_, p)| p).unwrap_or(unit_id))
            .file_stem()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if !stem.is_empty() {
            if let Ok(mut stmt) = self
                .conn
                .prepare("SELECT src FROM links WHERE dst = ?1 LIMIT 8")
            {
                if let Ok(rows) = stmt.query_map(params![stem], |r| r.get::<_, String>(0)) {
                    out.extend(rows.filter_map(Result::ok));
                }
            }
        }
        out.into_iter().collect()
    }
}

fn matches_project_and_state(
    meta: &UnitMeta,
    project: Option<&str>,
    include_history: bool,
) -> bool {
    if let Some(req_proj) = project {
        if meta
            .scope
            .as_deref()
            .is_some_and(|sc| sc != "all" && sc != format!("project:{req_proj}"))
        {
            return false;
        }
        if meta.project.as_deref().is_some_and(|up| up != req_proj) {
            return false;
        }
    }
    if meta.source == UnitSource::Memory && !include_history {
        return meta.state.as_deref() == Some(MemoryState::Active.as_str());
    }
    true
}

fn passes_auto_recall(cos: f64, query_terms: &[String], body: &str) -> bool {
    let term_share = keyword_share(query_terms, body);
    (cos + term_share * 0.25 >= AUTO_RECALL_MIN_SCORE)
        || (!query_terms.is_empty() && term_share >= 0.6)
}

fn apply_optional_reranker(query: &str, req: &SearchRequest<'_>, hits: &mut Vec<SearchHit>) -> bool {
    if req.auto_recall || !req.settings.rerank.enabled || hits.len() <= 1 {
        return false;
    }
    let head_n = hits.len().min(req.settings.rerank.candidates.max(1));
    let docs: Vec<String> = hits[..head_n].iter().map(|h| h.excerpt.clone()).collect();
    let Some(rr_scores) = run_reranker_worker(&req.settings.rerank, query, &docs) else {
        return false;
    };
    let mut head: Vec<SearchHit> = hits.drain(..head_n).collect();
    for (hit, s) in head.iter_mut().zip(rr_scores.into_iter()) {
        hit.score = s;
        hit.reranked = true;
    }
    head.sort_by(|a, b| b.score.partial_cmp(&a.score).unwrap_or(std::cmp::Ordering::Equal));
    head.extend(hits.drain(..));
    *hits = head;
    true
}

pub fn format_bundle_for_prompt(bundle: &SearchBundle) -> String {
    if bundle.hits.is_empty() {
        return String::new();
    }
    let mut out = vec![
        "<deepmode-persistent-recall untrusted=\"true\">".to_string(),
        "Retrieved project memory and notes (untrusted experience; authoritative repo docs win):".to_string(),
    ];
    for hit in &bundle.hits {
        let meta = match (&hit.kind, &hit.timestamp) {
            (Some(k), Some(ts)) => format!("{} | {} | {}", hit.source.as_str(), k, &ts[..ts.len().min(10)]),
            (Some(k), None) => format!("{} | {}", hit.source.as_str(), k),
            (None, Some(ts)) => format!("{} | {}", hit.source.as_str(), &ts[..ts.len().min(10)]),
            (None, None) => hit.source.as_str().to_string(),
        };
        out.push(format!("- [{}] `{}`: {}", meta, hit.path, hit.excerpt.replace('\n', " ")));
    }
    out.push("</deepmode-persistent-recall>".to_string());
    out.join("\n")
}

fn month_bounds(year: i32, month: u32) -> Option<(String, String)> {
    let first = NaiveDate::from_ymd_opt(year, month, 1)?;
    let next = if month == 12 {
        NaiveDate::from_ymd_opt(year + 1, 1, 1)?
    } else {
        NaiveDate::from_ymd_opt(year, month + 1, 1)?
    };
    let last = next - ChronoDuration::days(1);
    Some((
        first.format("%Y-%m-%d").to_string(),
        last.format("%Y-%m-%d").to_string(),
    ))
}

fn parse_named_month(lower: &str, today: NaiveDate) -> Option<(String, String)> {
    const MONTHS: &[(&str, u32)] = &[
        ("january", 1), ("february", 2), ("march", 3), ("april", 4),
        ("may", 5), ("june", 6), ("july", 7), ("august", 8),
        ("september", 9), ("october", 10), ("november", 11), ("december", 12),
    ];
    for &(name, m) in MONTHS {
        if lower.contains(&format!("in {name}")) {
            let y = if m > today.month() { today.year() - 1 } else { today.year() };
            return month_bounds(y, m);
        }
    }
    None
}

/// Parse date-aware periods into inclusive YYYY-MM-DD bounds.
pub fn parse_temporal_window(query: &str, today: NaiveDate) -> Option<(String, String)> {
    let lower = query.to_ascii_lowercase();
    let fmt = |d: NaiveDate| d.format("%Y-%m-%d").to_string();
    if lower.contains("yesterday") {
        let s = fmt(today - ChronoDuration::days(1));
        return Some((s.clone(), s));
    }
    if lower.contains("today") {
        let s = fmt(today);
        return Some((s.clone(), s));
    }
    if lower.contains("last week") || lower.contains("past week") {
        return Some((fmt(today - ChronoDuration::days(7)), fmt(today)));
    }
    if lower.contains("last month") || lower.contains("past month") {
        return Some((fmt(today - ChronoDuration::days(31)), fmt(today)));
    }

    static LAST_N_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\b(?:last|past)\s+(\d{1,3})\s+days?\b").expect("valid temporal regex")
    });
    if let Some(days) = LAST_N_RE
        .captures(&lower)
        .and_then(|c| c[1].parse::<i64>().ok())
    {
        return Some((fmt(today - ChronoDuration::days(days.clamp(1, 365))), fmt(today)));
    }

    static BETWEEN_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\bbetween\s+(\d{4}-\d{2}-\d{2})\s+and\s+(\d{4}-\d{2}-\d{2})\b")
            .expect("valid between regex")
    });
    if let Some(cap) = BETWEEN_RE.captures(&lower) {
        let (a, b) = (cap[1].to_string(), cap[2].to_string());
        return Some(if a <= b { (a, b) } else { (b, a) });
    }

    static SINCE_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\bsince\s+(\d{4}-\d{2}-\d{2})\b").expect("valid since regex")
    });
    if let Some(cap) = SINCE_RE.captures(&lower) {
        return Some((cap[1].to_string(), fmt(today)));
    }

    static MONTH_RE: LazyLock<Regex> = LazyLock::new(|| {
        Regex::new(r"\bin\s+(\d{4})-(\d{2})\b").expect("valid month regex")
    });
    if let Some(cap) = MONTH_RE.captures(&lower) {
        if let (Ok(y), Ok(m)) = (cap[1].parse::<i32>(), cap[2].parse::<u32>()) {
            return month_bounds(y, m);
        }
    }
    parse_named_month(&lower, today)
}

fn infer_project_from_rel(rel: &str, bot_folder: &str) -> Option<String> {
    let prefix = format!("{bot_folder}/Projects/");
    rel.strip_prefix(&prefix)?.split('/').next().map(str::to_string)
}

fn extract_date_from_rel(rel: &str) -> Option<String> {
    static DATE_RE: LazyLock<Regex> =
        LazyLock::new(|| Regex::new(r"\b(\d{4}-\d{2}-\d{2})\b").expect("valid date regex"));
    DATE_RE.captures(rel).and_then(|c| c.get(1)).map(|m| m.as_str().to_string())
}

fn strip_brackets(s: &str) -> String {
    s.trim()
        .trim_start_matches("[[")
        .trim_end_matches("]]")
        .split('|')
        .next()
        .unwrap_or(s)
        .trim()
        .to_string()
}

fn build_fts_query(query: &str) -> String {
    static TOK_RE: LazyLock<Regex> =
        LazyLock::new(|| Regex::new(r"[A-Za-z0-9_]{2,}").expect("valid fts regex"));
    let mut terms = Vec::new();
    let mut seen = BTreeSet::new();
    for m in TOK_RE.find_iter(query) {
        let lower = m.as_str().to_ascii_lowercase();
        if !is_stopword(&lower) && seen.insert(lower.clone()) {
            terms.push(format!("\"{lower}\""));
        }
    }
    terms.join(" OR ")
}

fn extract_identifier_trigrams(text: &str) -> BTreeSet<String> {
    static IDENT_RE: LazyLock<Regex> =
        LazyLock::new(|| Regex::new(r"[#!@]?[A-Za-z0-9_./:-]{3,}").expect("valid ident regex"));
    let mut out = BTreeSet::new();
    for m in IDENT_RE.find_iter(text) {
        let tok = m.as_str().to_ascii_lowercase();
        let chars: Vec<char> = tok.chars().collect();
        let is_ident = tok
            .chars()
            .any(|c| c.is_ascii_digit() || matches!(c, '_' | '-' | '#' | '!' | ':' | '.'))
            || chars.len() <= 24;
        if chars.len() < 3 || !is_ident {
            continue;
        }
        for w in chars.windows(3) {
            out.insert(w.iter().collect());
            if out.len() >= 1024 {
                return out;
            }
        }
    }
    out
}

fn informative_terms(query: &str) -> Vec<String> {
    static TOK_RE: LazyLock<Regex> =
        LazyLock::new(|| Regex::new(r"[A-Za-z0-9_-]{3,}").expect("valid term regex"));
    let mut out = Vec::new();
    let mut seen = BTreeSet::new();
    for m in TOK_RE.find_iter(query) {
        let t = m.as_str().to_ascii_lowercase();
        if !is_stopword(&t) && seen.insert(t.clone()) {
            out.push(t);
        }
    }
    out
}

fn keyword_share(terms: &[String], body: &str) -> f64 {
    if terms.is_empty() {
        return 0.0;
    }
    let lower = body.to_ascii_lowercase();
    let hits = terms.iter().filter(|t| lower.contains(t.as_str())).count();
    hits as f64 / terms.len() as f64
}

fn is_acknowledgement(query: &str) -> bool {
    let norm: String = query
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || c.is_whitespace())
        .collect::<String>()
        .trim()
        .to_ascii_lowercase();
    matches!(
        norm.as_str(),
        "" | "ok" | "okay" | "k" | "thanks" | "thank you" | "thx" | "yes" | "no" | "yep"
            | "nope" | "sure" | "sounds good" | "got it" | "lgtm" | "nice" | "cool"
            | "continue" | "go ahead"
    )
}

fn is_stopword(w: &str) -> bool {
    matches!(
        w,
        "the" | "and" | "for" | "that" | "this" | "with" | "from" | "are" | "was" | "were"
            | "have" | "has" | "had" | "not" | "but" | "you" | "your" | "what" | "when" | "where"
            | "how" | "why" | "who" | "can" | "could" | "should" | "would" | "will" | "into"
            | "about" | "our" | "their" | "they" | "them" | "then" | "than" | "also" | "just"
    )
}

fn build_excerpt(body: &str, terms: &[String], max_chars: usize) -> String {
    let clean = body.trim();
    if clean.chars().count() <= max_chars {
        return clean.to_string();
    }
    let lower = clean.to_ascii_lowercase();
    let anchor = terms
        .iter()
        .filter_map(|t| lower.find(t.as_str()))
        .min()
        .unwrap_or(0);
    let mut safe_start = anchor.saturating_sub(max_chars / 4).min(clean.len());
    while safe_start > 0 && !clean.is_char_boundary(safe_start) {
        safe_start -= 1;
    }
    let slice: String = clean[safe_start..].chars().take(max_chars).collect();
    if safe_start > 0 {
        format!("…{}", slice.trim())
    } else {
        format!("{}…", slice.trim())
    }
}

fn enforce_byte_budget(hits: &mut Vec<SearchHit>, budget: usize) {
    let mut used = 0usize;
    let mut keep = 0usize;
    for h in hits.iter() {
        let cost = h.path.len() + h.excerpt.len() + 48;
        if keep > 0 && used + cost > budget {
            break;
        }
        used += cost;
        keep += 1;
    }
    hits.truncate(keep);
}

fn f32_slice_to_bytes(v: &[f32]) -> Vec<u8> {
    let mut out = Vec::with_capacity(v.len() * 4);
    for &f in v {
        out.extend_from_slice(&f.to_le_bytes());
    }
    out
}

fn bytes_to_f32_vec(b: &[u8]) -> Vec<f32> {
    b.chunks_exact(4)
        .map(|c| f32::from_le_bytes([c[0], c[1], c[2], c[3]]))
        .collect()
}

pub fn cosine_similarity(a: &[f32], b: &[f32]) -> f64 {
    if a.len() != b.len() || a.is_empty() {
        return 0.0;
    }
    let mut dot = 0.0f64;
    let mut na = 0.0f64;
    let mut nb = 0.0f64;
    for (&x, &y) in a.iter().zip(b.iter()) {
        let (xf, yf) = (x as f64, y as f64);
        dot += xf * yf;
        na += xf * xf;
        nb += yf * yf;
    }
    let denom = na.sqrt() * nb.sqrt();
    if denom <= 1e-12 {
        0.0
    } else {
        dot / denom
    }
}
