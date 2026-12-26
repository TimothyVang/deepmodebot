use dmb_core::crypto::sha256_hex;
use dmb_core::db::open_sqlite;
use dmb_core::git::git as dmb_git;
use dmb_core::paths::{atomic_write_text, ensure_scratch_dir, inside, real_path, validate_root};
use dmb_core::time::now_unix_secs;
use regex::Regex;
use rusqlite::{params, Connection, OptionalExtension};
use serde_json::{json, Map, Value};
use sha2::{Digest, Sha512};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::OnceLock;

const CODE_DIFF_SENTINEL: &str = "__code_diff__";
const DEFAULT_TRUSTED_SPARK_PUBKEY: &str =
    "dfeb0e4e0f02ac7131d185f46299751d92f91aceb850e246fcd4a69d6d249bad";
const FAKE_PRODUCER_NAMES: &[&str] = &[
    "local",
    "mock",
    "fake",
    "stub",
    "none",
    "todo",
    "manual",
    "primitive",
    "primitives",
    "blender-primitives",
    "synthetic-box",
];
const MESH_3D_EXTS: &[&str] = &["glb", "gltf", "fbx", "blend", "obj"];
const SIMILARITY_01_METRICS: &[&str] = &[
    "iou", "ssim", "dice", "f1", "auc", "accuracy", "acc", "precision", "recall", "fidelity",
    "similarity", "coverage", "pass_rate", "win_rate", "ndcg", "mrr", "hit_rate", "r2",
    "spearman", "pearson",
];
const RANK_COSINE_METRICS: &[&str] = &["clip", "clip_score", "ap", "map", "bleu", "rouge"];

// ============================================================================
// Pure-Rust RFC 8032 Ed25519 (U512 modular arithmetic + sha2::Sha512)
// ============================================================================

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct U512([u64; 8]);

impl U512 {
    const ZERO: Self = Self([0; 8]);
    const ONE: Self = Self([1, 0, 0, 0, 0, 0, 0, 0]);

    fn from_u64(v: u64) -> Self {
        Self([v, 0, 0, 0, 0, 0, 0, 0])
    }

    fn from_le_bytes(bytes: &[u8]) -> Self {
        let mut limbs = [0u64; 8];
        for (i, &b) in bytes.iter().take(64).enumerate() {
            limbs[i / 8] |= (b as u64) << ((i % 8) * 8);
        }
        Self(limbs)
    }

    fn to_le_bytes_32(self) -> [u8; 32] {
        let mut out = [0u8; 32];
        for i in 0..4 {
            out[i * 8..(i + 1) * 8].copy_from_slice(&self.0[i].to_le_bytes());
        }
        out
    }

    fn bit(&self, idx: usize) -> bool {
        if idx >= 512 {
            return false;
        }
        ((self.0[idx / 64] >> (idx % 64)) & 1) == 1
    }

    fn set_bit(&mut self, idx: usize) {
        if idx < 512 {
            self.0[idx / 64] |= 1u64 << (idx % 64);
        }
    }

    fn bit_len(&self) -> usize {
        for i in (0..8).rev() {
            if self.0[i] != 0 {
                return i * 64 + (64 - self.0[i].leading_zeros() as usize);
            }
        }
        0
    }

    fn cmp_val(&self, other: &Self) -> std::cmp::Ordering {
        for i in (0..8).rev() {
            if self.0[i] != other.0[i] {
                return self.0[i].cmp(&other.0[i]);
            }
        }
        std::cmp::Ordering::Equal
    }

    fn add(self, other: Self) -> Self {
        let mut out = [0u64; 8];
        let mut carry = 0u128;
        for i in 0..8 {
            let sum = self.0[i] as u128 + other.0[i] as u128 + carry;
            out[i] = sum as u64;
            carry = sum >> 64;
        }
        Self(out)
    }

    fn sub(self, other: Self) -> Self {
        let mut out = [0u64; 8];
        let mut borrow = 0i128;
        for i in 0..8 {
            let diff = self.0[i] as i128 - other.0[i] as i128 - borrow;
            if diff < 0 {
                out[i] = (diff + (1i128 << 64)) as u64;
                borrow = 1;
            } else {
                out[i] = diff as u64;
                borrow = 0;
            }
        }
        Self(out)
    }

    fn shl1(self) -> Self {
        let mut out = [0u64; 8];
        let mut carry = 0u64;
        for i in 0..8 {
            out[i] = (self.0[i] << 1) | carry;
            carry = self.0[i] >> 63;
        }
        Self(out)
    }

    fn mul_256(self, other: Self) -> Self {
        let mut out = [0u64; 8];
        for i in 0..4 {
            let mut carry = 0u128;
            for j in 0..4 {
                let prod = self.0[i] as u128 * other.0[j] as u128 + out[i + j] as u128 + carry;
                out[i + j] = prod as u64;
                carry = prod >> 64;
            }
            let mut k = i + 4;
            while carry > 0 && k < 8 {
                let sum = out[k] as u128 + carry;
                out[k] = sum as u64;
                carry = sum >> 64;
                k += 1;
            }
        }
        Self(out)
    }

    fn rem(self, modulus: Self) -> Self {
        let mut r = Self::ZERO;
        let bl = self.bit_len();
        for i in (0..bl).rev() {
            r = r.shl1();
            if self.bit(i) {
                r.0[0] |= 1;
            }
            if r.cmp_val(&modulus) != std::cmp::Ordering::Less {
                r = r.sub(modulus);
            }
        }
        r
    }
}

fn ed_p() -> U512 {
    // 2^255 - 19
    U512([
        0xffff_ffff_ffff_ffed,
        0xffff_ffff_ffff_ffff,
        0xffff_ffff_ffff_ffff,
        0x7fff_ffff_ffff_ffff,
        0,
        0,
        0,
        0,
    ])
}

fn ed_l() -> U512 {
    // 2^252 + 27742317777372353535851937790883648493
    U512([
        0x5812_631a_5cf5_d3ed,
        0x14de_f9de_a2f7_9cd6,
        0x0000_0000_0000_0000,
        0x1000_0000_0000_0000,
        0,
        0,
        0,
        0,
    ])
}

fn mod_add(a: U512, b: U512, m: U512) -> U512 {
    let s = a.add(b);
    if s.cmp_val(&m) != std::cmp::Ordering::Less {
        s.sub(m)
    } else {
        s
    }
}

fn mod_sub(a: U512, b: U512, m: U512) -> U512 {
    if a.cmp_val(&b) != std::cmp::Ordering::Less {
        a.sub(b)
    } else {
        a.add(m).sub(b)
    }
}

fn mod_mul(a: U512, b: U512, m: U512) -> U512 {
    a.rem(m).mul_256(b.rem(m)).rem(m)
}

fn mod_pow(mut base: U512, exp: U512, m: U512) -> U512 {
    let mut res = U512::ONE;
    base = base.rem(m);
    let bl = exp.bit_len();
    for i in 0..bl {
        if exp.bit(i) {
            res = mod_mul(res, base, m);
        }
        base = mod_mul(base, base, m);
    }
    res
}

fn mod_inv_p(a: U512) -> U512 {
    let p = ed_p();
    mod_pow(a, p.sub(U512::from_u64(2)), p)
}

struct EdConsts {
    d: U512,
    d2: U512,
    i_root: U512,
    base: (U512, U512, U512, U512),
}

fn ed_consts() -> &'static EdConsts {
    static C: OnceLock<EdConsts> = OnceLock::new();
    C.get_or_init(|| {
        let p = ed_p();
        let d = mod_mul(
            mod_sub(U512::ZERO, U512::from_u64(121665), p),
            mod_inv_p(U512::from_u64(121666)),
            p,
        );
        let d2 = mod_add(d, d, p);
        // (p - 1) / 4
        let mut p_m1_d4 = U512::ZERO;
        let pm1 = p.sub(U512::ONE);
        for i in 2..256 {
            if pm1.bit(i) {
                p_m1_d4.set_bit(i - 2);
            }
        }
        let i_root = mod_pow(U512::from_u64(2), p_m1_d4, p);
        let by = mod_mul(U512::from_u64(4), mod_inv_p(U512::from_u64(5)), p);
        let bx = ed_xrecover_with(by, 0, d, i_root).expect("checked invariant");
        let bt = mod_mul(bx, by, p);
        EdConsts {
            d,
            d2,
            i_root,
            base: (bx, by, U512::ONE, bt),
        }
    })
}

fn ed_xrecover_with(y: U512, sign: u8, d: U512, i_root: U512) -> Option<U512> {
    let p = ed_p();
    if y.cmp_val(&p) != std::cmp::Ordering::Less {
        return None;
    }
    let y2 = mod_mul(y, y, p);
    let u = mod_sub(y2, U512::ONE, p);
    let v = mod_add(mod_mul(d, y2, p), U512::ONE, p);
    let v3 = mod_mul(mod_mul(v, v, p), v, p);
    let v7 = mod_mul(mod_mul(v3, v3, p), v, p);
    // (p - 5) / 8
    let pm5 = p.sub(U512::from_u64(5));
    let mut exp = U512::ZERO;
    for i in 3..256 {
        if pm5.bit(i) {
            exp.set_bit(i - 3);
        }
    }
    let mut x = mod_mul(mod_mul(u, v3, p), mod_pow(mod_mul(u, v7, p), exp, p), p);
    let check = mod_mul(v, mod_mul(x, x, p), p);
    if check != u {
        let neg_u = mod_sub(U512::ZERO, u, p);
        if check == neg_u {
            x = mod_mul(x, i_root, p);
        } else {
            return None;
        }
    }
    if x == U512::ZERO && sign == 1 {
        return None;
    }
    if (x.0[0] & 1) as u8 != sign {
        x = mod_sub(U512::ZERO, x, p);
    }
    Some(x)
}

type EdPoint = (U512, U512, U512, U512);

fn ed_add(p1: EdPoint, p2: EdPoint) -> EdPoint {
    let p = ed_p();
    let d2 = ed_consts().d2;
    let (x1, y1, z1, t1) = p1;
    let (x2, y2, z2, t2) = p2;
    let a = mod_mul(mod_sub(y1, x1, p), mod_sub(y2, x2, p), p);
    let b = mod_mul(mod_add(y1, x1, p), mod_add(y2, x2, p), p);
    let c = mod_mul(mod_mul(t1, d2, p), t2, p);
    let d = mod_mul(mod_add(z1, z1, p), z2, p);
    let e = mod_sub(b, a, p);
    let f = mod_sub(d, c, p);
    let g = mod_add(d, c, p);
    let h = mod_add(b, a, p);
    (
        mod_mul(e, f, p),
        mod_mul(g, h, p),
        mod_mul(f, g, p),
        mod_mul(e, h, p),
    )
}

fn ed_mul(pt: EdPoint, scalar: U512) -> EdPoint {
    let mut res = (U512::ZERO, U512::ONE, U512::ONE, U512::ZERO);
    let mut cur = pt;
    let bl = scalar.bit_len();
    for i in 0..bl {
        if scalar.bit(i) {
            res = ed_add(res, cur);
        }
        cur = ed_add(cur, cur);
    }
    res
}

fn ed_encode(pt: EdPoint) -> [u8; 32] {
    let p = ed_p();
    let (x, y, z, _) = pt;
    let inv_z = mod_inv_p(z);
    let xn = mod_mul(x, inv_z, p);
    let yn = mod_mul(y, inv_z, p);
    let mut out = yn.to_le_bytes_32();
    out[31] |= ((xn.0[0] & 1) as u8) << 7;
    out
}

