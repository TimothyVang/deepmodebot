use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use dmb_core::crypto::sha256_hex;
use dmb_core::paths::{atomic_write_text, home_dir};
use dmb_core::process::{run_cmd, which};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

// ============================================================================
// Part 1: Weight-Space Programming (`dl wsp`) — pure-Rust tensor/SVD/edits
// ============================================================================

#[derive(Debug, Clone, PartialEq)]
pub struct Tensor {
    pub shape: Vec<usize>,
    pub data: Vec<f32>,
}

impl Tensor {
    pub fn zeros(shape: Vec<usize>) -> Self {
        let n: usize = shape
            .iter()
            .try_fold(1usize, |acc, &d| acc.checked_mul(d))
            .unwrap_or(0);
        Self {
            shape,
            data: vec![0.0; n],
        }
    }

    pub fn size(&self) -> usize {
        self.data.len()
    }

    pub fn ndim(&self) -> usize {
        self.shape.len()
    }

    pub fn mean(&self) -> f64 {
        if self.data.is_empty() {
            return 0.0;
        }
        self.data.iter().map(|&x| x as f64).sum::<f64>() / self.data.len() as f64
    }

    pub fn std(&self) -> f64 {
        if self.data.is_empty() {
            return 0.0;
        }
        let m = self.mean();
        let var = self
            .data
            .iter()
            .map(|&x| (x as f64 - m).powi(2))
            .sum::<f64>()
            / self.data.len() as f64;
        var.sqrt()
    }

    pub fn absmax(&self) -> f64 {
        self.data
            .iter()
            .map(|&x| (x as f64).abs())
            .fold(0.0f64, f64::max)
    }

    pub fn zero_pct(&self) -> f64 {
        if self.data.is_empty() {
            return 0.0;
        }
        let z = self.data.iter().filter(|&&x| x == 0.0).count();
        100.0 * (z as f64) / (self.data.len() as f64)
    }

    pub fn l2_norm(&self) -> f64 {
        self.data
            .iter()
            .map(|&x| (x as f64) * (x as f64))
            .sum::<f64>()
            .sqrt()
    }

    pub fn sha16(&self) -> String {
        let mut bytes = Vec::with_capacity(self.data.len() * 4);
        for &v in &self.data {
            bytes.extend_from_slice(&v.to_le_bytes());
        }
        sha256_hex(&bytes)[..16].to_string()
    }

    pub fn transpose_2d(&self) -> Result<Self, String> {
        if self.shape.len() != 2 {
            return Err(format!("transpose_2d requires 2D tensor, got {:?}", self.shape));
        }
        let (r, c) = (self.shape[0], self.shape[1]);
        let total = r
            .checked_mul(c)
            .ok_or_else(|| format!("transpose_2d shape overflow: {:?}", self.shape))?;
        if self.data.len() != total {
            return Err(format!(
                "transpose_2d data length {} does not match shape {:?}",
                self.data.len(),
                self.shape
            ));
        }
        let mut out = vec![0.0f32; total];
        for i in 0..r {
            for j in 0..c {
                out[j * r + i] = self.data[i * c + j];
            }
        }
        Ok(Self {
            shape: vec![c, r],
            data: out,
        })
    }
}

fn f16_to_f32(bits: u16) -> f32 {
    let sign = ((bits >> 15) as u32) << 31;
    let exp = ((bits >> 10) & 0x1F) as i32;
    let frac = (bits & 0x03FF) as u32;
    if exp == 0 {
        if frac == 0 {
            return f32::from_bits(sign);
        }
        let mut f = frac;
        let mut e = -14i32;
        while (f & 0x0400) == 0 {
            f <<= 1;
            e -= 1;
        }
        let mant = (f & 0x03FF) << 13;
        let exp32 = ((e + 127) as u32) << 23;
        f32::from_bits(sign | exp32 | mant)
    } else if exp == 31 {
        let mant = frac << 13;
        f32::from_bits(sign | (0xFF << 23) | mant)
    } else {
        let exp32 = ((exp - 15 + 127) as u32) << 23;
        let mant = frac << 13;
        f32::from_bits(sign | exp32 | mant)
    }
}

fn bf16_to_f32(bits: u16) -> f32 {
    f32::from_bits((bits as u32) << 16)
}

fn parse_safetensors_shape(name: &str, meta: &Value) -> Result<(Vec<usize>, usize), String> {
    let shape_arr = meta
        .get("shape")
        .and_then(Value::as_array)
        .ok_or_else(|| format!("missing or invalid shape array for {name}"))?;
    let mut shape: Vec<usize> = Vec::with_capacity(shape_arr.len());
    for dim_v in shape_arr {
        let dim_u64 = dim_v
            .as_u64()
            .ok_or_else(|| format!("non-u64 shape dimension {dim_v} for {name}"))?;
        let dim = usize::try_from(dim_u64)
            .map_err(|_| format!("shape dimension overflow for {name}"))?;
        shape.push(dim);
    }
    let elem_count = shape
        .iter()
        .try_fold(1usize, |acc, &d| acc.checked_mul(d))
        .ok_or_else(|| format!("shape element count overflow for {name}"))?;
    Ok((shape, elem_count))
}

fn parse_safetensors_slice<'a>(
    name: &str,
    meta: &Value,
    data_base: usize,
    bytes: &'a [u8],
) -> Result<&'a [u8], String> {
    let offsets = meta
        .get("data_offsets")
        .and_then(Value::as_array)
        .ok_or_else(|| format!("missing data_offsets for {name}"))?;
    if offsets.len() != 2 {
        return Err(format!("invalid data_offsets for {name}"));
    }
    let rel_start = offsets[0]
        .as_u64()
        .ok_or_else(|| format!("non-u64 start data_offset for {name}"))
        .and_then(|v| usize::try_from(v).map_err(|_| format!("start data_offset overflow for {name}")))?;
    let rel_end = offsets[1]
        .as_u64()
        .ok_or_else(|| format!("non-u64 end data_offset for {name}"))
        .and_then(|v| usize::try_from(v).map_err(|_| format!("end data_offset overflow for {name}")))?;
    let start = data_base
        .checked_add(rel_start)
        .ok_or_else(|| format!("data_offset start addition overflow for {name}"))?;
    let end = data_base
        .checked_add(rel_end)
        .ok_or_else(|| format!("data_offset end addition overflow for {name}"))?;
    if end > bytes.len() || start > end {
        return Err(format!("data_offsets out of bounds for {name}"));
    }
    Ok(&bytes[start..end])
}

fn decode_safetensors_values(name: &str, dtype: &str, slice: &[u8]) -> Result<Vec<f32>, String> {
    match dtype {
        "F32" => Ok(slice
            .chunks_exact(4)
            .map(|c| f32::from_le_bytes([c[0], c[1], c[2], c[3]]))
            .collect()),
        "F64" => Ok(slice
            .chunks_exact(8)
            .map(|c| f64::from_le_bytes([c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7]]) as f32)
            .collect()),
        "F16" => Ok(slice
            .chunks_exact(2)
            .map(|c| f16_to_f32(u16::from_le_bytes([c[0], c[1]])))
            .collect()),
        "BF16" => Ok(slice
            .chunks_exact(2)
            .map(|c| bf16_to_f32(u16::from_le_bytes([c[0], c[1]])))
            .collect()),
        "I32" => Ok(slice
            .chunks_exact(4)
            .map(|c| i32::from_le_bytes([c[0], c[1], c[2], c[3]]) as f32)
            .collect()),
        "I64" => Ok(slice
            .chunks_exact(8)
            .map(|c| i64::from_le_bytes([c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7]]) as f32)
            .collect()),
        other => Err(format!("unsupported safetensors dtype {other:?} for {name}")),
    }
}

