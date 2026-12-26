use super::*;

pub(crate) fn slug_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z0-9]+(?:-[a-z0-9]+)*$").expect("valid regex"))
}

pub(crate) fn trivial_probe_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(r"(?i)^(?:ok|yes|checked|done|none|n/a|na|verified|looks\s+good|true)\.?$")
            .expect("valid regex")
    })
}

pub(crate) fn universal_claim_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)(?:^|[^A-Za-z0-9_])(?:100%|always\s+works|never\s+fails|zero\s+(?:bugs|errors|failures|gaps)|completely\s+bug[- ]free|supports?\s+all|handles?\s+every|guaranteed\s+to)(?:$|[^A-Za-z0-9_])",
        )
        .expect("valid regex")
    })
}

pub(crate) fn adversarial_signal_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)\b(?:issues?|bugs?|changelog|breaking|cve|advisor(?:y|ies)|source|code|line|repro|cmd:|test|benchmark|edge|limit|timeout|race|contradict|mismatch|falsif|counterexample|fail|regression|retract\w*|errat\w*|corrigendum|replicat\w*|sample\s+size|p-value|confound\w*|preprint|peer[- ]review\w*|methodolog\w*|ablation|meta[- ]analys\w*|rct|randomiz\w*|conflict|cohort|bias|generaliz\w*|effect\s+size|terminated|withdrawn|counterfactual\w*|lexical|overlap\w*|ssrf|injection\w*|fail-open|bypass\w*|deadlock\w*|drift\w*)\b",
        )
        .expect("valid regex")
    })
}

fn classify_structured_receipt(r: &str) -> Option<&'static str> {
    let (prefix, rest) = r.split_once(':')?;
    let body = rest.trim();
    if body.is_empty() || body.contains(char::is_whitespace) {
        return None;
    }
    match prefix.to_ascii_lowercase().as_str() {
        "doi" if body.starts_with("10.") && body.contains('/') => Some("doi"),
        "pmid" if body.bytes().all(|b| b.is_ascii_digit()) => Some("pubmed"),
        "pmcid" if body.starts_with("PMC") && body.len() > 3 => Some("pubmed"),
        "arxiv" if body.len() >= 6 => Some("arxiv"),
        "nct" if body.starts_with("NCT") && body.len() >= 7 => Some("clinical-trial"),
        "ror" if body.len() >= 6 => Some("ror"),
        "cve" if body.to_ascii_uppercase().starts_with("CVE-") => Some("advisory"),
        "ghsa" if body.to_ascii_uppercase().starts_with("GHSA-") => Some("advisory"),
        "rfc" if body.bytes().all(|b| b.is_ascii_digit()) => Some("rfc"),
        _ => None,
    }
}

fn is_receipt_line_spec(s: &str) -> bool {
    let t = s.trim();
    if t.is_empty() {
        return false;
    }
    match t.split_once('-') {
        Some((a, b)) => {
            !a.is_empty()
                && a.bytes().all(|c| c.is_ascii_digit())
                && !b.is_empty()
                && b.bytes().all(|c| c.is_ascii_digit())
        }
        None => t.bytes().all(|c| c.is_ascii_digit()),
    }
}

pub(crate) fn split_receipt_path_and_span(r: &str) -> (&str, &str, &str) {
    if let Some((head, tail)) = r.rsplit_once(':') {
        if head.len() > 1 && is_receipt_line_spec(tail) {
            if let Some((path2, line2)) = head.rsplit_once(':') {
                if path2.len() > 1
                    && !tail.contains('-')
                    && !line2.is_empty()
                    && line2.bytes().all(|c| c.is_ascii_digit())
                {
                    let line = line2.trim();
                    return (path2.trim(), line, line);
                }
            }
            let tail = tail.trim();
            let (start, end) = tail.split_once('-').unwrap_or((tail, tail));
            return (head.trim(), start.trim(), end.trim());
        }
    }
    (r.trim(), "", "")
}