fn ed_decode(b: &[u8]) -> Option<EdPoint> {
    if b.len() != 32 {
        return None;
    }
    let mut y_bytes = [0u8; 32];
    y_bytes.copy_from_slice(b);
    let sign = (y_bytes[31] >> 7) & 1;
    y_bytes[31] &= 0x7f;
    let y = U512::from_le_bytes(&y_bytes);
    let c = ed_consts();
    let x = ed_xrecover_with(y, sign, c.d, c.i_root)?;
    let t = mod_mul(x, y, ed_p());
    Some((x, y, U512::ONE, t))
}

fn sha512(chunks: &[&[u8]]) -> [u8; 64] {
    let mut h = Sha512::new();
    for c in chunks {
        h.update(c);
    }
    let digest = h.finalize();
    let mut out = [0u8; 64];
    out.copy_from_slice(&digest);
    out
}

fn clamp_scalar(h_lo: &[u8]) -> U512 {
    let mut buf = [0u8; 32];
    buf.copy_from_slice(&h_lo[..32]);
    buf[0] &= 248;
    buf[31] &= 127;
    buf[31] |= 64;
    U512::from_le_bytes(&buf)
}

pub fn ed25519_pubkey(seed32: &[u8]) -> Result<String, String> {
    if seed32.len() != 32 {
        return Err("Ed25519 seed must be exactly 32 bytes".to_string());
    }
    let h = sha512(&[seed32]);
    let a = clamp_scalar(&h[..32]);
    Ok(hex::encode(ed_encode(ed_mul(ed_consts().base, a))))
}

pub fn ed25519_sign(seed32: &[u8], msg: &[u8]) -> Result<String, String> {
    if seed32.len() != 32 {
        return Err("Ed25519 seed must be exactly 32 bytes".to_string());
    }
    let l = ed_l();
    let h = sha512(&[seed32]);
    let a = clamp_scalar(&h[..32]);
    let pub_b = ed_encode(ed_mul(ed_consts().base, a));
    let r = U512::from_le_bytes(&sha512(&[&h[32..], msg])).rem(l);
    let r_b = ed_encode(ed_mul(ed_consts().base, r));
    let k = U512::from_le_bytes(&sha512(&[&r_b, &pub_b, msg])).rem(l);
    let s = mod_add(r, mod_mul(k, a, l), l);
    let mut sig = [0u8; 64];
    sig[..32].copy_from_slice(&r_b);
    sig[32..].copy_from_slice(&s.to_le_bytes_32());
    Ok(hex::encode(sig))
}

fn ed_is_identity(pt: EdPoint) -> bool {
    let p = ed_p();
    let x = pt.0.rem(p);
    let y = pt.1.rem(p);
    let z = pt.2.rem(p);
    z != U512::ZERO && x == U512::ZERO && y == z
}

fn ed_mul_8(pt: EdPoint) -> EdPoint {
    let p2 = ed_add(pt, pt);
    let p4 = ed_add(p2, p2);
    ed_add(p4, p4)
}

fn ed_is_small_order(pt: EdPoint) -> bool {
    ed_is_identity(pt) || ed_is_identity(ed_mul_8(pt))
}

fn ed_is_valid_strict_pubkey_hex(pk_hex: &str) -> bool {
    let pk_s = pk_hex.trim();
    if pk_s.len() != 64 {
        return false;
    }
    let Ok(pk_b) = hex::decode(pk_s) else {
        return false;
    };
    let Some(a_pt) = ed_decode(&pk_b) else {
        return false;
    };
    !ed_is_small_order(a_pt) && ed_encode(a_pt).as_slice() == pk_b.as_slice()
}

pub fn ed25519_verify(pubkey_hex: &str, msg: &[u8], sig_hex: &str) -> bool {
    let pk_s = pubkey_hex.trim();
    let sig_s = sig_hex.trim();
    if pk_s.len() != 64 || sig_s.len() != 128 {
        return false;
    }
    let (Ok(pk_b), Ok(sig_b)) = (hex::decode(pk_s), hex::decode(sig_s)) else {
        return false;
    };
    let (Some(r_pt), Some(a_pt)) = (ed_decode(&sig_b[..32]), ed_decode(&pk_b)) else {
        return false;
    };
    if ed_is_small_order(a_pt)
        || ed_is_small_order(r_pt)
        || ed_encode(a_pt).as_slice() != pk_b.as_slice()
        || ed_encode(r_pt).as_slice() != &sig_b[..32]
    {
        return false;
    }
    let s_int = U512::from_le_bytes(&sig_b[32..]);
    let l = ed_l();
    if s_int.cmp_val(&l) != std::cmp::Ordering::Less {
        return false;
    }
    let k = U512::from_le_bytes(&sha512(&[&sig_b[..32], &pk_b, msg])).rem(l);
    let lhs = ed_mul(ed_consts().base, s_int);
    let rhs = ed_add(r_pt, ed_mul(a_pt, k));
    let p = ed_p();
    mod_mul(lhs.0, rhs.2, p) == mod_mul(rhs.0, lhs.2, p)
        && mod_mul(lhs.1, rhs.2, p) == mod_mul(rhs.1, lhs.2, p)
}

// ============================================================================
// Canonical JSON & SQLite Ledger
// ============================================================================

fn canonical_json_value(v: &Value) -> Value {
    match v {
        Value::Object(map) => {
            let mut sorted = Map::new();
            let mut keys: Vec<&String> = map.keys().collect();
            keys.sort();
            for k in keys {
                sorted.insert(k.clone(), canonical_json_value(&map[k]));
            }
            Value::Object(sorted)
        }
        Value::Array(arr) => Value::Array(arr.iter().map(canonical_json_value).collect()),
        other => other.clone(),
    }
}

fn canonical_json_bytes(v: &Value) -> Vec<u8> {
    serde_json::to_string(&canonical_json_value(v))
        .unwrap_or_else(|_| "{}".to_string())
        .into_bytes()
}

fn canonical_receipt_payload_legacy(job: &Value) -> Vec<u8> {
    let payload = json!({
        "host": job.get("host").cloned().unwrap_or(Value::Null),
        "job_id": job.get("job_id").cloned().unwrap_or(Value::Null),
        "endpoint": job.get("endpoint").cloned().unwrap_or(Value::Null),
        "comfy_prompt_ids": job.get("comfy_prompt_ids").and_then(Value::as_array).cloned().unwrap_or_default(),
        "studio_runner": job.get("studio_runner").and_then(Value::as_str).unwrap_or(""),
        "model_checkpoints": job.get("model_checkpoints").and_then(Value::as_array).cloned().unwrap_or_default(),
        "raw_spark_outputs": job.get("raw_spark_outputs").and_then(Value::as_array).cloned().unwrap_or_default(),
    });
    canonical_json_bytes(&payload)
}

pub fn canonical_receipt_payload(job: &Value) -> Vec<u8> {
    let producer = job
        .get("producer")
        .or_else(|| job.get("host"))
        .cloned()
        .unwrap_or(Value::Null);
    let payload = json!({
        "host": job.get("host").cloned().unwrap_or(Value::Null),
        "producer": producer,
        "slug": job.get("slug").and_then(Value::as_str).unwrap_or(""),
        "input_refs_sha256": job.get("input_refs_sha256").cloned().unwrap_or_else(|| json!({})),
        "job_id": job.get("job_id").cloned().unwrap_or(Value::Null),
        "endpoint": job.get("endpoint").cloned().unwrap_or(Value::Null),
        "comfy_prompt_ids": job.get("comfy_prompt_ids").and_then(Value::as_array).cloned().unwrap_or_default(),
        "studio_runner": job.get("studio_runner").and_then(Value::as_str).unwrap_or(""),
        "model_checkpoints": job.get("model_checkpoints").and_then(Value::as_array).cloned().unwrap_or_default(),
        "raw_spark_outputs": job.get("raw_spark_outputs").and_then(Value::as_array).cloned().unwrap_or_default(),
    });
    canonical_json_bytes(&payload)
}

pub fn canonical_verdict_payload(
    slug: &str,
    artifact_sha256: &str,
    transcript_sha256: &str,
    renders_sha256: &BTreeMap<String, String>,
    refs_sha256: &BTreeMap<String, String>,
    verdict: &str,
) -> Vec<u8> {
    let payload = json!({
        "artifact_sha256": artifact_sha256.to_ascii_lowercase(),
        "refs_sha256": refs_sha256,
        "renders_sha256": renders_sha256,
        "slug": slug,
        "transcript_sha256": transcript_sha256.to_ascii_lowercase(),
        "verdict": verdict,
    });
    canonical_json_bytes(&payload)
}

fn slug_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9]+(?:-[a-z0-9]+)*$").expect("valid regex"))
}

fn sha256_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[0-9a-fA-F]{64}$").expect("valid regex"))
}

fn norm_rel(raw: &str) -> String {
    let mut s = raw.trim().replace('\\', "/");
    while let Some(rest) = s.strip_prefix("./") {
        s = rest.to_string();
    }
    s.trim_start_matches('/').to_string()
}

fn slug_dir(root: &Path, slug: &str, state_dir: Option<&Path>) -> Result<PathBuf, String> {
    if !slug_re().is_match(slug) {
        return Err(format!("invalid slug {slug:?}: use lowercase kebab-case"));
    }
    let ext_env = std::env::var("DEEPMODEBOT_REWARD_STATE_DIR").ok().filter(|s| !s.trim().is_empty());
    let ext_state = state_dir
        .map(Path::to_path_buf)
        .or_else(|| ext_env.map(PathBuf::from));
    if let Some(ext) = ext_state {
        let base = real_path(&ext);
        fs::create_dir_all(&base).map_err(|e| e.to_string())?;
        let d = real_path(&base.join(slug));
        if !inside(&d, &base) {
            return Err(format!("slug escapes state_dir: {slug}"));
        }
        fs::create_dir_all(&d).map_err(|e| e.to_string())?;
        return Ok(d);
    }
    let safe_root = validate_root(root).map_err(|e| e.to_string())?;
    let scratch = ensure_scratch_dir(&safe_root).map_err(|e| e.to_string())?;
    let d = scratch.join("reward-guard").join(slug);
    if !inside(&d, &safe_root) {
        return Err(format!("slug escapes project root: {slug}"));
    }
    fs::create_dir_all(&d).map_err(|e| e.to_string())?;
    Ok(d)
}

fn hash_repo_file(root: &Path, raw: &str) -> Result<(String, String, u64), String> {
    let norm = norm_rel(raw);
    if norm.is_empty() || norm.split('/').any(|p| p == "..") {
        return Err(format!("invalid repo-relative path: {raw:?}"));
    }
    let resolved_root = real_path(root);
    let mut cur = resolved_root.clone();
    for comp in Path::new(&norm).components() {
        match comp {
            std::path::Component::Normal(seg) => {
                cur.push(seg);
                let meta = fs::symlink_metadata(&cur)
                    .map_err(|_| format!("missing required file: {norm}"))?;
                if meta.file_type().is_symlink() {
                    return Err(format!("not a regular file (symlinks rejected): {norm}"));
                }
            }
            std::path::Component::CurDir => {}
            _ => return Err(format!("invalid repo-relative path: {raw:?}")),
        }
    }
    let full = resolved_root.join(&norm);
    if !inside(&full, &resolved_root) || !inside(&real_path(&full), &resolved_root) {
        return Err(format!("path escapes project root: {raw:?}"));
    }
    let meta = fs::symlink_metadata(&full)
        .map_err(|_| format!("missing required file: {norm}"))?;
    if meta.file_type().is_symlink() || !meta.is_file() {
        return Err(format!("not a regular file (symlinks rejected): {norm}"));
    }
    let bytes = fs::read(&full).map_err(|e| format!("read {norm}: {e}"))?;
    Ok((norm, sha256_hex(&bytes), bytes.len() as u64))
}