fn parse_safetensors_entry(
    name: &str,
    meta: &Value,
    data_base: usize,
    bytes: &[u8],
) -> Result<Tensor, String> {
    let dtype = meta.get("dtype").and_then(Value::as_str).unwrap_or("");
    let elem_bytes: usize = match dtype {
        "F32" | "I32" => 4,
        "F64" | "I64" => 8,
        "F16" | "BF16" => 2,
        other => return Err(format!("unsupported safetensors dtype {other:?} for {name}")),
    };
    let (shape, elem_count) = parse_safetensors_shape(name, meta)?;
    let expected_bytes = elem_count
        .checked_mul(elem_bytes)
        .ok_or_else(|| format!("tensor byte length overflow for {name}"))?;
    let slice = parse_safetensors_slice(name, meta, data_base, bytes)?;
    if slice.len() != expected_bytes {
        return Err(format!(
            "tensor {name} byte length {} does not match shape {:?} * {} ({})",
            slice.len(),
            shape,
            elem_bytes,
            expected_bytes
        ));
    }
    let data = decode_safetensors_values(name, dtype, slice)?;
    Ok(Tensor { shape, data })
}

pub fn load_safetensors(path: &Path) -> Result<BTreeMap<String, Tensor>, String> {
    let bytes = fs::read(path)
        .map_err(|e| format!("failed reading {}: {e}", path.display()))?;
    if bytes.len() < 8 {
        return Err("safetensors file too short".into());
    }
    let header_len_bytes: [u8; 8] = bytes[0..8]
        .try_into()
        .map_err(|_| "safetensors header prefix invalid".to_string())?;
    let header_len_u64 = u64::from_le_bytes(header_len_bytes);
    let header_len = usize::try_from(header_len_u64)
        .map_err(|_| "safetensors header length exceeds platform usize".to_string())?;
    let data_base = 8usize
        .checked_add(header_len)
        .ok_or_else(|| "safetensors header length overflow".to_string())?;
    if data_base > bytes.len() {
        return Err("safetensors header exceeds file length".into());
    }
    let header: Value = serde_json::from_slice(&bytes[8..data_base])
        .map_err(|e| format!("invalid safetensors JSON header: {e}"))?;
    let Some(obj) = header.as_object() else {
        return Err("safetensors header is not a JSON object".into());
    };
    let mut out = BTreeMap::new();
    for (name, meta) in obj {
        if name == "__metadata__" {
            continue;
        }
        out.insert(name.clone(), parse_safetensors_entry(name, meta, data_base, &bytes)?);
    }
    Ok(out)
}

pub fn write_safetensors(path: &Path, weights: &BTreeMap<String, Tensor>) -> Result<(), String> {
    let mut header = serde_json::Map::new();
    let mut payload: Vec<u8> = Vec::new();
    for (name, t) in weights {
        let start = payload.len();
        for &v in &t.data {
            payload.extend_from_slice(&v.to_le_bytes());
        }
        let end = payload.len();
        header.insert(
            name.clone(),
            json!({
                "dtype": "F32",
                "shape": t.shape,
                "data_offsets": [start, end],
            }),
        );
    }
    let header_bytes = serde_json::to_vec(&Value::Object(header)).expect("valid json");
    let mut file_bytes = Vec::with_capacity(8 + header_bytes.len() + payload.len());
    file_bytes.extend_from_slice(&(header_bytes.len() as u64).to_le_bytes());
    file_bytes.extend_from_slice(&header_bytes);
    file_bytes.extend_from_slice(&payload);
    if let Some(p) = path.parent() {
        fs::create_dir_all(p).map_err(|e| format!("mkdir failed: {e}"))?;
    }
    fs::write(path, file_bytes).map_err(|e| format!("write failed: {e}"))
}

fn parse_json_tensor(val: &Value) -> Result<Tensor, String> {
    fn infer_shape(v: &Value, shape: &mut Vec<usize>) {
        if let Some(arr) = v.as_array() {
            shape.push(arr.len());
            if let Some(first) = arr.first() {
                infer_shape(first, shape);
            }
        }
    }
    fn flatten(v: &Value, out: &mut Vec<f32>) -> Result<(), String> {
        if let Some(arr) = v.as_array() {
            for item in arr {
                flatten(item, out)?;
            }
            Ok(())
        } else if let Some(n) = v.as_f64() {
            out.push(n as f32);
            Ok(())
        } else {
            Err("non-numeric element in JSON tensor".into())
        }
    }
    let mut shape = Vec::new();
    infer_shape(val, &mut shape);
    let mut data = Vec::new();
    flatten(val, &mut data)?;
    let expected: usize = shape
        .iter()
        .try_fold(1usize, |acc, &d| acc.checked_mul(d))
        .ok_or_else(|| format!("JSON tensor shape overflow: {shape:?}"))?;
    if data.len() != expected {
        return Err(format!("ragged JSON tensor: shape {shape:?} expects {expected} values, got {}", data.len()));
    }
    Ok(Tensor { shape, data })
}

pub fn load_weights(path: &Path) -> Result<BTreeMap<String, Tensor>, String> {
    if path.is_dir() {
        let mut out = BTreeMap::new();
        let mut entries: Vec<PathBuf> = fs::read_dir(path)
            .map_err(|e| format!("cannot read dir {}: {e}", path.display()))?
            .flatten()
            .map(|e| e.path())
            .collect();
        entries.sort();
        for p in entries {
            let ext = p.extension().and_then(|s| s.to_str()).unwrap_or("");
            if ext == "safetensors" {
                out.extend(load_safetensors(&p)?);
            } else if ext == "json" && p.file_name().and_then(|s| s.to_str()) != Some("config.json") {
                if let Ok(m) = load_weights(&p) {
                    out.extend(m);
                }
            }
        }
        if out.is_empty() {
            return Err(format!("no .safetensors or weight .json files in {}", path.display()));
        }
        return Ok(out);
    }
    let ext = path
        .extension()
        .and_then(|s| s.to_str())
        .map(|s| s.to_ascii_lowercase())
        .unwrap_or_default();
    match ext.as_str() {
        "safetensors" => load_safetensors(path),
        "json" => {
            let raw = fs::read_to_string(path)
                .map_err(|e| format!("failed reading {}: {e}", path.display()))?;
            let val: Value = serde_json::from_str(&raw)
                .map_err(|e| format!("invalid JSON {}: {e}", path.display()))?;
            let Some(obj) = val.as_object() else {
                return Err("weight JSON must be an object mapping names to arrays".into());
            };
            let mut out = BTreeMap::new();
            for (k, v) in obj {
                out.insert(k.clone(), parse_json_tensor(v)?);
            }
            Ok(out)
        }
        _ => Err(format!("unsupported checkpoint format: {}", path.display())),
    }
}