pub fn split_receipt_path_and_line(r: &str) -> (&str, &str) {
    let (path, start, _) = split_receipt_path_and_span(r);
    (path, start)
}

fn versioned_source_error(r: &str) -> Option<Result<(), String>> {
    let (left, right) = r.split_once(':')?;
    if !left.contains('@') || left.starts_with('/') {
        return None;
    }
    let (repo, rev) = left.split_once('@').unwrap_or((left, ""));
    if repo.trim().is_empty() || rev.trim().is_empty() || right.trim().is_empty() {
        return Some(Err(format!(
            "malformed versioned-source receipt {r:?} (expected non-empty repo@ref:path)"
        )));
    }
    Some(Ok(()))
}

fn verify_local_file_span(cand: &Path, path_part: &str, receipt: &str, start: &str, end: &str) -> Result<(), String> {
    if !cand.is_file() {
        return Err(format!(
            "receipt line spec `{start}` is attached to a directory, not a file: {path_part}"
        ));
    }
    let (Ok(first), Ok(last)) = (start.parse::<usize>(), end.parse::<usize>()) else {
        return Err(format!("unparseable receipt line spec in {receipt}"));
    };
    let total = fs::read(cand)
        .map(|b| String::from_utf8_lossy(&b).lines().count())
        .unwrap_or(0);
    if first < 1 {
        return Err(format!("receipt start line must be >= 1 in {path_part}"));
    }
    if last < first {
        return Err(format!("receipt line range {first}-{last} is inverted in {path_part}"));
    }
    if last > total {
        return Err(format!("receipt line {last} out of range (1..{total}) in {path_part}"));
    }
    Ok(())
}

pub(crate) fn verify_local_or_external_receipt(receipt: &str, root: &Path) -> Result<&'static str, String> {
    let r = receipt.trim();
    if r.is_empty() {
        return Err("empty receipt".to_string());
    }
    if let Some(kind) = classify_structured_receipt(r) {
        return Ok(kind);
    }
    if let Some(rest) = r.strip_prefix("https://").or_else(|| r.strip_prefix("http://")) {
        let valid_host = !rest.is_empty()
            && !rest.contains(char::is_whitespace)
            && (rest.contains('.') || rest.starts_with("localhost"));
        return if valid_host { Ok("url") } else { Err(format!("malformed URL receipt: {receipt}")) };
    }
    if r.starts_with("cmd:") && r.len() > 6 {
        return Ok("command");
    }
    if r.strip_prefix("scan:")
        .or_else(|| r.strip_prefix("missing:"))
        .is_some_and(|rest| !rest.trim().is_empty())
    {
        return Ok("scan-state");
    }
    let versioned = versioned_source_error(r);
    if let Some(Ok(())) = versioned {
        return Ok("versioned-source");
    }
    let (path_part, start, end) = split_receipt_path_and_span(r);
    let safe_root = real_path(root);
    let cand = real_path(&safe_root.join(path_part));
    if !inside(&cand, &safe_root) {
        return Err(format!("receipt path escapes root: {receipt}"));
    }
    if !cand.exists() {
        return Err(match versioned {
            Some(Err(msg)) => msg,
            _ => format!("receipt path does not exist on disk: {path_part}"),
        });
    }
    if !start.is_empty() {
        verify_local_file_span(&cand, path_part, receipt, start, end)?;
    }
    Ok("local-file")
}