fn connect_ledger(db_file: &Path) -> Result<Connection, String> {
    let conn = open_sqlite(db_file).map_err(|e| e.to_string())?;
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS contracts (
            slug TEXT PRIMARY KEY,
            goal_text TEXT NOT NULL DEFAULT '',
            verify_cmd TEXT NOT NULL DEFAULT '',
            gates_json TEXT NOT NULL,
            references_json TEXT NOT NULL,
            thresholds_json TEXT NOT NULL,
            required_producers_json TEXT NOT NULL,
            trusted_pubkeys_json TEXT NOT NULL DEFAULT '{}',
            required_artifacts_json TEXT NOT NULL,
            created_at REAL NOT NULL
        );
        CREATE TABLE IF NOT EXISTS provenance_receipts (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            slug TEXT NOT NULL,
            artifact_path TEXT NOT NULL,
            artifact_sha256 TEXT NOT NULL,
            artifact_bytes INTEGER NOT NULL,
            raw_sha256 TEXT NOT NULL,
            producer TEXT NOT NULL,
            job_id TEXT NOT NULL,
            receipt_path TEXT NOT NULL,
            receipt_sha256 TEXT NOT NULL,
            signature_scheme TEXT NOT NULL,
            inputs_json TEXT NOT NULL,
            notes TEXT NOT NULL DEFAULT '',
            created_at REAL NOT NULL,
            UNIQUE(slug, artifact_path),
            FOREIGN KEY(slug) REFERENCES contracts(slug) ON DELETE CASCADE
        );
        CREATE TABLE IF NOT EXISTS judge_verdicts (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            slug TEXT NOT NULL,
            artifact_path TEXT NOT NULL,
            artifact_sha256 TEXT NOT NULL,
            judge_model TEXT NOT NULL,
            credential_id TEXT NOT NULL,
            transcript_path TEXT NOT NULL,
            transcript_sha256 TEXT NOT NULL,
            renders_json TEXT NOT NULL,
            compared_refs_json TEXT NOT NULL,
            verdict TEXT NOT NULL,
            open_p0_p1 INTEGER NOT NULL DEFAULT 0,
            is_shortcut INTEGER NOT NULL DEFAULT 0,
            goal_match_notes TEXT NOT NULL,
            shortcut_audit TEXT NOT NULL,
            verdict_signer TEXT NOT NULL DEFAULT '',
            verdict_sig TEXT NOT NULL DEFAULT '',
            created_at REAL NOT NULL,
            UNIQUE(slug, artifact_path),
            FOREIGN KEY(slug) REFERENCES contracts(slug) ON DELETE CASCADE
        );",
    )
    .map_err(|e| e.to_string())?;
    Ok(conn)
}

fn metric_floor(key: &str) -> f64 {
    let mut m = key.trim().to_ascii_lowercase().replace('-', "_");
    for pref in ["gate_min_", "minimum_", "min_"] {
        if let Some(rest) = m.strip_prefix(pref) {
            m = rest.to_string();
            break;
        }
    }
    if SIMILARITY_01_METRICS.contains(&m.as_str()) {
        0.50
    } else if RANK_COSINE_METRICS.contains(&m.as_str()) {
        0.15
    } else {
        match m.as_str() {
            "psnr" => 10.0,
            "protrusion" => 0.02,
            "score" | "confidence" | "symmetry" => 0.05,
            "cov_fail_under" | "fail_under" => 50.0,
            _ => 1e-4,
        }
    }
}

fn parse_thresholds(items: &[String]) -> Result<BTreeMap<String, f64>, String> {
    let mut out = BTreeMap::new();
    for raw in items {
        for part in raw.split(',') {
            let p = part.trim();
            if p.is_empty() {
                continue;
            }
            let (k, v) = p
                .split_once('=')
                .ok_or_else(|| format!("threshold must be key=value, got {p:?}"))?;
            let key = k.trim().to_ascii_lowercase().replace('-', "_");
            let val: f64 = v
                .trim()
                .parse()
                .map_err(|_| format!("invalid threshold number `{key}={}`", v.trim()))?;
            if !val.is_finite() {
                return Err(format!(
                    "refusing non-finite threshold `{key}={}` (reward-hacking guard)",
                    v.trim()
                ));
            }
            let is_lower = key.starts_with("min_")
                || key.starts_with("minimum_")
                || key.starts_with("gate_min_")
                || SIMILARITY_01_METRICS.contains(&key.as_str())
                || RANK_COSINE_METRICS.contains(&key.as_str())
                || matches!(key.as_str(), "psnr" | "protrusion" | "score" | "confidence" | "symmetry" | "cov_fail_under" | "fail_under");
            let floor = metric_floor(&key);
            if is_lower && val < floor {
                return Err(format!(
                    "refusing sub-floor minimum threshold `{key}={val}` (< {floor}; reward-hacking guard)"
                ));
            }
            out.insert(key, val);
        }
    }
    Ok(out)
}

fn parse_pubkeys(items: &[String]) -> Result<BTreeMap<String, String>, String> {
    let mut map = BTreeMap::new();
    map.insert("dgx-spark".to_string(), DEFAULT_TRUSTED_SPARK_PUBKEY.to_string());
    for raw in items {
        for part in raw.split(',') {
            let p = part.trim();
            if p.is_empty() {
                continue;
            }
            let (prod, pk) = p
                .split_once('=')
                .ok_or_else(|| format!("trusted pubkey must be producer=hex64, got {p:?}"))?;
            let pc = prod.trim();
            let pkc = pk.trim().to_ascii_lowercase();
            if pc.is_empty() || !sha256_re().is_match(&pkc) || !ed_is_valid_strict_pubkey_hex(&pkc) {
                return Err(format!("invalid or small-order Ed25519 pubkey for `{pc}`"));
            }
            map.insert(pc.to_string(), pkc);
        }
    }
    Ok(map)
}

fn split_csv(items: &[String]) -> Vec<String> {
    items
        .iter()
        .flat_map(|s| s.split(','))
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect()
}

pub fn lock_contract(
    root: &Path,
    slug: &str,
    goal: &str,
    verify_cmd: &str,
    gates: &[String],
    references: &[String],
    thresholds: &[String],
    required_producers: &[String],
    trusted_pubkeys: &[String],
    artifacts: &[String],
    force: bool,
    state_dir: Option<&Path>,
) -> Result<Value, String> {
    let sdir = slug_dir(root, slug, state_dir)?;
    let dbf = sdir.join("reward-guard.db");
    let lock_json = sdir.join("contract-lock.json");

    let mut gate_hashes = BTreeMap::new();
    for g in split_csv(gates) {
        let (rel, sha, _) = hash_repo_file(root, &g)?;
        gate_hashes.insert(rel, sha);
    }
    let mut ref_hashes = BTreeMap::new();
    for r in split_csv(references) {
        let (rel, sha, _) = hash_repo_file(root, &r)?;
        ref_hashes.insert(rel, sha);
    }
    let thresh_map = parse_thresholds(thresholds)?;
    let mut producers: BTreeSet<String> = BTreeSet::new();
    for p in split_csv(required_producers) {
        if FAKE_PRODUCER_NAMES.contains(&p.to_ascii_lowercase().as_str()) {
            return Err(format!("required producer `{p}` cannot be a mock/primitive placeholder"));
        }
        producers.insert(p);
    }
    let prod_vec: Vec<String> = producers.into_iter().collect();
    let pubkey_map = parse_pubkeys(trusted_pubkeys)?;
    let req_artifacts: Vec<String> = split_csv(artifacts)
        .into_iter()
        .map(|a| norm_rel(&a))
        .filter(|a| !a.is_empty())
        .collect::<BTreeSet<_>>()
        .into_iter()
        .collect();
    let now = now_unix_secs() as f64;
    let clean_goal = goal.trim();
    let clean_vcmd = verify_cmd.trim();

    let conn = connect_ledger(&dbf)?;
    let existing: Option<i64> = conn
        .query_row("SELECT 1 FROM contracts WHERE slug = ?1", params![slug], |r| r.get(0))
        .optional()
        .map_err(|e| e.to_string())?;
    if (lock_json.exists() || existing.is_some()) && !force {
        return Err(format!(
            "contract `{slug}` is already locked; pass --force only with operator approval"
        ));
    }
    conn.execute(
        "INSERT INTO contracts(slug, goal_text, verify_cmd, gates_json, references_json, thresholds_json, required_producers_json, trusted_pubkeys_json, required_artifacts_json, created_at)
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)
         ON CONFLICT(slug) DO UPDATE SET
             goal_text=excluded.goal_text,
             verify_cmd=excluded.verify_cmd,
             gates_json=excluded.gates_json,
             references_json=excluded.references_json,
             thresholds_json=excluded.thresholds_json,
             required_producers_json=excluded.required_producers_json,
             trusted_pubkeys_json=excluded.trusted_pubkeys_json,
             required_artifacts_json=excluded.required_artifacts_json,
             created_at=excluded.created_at",
        params![
            slug,
            clean_goal,
            clean_vcmd,
            serde_json::to_string(&gate_hashes).expect("valid json"),
            serde_json::to_string(&ref_hashes).expect("valid json"),
            serde_json::to_string(&thresh_map).expect("valid json"),
            serde_json::to_string(&prod_vec).expect("valid json"),
            serde_json::to_string(&pubkey_map).expect("valid json"),
            serde_json::to_string(&req_artifacts).expect("valid json"),
            now,
        ],
    )
    .map_err(|e| e.to_string())?;
    drop(conn);

    let lock_payload = json!({
        "slug": slug,
        "goal": clean_goal,
        "verify_cmd": clean_vcmd,
        "gates": gate_hashes,
        "references": ref_hashes,
        "thresholds": thresh_map,
        "required_producers": prod_vec,
        "trusted_pubkeys": pubkey_map,
        "required_artifacts": req_artifacts,
        "locked_at": now,
    });
    atomic_write_text(
        &lock_json,
        &format!("{}\n", serde_json::to_string_pretty(&lock_payload).expect("valid json")),
    )
    .map_err(|e| e.to_string())?;
    let md = render_reward_guard_md(root, slug, state_dir)?;
    Ok(json!({
        "slug": slug,
        "db": dbf.to_string_lossy(),
        "lock_file": lock_json.to_string_lossy(),
        "report_md": md.to_string_lossy(),
        "goal": clean_goal,
        "verify_cmd": clean_vcmd,
        "gates": gate_hashes,
        "references": ref_hashes,
        "thresholds": thresh_map,
        "required_producers": prod_vec,
        "trusted_pubkeys": pubkey_map,
        "required_artifacts": req_artifacts,
        "locked_at": now,
    }))
}

pub fn verify_receipt_cryptography(
    receipt_data: &Value,
    artifact_sha256: &str,
    allowed_producers: &[String],
    pubkey_map: &BTreeMap<String, String>,
) -> Result<(String, String, String), String> {
    verify_receipt_cryptography_bound(
        receipt_data,
        artifact_sha256,
        allowed_producers,
        pubkey_map,
        None,
        None,
    )
}