/// Exact singular values of a 2D matrix via symmetric Jacobi eigendecomposition of Gram matrix.
pub fn spectrum(m: &Tensor, top_k: Option<usize>) -> Result<Vec<f64>, String> {
    if m.shape.len() != 2 {
        return Err(format!("spectrum requires 2D tensor, got {:?}", m.shape));
    }
    let (r, c) = (m.shape[0], m.shape[1]);
    if r == 0 || c == 0 {
        return Ok(Vec::new());
    }
    // Build smaller Gram matrix: n x n where n = min(r, c)
    let n = r.min(c);
    let mut g = vec![0.0f64; n * n];
    if r <= c {
        for i in 0..r {
            for j in i..r {
                let mut sum = 0.0f64;
                for k in 0..c {
                    sum += (m.data[i * c + k] as f64) * (m.data[j * c + k] as f64);
                }
                g[i * n + j] = sum;
                g[j * n + i] = sum;
            }
        }
    } else {
        for i in 0..c {
            for j in i..c {
                let mut sum = 0.0f64;
                for k in 0..r {
                    sum += (m.data[k * c + i] as f64) * (m.data[k * c + j] as f64);
                }
                g[i * n + j] = sum;
                g[j * n + i] = sum;
            }
        }
    }

    // Cyclic Jacobi diagonalization on symmetric n x n Gram matrix
    let max_sweeps = 64;
    for _ in 0..max_sweeps {
        let mut max_off = 0.0f64;
        for p in 0..n {
            for q in (p + 1)..n {
                let apq = g[p * n + q];
                if apq.abs() > max_off {
                    max_off = apq.abs();
                }
                if apq.abs() < 1e-14 {
                    continue;
                }
                let app = g[p * n + p];
                let aqq = g[q * n + q];
                let tau = (aqq - app) / (2.0 * apq);
                let t = if tau >= 0.0 {
                    1.0 / (tau + (1.0 + tau * tau).sqrt())
                } else {
                    -1.0 / (-tau + (1.0 + tau * tau).sqrt())
                };
                let cs = 1.0 / (1.0 + t * t).sqrt();
                let sn = t * cs;

                g[p * n + p] = app - t * apq;
                g[q * n + q] = aqq + t * apq;
                g[p * n + q] = 0.0;
                g[q * n + p] = 0.0;
                for k in 0..n {
                    if k != p && k != q {
                        let gkp = g[k * n + p];
                        let gkq = g[k * n + q];
                        let np = cs * gkp - sn * gkq;
                        let nq = sn * gkp + cs * gkq;
                        g[k * n + p] = np;
                        g[p * n + k] = np;
                        g[k * n + q] = nq;
                        g[q * n + k] = nq;
                    }
                }
            }
        }
        if max_off < 1e-12 {
            break;
        }
    }

    let mut svals: Vec<f64> = (0..n).map(|i| g[i * n + i].max(0.0).sqrt()).collect();
    svals.sort_by(|a, b| b.partial_cmp(a).unwrap_or(std::cmp::Ordering::Equal));
    if let Some(k) = top_k {
        svals.truncate(k);
    }
    Ok(svals)
}

pub fn eff_rank(m: &Tensor) -> Result<f64, String> {
    let s = spectrum(m, None)?;
    let sum_s2: f64 = s.iter().map(|&v| v * v).sum();
    let sum_s4: f64 = s.iter().map(|&v| v.powi(4)).sum();
    Ok((sum_s2 * sum_s2) / sum_s4.max(1e-30))
}

pub fn summarize_weights(weights: &BTreeMap<String, Tensor>, ranks: bool, max_svd: usize) -> String {
    let mut lines = vec![format!(
        "{:<48} {:>16} {:>9} {:>9} {:>9} {:>6} {:>8}",
        "name", "shape", "mean", "std", "absmax", "zero%", "effrank"
    )];
    let mut total = 0usize;
    for (k, v) in weights {
        total += v.size();
        let er = if ranks && v.ndim() == 2 && v.shape[0].max(v.shape[1]) <= max_svd {
            eff_rank(v)
                .map(|r| format!("{r:8.1}"))
                .unwrap_or_default()
        } else {
            String::new()
        };
        let shape_s = format!(
            "({})",
            v.shape
                .iter()
                .map(|d| d.to_string())
                .collect::<Vec<_>>()
                .join(", ")
        );
        let name_cut: String = k.chars().take(48).collect();
        lines.push(format!(
            "{name_cut:<48} {shape_s:>16} {:9.4} {:9.4} {:9.4} {:6.1} {er:>8}",
            v.mean(),
            v.std(),
            v.absmax(),
            v.zero_pct()
        ));
    }
    lines.push(format!("total parameters: {total}"));
    lines.join("\n")
}

pub fn ascii_grid(values: &[f64], rows: usize, cols: usize, chars: &str) -> Result<String, String> {
    if values.len() != rows * cols {
        return Err(format!(
            "ascii_grid shape ({rows}, {cols}) does not match {} values",
            values.len()
        ));
    }
    let palette: Vec<char> = chars.chars().collect();
    if palette.is_empty() {
        return Err("empty palette".into());
    }
    let vmax = values
        .iter()
        .map(|v| v.abs())
        .fold(0.0f64, f64::max)
        + 1e-12;
    let mut out = Vec::with_capacity(rows);
    for r in 0..rows {
        let mut line = String::with_capacity(cols * 2);
        for c in 0..cols {
            let norm = values[r * cols + c].abs() / vmax;
            let idx = ((norm * (palette.len() - 1) as f64).round() as usize)
                .min(palette.len() - 1);
            line.push(palette[idx]);
            line.push(palette[idx]);
        }
        out.push(line);
    }
    Ok(out.join("\n"))
}

pub fn matmul(a: &Tensor, b: &Tensor) -> Result<Tensor, String> {
    if a.shape.len() != 2 || b.shape.len() != 2 || a.shape[1] != b.shape[0] {
        return Err(format!(
            "incompatible shapes for matmul: {:?} x {:?}",
            a.shape, b.shape
        ));
    }
    let (m, k, n) = (a.shape[0], a.shape[1], b.shape[1]);
    let mut out = vec![0.0f32; m * n];
    for i in 0..m {
        for p in 0..k {
            let aip = a.data[i * k + p] as f64;
            for j in 0..n {
                out[i * n + j] += (aip * (b.data[p * n + j] as f64)) as f32;
            }
        }
    }
    Ok(Tensor {
        shape: vec![m, n],
        data: out,
    })
}

pub fn composition(ov1: &Tensor, qk2: &Tensor, kind: &str) -> Result<f64, String> {
    let prod = match kind {
        "K" => matmul(qk2, &ov1.transpose_2d()?)?,
        "Q" | "V" => matmul(ov1, qk2)?,
        other => return Err(format!("invalid composition kind {other:?}")),
    };
    let denom = ov1.l2_norm() * qk2.l2_norm() + 1e-30;
    Ok(prod.l2_norm() / denom)
}

pub fn unit_direction(acts_a: &Tensor, acts_b: &Tensor) -> Result<Vec<f32>, String> {
    if acts_a.shape.len() != 2 || acts_b.shape.len() != 2 || acts_a.shape[1] != acts_b.shape[1] {
        return Err("acts_a and acts_b must be 2D with matching hidden dimension".into());
    }
    let d = acts_a.shape[1];
    let na = acts_a.shape[0].max(1) as f64;
    let nb = acts_b.shape[0].max(1) as f64;
    let mut diff = vec![0.0f64; d];
    for r in 0..acts_a.shape[0] {
        for c in 0..d {
            diff[c] += acts_a.data[r * d + c] as f64 / na;
        }
    }
    for r in 0..acts_b.shape[0] {
        for c in 0..d {
            diff[c] -= acts_b.data[r * d + c] as f64 / nb;
        }
    }
    let norm = diff.iter().map(|v| v * v).sum::<f64>().sqrt() + 1e-30;
    Ok(diff.into_iter().map(|v| (v / norm) as f32).collect())
}