fn receipt_window_text(receipt: &str, root: &Path) -> Option<String> {
    let (path_part, start, end) = split_receipt_path_and_span(receipt.trim());
    let safe_root = real_path(root);
    let cand = real_path(&safe_root.join(path_part));
    if !inside(&cand, &safe_root) || !cand.is_file() {
        return None;
    }
    let bytes = fs::read(&cand).ok()?;
    let text = String::from_utf8_lossy(&bytes);
    let lines: Vec<&str> = text.lines().collect();
    let (lo, hi) = match (start.parse::<usize>(), end.parse::<usize>()) {
        (Ok(first), Ok(last)) if first >= 1 && last >= first => (
            first.saturating_sub(SUPPORT_CONTEXT_LINES).max(1),
            last.saturating_add(SUPPORT_CONTEXT_LINES).min(lines.len()),
        ),
        _ => (1, SUPPORT_HEAD_LINES.min(lines.len())),
    };
    if lo > hi {
        return Some(String::new());
    }
    Some(lines[lo - 1..hi].join("\n"))
}

static STOPWORD_SET: LazyLock<HashSet<&'static str>> = LazyLock::new(|| STOPWORDS.iter().copied().collect());
static SCOPE_IDENT_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"(?i)^(?:CVE-\d{4}-\d{4,}|GHSA(?:-[0-9a-z]{4}){3}|RFC-?\d{1,5})$").expect("valid regex")
});
static OWNER_REPO_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"^([A-Za-z0-9][A-Za-z0-9_.-]*)/([A-Za-z0-9][A-Za-z0-9_.-]*)$").expect("valid regex")
});
static COMPOUND_IDENT_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"^[A-Za-z][A-Za-z0-9]*(?:[-_][A-Za-z0-9]+)+$").expect("valid regex"));

fn is_numeric_token(s: &str) -> bool {
    let (int, frac) = match s.split_once('.') {
        Some((i, f)) => (i, Some(f)),
        None => (s, None),
    };
    !int.is_empty()
        && int.bytes().all(|b| b.is_ascii_digit())
        && frac.is_none_or(|f| !f.is_empty() && f.bytes().all(|b| b.is_ascii_digit()))
}

fn is_significant_term(w: &str) -> bool {
    !STOPWORD_SET.contains(w)
        && !w.bytes().all(|b| b.is_ascii_digit())
        && (w.chars().count() >= 3 || SHORT_TECH_TOKENS.contains(&w))
}

fn camel_components(s: &str) -> Vec<String> {
    let chars: Vec<char> = s.chars().collect();
    let mut out = Vec::new();
    let mut cur = String::new();
    for (i, &c) in chars.iter().enumerate() {
        if i > 0 && c.is_uppercase() && !cur.is_empty() {
            let prev = chars[i - 1];
            let next_lower = chars.get(i + 1).is_some_and(|n| n.is_lowercase());
            if prev.is_lowercase() || prev.is_ascii_digit() || (prev.is_uppercase() && next_lower) {
                out.push(cur.to_lowercase());
                cur.clear();
            }
        }
        cur.push(c);
    }
    if !cur.is_empty() {
        out.push(cur.to_lowercase());
    }
    out
}

fn is_word_char(c: char) -> bool {
    c.is_alphanumeric() || matches!(c, '_' | '-' | '.')
}

fn raw_words(text: &str) -> impl Iterator<Item = &str> {
    text.split(|c: char| !is_word_char(c))
        .map(|w| w.trim_matches(|c| matches!(c, '_' | '-' | '.')))
        .filter(|w| !w.is_empty())
}

#[derive(Default)]
struct LexProfile {
    seq: Vec<String>,
    pub(crate) terms: BTreeSet<String>,
    numbers: BTreeSet<String>,
}

fn lex_profile(text: &str) -> LexProfile {
    let mut p = LexProfile::default();
    for word in raw_words(text) {
        if is_numeric_token(word) {
            p.numbers.insert(word.to_string());
            continue;
        }
        for piece in word.split('.').filter(|s| !s.is_empty()) {
            if is_numeric_token(piece) {
                p.numbers.insert(piece.to_string());
                continue;
            }
            let comps: Vec<String> = piece
                .split(['_', '-'])
                .filter(|s| !s.is_empty())
                .flat_map(camel_components)
                .collect();
            if comps.len() > 1 {
                let whole = piece.to_lowercase();
                if is_significant_term(&whole) {
                    p.terms.insert(whole);
                }
            }
            for comp in comps {
                if is_numeric_token(&comp) {
                    p.numbers.insert(comp);
                } else if is_significant_term(&comp) {
                    p.terms.insert(comp.clone());
                    p.seq.push(comp);
                }
            }
        }
    }
    p
}