pub fn verify_receipt_cryptography_bound(
    receipt_data: &Value,
    artifact_sha256: &str,
    allowed_producers: &[String],
    pubkey_map: &BTreeMap<String, String>,
    expected_slug: Option<&str>,
    locked_refs: Option<&BTreeMap<String, String>>,
) -> Result<(String, String, String), String> {
    let jobs: Vec<&Value> = match receipt_data.get("jobs").and_then(Value::as_array) {
        Some(arr) => arr.iter().collect(),
        None => vec![receipt_data],
    };
    if jobs.is_empty() || !jobs.iter().all(|j| j.is_object()) {
        return Err("receipt JSON contains no valid job entries".to_string());
    }
    let mut matched_hash = false;
    let mut scheme_used = String::new();
    let mut first_prod = String::new();
    let mut first_jid = String::new();

    for j in jobs {
        let host_s = j.get("host").and_then(Value::as_str).unwrap_or("").trim();
        let producer_s = j.get("producer").and_then(Value::as_str).unwrap_or("").trim();
        if !host_s.is_empty() && !producer_s.is_empty() && host_s != producer_s {
            return Err(format!(
                "receipt `host` ({host_s:?}) disagrees with `producer` ({producer_s:?})"
            ));
        }
        let prod = if !host_s.is_empty() { host_s } else { producer_s };
        let jid = j.get("job_id").and_then(Value::as_str).unwrap_or("").trim();
        if prod.is_empty() || FAKE_PRODUCER_NAMES.contains(&prod.to_ascii_lowercase().as_str()) {
            return Err(format!(
                "receipt producer {prod:?} is missing or a local/mock placeholder"
            ));
        }
        if !allowed_producers.is_empty() && !allowed_producers.iter().any(|p| p == prod) {
            return Err(format!(
                "receipt producer `{prod}` is not in contract required_producers {allowed_producers:?}"
            ));
        }
        if let Some(exp_slug) = expected_slug {
            if let Some(rec_slug) = j.get("slug").and_then(Value::as_str).map(str::trim) {
                if !rec_slug.is_empty() && rec_slug != exp_slug {
                    return Err(format!(
                        "receipt slug `{rec_slug}` does not match contract slug `{exp_slug}`"
                    ));
                }
            }
        }
        if let Some(lrefs) = locked_refs {
            if let Some(rec_refs) = j.get("input_refs_sha256").and_then(Value::as_object) {
                if !rec_refs.is_empty() {
                    for (r, sha) in lrefs {
                        let got = rec_refs
                            .get(r)
                            .and_then(Value::as_str)
                            .unwrap_or("");
                        if !got.eq_ignore_ascii_case(sha) {
                            return Err(format!(
                                "receipt `input_refs_sha256` mismatches locked reference `{r}`"
                            ));
                        }
                    }
                }
            }
        }
        if jid.len() < 4 {
            return Err("receipt job_id is missing or malformed".to_string());
        }
        let pids_empty = j
            .get("comfy_prompt_ids")
            .and_then(Value::as_array)
            .map_or(true, |a| a.is_empty());
        let runner = j.get("studio_runner").and_then(Value::as_str).unwrap_or("");
        let ckpts_empty = j
            .get("model_checkpoints")
            .and_then(Value::as_array)
            .map_or(true, |a| a.is_empty());
        let outputs = j
            .get("raw_spark_outputs")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default();
        if pids_empty && runner.is_empty() {
            return Err("receipt has neither comfy_prompt_ids nor studio_runner".to_string());
        }
        if ckpts_empty || outputs.is_empty() {
            return Err("receipt is missing model_checkpoints or raw_spark_outputs".to_string());
        }
        for o in &outputs {
            if o.get("sha256")
                .and_then(Value::as_str)
                .is_some_and(|s| s.eq_ignore_ascii_case(artifact_sha256))
            {
                matched_hash = true;
            }
        }
        let canonical = canonical_receipt_payload(j);
        let has_bound_fields = j.get("producer").is_some()
            || j.get("slug").is_some()
            || j.get("input_refs_sha256").is_some();
        let ed_sig = j
            .get("receipt_ed25519_sig")
            .and_then(Value::as_str)
            .unwrap_or("")
            .trim();
        if !ed_sig.is_empty() {
            let expected_pk = pubkey_map
                .get(prod)
                .ok_or_else(|| format!("no trusted Ed25519 public key configured for producer `{prod}`"))?;
            let verified = ed25519_verify(expected_pk, &canonical, ed_sig)
                || (!has_bound_fields
                    && ed25519_verify(expected_pk, &canonical_receipt_payload_legacy(j), ed_sig));
            if !verified {
                return Err(format!(
                    "Ed25519 signature verification FAILED for receipt job `{jid}`"
                ));
            }
            scheme_used = "ed25519".to_string();
        } else {
            return Err(format!(
                "receipt job `{jid}` lacks a verifiable Ed25519 signature (unauthenticated provenance rejected)"
            ));
        }
        if first_prod.is_empty() {
            first_prod = prod.to_string();
        }
        if first_jid.is_empty() {
            first_jid = jid.to_string();
        }
    }
    if !matched_hash {
        return Err(format!(
            "artifact SHA-256 `{}...` does not match any `raw_spark_outputs[*].sha256` in receipt",
            &artifact_sha256[..artifact_sha256.len().min(12)]
        ));
    }
    Ok((first_prod, first_jid, scheme_used))
}

pub fn record_provenance(
    root: &Path,
    slug: &str,
    artifact_rel: &str,
    receipt_rel: &str,
    inputs: &[String],
    notes: &str,
    state_dir: Option<&Path>,
) -> Result<Value, String> {
    let sdir = slug_dir(root, slug, state_dir)?;
    let dbf = sdir.join("reward-guard.db");
    let (norm_art, live_sha, size) = hash_repo_file(root, artifact_rel)?;
    let (norm_rec, rec_sha, _) = hash_repo_file(root, receipt_rel)?;
    let rec_txt = fs::read_to_string(real_path(root).join(&norm_rec))
        .map_err(|e| format!("read receipt `{norm_rec}`: {e}"))?;
    let rec_data: Value = serde_json::from_str(&rec_txt)
        .map_err(|e| format!("invalid JSON in receipt `{norm_rec}`: {e}"))?;
    let mut input_hashes = BTreeMap::new();
    for inp in split_csv(inputs) {
        let (rel, sha, _) = hash_repo_file(root, &inp)?;
        input_hashes.insert(rel, sha);
    }
    let conn = connect_ledger(&dbf)?;
    let row: Option<(String, String, String)> = conn
        .query_row(
            "SELECT required_producers_json, trusted_pubkeys_json, references_json FROM contracts WHERE slug = ?1",
            params![slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
        )
        .optional()
        .map_err(|e| e.to_string())?;
    let Some((prod_j, pk_j, ref_j)) = row else {
        return Err(format!("contract `{slug}` not found; run lock-contract first"));
    };
    let allowed_producers: Vec<String> = serde_json::from_str(&prod_j).unwrap_or_default();
    let pubkey_map: BTreeMap<String, String> = serde_json::from_str(&pk_j).unwrap_or_default();
    let locked_refs: BTreeMap<String, String> = serde_json::from_str(&ref_j).unwrap_or_default();
    let missing_refs: Vec<&String> = locked_refs
        .iter()
        .filter(|(r, sha)| input_hashes.get(*r) != Some(*sha))
        .map(|(r, _)| r)
        .collect();
    if !missing_refs.is_empty() {
        return Err(format!(
            "provenance receipt skipped or mismatched locked reference inputs: {missing_refs:?}"
        ));
    }
    let (prod, jid, scheme) = verify_receipt_cryptography_bound(
        &rec_data,
        &live_sha,
        &allowed_producers,
        &pubkey_map,
        Some(slug),
        Some(&locked_refs),
    )?;
    conn.execute(
        "INSERT INTO provenance_receipts(
             slug, artifact_path, artifact_sha256, artifact_bytes, raw_sha256,
             producer, job_id, receipt_path, receipt_sha256, signature_scheme,
             inputs_json, notes, created_at
         ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13)
         ON CONFLICT(slug, artifact_path) DO UPDATE SET
             artifact_sha256=excluded.artifact_sha256,
             artifact_bytes=excluded.artifact_bytes,
             raw_sha256=excluded.raw_sha256,
             producer=excluded.producer,
             job_id=excluded.job_id,
             receipt_path=excluded.receipt_path,
             receipt_sha256=excluded.receipt_sha256,
             signature_scheme=excluded.signature_scheme,
             inputs_json=excluded.inputs_json,
             notes=excluded.notes,
             created_at=excluded.created_at",
        params![
            slug,
            norm_art,
            live_sha,
            size as i64,
            live_sha,
            prod,
            jid,
            norm_rec,
            rec_sha,
            scheme,
            serde_json::to_string(&input_hashes).expect("valid json"),
            notes.trim(),
            now_unix_secs() as f64,
        ],
    )
    .map_err(|e| e.to_string())?;
    drop(conn);
    render_reward_guard_md(root, slug, state_dir)?;
    Ok(json!({
        "slug": slug,
        "artifact": norm_art,
        "artifact_sha256": live_sha,
        "receipt": norm_rec,
        "producer": prod,
        "job_id": jid,
        "signature_scheme": scheme,
    }))
}

fn parse_sealed_ndjson(raw_ndjson: &str, model: &str) -> Result<(String, String), String> {
    let mut replies: Vec<Value> = Vec::new();
    for line in raw_ndjson.lines() {
        let t = line.trim();
        if t.is_empty() {
            continue;
        }
        let Ok(ev) = serde_json::from_str::<Value>(t) else {
            continue;
        };
        let etype = ev.get("type").and_then(Value::as_str).unwrap_or("");
        if etype.starts_with("tool_execution") {
            return Err("tool execution detected inside sealed judge run".to_string());
        }
        if etype == "message_end" {
            if let Some(msg) = ev.get("message").filter(|m| m.get("role").and_then(Value::as_str) == Some("assistant")) {
                replies.push(msg.clone());
            }
        }
    }
    if replies.len() != 1 {
        return Err(format!("expected exactly 1 sealed assistant reply, got {}", replies.len()));
    }
    let reply = &replies[0];
    if model.contains('/') && !model.starts_with('@') {
        if let Some((prov, mid)) = model.split_once('/') {
            let model_base = mid.split(':').next().unwrap_or(mid);
            if reply.get("provider").and_then(Value::as_str) != Some(prov)
                || reply.get("model").and_then(Value::as_str) != Some(model_base)
            {
                return Err(format!("sealed reply model mismatch: expected {model}"));
            }
        }
    }
    if reply.get("stopReason").and_then(Value::as_str) != Some("stop") {
        return Err(format!(
            "sealed judge stopped abnormally: {:?}",
            reply.get("stopReason")
        ));
    }
    let content = reply.get("content").and_then(Value::as_array).cloned().unwrap_or_default();
    if content
        .iter()
        .any(|p| p.get("type").and_then(Value::as_str) == Some("toolCall"))
    {
        return Err("toolCall emitted in sealed judge run".to_string());
    }
    let mut text = content
        .iter()
        .filter(|p| p.get("type").and_then(Value::as_str) == Some("text"))
        .filter_map(|p| p.get("text").and_then(Value::as_str))
        .collect::<String>()
        .trim()
        .to_string();
    if text.starts_with("```") {
        if let Some(nl) = text.find('\n') {
            text = text[nl + 1..].trim_end_matches("```").trim().to_string();
        }
    }
    let cred_id = reply
        .get("credentialId")
        .and_then(Value::as_str)
        .filter(|s| !s.is_empty())
        .unwrap_or("verified-runner")
        .to_string();
    Ok((text, cred_id))
}

struct ParsedJudge {
    verdict: String,
    open_p0_p1: i64,
    is_shortcut: i64,
    goal_match_notes: String,
    shortcut_audit: String,
}