pub fn ablate_direction(
    w: &Tensor,
    u: &[f32],
    alpha: f32,
    units: Option<&[usize]>,
    layout: &str,
) -> Result<Tensor, String> {
    if w.shape.len() != 2 {
        return Err("ablate_direction requires 2D weight matrix".into());
    }
    let unorm = u.iter().map(|&x| (x as f64) * (x as f64)).sum::<f64>().sqrt();
    if unorm < 1e-12 {
        return Err("direction vector u has near-zero norm".into());
    }
    let u_unit: Vec<f64> = u.iter().map(|&x| (x as f64) / unorm).collect();
    let (rows, cols) = (w.shape[0], w.shape[1]);
    let mut out = w.clone();

    if layout == "out_in" {
        if u_unit.len() != rows {
            return Err(format!("u len {} != rows {rows}", u_unit.len()));
        }
        let allowed: Option<HashSet<usize>> = units.map(|s| s.iter().copied().collect());
        for j in 0..cols {
            if allowed.as_ref().is_some_and(|set| !set.contains(&j)) {
                continue;
            }
            let mut proj = 0.0f64;
            for i in 0..rows {
                proj += u_unit[i] * (w.data[i * cols + j] as f64);
            }
            for i in 0..rows {
                out.data[i * cols + j] -= (alpha as f64 * u_unit[i] * proj) as f32;
            }
        }
    } else {
        if u_unit.len() != cols {
            return Err(format!("u len {} != cols {cols}", u_unit.len()));
        }
        let allowed: Option<HashSet<usize>> = units.map(|s| s.iter().copied().collect());
        for i in 0..rows {
            if allowed.as_ref().is_some_and(|set| !set.contains(&i)) {
                continue;
            }
            let mut proj = 0.0f64;
            for j in 0..cols {
                proj += (w.data[i * cols + j] as f64) * u_unit[j];
            }
            for j in 0..cols {
                out.data[i * cols + j] -= (alpha as f64 * proj * u_unit[j]) as f32;
            }
        }
    }
    Ok(out)
}