pub(crate) fn word_set(text: &str) -> BTreeSet<String> {
    raw_words(text)
        .map(str::to_lowercase)
        .filter(|w| is_significant_term(w) && !is_numeric_token(w))
        .collect()
}

pub(crate) fn coverage_tokens(text: &str) -> HashSet<String> {
    let mut out = HashSet::new();
    for word in raw_words(text) {
        out.insert(word.to_lowercase());
        for piece in word.split('.').filter(|s| !s.is_empty()) {
            out.insert(piece.to_lowercase());
            for part in piece.split(['_', '-']).filter(|s| !s.is_empty()) {
                out.insert(part.to_lowercase());
                out.extend(camel_components(part));
            }
        }
    }
    out
}

fn phrase_set(seq: &[String]) -> BTreeSet<String> {
    let mut out = BTreeSet::new();
    for n in 2..=3 {
        for w in seq.windows(n) {
            out.insert(w.join(" "));
        }
    }
    out
}

fn recall_ratio(claim: &BTreeSet<String>, source: &BTreeSet<String>) -> f64 {
    if claim.is_empty() {
        0.0
    } else {
        claim.intersection(source).count() as f64 / claim.len() as f64
    }
}

pub(crate) fn jaccard(a: &BTreeSet<String>, b: &BTreeSet<String>) -> f64 {
    let union = a.union(b).count();
    if union == 0 {
        0.0
    } else {
        a.intersection(b).count() as f64 / union as f64
    }
}

pub(crate) fn round4(x: f64) -> f64 {
    (x * 10_000.0).round() / 10_000.0
}

pub fn score_claim_support(claim: &str, source_text: &str) -> ClaimSupport {
    let c = lex_profile(claim);
    let s = lex_profile(source_text);
    let matched_terms = c.terms.intersection(&s.terms).count();
    let total_terms = c.terms.len();
    let term_score = recall_ratio(&c.terms, &s.terms);
    let claim_phrases = phrase_set(&c.seq);
    let phrase_score = if claim_phrases.is_empty() {
        term_score
    } else {
        recall_ratio(&claim_phrases, &phrase_set(&s.seq))
    };
    let numeric_score = (!c.numbers.is_empty()).then(|| recall_ratio(&c.numbers, &s.numbers));
    let score = round4(if matched_terms == 0 {
        0.0
    } else {
        match numeric_score {
            Some(ns) => 0.40 * phrase_score + 0.35 * term_score + 0.25 * ns,
            None => 0.50 * phrase_score + 0.50 * term_score,
        }
    });
    let band = if score >= HIGH_SUPPORT_FLOOR {
        "high"
    } else if score >= MEDIUM_SUPPORT_FLOOR {
        "medium"
    } else {
        "low"
    };
    ClaimSupport {
        score,
        band: band.to_string(),
        phrase_score: round4(phrase_score),
        term_score: round4(term_score),
        numeric_score: numeric_score.map(round4),
        matched_terms,
        total_terms,
    }
}

pub(crate) fn local_claim_support(claim: &ResearchClaim, receipt_kind: &str, root: &Path) -> Option<(ClaimSupport, usize)> {
    if receipt_kind != "local-file" {
        return None;
    }
    let window = receipt_window_text(&claim.primary_receipt, root)?;
    let window_chars = window.trim().chars().count();
    Some((score_claim_support(&claim.claim, &window), window_chars))
}

fn is_generic_scope_word(lower: &str) -> bool {
    let acronym_stem = lower.strip_suffix('s').unwrap_or(lower);
    STOPWORD_SET.contains(lower)
        || SCOPE_LEAD_WORDS.contains(&lower)
        || GENERIC_ACRONYMS.contains(&lower)
        || GENERIC_ACRONYMS.contains(&acronym_stem)
}