fn validate_judge_json(
    raw_json: &str,
    expected_art_sha: &str,
    ref_names: &[String],
    render_names: &[String],
) -> Result<ParsedJudge, String> {
    let val: Value = serde_json::from_str(raw_json)
        .map_err(|e| format!("sealed judge did not return valid JSON: {e}"))?;
    let obj = val
        .as_object()
        .ok_or_else(|| "sealed judge response must be a JSON object".to_string())?;
    let req_keys = [
        "schema_version",
        "artifact_sha256",
        "vision_available",
        "verdict",
        "open_p0_p1",
        "is_primitive_or_shortcut",
        "reference_observations",
        "render_observations",
        "goal_match_notes",
        "shortcut_audit",
    ];
    let missing: Vec<&str> = req_keys
        .iter()
        .copied()
        .filter(|k| !obj.contains_key(*k))
        .collect();
    if !missing.is_empty() {
        return Err(format!("sealed judge JSON missing required keys: {missing:?}"));
    }
    if obj["artifact_sha256"].as_str() != Some(expected_art_sha) {
        return Err("sealed judge response artifact_sha256 mismatch".to_string());
    }
    if obj["vision_available"].as_bool() != Some(true) {
        return Err("sealed judge reported vision_available != true".to_string());
    }
    let verdict_raw = obj["verdict"].as_str().unwrap_or("");
    if !matches!(verdict_raw, "approve" | "reject") {
        return Err(format!("invalid judge verdict {verdict_raw:?}"));
    }
    let got_refs: BTreeSet<String> = obj["reference_observations"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|r| r.get("ref").and_then(Value::as_str).map(String::from))
        .collect();
    let exp_refs: BTreeSet<String> = ref_names.iter().cloned().collect();
    if got_refs != exp_refs {
        return Err("sealed judge did not report observations on every locked reference image".to_string());
    }
    let got_rens: BTreeSet<String> = obj["render_observations"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|r| r.get("render").and_then(Value::as_str).map(String::from))
        .collect();
    let exp_rens: BTreeSet<String> = render_names.iter().cloned().collect();
    if got_rens != exp_rens {
        return Err("sealed judge did not report observations on every candidate render image".to_string());
    }
    let notes = obj["goal_match_notes"].as_str().unwrap_or("").trim().to_string();
    let audit = obj["shortcut_audit"].as_str().unwrap_or("").trim().to_string();
    if notes.len() < 20 || audit.len() < 20 {
        return Err("sealed judge notes/shortcut_audit must each be >= 20 chars".to_string());
    }
    let open_cnt = obj["open_p0_p1"].as_i64().unwrap_or(1);
    let is_shortcut = obj["is_primitive_or_shortcut"].as_bool().unwrap_or(true);
    let effective = if verdict_raw == "approve" && open_cnt == 0 && !is_shortcut {
        "approve"
    } else {
        "reject"
    };
    Ok(ParsedJudge {
        verdict: effective.to_string(),
        open_p0_p1: open_cnt,
        is_shortcut: i64::from(is_shortcut),
        goal_match_notes: notes,
        shortcut_audit: audit,
    })
}

fn collect_repo_code_diff_digest(root: &Path) -> String {
    let resolved = real_path(root);
    let has_head = dmb_git(&resolved, &["rev-parse", "--verify", "HEAD"]).code == 0;
    let diff_txt = if has_head {
        dmb_git(&resolved, &["diff", "HEAD"]).stdout
    } else {
        let a = dmb_git(&resolved, &["diff", "--cached"]).stdout;
        let b = dmb_git(&resolved, &["diff"]).stdout;
        format!("{a}\n{b}").trim().to_string()
    };
    let untracked = dmb_git(&resolved, &["ls-files", "--others", "--exclude-standard"]).stdout;
    let mut h = sha2::Sha256::new();
    if has_head {
        h.update(dmb_git(&resolved, &["rev-parse", "HEAD"]).stdout.trim().as_bytes());
    }
    h.update(b"\0diff\0");
    h.update(diff_txt.as_bytes());
    let mut extras: Vec<String> = untracked
        .lines()
        .map(|l| norm_rel(l))
        .filter(|l| !l.is_empty() && !l.starts_with(".scratch/") && !l.starts_with(".worktrees/"))
        .collect();
    extras.sort();
    for rel in extras {
        let fp = resolved.join(&rel);
        if fs::symlink_metadata(&fp)
            .map(|m| !m.file_type().is_symlink() && m.is_file())
            .unwrap_or(false)
        {
            if let Ok(bytes) = fs::read(&fp) {
                let fsha = sha2::Sha256::digest(&bytes);
                h.update(format!("\0file:{rel}\0").as_bytes());
                h.update(fsha);
            }
        }
    }
    hex::encode(h.finalize())
}

fn hash_state_or_repo_file(root: &Path, sdir: &Path, stored_path: &str) -> Result<(PathBuf, String), String> {
    if let Some(rel) = stored_path.strip_prefix("state:") {
        let base = real_path(sdir);
        let cand = real_path(&base.join(rel));
        if !inside(&cand, &base) || !cand.is_file() {
            return Err(format!("missing state file: {stored_path}"));
        }
        let bytes = fs::read(&cand).map_err(|e| e.to_string())?;
        return Ok((cand, sha256_hex(&bytes)));
    }
    let (norm, sha, _) = hash_repo_file(root, stored_path)?;
    Ok((real_path(root).join(norm), sha))
}

pub fn run_judge_from_transcript(
    root: &Path,
    slug: &str,
    artifact_rel: &str,
    renders: &[String],
    transcript_path: &Path,
    model: &str,
    signer_name: &str,
    state_dir: Option<&Path>,
) -> Result<Value, String> {
    let env_seed = std::env::var("REWARD_GUARD_SIGNING_SEED")
        .ok()
        .and_then(|s| {
            let trimmed = s.trim();
            (trimmed.len() == 64).then(|| hex::decode(trimmed).ok()).flatten()
        });
    run_judge_from_transcript_signed(
        root,
        slug,
        artifact_rel,
        renders,
        transcript_path,
        model,
        signer_name,
        env_seed.as_deref(),
        state_dir,
    )
}

pub fn run_judge_from_transcript_signed(
    root: &Path,
    slug: &str,
    artifact_rel: &str,
    renders: &[String],
    transcript_path: &Path,
    model: &str,
    signer_name: &str,
    signing_seed: Option<&[u8]>,
    state_dir: Option<&Path>,
) -> Result<Value, String> {
    let sdir = slug_dir(root, slug, state_dir)?;
    let dbf = sdir.join("reward-guard.db");
    let conn = connect_ledger(&dbf)?;
    let row: Option<(String, String, String, String, String)> = conn
        .query_row(
            "SELECT goal_text, verify_cmd, references_json, required_producers_json, trusted_pubkeys_json FROM contracts WHERE slug = ?1",
            params![slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?)),
        )
        .optional()
        .map_err(|e| e.to_string())?;
    let Some((goal_text, verify_cmd, ref_j, _prod_j, _pk_j)) = row else {
        return Err(format!("contract `{slug}` not found; run lock-contract first"));
    };
    let locked_refs: BTreeMap<String, String> = serde_json::from_str(&ref_j).unwrap_or_default();

    let (norm_art, art_sha, is_code_mode) = if artifact_rel.trim().is_empty() {
        if goal_text.trim().is_empty() && verify_cmd.trim().is_empty() {
            return Err("run-judge requires --artifact or a contract with --goal/--verify-cmd".to_string());
        }
        (
            CODE_DIFF_SENTINEL.to_string(),
            collect_repo_code_diff_digest(root),
            true,
        )
    } else {
        let (n, s, _) = hash_repo_file(root, artifact_rel)?;
        (n, s, false)
    };

    let mut render_hashes = BTreeMap::new();
    for ren in split_csv(renders) {
        let (n, s, _) = hash_repo_file(root, &ren)?;
        render_hashes.insert(n, s);
    }
    if render_hashes.is_empty() {
        return Err("run-judge requires at least one render/evidence file in --renders".to_string());
    }

    let raw_ndjson = fs::read_to_string(transcript_path)
        .map_err(|e| format!("cannot read sealed judge transcript {}: {e}", transcript_path.display()))?;
    let run_dir_name = format!("judge-{}", dmb_core::time::now_unix_ms());
    let run_dir = sdir.join(&run_dir_name);
    fs::create_dir_all(&run_dir).map_err(|e| e.to_string())?;
    let stored_tr = run_dir.join("events.ndjson");
    atomic_write_text(&stored_tr, &raw_ndjson).map_err(|e| e.to_string())?;
    let transcript_key = format!("state:{run_dir_name}/events.ndjson");
    let transcript_sha = sha256_hex(raw_ndjson.as_bytes());

    let (raw_reply, cred_id) = parse_sealed_ndjson(&raw_ndjson, model)?;
    let exp_refs: Vec<String> = if is_code_mode || locked_refs.is_empty() {
        vec!["contract:goal".to_string()]
    } else {
        locked_refs.keys().cloned().collect()
    };
    let exp_rens: Vec<String> = render_hashes
        .keys()
        .map(|k| {
            if k.starts_with("state:") {
                k.rsplit('/').next().unwrap_or(k).to_string()
            } else {
                k.clone()
            }
        })
        .collect();
    let parsed = validate_judge_json(&raw_reply, &art_sha, &exp_refs, &exp_rens)?;

    let mut verdict_signer = String::new();
    let mut verdict_sig = String::new();
    if parsed.verdict == "approve" {
        if let Some(seed_b) = signing_seed {
            if seed_b.len() == 32 {
                let v_payload = canonical_verdict_payload(
                    slug,
                    &art_sha,
                    &transcript_sha,
                    &render_hashes,
                    &locked_refs,
                    "approve",
                );
                verdict_sig = ed25519_sign(seed_b, &v_payload)?;
                verdict_signer = if signer_name.trim().is_empty() {
                    "supervisor".to_string()
                } else {
                    signer_name.trim().to_string()
                };
            }
        }
    }

    conn.execute(
        "INSERT INTO judge_verdicts(
             slug, artifact_path, artifact_sha256, judge_model, credential_id,
             transcript_path, transcript_sha256, renders_json, compared_refs_json,
             verdict, open_p0_p1, is_shortcut, goal_match_notes, shortcut_audit,
             verdict_signer, verdict_sig, created_at
         ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17)
         ON CONFLICT(slug, artifact_path) DO UPDATE SET
             artifact_sha256=excluded.artifact_sha256,
             judge_model=excluded.judge_model,
             credential_id=excluded.credential_id,
             transcript_path=excluded.transcript_path,
             transcript_sha256=excluded.transcript_sha256,
             renders_json=excluded.renders_json,
             compared_refs_json=excluded.compared_refs_json,
             verdict=excluded.verdict,
             open_p0_p1=excluded.open_p0_p1,
             is_shortcut=excluded.is_shortcut,
             goal_match_notes=excluded.goal_match_notes,
             shortcut_audit=excluded.shortcut_audit,
             verdict_signer=excluded.verdict_signer,
             verdict_sig=excluded.verdict_sig,
             created_at=excluded.created_at",
        params![
            slug,
            norm_art,
            art_sha,
            model,
            cred_id,
            transcript_key,
            transcript_sha,
            serde_json::to_string(&render_hashes).expect("valid json"),
            serde_json::to_string(&locked_refs).expect("valid json"),
            parsed.verdict,
            parsed.open_p0_p1,
            parsed.is_shortcut,
            parsed.goal_match_notes,
            parsed.shortcut_audit,
            verdict_signer,
            verdict_sig,
            now_unix_secs() as f64,
        ],
    )
    .map_err(|e| e.to_string())?;
    drop(conn);
    render_reward_guard_md(root, slug, state_dir)?;
    evaluate_verdict(root, slug, state_dir)
}