pub fn ablate_units(w: &Tensor, units: &[usize], layout: &str, scale: f32) -> Result<Tensor, String> {
    if w.shape.len() != 2 {
        return Err("ablate_units requires 2D weight matrix".into());
    }
    let (rows, cols) = (w.shape[0], w.shape[1]);
    let mut out = w.clone();
    if layout == "out_in" {
        for &j in units {
            if j < cols {
                for i in 0..rows {
                    out.data[i * cols + j] *= scale;
                }
            }
        }
    } else {
        for &i in units {
            if i < rows {
                for j in 0..cols {
                    out.data[i * cols + j] *= scale;
                }
            }
        }
    }
    Ok(out)
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct EditStat {
    pub tensor: String,
    pub changed: usize,
    pub size: usize,
    pub rel_change: f64,
    pub sha_base: String,
    pub sha_edit: String,
    pub why: String,
}

pub struct EditSession {
    pub base: BTreeMap<String, Tensor>,
    pub edits: BTreeMap<String, Tensor>,
    pub why: BTreeMap<String, String>,
    pub forbidden: BTreeSet<String>,
    pub allow_scalar: bool,
}

impl EditSession {
    pub fn new(
        base: BTreeMap<String, Tensor>,
        forbidden: impl IntoIterator<Item = String>,
        allow_scalar: bool,
    ) -> Self {
        Self {
            base,
            edits: BTreeMap::new(),
            why: BTreeMap::new(),
            forbidden: forbidden.into_iter().collect(),
            allow_scalar,
        }
    }

    pub fn save_edit(&mut self, name: &str, arr: Tensor, why: &str) -> Result<EditStat, String> {
        let b = self
            .base
            .get(name)
            .ok_or_else(|| format!("unknown tensor {name}"))?;
        if self.forbidden.contains(name) {
            return Err(format!("{name} is out of scope for edits"));
        }
        if arr.shape != b.shape {
            return Err(format!("shape {:?} != {:?}", arr.shape, b.shape));
        }
        if !arr.data.iter().all(|v| v.is_finite()) {
            return Err("non-finite values".into());
        }
        if !self.allow_scalar {
            let mut first_ratio: Option<f64> = None;
            let mut all_same = true;
            let mut has_nz = false;
            for (&a, &bv) in arr.data.iter().zip(&b.data) {
                if bv != 0.0 {
                    has_nz = true;
                    let r = (a as f64) / (bv as f64);
                    match first_ratio {
                        None => first_ratio = Some(r),
                        Some(fr) => {
                            if (r - fr).abs() > 1e-5 * fr.abs().max(1.0) {
                                all_same = false;
                                break;
                            }
                        }
                    }
                } else if a.abs() > 1e-6 {
                    all_same = false;
                    break;
                }
            }
            if has_nz
                && all_same
                && first_ratio.is_some_and(|r| (r - 1.0).abs() > 1e-5)
            {
                return Err(
                    "whole-tensor scaling is a global knob, not a targeted edit".into(),
                );
            }
        }
        self.edits.insert(name.to_string(), arr);
        self.why.insert(name.to_string(), why.to_string());
        self.stat(name)
    }

    pub fn stat(&self, name: &str) -> Result<EditStat, String> {
        let a = self
            .edits
            .get(name)
            .ok_or_else(|| format!("no edit for {name}"))?;
        let b = self
            .base
            .get(name)
            .ok_or_else(|| format!("unknown tensor {name}"))?;
        let mut changed = 0usize;
        let mut diff_sq = 0.0f64;
        for (&av, &bv) in a.data.iter().zip(&b.data) {
            let d = (av as f64) - (bv as f64);
            if d != 0.0 {
                changed += 1;
                diff_sq += d * d;
            }
        }
        Ok(EditStat {
            tensor: name.to_string(),
            changed,
            size: b.size(),
            rel_change: diff_sq.sqrt() / (b.l2_norm() + 1e-30),
            sha_base: b.sha16(),
            sha_edit: a.sha16(),
            why: self.why.get(name).cloned().unwrap_or_default(),
        })
    }

    pub fn manifest(&self) -> Value {
        let per: Vec<EditStat> = self
            .edits
            .keys()
            .filter_map(|k| self.stat(k).ok())
            .collect();
        let total: usize = self.base.values().map(Tensor::size).sum();
        let changed: usize = per.iter().map(|s| s.changed).sum();
        json!({
            "tensors": per,
            "changed": changed,
            "total": total,
            "changed_share": (changed as f64) / (total.max(1) as f64),
        })
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BudgetState {
    pub total: i64,
    pub used: i64,
    pub log: Vec<Value>,
}

pub struct Budget {
    path: PathBuf,
    pub state: BudgetState,
}

impl Budget {
    pub fn open(workdir: &Path, total: i64) -> Result<Self, String> {
        fs::create_dir_all(workdir)
            .map_err(|e| format!("failed creating {}: {e}", workdir.display()))?;
        let path = workdir.join("budget.json");
        let state = if path.is_file() {
            let raw = fs::read_to_string(&path)
                .map_err(|e| format!("failed reading budget: {e}"))?;
            serde_json::from_str(&raw).map_err(|e| format!("invalid budget JSON: {e}"))?
        } else {
            let s = BudgetState {
                total,
                used: 0,
                log: Vec::new(),
            };
            atomic_write_text(&path, &dmb_core::json::to_pretty(&s))
                .map_err(|e| format!("failed writing budget: {e}"))?;
            s
        };
        Ok(Self { path, state })
    }

    pub fn remaining(&self) -> i64 {
        self.state.total - self.state.used
    }

    pub fn spend(&mut self, kind: &str, note: &str) -> Result<i64, String> {
        if self.remaining() <= 0 {
            return Err("forward-pass budget exhausted: make the final choice".into());
        }
        self.state.used += 1;
        let k = self.state.used;
        self.state.log.push(json!({
            "k": k,
            "kind": kind,
            "note": note,
            "t": dmb_core::time::now_iso8601(),
        }));
        atomic_write_text(&self.path, &dmb_core::json::to_pretty(&self.state))
            .map_err(|e| format!("failed saving budget: {e}"))?;
        Ok(k)
    }

    pub fn refund(&mut self, reason: &str) -> Result<(), String> {
        if self.state.used <= 0 {
            return Err("cannot refund: budget used is already 0".into());
        }
        self.state.used -= 1;
        self.state.log.push(json!({"refund": reason}));
        atomic_write_text(&self.path, &dmb_core::json::to_pretty(&self.state))
            .map_err(|e| format!("failed saving budget: {e}"))
    }
}

fn log_comb(n: usize, k: usize) -> f64 {
    let mut sum = 0.0f64;
    let k = k.min(n - k);
    for i in 1..=k {
        sum += ((n - k + i) as f64).ln() - (i as f64).ln();
    }
    sum
}

pub fn paired_stats(original: &[f64], edited: &[f64]) -> Result<Value, String> {
    if original.len() != edited.len() {
        return Err("pair the items: same problems, same order".into());
    }
    let n = original.len();
    if n == 0 {
        return Err("empty sample list".into());
    }
    if original.iter().any(|v| !v.is_finite()) || edited.iter().any(|v| !v.is_finite()) {
        return Err("sample values must be finite numbers".into());
    }
    let o_mean = original.iter().sum::<f64>() / n as f64;
    let e_mean = edited.iter().sum::<f64>() / n as f64;
    let diffs: Vec<f64> = original
        .iter()
        .zip(edited)
        .map(|(o, e)| e - o)
        .collect();
    let gain = diffs.iter().sum::<f64>() / n as f64;
    let se = if n > 1 {
        let var = diffs.iter().map(|d| (d - gain).powi(2)).sum::<f64>() / (n - 1) as f64;
        (var / n as f64).sqrt()
    } else {
        0.0
    };
    let rescues = original
        .iter()
        .zip(edited)
        .filter(|(&o, &e)| o < 0.5 && e >= 0.5)
        .count();
    let losses = original
        .iter()
        .zip(edited)
        .filter(|(&o, &e)| o >= 0.5 && e < 0.5)
        .count();
    let m = rescues + losses;
    let mcnemar_p = if m == 0 {
        1.0
    } else {
        let k = rescues.min(losses);
        let mut tail = 0.0f64;
        let denom = (m as f64) * 2.0f64.ln();
        for i in 0..=k {
            tail += (log_comb(m, i) - denom).exp();
        }
        (2.0 * tail).min(1.0)
    };
    let z = if se > 0.0 { Some(gain / se) } else { None };
    Ok(json!({
        "n": n,
        "original": o_mean,
        "edited": e_mean,
        "gain": gain,
        "se": se,
        "z": z,
        "rescues": rescues,
        "losses": losses,
        "mcnemar_p": mcnemar_p,
    }))
}

// ============================================================================
// Part 2: HuggingFace model card/config pass auditor (`dl hf-passes`)
// ============================================================================

pub fn audit_hf_model_dir(dir: &Path) -> Result<Value, String> {
    let cfg_path = dir.join("config.json");
    if !cfg_path.is_file() {
        return Err(format!("missing config.json in {}", dir.display()));
    }
    let cfg: Value = serde_json::from_str(
        &fs::read_to_string(&cfg_path).map_err(|e| format!("failed reading config.json: {e}"))?,
    )
    .map_err(|e| format!("invalid config.json: {e}"))?;

    let model_type = cfg
        .get("model_type")
        .and_then(Value::as_str)
        .unwrap_or("unknown");
    let block_path = match model_type {
        "gpt2" | "gpt_bigcode" | "falcon" => "transformer.h",
        "gpt_neox" => "gpt_neox.layers",
        "qwen3_vl" | "llava" | "paligemma" => "model.language_model.layers",
        _ => "model.layers",
    };
    let hidden = cfg.get("hidden_size").and_then(Value::as_u64).unwrap_or(0);
    let layers = cfg
        .get("num_hidden_layers")
        .and_then(Value::as_u64)
        .unwrap_or(0);
    let q_heads = cfg
        .get("num_attention_heads")
        .and_then(Value::as_u64)
        .unwrap_or(0);
    let kv_heads = cfg
        .get("num_key_value_heads")
        .and_then(Value::as_u64)
        .unwrap_or(q_heads);
    let vocab = cfg.get("vocab_size").and_then(Value::as_u64).unwrap_or(0);
    let dtype = cfg
        .get("torch_dtype")
        .and_then(Value::as_str)
        .unwrap_or("unknown");

    let tok_cfg = dir.join("tokenizer_config.json");
    let has_chat_template = fs::read_to_string(&tok_cfg)
        .ok()
        .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        .is_some_and(|v| v.get("chat_template").is_some_and(|ct| !ct.is_null()));

    let mut card_license: Option<String> = None;
    let mut card_warnings: Vec<String> = Vec::new();
    let readme = dir.join("README.md");
    if readme.is_file() {
        if let Ok(txt) = fs::read_to_string(&readme) {
            let norm = txt.replace("\r\n", "\n");
            if let Some(rest) = norm.strip_prefix("---\n") {
                if let Some(end) = rest.find("\n---\n") {
                    if let Ok(yaml) = serde_yaml::from_str::<serde_yaml::Value>(&rest[..end]) {
                        card_license = yaml
                            .get("license")
                            .and_then(serde_yaml::Value::as_str)
                            .map(String::from);
                    }
                }
            } else {
                card_warnings.push("README.md model card is missing YAML frontmatter".into());
            }
        }
    } else {
        card_warnings.push("missing README.md model card".into());
    }
    if card_license.is_none() {
        card_warnings.push("model card does not declare a license".into());
    }

    let safetensors_count = fs::read_dir(dir)
        .ok()
        .map(|rd| {
            rd.flatten()
                .filter(|e| e.path().extension().and_then(|s| s.to_str()) == Some("safetensors"))
                .count()
        })
        .unwrap_or(0);

    Ok(json!({
        "dir": dir.to_string_lossy(),
        "model_type": model_type,
        "block_path": block_path,
        "torch_dtype": dtype,
        "hidden_size": hidden,
        "num_hidden_layers": layers,
        "num_attention_heads": q_heads,
        "num_key_value_heads": kv_heads,
        "gqa_ratio": if kv_heads > 0 { q_heads / kv_heads } else { 0 },
        "vocab_size": vocab,
        "has_chat_template": has_chat_template,
        "safetensors_shards": safetensors_count,
        "card_license": card_license,
        "warnings": card_warnings,
        "ok": hidden > 0 && layers > 0,
    }))
}

pub fn run_dl(args: &[String]) -> ExitCode {
    if args.is_empty() || matches!(args[0].as_str(), "-h" | "--help" | "help") {
        println!(
            "Usage:\n\
  dmb dl wsp inspect <checkpoint.safetensors|weights.json|dir> [--no-ranks] [--json]\n\
  dmb dl wsp stats --orig 1,0,1 --edited 1,1,1 [--json]\n\
  dmb dl wsp budget <workdir> <init|spend|refund|status> [--total N] [--kind K] [--note N]\n\
  dmb dl hf-passes <model-dir> [--json]"
        );
        return ExitCode::SUCCESS;
    }

    match args[0].as_str() {
        "wsp" => {
            let sub = args.get(1).map(String::as_str).unwrap_or("help");
            let rest = if args.len() > 2 { &args[2..] } else { &[] };
            match sub {
                "inspect" => {
                    let mut target = String::new();
                    let mut ranks = true;
                    let mut as_json = false;
                    for a in rest {
                        match a.as_str() {
                            "--no-ranks" => ranks = false,
                            "--json" => as_json = true,
                            s if !s.starts_with('-') && target.is_empty() => target = s.to_string(),
                            _ => {}
                        }
                    }
                    if target.is_empty() {
                        eprintln!("dl wsp inspect: missing checkpoint path");
                        return ExitCode::from(2);
                    }
                    match load_weights(Path::new(&target)) {
                        Ok(weights) => {
                            if as_json {
                                let rows: Vec<Value> = weights
                                    .iter()
                                    .map(|(k, v)| {
                                        let er = if ranks && v.ndim() == 2 && v.shape[0].max(v.shape[1]) <= 1024 {
                                            eff_rank(v).ok()
                                        } else {
                                            None
                                        };
                                        json!({
                                            "name": k,
                                            "shape": v.shape,
                                            "size": v.size(),
                                            "mean": v.mean(),
                                            "std": v.std(),
                                            "absmax": v.absmax(),
                                            "zero_pct": v.zero_pct(),
                                            "eff_rank": er,
                                            "sha16": v.sha16(),
                                        })
                                    })
                                    .collect();
                                println!("{}", dmb_core::json::to_pretty(&json!({"tensors": rows})));
                            } else {
                                println!("{}", summarize_weights(&weights, ranks, 1024));
                            }
                            ExitCode::SUCCESS
                        }
                        Err(e) => {
                            eprintln!("dl wsp inspect: {e}");
                            ExitCode::FAILURE
                        }
                    }
                }
                "stats" => {
                    let mut orig_s = String::new();
                    let mut edit_s = String::new();
                    let mut i = 0;
                    while i < rest.len() {
                        match rest[i].as_str() {
                            "--orig" if i + 1 < rest.len() => {
                                orig_s = rest[i + 1].clone();
                                i += 2;
                            }
                            "--edited" if i + 1 < rest.len() => {
                                edit_s = rest[i + 1].clone();
                                i += 2;
                            }
                            _ => i += 1,
                        }
                    }
                    let parse_vec = |s: &str, flag: &str| -> Result<Vec<f64>, String> {
                        let mut out = Vec::new();
                        for raw in s.split(',') {
                            let t = raw.trim();
                            if t.is_empty() {
                                continue;
                            }
                            let v = t
                                .parse::<f64>()
                                .map_err(|_| format!("invalid float {t:?} in {flag}"))?;
                            if !v.is_finite() {
                                return Err(format!("non-finite float {t:?} in {flag}"));
                            }
                            out.push(v);
                        }
                        Ok(out)
                    };
                    let orig_v = match parse_vec(&orig_s, "--orig") {
                        Ok(v) => v,
                        Err(e) => {
                            eprintln!("dl wsp stats: {e}");
                            return ExitCode::from(2);
                        }
                    };
                    let edit_v = match parse_vec(&edit_s, "--edited") {
                        Ok(v) => v,
                        Err(e) => {
                            eprintln!("dl wsp stats: {e}");
                            return ExitCode::from(2);
                        }
                    };
                    match paired_stats(&orig_v, &edit_v) {
                        Ok(v) => {
                            println!("{}", dmb_core::json::to_pretty(&v));
                            ExitCode::SUCCESS
                        }
                        Err(e) => {
                            eprintln!("dl wsp stats: {e}");
                            ExitCode::FAILURE
                        }
                    }
                }
                "budget" => {
                    let Some(workdir) = rest.first() else {
                        eprintln!("dl wsp budget: missing <workdir>");
                        return ExitCode::from(2);
                    };
                    let action = rest.get(1).map(String::as_str).unwrap_or("status");
                    let mut total = 10i64;
                    let mut kind = "generate".to_string();
                    let mut note = String::new();
                    let mut i = 2;
                    while i < rest.len() {
                        match rest[i].as_str() {
                            "--total" if i + 1 < rest.len() => {
                                total = rest[i + 1].parse().unwrap_or(10);
                                i += 2;
                            }
                            "--kind" if i + 1 < rest.len() => {
                                kind = rest[i + 1].clone();
                                i += 2;
                            }
                            "--note" if i + 1 < rest.len() => {
                                note = rest[i + 1].clone();
                                i += 2;
                            }
                            _ => i += 1,
                        }
                    }
                    let mut b = match Budget::open(Path::new(workdir), total) {
                        Ok(b) => b,
                        Err(e) => {
                            eprintln!("dl wsp budget: {e}");
                            return ExitCode::FAILURE;
                        }
                    };
                    let res = match action {
                        "spend" => b.spend(&kind, &note).map(|k| json!({"spent": k, "remaining": b.remaining()})),
                        "refund" => b.refund(&note).map(|()| json!({"refunded": true, "remaining": b.remaining()})),
                        _ => Ok(json!({"total": b.state.total, "used": b.state.used, "remaining": b.remaining()})),
                    };
                    match res {
                        Ok(v) => {
                            println!("{}", dmb_core::json::to_pretty(&v));
                            ExitCode::SUCCESS
                        }
                        Err(e) => {
                            eprintln!("dl wsp budget: {e}");
                            ExitCode::FAILURE
                        }
                    }
                }
                _ => {
                    println!("Usage: dmb dl wsp <inspect|stats|budget> ...");
                    ExitCode::SUCCESS
                }
            }
        }
        "hf-passes" => {
            let mut dir = String::new();
            let mut as_json = false;
            for a in &args[1..] {
                if a == "--json" {
                    as_json = true;
                } else if !a.starts_with('-') && dir.is_empty() {
                    dir = a.clone();
                }
            }
            if dir.is_empty() {
                eprintln!("dl hf-passes: missing <model-dir>");
                return ExitCode::from(2);
            }
            match audit_hf_model_dir(Path::new(&dir)) {
                Ok(rep) => {
                    if as_json {
                        println!("{}", dmb_core::json::to_pretty(&rep));
                    } else {
                        println!(
                            "hf-passes {}: type={} blocks={} layers={} hidden={} dtype={} license={:?}",
                            dir,
                            rep["model_type"].as_str().unwrap_or("?"),
                            rep["block_path"].as_str().unwrap_or("?"),
                            rep["num_hidden_layers"],
                            rep["hidden_size"],
                            rep["torch_dtype"].as_str().unwrap_or("?"),
                            rep["card_license"]
                        );
                        if let Some(ws) = rep["warnings"].as_array() {
                            for w in ws.iter().filter_map(Value::as_str) {
                                println!("  warn: {w}");
                            }
                        }
                    }
                    ExitCode::SUCCESS
                }
                Err(e) => {
                    eprintln!("dl hf-passes: {e}");
                    ExitCode::FAILURE
                }
            }
        }
        other => {
            eprintln!("dl: unknown subcommand {other:?} (expected wsp or hf-passes)");
            ExitCode::from(2)
        }
    }
}

// ============================================================================
// Part 3: `check-agy` (Antigravity CLI, plugin, hooks, MCP & dispatch check)
// ============================================================================

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AgyCheckReport {
    pub ok: bool,
    pub agy_cli: Option<String>,
    pub agy_version: Option<String>,
    pub settings_path: String,
    pub settings_valid: bool,
    pub plugin_dir: String,
    pub plugin_valid: bool,
    pub hooks_valid: bool,
    pub global_mcp_servers: Vec<String>,
    pub workspace_mcp_servers: Vec<String>,
    pub tool_dispatch_self_test: bool,
    pub warnings: Vec<String>,
    pub errors: Vec<String>,
}

pub fn check_antigravity_env(home: &Path, workspace: Option<&Path>) -> AgyCheckReport {
    let mut warnings = Vec::new();
    let mut errors = Vec::new();

    let agy_bin = which("agy");
    let agy_version = agy_bin.as_ref().and_then(|_| {
        let res = run_cmd("agy", &["--version"]);
        if res.code == 0 {
            Some(res.stdout.trim().to_string())
        } else {
            None
        }
    });
    if agy_bin.is_none() {
        warnings.push("`agy` CLI not found on PATH".to_string());
    }

    let settings_path = home.join(".gemini/antigravity-cli/settings.json");
    let settings_valid = if settings_path.is_file() {
        match fs::read_to_string(&settings_path)
            .map_err(|e| e.to_string())
            .and_then(|s| serde_json::from_str::<Value>(&s).map_err(|e| e.to_string()))
        {
            Ok(v) if v.is_object() => true,
            Ok(_) => {
                errors.push(format!("{}: settings.json is not a JSON object", settings_path.display()));
                false
            }
            Err(e) => {
                errors.push(format!("{}: invalid JSON ({e})", settings_path.display()));
                false
            }
        }
    } else {
        errors.push(format!("settings.json not found at {}", settings_path.display()));
        false
    };

    let plugin_dir = home.join(".gemini/config/plugins/deepmodebot");
    let plugin_manifest = plugin_dir.join(".antigravity-plugin/plugin.json");
    let plugin_valid = if plugin_manifest.is_file() {
        match fs::read_to_string(&plugin_manifest)
            .map_err(|e| e.to_string())
            .and_then(|s| serde_json::from_str::<Value>(&s).map_err(|e| e.to_string()))
        {
            Ok(v) => {
                let valid = v.get("name").and_then(Value::as_str).is_some()
                    && v.get("version").and_then(Value::as_str).is_some();
                if !valid {
                    errors.push(format!(
                        "{}: plugin.json missing required name or version",
                        plugin_manifest.display()
                    ));
                }
                valid
            }
            Err(e) => {
                errors.push(format!("invalid plugin.json: {e}"));
                false
            }
        }
    } else {
        errors.push(format!(
            "deepmodebot plugin not installed at {}",
            plugin_dir.display()
        ));
        false
    };

    let hooks_path = plugin_dir.join("hooks/hooks.json");
    let alt_hooks = plugin_dir.join("hooks.json");
    let hooks_target = if hooks_path.is_file() {
        Some(&hooks_path)
    } else if alt_hooks.is_file() {
        Some(&alt_hooks)
    } else {
        None
    };
    let hooks_valid = match hooks_target {
        Some(hp) => match fs::read_to_string(hp)
            .map_err(|e| e.to_string())
            .and_then(|s| serde_json::from_str::<Value>(&s).map_err(|e| e.to_string()))
        {
            Ok(v) if v.is_object() => true,
            Ok(_) => {
                errors.push(format!("{} is not a JSON object", hp.display()));
                false
            }
            Err(e) => {
                errors.push(format!("invalid hooks JSON {}: {e}", hp.display()));
                false
            }
        },
        None => {
            errors.push(format!(
                "hooks.json not found under {}",
                plugin_dir.display()
            ));
            false
        }
    };

    let read_mcp_servers = |p: &Path, errs: &mut Vec<String>| -> Vec<String> {
        if !p.is_file() {
            return Vec::new();
        }
        match fs::read_to_string(p)
            .map_err(|e| e.to_string())
            .and_then(|s| serde_json::from_str::<Value>(&s).map_err(|e| e.to_string()))
        {
            Ok(v) => v
                .get("mcpServers")
                .and_then(Value::as_object)
                .map(|m| m.keys().cloned().collect())
                .unwrap_or_default(),
            Err(e) => {
                errs.push(format!("invalid MCP config {}: {e}", p.display()));
                Vec::new()
            }
        }
    };

    let global_mcp = home.join(".gemini/config/mcp_config.json");
    let global_mcp_servers = read_mcp_servers(&global_mcp, &mut errors);
    let workspace_mcp_servers = workspace
        .map(|w| read_mcp_servers(&w.join(".agents/mcp_config.json"), &mut errors))
        .unwrap_or_default();

    for srv in &workspace_mcp_servers {
        if global_mcp_servers.contains(srv) {
            warnings.push(format!(
                "workspace .agents/mcp_config.json defines {srv:?}, which is shadowed by global mcp_config.json"
            ));
        }
    }

    let probe_bin = |bin: &Path, args: &[&str]| -> bool {
        let s = bin.to_string_lossy();
        run_cmd(&s, args).code == 0
    };
    let sibling_dmb = std::env::current_exe().ok().and_then(|exe| {
        let bin_name = if cfg!(windows) { "dmb.exe" } else { "dmb" };
        let mut candidates = Vec::new();
        if let Some(p) = exe.parent() {
            candidates.push(p.join(bin_name));
            if let Some(gp) = p.parent() {
                candidates.push(gp.join(bin_name));
            }
        }
        candidates.into_iter().find(|c| c.is_file())
    });
    let tool_dispatch_self_test = agy_version.is_some()
        || which("dmb").is_some_and(|p| probe_bin(&p, &["--version"]))
        || sibling_dmb.is_some_and(|p| probe_bin(&p, &["--version"]));
    if !tool_dispatch_self_test {
        errors.push(
            "tool dispatch probe failed: neither `agy --version` nor `dmb --version` succeeded"
                .to_string(),
        );
    }

    let ok = errors.is_empty()
        && settings_valid
        && plugin_valid
        && hooks_valid
        && tool_dispatch_self_test;

    AgyCheckReport {
        ok,
        agy_cli: agy_bin.map(|p| p.to_string_lossy().into_owned()),
        agy_version,
        settings_path: settings_path.to_string_lossy().into_owned(),
        settings_valid,
        plugin_dir: plugin_dir.to_string_lossy().into_owned(),
        plugin_valid,
        hooks_valid,
        global_mcp_servers,
        workspace_mcp_servers,
        tool_dispatch_self_test,
        warnings,
        errors,
    }
}

pub fn run_check_agy(args: &[String]) -> ExitCode {
    let mut workspace: Option<PathBuf> = None;
    let mut home_override: Option<PathBuf> = None;
    let mut as_json = false;
    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-h" | "--help" => {
                println!("Usage: dmb check-agy [--workspace DIR] [--home DIR] [--json]");
                return ExitCode::SUCCESS;
            }
            "--workspace" if i + 1 < args.len() => {
                workspace = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--home" if i + 1 < args.len() => {
                home_override = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }
    let home = home_override.unwrap_or_else(home_dir);
    let ws = workspace.or_else(|| std::env::current_dir().ok());
    let rep = check_antigravity_env(&home, ws.as_deref());
    if as_json {
        println!("{}", dmb_core::json::to_pretty(&rep));
    } else {
        println!(
            "check-agy: ok={} cli={:?} plugin={} hooks={} global_mcp={}",
            rep.ok,
            rep.agy_cli,
            rep.plugin_valid,
            rep.hooks_valid,
            rep.global_mcp_servers.len()
        );
        for w in &rep.warnings {
            println!("  warn: {w}");
        }
        for e in &rep.errors {
            println!("  error: {e}");
        }
    }
    if rep.ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::FAILURE
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use uuid::Uuid;

    #[test]
    fn test_wsp_safetensors_svd_edits_and_paired_stats() {
        let tmp = std::env::temp_dir().join(format!("dmb-wsp-test-{}", Uuid::new_v4()));
        fs::create_dir_all(&tmp).unwrap();

        // Rank-1 matrix: [[1, 2], [2, 4]] -> eff_rank == 1.0
        let rank1 = Tensor {
            shape: vec![2, 2],
            data: vec![1.0, 2.0, 2.0, 4.0],
        };
        // Identity 2x2 -> eff_rank == 2.0
        let eye = Tensor {
            shape: vec![2, 2],
            data: vec![1.0, 0.0, 0.0, 1.0],
        };
        assert!((eff_rank(&rank1).unwrap() - 1.0).abs() < 1e-4);
        assert!((eff_rank(&eye).unwrap() - 2.0).abs() < 1e-4);

        let mut weights = BTreeMap::new();
        weights.insert("layer0.weight".into(), rank1.clone());
        weights.insert("lm_head.weight".into(), eye.clone());
        let st_path = tmp.join("model.safetensors");
        write_safetensors(&st_path, &weights).unwrap();
        let loaded = load_weights(&st_path).unwrap();
        assert_eq!(loaded["layer0.weight"], rank1);
        assert_eq!(loaded["lm_head.weight"], eye);

        let summary = summarize_weights(&loaded, true, 64);
        assert!(summary.contains("layer0.weight"));
        assert!(summary.contains("total parameters: 8"));

        // EditSession guards: forbidden tensor and whole-tensor scalar knob rejected
        let mut ses = EditSession::new(loaded, vec!["lm_head.weight".into()], false);
        assert!(ses.save_edit("lm_head.weight", eye.clone(), "bad").is_err());
        let scaled = Tensor {
            shape: vec![2, 2],
            data: vec![2.0, 4.0, 4.0, 8.0],
        };
        assert!(ses.save_edit("layer0.weight", scaled, "global scale").is_err());

        // Direction ablation removes projection along u=[1, 0]
        let ablated = ablate_direction(&eye, &[1.0, 0.0], 1.0, None, "out_in").unwrap();
        assert!(ablated.data[0].abs() < 1e-5);
        assert!((ablated.data[3] - 1.0).abs() < 1e-5);
        let st = ses.save_edit("layer0.weight", ablated, "targeted ablation").unwrap();
        assert!(st.changed > 0);

        // ASCII grid & paired stats & Budget
        let grid = ascii_grid(&[0.0, 0.5, 1.0, 0.25], 2, 2, " .:-=+*#%@").unwrap();
        assert_eq!(grid.lines().count(), 2);

        let stats = paired_stats(&[0.0, 0.0, 1.0, 0.0], &[1.0, 1.0, 1.0, 1.0]).unwrap();
        assert_eq!(stats["rescues"], 3);
        assert_eq!(stats["losses"], 0);

        let mut b = Budget::open(&tmp, 1).unwrap();
        assert_eq!(b.spend("generate", "trial").unwrap(), 1);
        assert!(b.spend("generate", "over").is_err());
        b.refund("error").unwrap();
        assert_eq!(b.remaining(), 1);

        let _ = fs::remove_dir_all(&tmp);
    }

    #[test]
    fn test_hf_passes_and_check_agy() {
        let tmp = std::env::temp_dir().join(format!("dmb-hf-agy-{}", Uuid::new_v4()));
        let model_dir = tmp.join("model");
        fs::create_dir_all(&model_dir).unwrap();
        fs::write(
            model_dir.join("config.json"),
            serde_json::to_string(&json!({
                "model_type": "qwen2",
                "hidden_size": 1024,
                "num_hidden_layers": 24,
                "num_attention_heads": 16,
                "num_key_value_heads": 4,
                "vocab_size": 151936,
                "torch_dtype": "bfloat16"
            }))
            .unwrap(),
        )
        .unwrap();
        fs::write(
            model_dir.join("README.md"),
            "---\nlicense: apache-2.0\n---\n# Model Card\n",
        )
        .unwrap();
        let hf = audit_hf_model_dir(&model_dir).unwrap();
        assert_eq!(hf["ok"], true);
        assert_eq!(hf["block_path"], "model.layers");
        assert_eq!(hf["gqa_ratio"], 4);
        assert_eq!(hf["card_license"], "apache-2.0");

        let fake_home = tmp.join("home");
        let fake_ws = tmp.join("ws");
        fs::create_dir_all(fake_home.join(".gemini/antigravity-cli")).unwrap();
        fs::create_dir_all(fake_home.join(".gemini/config/plugins/deepmodebot/.antigravity-plugin")).unwrap();
        fs::create_dir_all(fake_home.join(".gemini/config/plugins/deepmodebot/hooks")).unwrap();
        fs::create_dir_all(fake_ws.join(".agents")).unwrap();
        fs::write(fake_home.join(".gemini/antigravity-cli/settings.json"), "{}").unwrap();
        fs::write(
            fake_home.join(".gemini/config/plugins/deepmodebot/.antigravity-plugin/plugin.json"),
            r#"{"name":"deepmodebot","version":"0.12.0"}"#,
        )
        .unwrap();
        fs::write(
            fake_home.join(".gemini/config/plugins/deepmodebot/hooks/hooks.json"),
            "{}",
        )
        .unwrap();
        fs::write(
            fake_home.join(".gemini/config/mcp_config.json"),
            r#"{"mcpServers":{"omp":{"command":"bun"}}}"#,
        )
        .unwrap();
        fs::write(
            fake_ws.join(".agents/mcp_config.json"),
            r#"{"mcpServers":{"omp":{"command":"bun"}}}"#,
        )
        .unwrap();

        let agy = check_antigravity_env(&fake_home, Some(&fake_ws));
        assert!(agy.settings_valid);
        assert!(agy.plugin_valid);
        assert!(agy.hooks_valid);
        assert_eq!(
            agy.ok,
            agy.errors.is_empty()
                && agy.settings_valid
                && agy.plugin_valid
                && agy.hooks_valid
                && agy.tool_dispatch_self_test
        );
        if agy.agy_version.is_some() || which("dmb").is_some() {
            assert!(agy.tool_dispatch_self_test);
            assert!(agy.ok);
        }
        assert!(agy.warnings.iter().any(|w| w.contains("shadowed")));

        let empty_home = tmp.join("empty-home");
        fs::create_dir_all(&empty_home).unwrap();
        let missing = check_antigravity_env(&empty_home, None);
        assert!(!missing.ok);
        assert!(!missing.settings_valid);
        assert!(!missing.plugin_valid);
        assert!(!missing.hooks_valid);
        assert!(!missing.errors.is_empty());

        let _ = fs::remove_dir_all(&tmp);
    }
}