fn scope_entity_candidate(token: &str) -> Option<String> {
    if SCOPE_IDENT_RE.is_match(token) {
        return Some(token.to_string());
    }
    if let Some(caps) = OWNER_REPO_RE.captures(token) {
        let has_letter = |s: &str| s.chars().any(char::is_alphabetic);
        let (owner, repo) = (&caps[1], &caps[2]);
        let generic = |s: &str| STOPWORD_SET.contains(s.to_lowercase().as_str());
        return (has_letter(owner) && has_letter(repo) && !generic(owner) && !generic(repo))
            .then(|| token.to_string());
    }
    if COMPOUND_IDENT_RE.is_match(token) {
        if token.contains('_') {
            return Some(token.to_string());
        }
        let parts: Vec<String> = token.split('-').map(str::to_lowercase).collect();
        let last = parts.last().map_or("", String::as_str);
        let english_adj = last.ends_with("ed")
            || last.ends_with("ing")
            || matches!(last, "only" | "first" | "aware" | "free" | "safe" | "level" | "scale" | "wide" | "ready");
        let english = english_adj
            || parts.iter().any(|p| {
                STOPWORD_SET.contains(p.as_str()) || (p.chars().count() == 1 && p.chars().all(char::is_alphabetic))
            })
            || HYPHEN_PREFIX_WORDS.contains(&parts[0].as_str());
        return (!english).then(|| token.to_string());
    }
    if token.chars().count() < 2 || !token.chars().all(|c| c.is_alphanumeric() || matches!(c, '.' | '+' | '#')) {
        return None;
    }
    let mut chars = token.chars();
    let first_upper = chars.next().is_some_and(char::is_uppercase);
    let inner_upper = chars.any(char::is_uppercase);
    let has_alpha = token.chars().any(char::is_alphabetic);
    let has_digit = token.chars().any(|c| c.is_ascii_digit());
    let lower = token.to_lowercase();
    let version_tag = lower.strip_prefix('v').is_some_and(|d| !d.is_empty() && d.bytes().all(|b| b.is_ascii_digit()));
    if !(first_upper || inner_upper || (has_alpha && has_digit)) || version_tag || is_generic_scope_word(&lower) {
        return None;
    }
    Some(token.to_string())
}

pub fn extract_scope_entities(query: &str) -> Vec<String> {
    let tokens: Vec<&str> = query
        .split_whitespace()
        .map(|t| {
            let t = t.trim_matches(|c: char| "\"'`()[]{}<>,;:!?.*“”‘’".contains(c));
            t.strip_suffix("'s").or_else(|| t.strip_suffix("’s")).unwrap_or(t)
        })
        .filter(|t| !t.is_empty())
        .collect();
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    let mut i = 0;
    while i < tokens.len() {
        let tok = tokens[i];
        let mut entity = None;
        if tok.eq_ignore_ascii_case("rfc") {
            if let Some(num) = tokens.get(i + 1).filter(|n| n.bytes().all(|b| b.is_ascii_digit())) {
                entity = Some(format!("{tok} {num}"));
                i += 1;
            }
        }
        if entity.is_none() {
            entity = if let Some(idx) = tok.find("github.com/") {
                let mut segs = tok[idx + "github.com/".len()..].split('/').filter(|s| !s.is_empty());
                match (segs.next(), segs.next()) {
                    (Some(owner), Some(repo)) => Some(format!("{owner}/{}", repo.trim_end_matches(".git"))),
                    _ => None,
                }
            } else if tok.contains("://") {
                None
            } else {
                scope_entity_candidate(tok)
            };
        }
        if let Some(e) = entity {
            if seen.insert(e.to_lowercase()) {
                out.push(e);
            }
        }
        i += 1;
    }
    out
}