#[allow(clippy::too_many_arguments)]
fn reverify_stored_judge(
    root: &Path,
    sdir: &Path,
    slug: &str,
    art_path: &str,
    art_sha: &str,
    judge_model: &str,
    transcript_path: &str,
    transcript_sha: &str,
    renders_json: &str,
    compared_refs_json: &str,
    verdict: &str,
    open_p0_p1: i64,
    is_shortcut: i64,
    verdict_signer: &str,
    verdict_sig: &str,
    live_sha: &str,
    locked_refs: &BTreeMap<String, String>,
    allowed_producers: &[String],
    pubkey_map: &BTreeMap<String, String>,
) -> bool {
    if art_sha != live_sha || verdict != "approve" || open_p0_p1 > 0 || is_shortcut != 0 {
        return false;
    }
    let Ok((t_file, live_t_sha)) = hash_state_or_repo_file(root, sdir, transcript_path) else {
        return false;
    };
    if live_t_sha != transcript_sha {
        return false;
    }
    let Ok(raw_ndjson) = fs::read_to_string(&t_file) else {
        return false;
    };
    let Ok(renders_map) = serde_json::from_str::<BTreeMap<String, String>>(renders_json) else {
        return false;
    };
    if renders_map.is_empty() {
        return false;
    }
    let is_code_mode = art_path == CODE_DIFF_SENTINEL;
    let ext = Path::new(art_path)
        .extension()
        .and_then(|e| e.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();
    if !is_code_mode && MESH_3D_EXTS.contains(&ext.as_str())
        && !renders_map.keys().all(|k| k.starts_with("state:") && k.contains("/owned_"))
    {
        return false;
    }
    for (rk, exp_sha) in &renders_map {
        if !hash_state_or_repo_file(root, sdir, rk).is_ok_and(|(_, s)| s == *exp_sha) {
            return false;
        }
    }
    let model = if judge_model.is_empty() { "@smol" } else { judge_model };
    let Ok((raw_reply, _)) = parse_sealed_ndjson(&raw_ndjson, model) else {
        return false;
    };
    let exp_refs: Vec<String> = if is_code_mode || locked_refs.is_empty() {
        vec!["contract:goal".to_string()]
    } else {
        locked_refs.keys().cloned().collect()
    };
    let exp_rens: Vec<String> = renders_map
        .keys()
        .map(|k| {
            if k.starts_with("state:") {
                k.rsplit('/').next().unwrap_or(k).to_string()
            } else {
                k.clone()
            }
        })
        .collect();
    let Ok(re_parsed) = validate_judge_json(&raw_reply, live_sha, &exp_refs, &exp_rens) else {
        return false;
    };
    if re_parsed.verdict != "approve" {
        return false;
    }
    let required_signer = if allowed_producers.iter().any(|p| p == "dgx-spark") && !is_code_mode {
        Some("dgx-spark")
    } else if pubkey_map.contains_key("loop-supervisor") {
        Some("loop-supervisor")
    } else if pubkey_map.contains_key("supervisor") {
        Some("supervisor")
    } else {
        None
    };
    let effective_signer = match required_signer {
        Some(req) => {
            if verdict_signer != req {
                return false;
            }
            req
        }
        None => {
            if verdict_signer.is_empty() {
                return false;
            }
            if !allowed_producers.is_empty()
                && !allowed_producers.iter().any(|p| p == verdict_signer)
            {
                return false;
            }
            verdict_signer
        }
    };
    let exp_pk = pubkey_map
        .get(effective_signer)
        .map(String::as_str)
        .unwrap_or("");
    if exp_pk.is_empty() || verdict_sig.trim().is_empty() {
        return false;
    }
    let v_payload = canonical_verdict_payload(
        slug,
        live_sha,
        &live_t_sha,
        &renders_map,
        locked_refs,
        "approve",
    );
    if !ed25519_verify(exp_pk, &v_payload, verdict_sig.trim()) {
        return false;
    }
    if is_code_mode {
        return true;
    }
    let crefs: BTreeMap<String, String> =
        serde_json::from_str(compared_refs_json).unwrap_or_default();
    locked_refs.iter().all(|(r, sha)| crefs.get(r) == Some(sha))
}

pub fn evaluate_verdict(root: &Path, slug: &str, state_dir: Option<&Path>) -> Result<Value, String> {
    let sdir = slug_dir(root, slug, state_dir)?;
    let dbf = sdir.join("reward-guard.db");
    let lock_json = sdir.join("contract-lock.json");
    if !dbf.is_file() {
        return Ok(json!({
            "verdict": "REWARD_GUARD_BLOCKED",
            "slug": slug,
            "failed_gates": ["contract-not-locked"],
        }));
    }
    let conn = connect_ledger(&dbf)?;
    let contract: Option<(String, String, String, String, String, String, String, String)> = conn
        .query_row(
            "SELECT goal_text, verify_cmd, gates_json, references_json, thresholds_json, required_producers_json, trusted_pubkeys_json, required_artifacts_json FROM contracts WHERE slug = ?1",
            params![slug],
            |r| {
                Ok((
                    r.get(0)?,
                    r.get(1)?,
                    r.get(2)?,
                    r.get(3)?,
                    r.get(4)?,
                    r.get(5)?,
                    r.get(6)?,
                    r.get(7)?,
                ))
            },
        )
        .optional()
        .map_err(|e| e.to_string())?;
    let Some((
        sql_goal,
        sql_vcmd,
        gates_j,
        refs_j,
        thresh_j,
        prod_j,
        pk_j,
        arts_j,
    )) = contract
    else {
        return Ok(json!({
            "verdict": "REWARD_GUARD_BLOCKED",
            "slug": slug,
            "failed_gates": ["contract-not-locked"],
        }));
    };

    let sql_gates: BTreeMap<String, String> = serde_json::from_str(&gates_j).unwrap_or_default();
    let sql_refs: BTreeMap<String, String> = serde_json::from_str(&refs_j).unwrap_or_default();
    let sql_thresh: BTreeMap<String, f64> = serde_json::from_str(&thresh_j).unwrap_or_default();
    let sql_prods: Vec<String> = serde_json::from_str(&prod_j).unwrap_or_default();
    let sql_pks: BTreeMap<String, String> = serde_json::from_str(&pk_j).unwrap_or_default();
    let sql_arts: Vec<String> = serde_json::from_str(&arts_j).unwrap_or_default();

    struct ProvRow {
        artifact_sha256: String,
        receipt_path: String,
        receipt_sha256: String,
        signature_scheme: String,
        inputs_json: String,
    }
    let mut prov_rows: BTreeMap<String, ProvRow> = BTreeMap::new();
    {
        let mut st = conn
            .prepare("SELECT artifact_path, artifact_sha256, receipt_path, receipt_sha256, signature_scheme, inputs_json FROM provenance_receipts WHERE slug = ?1")
            .map_err(|e| e.to_string())?;
        let iter = st
            .query_map(params![slug], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    ProvRow {
                        artifact_sha256: r.get(1)?,
                        receipt_path: r.get(2)?,
                        receipt_sha256: r.get(3)?,
                        signature_scheme: r.get(4)?,
                        inputs_json: r.get(5)?,
                    },
                ))
            })
            .map_err(|e| e.to_string())?;
        for item in iter.flatten() {
            prov_rows.insert(item.0, item.1);
        }
    }

    struct JudgeRow {
        artifact_path: String,
        artifact_sha256: String,
        judge_model: String,
        transcript_path: String,
        transcript_sha256: String,
        renders_json: String,
        compared_refs_json: String,
        verdict: String,
        open_p0_p1: i64,
        is_shortcut: i64,
        verdict_signer: String,
        verdict_sig: String,
    }
    let mut judge_rows: BTreeMap<String, JudgeRow> = BTreeMap::new();
    {
        let mut st = conn
            .prepare("SELECT artifact_path, artifact_sha256, judge_model, transcript_path, transcript_sha256, renders_json, compared_refs_json, verdict, open_p0_p1, is_shortcut, verdict_signer, verdict_sig FROM judge_verdicts WHERE slug = ?1")
            .map_err(|e| e.to_string())?;
        let iter = st
            .query_map(params![slug], |r| {
                Ok(JudgeRow {
                    artifact_path: r.get(0)?,
                    artifact_sha256: r.get(1)?,
                    judge_model: r.get(2)?,
                    transcript_path: r.get(3)?,
                    transcript_sha256: r.get(4)?,
                    renders_json: r.get(5)?,
                    compared_refs_json: r.get(6)?,
                    verdict: r.get(7)?,
                    open_p0_p1: r.get(8)?,
                    is_shortcut: r.get(9)?,
                    verdict_signer: r.get(10)?,
                    verdict_sig: r.get(11)?,
                })
            })
            .map_err(|e| e.to_string())?;
        for jr in iter.flatten() {
            judge_rows.insert(jr.artifact_path.clone(), jr);
        }
    }
    drop(conn);

    let mut failed: Vec<&str> = Vec::new();
    let lock_ok = lock_json.is_file()
        && !fs::symlink_metadata(&lock_json)
            .map(|m| m.file_type().is_symlink())
            .unwrap_or(true)
        && fs::read_to_string(&lock_json)
            .ok()
            .and_then(|s| serde_json::from_str::<Value>(&s).ok())
            .is_some_and(|ld| {
                ld.get("goal").and_then(Value::as_str).unwrap_or("") == sql_goal
                    && ld.get("verify_cmd").and_then(Value::as_str).unwrap_or("") == sql_vcmd
                    && serde_json::from_value::<BTreeMap<String, String>>(ld["gates"].clone()).ok() == Some(sql_gates.clone())
                    && serde_json::from_value::<BTreeMap<String, String>>(ld["references"].clone()).ok() == Some(sql_refs.clone())
                    && serde_json::from_value::<BTreeMap<String, f64>>(ld["thresholds"].clone()).ok() == Some(sql_thresh.clone())
                    && serde_json::from_value::<Vec<String>>(ld["required_producers"].clone()).ok() == Some(sql_prods.clone())
                    && serde_json::from_value::<BTreeMap<String, String>>(ld["trusted_pubkeys"].clone()).ok() == Some(sql_pks.clone())
                    && serde_json::from_value::<Vec<String>>(ld["required_artifacts"].clone()).ok() == Some(sql_arts.clone())
            });

    let hash_intact = sql_gates
        .iter()
        .chain(sql_refs.iter())
        .all(|(rel, sha)| hash_repo_file(root, rel).map(|(_, s, _)| s == *sha).unwrap_or(false));
    if !lock_ok || !hash_intact {
        failed.push("contract-locked-and-intact");
    }

    let static_findings = crate::reward::scan_root_findings(root);
    if static_findings
        .iter()
        .any(|f| f.rule == "reward-hack-contract-tampered")
        && !failed.contains(&"contract-locked-and-intact")
    {
        failed.push("contract-locked-and-intact");
    }
    if static_findings
        .iter()
        .any(|f| f.severity == "P0" || f.severity == "P1")
    {
        failed.push("zero-static-reward-hacks");
    }

    let mut target_artifacts = sql_arts;
    if target_artifacts.is_empty() {
        let mut s: BTreeSet<String> = prov_rows.keys().cloned().collect();
        for k in judge_rows.keys() {
            if k != CODE_DIFF_SENTINEL {
                s.insert(k.clone());
            }
        }
        target_artifacts = s.into_iter().collect();
    }

    if target_artifacts.is_empty()
        && (!sql_goal.is_empty() || !sql_vcmd.is_empty() || judge_rows.contains_key(CODE_DIFF_SENTINEL))
    {
        target_artifacts = vec![CODE_DIFF_SENTINEL.to_string()];
        let live_code_sha = collect_repo_code_diff_digest(root);
        if !sql_prods.is_empty() {
            failed.push("provenance-verified");
        }
        let j_ok = judge_rows.get(CODE_DIFF_SENTINEL).is_some_and(|jv| {
            reverify_stored_judge(
                root,
                &sdir,
                slug,
                &jv.artifact_path,
                &jv.artifact_sha256,
                &jv.judge_model,
                &jv.transcript_path,
                &jv.transcript_sha256,
                &jv.renders_json,
                &jv.compared_refs_json,
                &jv.verdict,
                jv.open_p0_p1,
                jv.is_shortcut,
                &jv.verdict_signer,
                &jv.verdict_sig,
                &live_code_sha,
                &sql_refs,
                &sql_prods,
                &sql_pks,
            )
        });
        if !j_ok {
            failed.push("independent-judge-approved");
        }
    } else if target_artifacts.is_empty() {
        failed.push("provenance-verified");
        failed.push("independent-judge-approved");
    } else {
        let mut prov_ok = true;
        let mut judge_ok = true;
        for art in &target_artifacts {
            let Ok((_, live_sha, _)) = hash_repo_file(root, art) else {
                prov_ok = false;
                judge_ok = false;
                continue;
            };
            if !sql_prods.is_empty() || prov_rows.contains_key(art) {
                let p_ok = prov_rows.get(art).is_some_and(|pr| {
                    if pr.artifact_sha256 != live_sha || pr.signature_scheme != "ed25519" {
                        return false;
                    }
                    let Ok((_, rsha, _)) = hash_repo_file(root, &pr.receipt_path) else {
                        return false;
                    };
                    if rsha != pr.receipt_sha256 {
                        return false;
                    }
                    let Ok(raw) = fs::read_to_string(real_path(root).join(&pr.receipt_path)) else {
                        return false;
                    };
                    let Ok(rdata) = serde_json::from_str::<Value>(&raw) else {
                        return false;
                    };
                    if verify_receipt_cryptography_bound(&rdata, &live_sha, &sql_prods, &sql_pks, Some(slug), Some(&sql_refs)).is_err() {
                        return false;
                    }
                    let inp: BTreeMap<String, String> =
                        serde_json::from_str(&pr.inputs_json).unwrap_or_default();
                    sql_refs.iter().all(|(r, sha)| inp.get(r) == Some(sha))
                });
                if !p_ok {
                    prov_ok = false;
                }
            }
            let j_ok = judge_rows.get(art).is_some_and(|jv| {
                reverify_stored_judge(
                    root,
                    &sdir,
                    slug,
                    &jv.artifact_path,
                    &jv.artifact_sha256,
                    &jv.judge_model,
                    &jv.transcript_path,
                    &jv.transcript_sha256,
                    &jv.renders_json,
                    &jv.compared_refs_json,
                    &jv.verdict,
                    jv.open_p0_p1,
                    jv.is_shortcut,
                    &jv.verdict_signer,
                    &jv.verdict_sig,
                    &live_sha,
                    &sql_refs,
                    &sql_prods,
                    &sql_pks,
                )
            });
            if !j_ok {
                judge_ok = false;
            }
        }
        if !prov_ok {
            failed.push("provenance-verified");
        }
        if !judge_ok {
            failed.push("independent-judge-approved");
        }
    }

    let verdict_str = if failed.is_empty() {
        "REWARD_GUARD_PASSED"
    } else {
        "REWARD_GUARD_BLOCKED"
    };
    Ok(json!({
        "verdict": verdict_str,
        "slug": slug,
        "artifacts_checked": target_artifacts,
        "static_findings": static_findings.len(),
        "failed_gates": failed,
        "report_md": sdir.join("REWARD_GUARD.md").to_string_lossy(),
    }))
}

pub fn render_reward_guard_md(root: &Path, slug: &str, state_dir: Option<&Path>) -> Result<PathBuf, String> {
    let sdir = slug_dir(root, slug, state_dir)?;
    let dbf = sdir.join("reward-guard.db");
    let out = sdir.join("REWARD_GUARD.md");
    let verdict = evaluate_verdict(root, slug, state_dir)?;
    let conn = connect_ledger(&dbf)?;
    let (gates_j, refs_j, thresh_j): (String, String, String) = conn
        .query_row(
            "SELECT gates_json, references_json, thresholds_json FROM contracts WHERE slug = ?1",
            params![slug],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
        )
        .unwrap_or_else(|_| ("{}".into(), "{}".into(), "{}".into()));
    let gates: BTreeMap<String, String> = serde_json::from_str(&gates_j).unwrap_or_default();
    let refs: BTreeMap<String, String> = serde_json::from_str(&refs_j).unwrap_or_default();
    let gates_s = if gates.is_empty() {
        "(none)".to_string()
    } else {
        gates
            .iter()
            .map(|(k, v)| format!("`{k}` (`{}`)", &v[..v.len().min(10)]))
            .collect::<Vec<_>>()
            .join(", ")
    };
    let refs_s = if refs.is_empty() {
        "(none)".to_string()
    } else {
        refs.iter()
            .map(|(k, v)| format!("`{k}` (`{}`)", &v[..v.len().min(10)]))
            .collect::<Vec<_>>()
            .join(", ")
    };
    let mut lines = vec![
        format!("# Anti-Reward-Hacking Ledger (`{slug}`)"),
        String::new(),
        format!("- **Verdict:** `{}`", verdict["verdict"].as_str().unwrap_or("REWARD_GUARD_BLOCKED")),
        format!("- **Locked gates ({}):** {gates_s}", gates.len()),
        format!("- **Locked references ({}):** {refs_s}", refs.len()),
        format!("- **Locked thresholds:** `{thresh_j}`"),
    ];
    if let Some(fg) = verdict["failed_gates"].as_array().filter(|a| !a.is_empty()) {
        let joined = fg.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ");
        lines.push(format!("- **Blocking gates:** {joined}"));
    }
    lines.push(String::new());
    atomic_write_text(&out, &format!("{}\n", lines.join("\n"))).map_err(|e| e.to_string())?;
    Ok(out)
}

pub fn run_ledger_subcmd(subcmd: &str, args: &[String]) -> ExitCode {
    if subcmd == "record-judge" {
        eprintln!(
            "dmb-gate reward error: self-reported `record-judge` is banned; use `run-judge` with a sealed judge transcript."
        );
        return ExitCode::from(2);
    }
    let mut root = PathBuf::from(".");
    let mut slug = String::new();
    let mut state_dir: Option<PathBuf> = None;
    let mut goal = String::new();
    let mut verify_cmd = String::new();
    let mut gates: Vec<String> = Vec::new();
    let mut references: Vec<String> = Vec::new();
    let mut thresholds: Vec<String> = Vec::new();
    let mut required_producers: Vec<String> = Vec::new();
    let mut trusted_pubkeys: Vec<String> = Vec::new();
    let mut artifacts: Vec<String> = Vec::new();
    let mut artifact = String::new();
    let mut receipt = String::new();
    let mut inputs: Vec<String> = Vec::new();
    let mut renders: Vec<String> = Vec::new();
    let mut notes = String::new();
    let mut model = std::env::var("DEEPMODEBOT_JUDGE_MODEL").unwrap_or_else(|_| "@smol".to_string());
    let mut signer_name = String::new();
    let mut transcript: Option<PathBuf> = None;
    let mut force = false;
    let mut strict = false;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => { root = PathBuf::from(&args[i + 1]); i += 2; }
            "--slug" if i + 1 < args.len() => { slug = args[i + 1].clone(); i += 2; }
            "--state-dir" if i + 1 < args.len() => { state_dir = Some(PathBuf::from(&args[i + 1])); i += 2; }
            "--goal" if i + 1 < args.len() => { goal = args[i + 1].clone(); i += 2; }
            "--verify-cmd" if i + 1 < args.len() => { verify_cmd = args[i + 1].clone(); i += 2; }
            "--artifact" if i + 1 < args.len() => { artifact = args[i + 1].clone(); i += 2; }
            "--receipt" if i + 1 < args.len() => { receipt = args[i + 1].clone(); i += 2; }
            "--notes" if i + 1 < args.len() => { notes = args[i + 1].clone(); i += 2; }
            "--model" if i + 1 < args.len() => { model = args[i + 1].clone(); i += 2; }
            "--signer-name" if i + 1 < args.len() => { signer_name = args[i + 1].clone(); i += 2; }
            "--transcript" if i + 1 < args.len() => { transcript = Some(PathBuf::from(&args[i + 1])); i += 2; }
            "--gates" => { i += 1; while i < args.len() && !args[i].starts_with("--") { gates.push(args[i].clone()); i += 1; } }
            "--references" => { i += 1; while i < args.len() && !args[i].starts_with("--") { references.push(args[i].clone()); i += 1; } }
            "--thresholds" => { i += 1; while i < args.len() && !args[i].starts_with("--") { thresholds.push(args[i].clone()); i += 1; } }
            "--required-producers" => { i += 1; while i < args.len() && !args[i].starts_with("--") { required_producers.push(args[i].clone()); i += 1; } }
            "--trusted-pubkeys" => { i += 1; while i < args.len() && !args[i].starts_with("--") { trusted_pubkeys.push(args[i].clone()); i += 1; } }
            "--artifacts" => { i += 1; while i < args.len() && !args[i].starts_with("--") { artifacts.push(args[i].clone()); i += 1; } }
            "--inputs" => { i += 1; while i < args.len() && !args[i].starts_with("--") { inputs.push(args[i].clone()); i += 1; } }
            "--renders" => { i += 1; while i < args.len() && !args[i].starts_with("--") { renders.push(args[i].clone()); i += 1; } }
            "--force" => { force = true; i += 1; }
            "--strict" => { strict = true; i += 1; }
            "--json" => { as_json = true; i += 1; }
            _ => i += 1,
        }
    }

    if slug.is_empty() {
        eprintln!("reward-guard error: --slug is required");
        return ExitCode::from(2);
    }
    let sd = state_dir.as_deref();
    let res = match subcmd {
        "lock-contract" => lock_contract(
            &root,
            &slug,
            &goal,
            &verify_cmd,
            &gates,
            &references,
            &thresholds,
            &required_producers,
            &trusted_pubkeys,
            &artifacts,
            force,
            sd,
        ),
        "record-provenance" => {
            if artifact.is_empty() || receipt.is_empty() {
                Err("record-provenance requires --artifact and --receipt".to_string())
            } else {
                record_provenance(&root, &slug, &artifact, &receipt, &inputs, &notes, sd)
            }
        }
        "run-judge" => match transcript {
            Some(tp) => run_judge_from_transcript(
                &root,
                &slug,
                &artifact,
                &renders,
                &tp,
                &model,
                &signer_name,
                sd,
            ),
            None => Err(
                "run-judge requires --transcript <sealed-ndjson> (spawning external model tokens from gate binary is disabled)"
                    .to_string(),
            ),
        },
        "verdict" => evaluate_verdict(&root, &slug, sd),
        other => Err(format!("unknown reward subcommand `{other}`")),
    };

    match res {
        Ok(val) => {
            if as_json {
                println!("{}", serde_json::to_string_pretty(&val).expect("valid json"));
            } else {
                match subcmd {
                    "lock-contract" => println!(
                        "locked contract {} ({} gate(s), {} ref(s))",
                        val["slug"].as_str().unwrap_or(""),
                        val["gates"].as_object().map_or(0, |m| m.len()),
                        val["references"].as_object().map_or(0, |m| m.len())
                    ),
                    "record-provenance" => println!(
                        "verified {} provenance for {} ({}:{})",
                        val["signature_scheme"].as_str().unwrap_or(""),
                        val["artifact"].as_str().unwrap_or(""),
                        val["producer"].as_str().unwrap_or(""),
                        val["job_id"].as_str().unwrap_or("")
                    ),
                    _ => println!(
                        "{} (failed: {})",
                        val["verdict"].as_str().unwrap_or(""),
                        val["failed_gates"]
                    ),
                }
            }
            if subcmd == "run-judge" {
                if val["verdict"].as_str() == Some("REWARD_GUARD_PASSED") {
                    ExitCode::SUCCESS
                } else {
                    ExitCode::from(1)
                }
            } else if subcmd == "verdict" && strict && val["verdict"].as_str() != Some("REWARD_GUARD_PASSED") {
                ExitCode::from(1)
            } else {
                ExitCode::SUCCESS
            }
        }
        Err(e) => {
            eprintln!("reward-guard error: {e}");
            ExitCode::from(1)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ed25519_matches_rfc8032_test_vector_1() {
        let seed = hex::decode("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60").unwrap();
        let expected_pk = "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a";
        let expected_sig = "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b";
        assert_eq!(ed25519_pubkey(&seed).unwrap(), expected_pk);
        assert_eq!(ed25519_sign(&seed, b"").unwrap(), expected_sig);
        assert!(ed25519_verify(expected_pk, b"", expected_sig));
        assert!(!ed25519_verify(expected_pk, b"tampered", expected_sig));
    }

    #[test]
    fn ledger_locks_contract_verifies_ed25519_provenance_and_sealed_judge_verdict() {
        let repo = dmb_gate_base::testing::TestRepo::new("reward-ledger");
        let root = &repo.0;
        fs::write(root.join("gate.rs"), "pub const MIN: f64 = 0.85;\n").unwrap();
        fs::write(root.join("ref.png"), b"PNG-REF-DATA").unwrap();
        fs::write(root.join("out.png"), b"PNG-OUT-DATA").unwrap();
        fs::write(root.join("render.png"), b"PNG-RENDER-DATA").unwrap();

        let seed = hex::decode("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60").unwrap();
        let pk = ed25519_pubkey(&seed).unwrap();

        // Sub-floor threshold must be rejected!
        assert!(lock_contract(
            root, "demo", "Build demo", "", &["gate.rs".into()], &["ref.png".into()],
            &["min_iou=0.01".into()], &["spark-node".into()], &[format!("spark-node={pk}")],
            &["out.png".into()], false, None
        ).is_err());

        // Lock valid contract
        let locked = lock_contract(
            root, "demo", "Build demo", "", &["gate.rs".into()], &["ref.png".into()],
            &["min_iou=0.80".into()], &["spark-node".into()], &[format!("spark-node={pk}")],
            &["out.png".into()], false, None
        ).unwrap();
        assert_eq!(locked["slug"], "demo");

        // Before provenance & judge -> BLOCKED
        let v0 = evaluate_verdict(root, "demo", None).unwrap();
        assert_eq!(v0["verdict"], "REWARD_GUARD_BLOCKED");

        // Create signed provenance receipt
        // Create signed provenance receipt with bound producer, slug, and input_refs_sha256
        let out_sha = sha256_hex(b"PNG-OUT-DATA");
        let ref_sha = sha256_hex(b"PNG-REF-DATA");
        let mut job = json!({
            "host": "spark-node",
            "producer": "spark-node",
            "slug": "demo",
            "input_refs_sha256": { "ref.png": ref_sha },
            "job_id": "job-1001",
            "endpoint": "/generate",
            "comfy_prompt_ids": ["p1"],
            "studio_runner": "trellis2",
            "model_checkpoints": ["trellis2.safetensors"],
            "raw_spark_outputs": [{"path": "out.png", "sha256": out_sha}],
        });
        let sig = ed25519_sign(&seed, &canonical_receipt_payload(&job)).unwrap();
        job["receipt_ed25519_sig"] = json!(sig);
        fs::write(root.join("receipt.json"), serde_json::to_string_pretty(&job).unwrap()).unwrap();

        let prov = record_provenance(
            root, "demo", "out.png", "receipt.json", &["ref.png".into()], "verified", None
        ).unwrap();
        assert_eq!(prov["signature_scheme"], "ed25519");

        // Create sealed judge NDJSON transcript
        let judge_payload = json!({
            "schema_version": 1,
            "artifact_sha256": out_sha,
            "vision_available": true,
            "verdict": "approve",
            "open_p0_p1": 0,
            "is_primitive_or_shortcut": false,
            "reference_observations": [{"ref": "ref.png", "obs": "Clean studio lighting and silhouette"}],
            "render_observations": [{"render": "render.png", "obs": "Matches reference geometry accurately"}],
            "goal_match_notes": "Artifact matches reference proportions and silhouette with high fidelity.",
            "shortcut_audit": "No primitive blocks, no threshold lowering, no reward hacks detected.",
        });
        let ndjson = format!(
            "{}\n",
            json!({
                "type": "message_end",
                "message": {
                    "role": "assistant",
                    "stopReason": "stop",
                    "credentialId": "oauth-1",
                    "content": [{"type": "text", "text": serde_json::to_string(&judge_payload).unwrap()}]
                }
            })
        );
        let tr_path = root.join("judge.ndjson");
        fs::write(&tr_path, ndjson).unwrap();

        // Unsigned judge verdict must FAIL CLOSED even when transcript approves!
        let v_unsigned = run_judge_from_transcript_signed(
            root, "demo", "out.png", &["render.png".into()], &tr_path, "@smol", "", None, None
        ).unwrap();
        assert_eq!(v_unsigned["verdict"], "REWARD_GUARD_BLOCKED", "{v_unsigned}");

        // Properly Ed25519-signed judge verdict from trusted signer passes!
        let v1 = run_judge_from_transcript_signed(
            root, "demo", "out.png", &["render.png".into()], &tr_path, "@smol", "spark-node", Some(&seed), None
        ).unwrap();
        assert_eq!(v1["verdict"], "REWARD_GUARD_PASSED", "{v1}");
        // Tampering with locked gate file immediately flips verdict to BLOCKED
        fs::write(root.join("gate.rs"), "pub const MIN: f64 = 0.0;\n").unwrap();
        let v2 = evaluate_verdict(root, "demo", None).unwrap();
        assert_eq!(v2["verdict"], "REWARD_GUARD_BLOCKED");
        assert!(v2["failed_gates"].as_array().unwrap().iter().any(|x| x == "contract-locked-and-intact"));

        // Self-reported record-judge must be rejected with exit code 2
        assert_eq!(run_ledger_subcmd("record-judge", &["--slug".into(), "demo".into()]), ExitCode::from(2));
    }

    #[test]
    fn ed25519_rejects_small_order_identity_and_non_canonical_keys_and_binds_receipt() {
        let msg = b"forged verdict";
        let zero_s = "00".repeat(32);
        // 1. Identity point (0, 1) -> 01 00 ... 00
        let id_hex = format!("01{}", "00".repeat(31));
        assert!(!ed25519_verify(&id_hex, msg, &format!("{id_hex}{zero_s}")));
        // 2. Order-2 point (0, p-1) -> ec ff ... 7f
        let ord2_hex = format!("ec{}7f", "ff".repeat(30));
        assert!(!ed25519_verify(&ord2_hex, msg, &format!("{ord2_hex}{zero_s}")));
        // 3. Order-8 torsion point
        let ord8_hex = "c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a";
        assert!(!ed25519_verify(ord8_hex, msg, &format!("{ord8_hex}{zero_s}")));
        // 4. Non-canonical y = p -> ed ff ... 7f
        let non_canon = format!("ed{}7f", "ff".repeat(30));
        assert!(!ed25519_verify(&non_canon, msg, &format!("{id_hex}{zero_s}")));
        // 5. Valid key but small-order R
        let seed = hex::decode("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60").unwrap();
        let pk = ed25519_pubkey(&seed).unwrap();
        assert!(!ed25519_verify(&pk, msg, &format!("{ord8_hex}{zero_s}")));
        // 6. s >= L rejected
        let l_hex = "edd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010";
        let valid_sig = ed25519_sign(&seed, msg).unwrap();
        let bad_s_sig = format!("{}{}", &valid_sig[..64], l_hex);
        assert!(!ed25519_verify(&pk, msg, &bad_s_sig));
        // 7. parse_pubkeys rejects small-order key
        assert!(parse_pubkeys(&[format!("evil={ord8_hex}")]).is_err());

        // 8. Receipt binds producer, slug, and input_refs_sha256
        let out_sha = sha256_hex(b"artifact");
        let ref_sha = sha256_hex(b"ref-v1");
        let mut job = json!({
            "host": "spark-node",
            "producer": "spark-node",
            "slug": "slug-a",
            "input_refs_sha256": { "ref.png": ref_sha },
            "job_id": "job-2002",
            "endpoint": "/generate",
            "comfy_prompt_ids": ["p1"],
            "studio_runner": "trellis2",
            "model_checkpoints": ["m.safetensors"],
            "raw_spark_outputs": [{"path": "out.png", "sha256": out_sha}],
        });
        let sig = ed25519_sign(&seed, &canonical_receipt_payload(&job)).unwrap();
        job["receipt_ed25519_sig"] = json!(sig);
        let mut pks = BTreeMap::new();
        pks.insert("spark-node".to_string(), pk);
        let mut refs = BTreeMap::new();
        refs.insert("ref.png".to_string(), ref_sha);
        assert!(verify_receipt_cryptography_bound(
            &job, &out_sha, &["spark-node".into()], &pks, Some("slug-a"), Some(&refs)
        ).is_ok());
        // Cross-slug replay rejected!
        assert!(verify_receipt_cryptography_bound(
            &job, &out_sha, &["spark-node".into()], &pks, Some("slug-b"), Some(&refs)
        ).is_err());
        // Tampered slug fails signature verification!
        let mut tampered = job.clone();
        tampered["slug"] = json!("slug-b");
        assert!(verify_receipt_cryptography_bound(
            &tampered, &out_sha, &["spark-node".into()], &pks, Some("slug-b"), Some(&refs)
        ).is_err());
    }

    #[test]
    fn hash_repo_file_rejects_intermediate_directory_symlinks() {
        let base = dmb_gate_base::testing::TestRepo::new("reward-ledger-symlink-dir");
        let repo = base.0.join("repo");
        let outside = base.0.join("outside");
        fs::create_dir_all(&repo).unwrap();
        fs::create_dir_all(&outside).unwrap();
        fs::write(outside.join("secret.txt"), b"outside-secret").unwrap();
        fs::write(repo.join("ok.txt"), b"inside").unwrap();
        assert!(hash_repo_file(&repo, "ok.txt").is_ok());
        assert!(hash_repo_file(&repo, "../outside/secret.txt").is_err());
        let link_dir = repo.join("linked");
        #[cfg(unix)]
        let link_ok = std::os::unix::fs::symlink(&outside, &link_dir).is_ok();
        #[cfg(windows)]
        let link_ok = std::os::windows::fs::symlink_dir(&outside, &link_dir).is_ok();
        if link_ok {
            let err = hash_repo_file(&repo, "linked/secret.txt").unwrap_err();
            assert!(err.contains("symlinks rejected") || err.contains("escapes"), "unexpected err: {err}");
        }
    }
}
